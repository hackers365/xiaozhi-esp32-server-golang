//go:build e2e

package nocgo_e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/spf13/viper"
	"xiaozhi-esp32-server-golang/internal/codec/opus"
)

// The server process, transports and audio processing are real. External
// control-plane and cloud protocols are fixtures, so these tests need no keys.
type cloudFixture struct {
	server            *httptest.Server
	asrBytes          atomic.Int64
	asrConnections    atomic.Int64
	llmCalls          atomic.Int64
	ttsCalls          atomic.Int64
	vadStops          atomic.Int64
	slowTTS           atomic.Bool
	ttsCancelled      atomic.Int64
	capabilityReports atomic.Int64
	deviceConfig      func(string) map[string]any
	redactKeys        []string
	serverLogPath     string
}

func newCloudFixture(t *testing.T) *cloudFixture {
	f := &cloudFixture{}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.server.Close)
	return f
}

func jsonResponse(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func configItem(provider string, data map[string]any) map[string]any {
	b, _ := json.Marshal(data)
	return map[string]any{"provider": provider, "json_data": string(b)}
}

func (f *cloudFixture) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/asr":
		f.serveASR(w, r)
	case "/v1/chat/completions":
		f.llmCalls.Add(1)
		var req struct{ Stream bool }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			jsonResponse(w, map[string]any{"id": "fixture", "choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "这是无 CGO 的测试回复。"}, "finish_reason": "stop"}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"这是无 CGO 的测试回复。\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	case "/tts":
		f.ttsCalls.Add(1)
		duration := 800 * time.Millisecond
		if f.slowTTS.Load() {
			duration = 8 * time.Second
		}
		wav := wave(24000, duration)
		w.Header().Set("Content-Type", "audio/wav")
		for start := 0; start < len(wav); start += 960 {
			select {
			case <-r.Context().Done():
				f.ttsCancelled.Add(1)
				return
			default:
			}
			if _, err := w.Write(wav[start:min(start+960, len(wav))]); err != nil {
				f.ttsCancelled.Add(1)
				return
			}
			if flush, ok := w.(http.Flusher); ok {
				flush.Flush()
			}
			if duration > time.Second {
				select {
				case <-r.Context().Done():
					f.ttsCancelled.Add(1)
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}
	case "/api/system/configs":
		jsonResponse(w, map[string]any{"data": map[string]any{}})
	case "/api/configs":
		if f.deviceConfig != nil {
			jsonResponse(w, map[string]any{"data": f.deviceConfig(r.URL.Query().Get("device_id"))})
			return
		}
		auto := !strings.Contains(r.URL.Query().Get("device_id"), "manual")
		jsonResponse(w, map[string]any{"data": map[string]any{
			"asr":    configItem("aliyun_qwen3", map[string]any{"api_key": "fixture", "ws_url": strings.Replace(f.server.URL, "http://", "ws://", 1) + "/asr", "model": "fixture", "sample_rate": 16000, "format": "pcm", "auto_end": auto}),
			"llm":    configItem("openai", map[string]any{"type": "openai", "api_key": "fixture", "base_url": f.server.URL + "/v1", "model_name": "fixture", "streamable": true}),
			"tts":    configItem("openai", map[string]any{"api_key": "fixture", "api_url": f.server.URL + "/tts", "model": "fixture", "voice": "fixture", "response_format": "wav"}),
			"memory": configItem("nomemo", map[string]any{}), "vad": configItem("ten_vad", map[string]any{}), "memory_mode": "none", "speaker_chat_mode": "off", "agent_id": "1", "prompt": "回答一句简短的话。",
		}})
	case "/api/internal/device/check-activation":
		jsonResponse(w, map[string]any{"activated": true})
	case "/ws":
		if r.Header.Get("X-Cgo-Enabled") == "false" {
			f.capabilityReports.Add(1)
		}
		conn, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var request struct {
				ID string `json:"id"`
			}
			if err = conn.ReadJSON(&request); err != nil {
				return
			}
			if request.ID != "" {
				_ = conn.WriteJSON(map[string]any{"id": request.ID, "type": "response", "status": 200, "body": map[string]any{}})
			}
		}
	default:
		jsonResponse(w, map[string]any{"data": []any{}})
	}
}

func (f *cloudFixture) serveASR(w http.ResponseWriter, r *http.Request) {
	c, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	f.asrConnections.Add(1)
	active, automatic, finished := false, false, false
	silent := 0
	complete := func() {
		if finished {
			return
		}
		finished = true
		if automatic {
			f.vadStops.Add(1)
			_ = c.WriteJSON(map[string]any{"type": "input_audio_buffer.speech_stopped"})
		}
		_ = c.WriteJSON(map[string]any{"type": "input_audio_buffer.committed"})
		_ = c.WriteJSON(map[string]any{"type": "conversation.item.input_audio_transcription.completed", "transcript": "请回答一条简短的消息。"})
	}
	for {
		var event map[string]any
		if c.ReadJSON(&event) != nil {
			return
		}
		switch event["type"] {
		case "session.update":
			active, finished, silent = false, false, 0
			if session, ok := event["session"].(map[string]any); ok {
				if turn, ok := session["turn_detection"].(map[string]any); ok {
					automatic = turn["type"] == "server_vad"
				}
			}
			_ = c.WriteJSON(map[string]any{"type": "session.updated"})
		case "input_audio_buffer.append":
			data, _ := event["audio"].(string)
			pcm, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				return
			}
			f.asrBytes.Add(int64(len(pcm)))
			peak := 0
			for i := 0; i+1 < len(pcm); i += 2 {
				v := int(int16(binary.LittleEndian.Uint16(pcm[i:])))
				peak = max(peak, max(v, -v))
			}
			if peak > 500 {
				silent = 0
				if !active {
					active = true
					_ = c.WriteJSON(map[string]any{"type": "input_audio_buffer.speech_started"})
				}
			} else if active {
				silent += len(pcm) / 2
			}
			if automatic && silent >= 2400 {
				complete()
			}
		case "input_audio_buffer.commit":
			complete()
		case "session.finish":
			_ = c.WriteJSON(map[string]any{"type": "session.finished"})
		}
	}
}

func wave(rate int, duration time.Duration) []byte {
	n := rate * int(duration/time.Millisecond) / 1000
	b := make([]byte, 44+2*n)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], uint32(rate))
	binary.LittleEndian.PutUint32(b[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], uint32(n*2))
	for i := 0; i < n; i++ {
		v := int16(9000 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
		binary.LittleEndian.PutUint16(b[44+2*i:], uint16(v))
	}
	return b
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

type serverOptions struct {
	mqtt        bool
	managerPort int
}

func startServer(t *testing.T, f *cloudFixture, options ...serverOptions) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binaryPath := os.Getenv("NOCGO_E2E_SERVER")
	if binaryPath != "" && !filepath.IsAbs(binaryPath) {
		binaryPath = filepath.Join(root, binaryPath)
	}
	if binaryPath == "" {
		binaryPath = filepath.Join(dir, "server")
		if runtime.GOOS == "windows" {
			binaryPath += ".exe"
		}
		cmd := exec.Command("go", "build", "-mod=readonly", "-tags", "manager", "-o", binaryPath, "./cmd/server")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build: %v\n%s", err, out)
		}
	}
	binaryPath, err = filepath.Abs(binaryPath)
	if err != nil {
		t.Fatal(err)
	}
	// The program uses its executable directory as its working directory.
	// Copy a supplied artifact so every runtime file stays inside this fixture.
	if os.Getenv("NOCGO_E2E_SERVER") != "" {
		data, err := os.ReadFile(binaryPath)
		if err != nil {
			t.Fatal(err)
		}
		binaryPath = filepath.Join(dir, "server")
		if runtime.GOOS == "windows" {
			binaryPath += ".exe"
		}
		if err = os.WriteFile(binaryPath, data, 0755); err != nil {
			t.Fatal(err)
		}
	}
	version, err := exec.Command(binaryPath, "-version").CombinedOutput()
	if err != nil || !bytes.Contains(version, []byte("cgo=false")) {
		t.Fatalf("expected CGO-free binary: %v %s", err, version)
	}
	port := freeTCPPort(t)
	v := viper.New()
	v.SetConfigFile(filepath.Join(root, "build/common/main_config.yaml"))
	if err = v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	for k, value := range map[string]any{
		"manager.backend_url":                    f.server.URL,
		"manager.auth_token":                     "fixture",
		"manager.endpoint_auth_token":            "fixture-endpoint-secret",
		"config_provider.enable_periodic_update": false,
		"websocket.host":                         "127.0.0.1", "websocket.port": port,
		"mqtt.enable": false, "mqtt_server.enable": false,
		"mcp.enable": false, "local_mcp.enable": false, "voice_identify.enable": false,
		"redis.host": "127.0.0.1", "redis.port": freeTCPPort(t),
		"chat.realtime_mode": 4, "auth.enable": false,
		"log.level": "debug", "log.path": "logs",
	} {
		v.Set(k, value)
	}
	var opts serverOptions
	if len(options) > 0 {
		opts = options[0]
	}
	if opts.mqtt {
		mqttPort := freeTCPPort(t)
		udp, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		udpPort := udp.LocalAddr().(*net.UDPAddr).Port
		udp.Close()
		for k, value := range map[string]any{
			"mqtt.enable": true, "mqtt.broker": "127.0.0.1", "mqtt.port": mqttPort,
			"mqtt_server.enable": true, "mqtt_server.listen_host": "127.0.0.1", "mqtt_server.listen_port": mqttPort,
			"udp.listen_host": "127.0.0.1", "udp.listen_port": udpPort, "udp.external_host": "127.0.0.1", "udp.external_port": udpPort,
			"ota.test.mqtt.enable": true, "ota.test.mqtt.endpoint": fmt.Sprintf("127.0.0.1:%d", mqttPort),
		} {
			v.Set(k, value)
		}
	}
	config, err := json.Marshal(v.AllSettings())
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.json")
	if err = os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.Create(filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	f.serverLogPath = logFile.Name()
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{"-c", configPath, "-manager-enable=false", "-asr-enable=false"}
	if opts.managerPort > 0 {
		managerConfig := map[string]any{
			"server":   map[string]any{"host": "127.0.0.1", "port": fmt.Sprint(opts.managerPort), "mode": "release"},
			"database": map[string]any{"type": "sqlite", "sqlite": map[string]any{"file_path": filepath.Join(dir, "manager.db")}},
			"jwt":      map[string]any{"secret": managerJWTSecret, "expire_hour": 1}, "internal_auth_token": "fixture", "endpoint_auth_token": "fixture-endpoint-secret",
			"storage": map[string]any{"speaker_audio_path": filepath.Join(dir, "speaker-audio"), "max_file_size": 1048576},
		}
		data, err := json.Marshal(managerConfig)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "manager.json")
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		args = []string{"-c", configPath, "-manager-enable=true", "-manager-config", path, "-asr-enable=false"}
	}
	cmd := exec.CommandContext(ctx, binaryPath, args...)
	cmd.Env = append(os.Environ(), "JWT_SECRET="+managerJWTSecret)
	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var processErr error
	go func() { processErr = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		cancel()
		<-exited
		logFile.Close()
		if t.Failed() {
			out, _ := os.ReadFile(logFile.Name())
			for _, key := range f.redactKeys {
				if key != "" {
					out = bytes.ReplaceAll(out, []byte(key), []byte("[REDACTED]"))
				}
			}
			if len(out) > 100000 {
				out = out[len(out)-100000:]
			}
			t.Logf("server log:\n%s", out)
		}
	})
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-exited:
			t.Fatalf("server exited during startup: %v", processErr)
		default:
		}
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 200*time.Millisecond)
		if err == nil {
			conn.Close()
			url := fmt.Sprintf("ws://127.0.0.1:%d/xiaozhi/v1/", port)
			if opts.mqtt {
				// The device socket starts before the background MQTT adapter has
				// necessarily subscribed. Probe with a separate device so startup
				// packet loss cannot consume the first voice case's hello.
				connectMQTTDevice(t, url, "startup-probe", 16000, true)
			}
			return url
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("server did not listen")
	return ""
}

type deviceEvent struct {
	typ, state, text string
	at               time.Time
	outputRate       int
	audio            []byte
	err              error
}
type device struct {
	conn       *websocket.Conn
	events     chan deviceEvent
	done       chan struct{}
	decoder    *opus.Decoder
	rate       int
	outputRate int
	writeJSON  func(any) error
	writeAudio func([]byte) error
}

func connectDevice(t *testing.T, url, mode string, rate int) *device {
	t.Helper()
	id := fmt.Sprintf("nocgo-e2e-%s-%d", mode, time.Now().UnixNano())
	headers := http.Header{"Device-Id": {id}, "Client-Id": {"nocgo-e2e"}, "Protocol-Version": {"1"}}
	c, _, err := websocket.DefaultDialer.Dial(url, headers)
	if err != nil {
		t.Fatal(err)
	}
	d := &device{conn: c, events: make(chan deviceEvent, 2048), done: make(chan struct{}), rate: rate}
	d.writeJSON = c.WriteJSON
	d.writeAudio = func(p []byte) error { return c.WriteMessage(websocket.BinaryMessage, p) }
	t.Cleanup(func() { close(d.done); c.Close() })
	go func() {
		for {
			kind, p, err := c.ReadMessage()
			e := deviceEvent{err: err, at: time.Now()}
			if kind == websocket.BinaryMessage {
				e.audio = p
			} else {
				var v struct {
					Type, State, Text string
					AudioParams       struct {
						SampleRate int `json:"sample_rate"`
					} `json:"audio_params"`
				}
				_ = json.Unmarshal(p, &v)
				e.typ, e.state, e.text = v.Type, v.State, v.Text
				e.outputRate = v.AudioParams.SampleRate
			}
			select {
			case d.events <- e:
			case <-d.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	d.send(t, map[string]any{"type": "hello", "device_id": id, "transport": "websocket", "version": 1, "features": map[string]any{}, "audio_params": map[string]any{"sample_rate": rate, "channels": 1, "frame_duration": 20, "format": "opus"}})
	select {
	case e := <-d.events:
		if e.err != nil || e.typ != "hello" {
			t.Fatalf("hello: %+v", e)
		}
		d.outputRate = e.outputRate
	case <-time.After(10 * time.Second):
		t.Fatal("hello timeout")
	}
	d.decoder, err = opus.NewDecoder(d.outputRate, 1)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func (d *device) send(t *testing.T, v any) {
	t.Helper()
	if err := d.writeJSON(v); err != nil {
		t.Fatal(err)
	}
}
func (d *device) speak(t *testing.T, mode string) {
	t.Helper()
	d.send(t, map[string]any{"type": "listen", "state": "start", "mode": mode})
	time.Sleep(150 * time.Millisecond)
	e, err := opus.NewEncoder(d.rate, 1, opus.AppAudio)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]int16, d.rate/50)
	out := make([]byte, 2000)
	for frame := 0; frame < 45; frame++ {
		for i := range pcm {
			pcm[i] = 0
			if frame < 25 {
				pcm[i] = int16(9000 * math.Sin(2*math.Pi*330*float64(frame*len(pcm)+i)/float64(d.rate)))
			}
		}
		n, err := e.Encode(pcm, out)
		if err != nil {
			t.Fatal(err)
		}
		if err = d.writeAudio(out[:n]); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mode == "manual" {
		d.send(t, map[string]any{"type": "listen", "state": "stop", "mode": mode})
	}
}
func (d *device) roundtrip(t *testing.T) {
	t.Helper()
	deadline := time.After(20 * time.Second)
	stt, sentence, audio, signal, samples := 0, 0, 0, 0, 0
	for {
		select {
		case e := <-d.events:
			if e.err != nil {
				t.Fatal(e.err)
			}
			if len(e.audio) > 0 {
				pcm := make([]int16, d.outputRate*120/1000)
				n, err := d.decoder.Decode(e.audio, pcm)
				if err != nil || n == 0 {
					t.Fatalf("decode reply: %d %v", n, err)
				}
				audio++
				samples += n
				for _, v := range pcm[:n] {
					if v != 0 {
						signal++
						break
					}
				}
			}
			if e.typ == "stt" && e.text != "" {
				stt++
			}
			if e.typ == "tts" && e.state == "sentence_start" && e.text != "" {
				sentence++
			}
			if e.typ == "tts" && e.state == "stop" {
				if stt == 0 || sentence == 0 || audio == 0 || signal == 0 || samples < d.outputRate*700/1000 {
					t.Fatalf("incomplete roundtrip stt=%d sentence=%d audio=%d signal=%d samples=%d", stt, sentence, audio, signal, samples)
				}
				t.Logf("stt=%d sentences=%d decoded_audio=%d signal_frames=%d output=%dHz/%dms", stt, sentence, audio, signal, d.outputRate, samples*1000/d.outputRate)
				return
			}
		case <-deadline:
			t.Fatalf("roundtrip timeout stt=%d sentence=%d audio=%d", stt, sentence, audio)
		}
	}
}

func TestNoCGOVoiceRoundtrip(t *testing.T) {
	f := newCloudFixture(t)
	url := startServer(t, f)
	for _, profile := range []struct {
		mode        string
		rate, turns int
	}{{"manual", 16000, 3}, {"auto", 16000, 3}, {"auto", 24000, 2}, {"auto", 48000, 1}, {"realtime", 16000, 2}} {
		t.Run(fmt.Sprintf("%s_%d", profile.mode, profile.rate), func(t *testing.T) {
			d := connectDevice(t, url, profile.mode, profile.rate)
			for turn := 0; turn < profile.turns; turn++ {
				d.speak(t, profile.mode)
				d.roundtrip(t)
			}
		})
	}
	t.Run("abort_during_tts_then_resume", func(t *testing.T) {
		d := connectDevice(t, url, "manual-abort", 16000)
		cancelled := f.ttsCancelled.Load()
		f.slowTTS.Store(true)
		t.Cleanup(func() { f.slowTTS.Store(false) })
		d.speak(t, "manual")
		deadline := time.After(10 * time.Second)
		for {
			select {
			case event := <-d.events:
				if event.err != nil {
					t.Fatal(event.err)
				}
				if len(event.audio) > 0 {
					goto playing
				}
			case <-deadline:
				t.Fatal("TTS did not produce audio before abort")
			}
		}
	playing:
		started := time.Now()
		d.send(t, map[string]any{"type": "abort", "reason": "wake_word_detected"})
		deadline = time.After(3 * time.Second)
		for {
			select {
			case event := <-d.events:
				if event.err != nil {
					t.Fatal(event.err)
				}
				if event.typ == "tts" && event.state == "stop" {
					goto stopped
				}
			case <-deadline:
				t.Fatal("abort did not stop TTS")
			}
		}
	stopped:
		t.Logf("abort to tts.stop: %s", time.Since(started))
		until := time.Now().Add(3 * time.Second)
		for f.ttsCancelled.Load() == cancelled && time.Now().Before(until) {
			time.Sleep(10 * time.Millisecond)
		}
		if f.ttsCancelled.Load() == cancelled {
			t.Fatal("upstream TTS request was not cancelled")
		}
		f.slowTTS.Store(false)
		d.speak(t, "manual")
		d.roundtrip(t)
	})
	t.Run("local_vad_required_rejected_then_manual_recovers", func(t *testing.T) {
		d := connectDevice(t, url, "manual-no-cloud-vad", 16000)
		before := f.asrConnections.Load()
		d.speak(t, "auto")
		if f.asrConnections.Load() != before {
			t.Fatal("automatic listening started ASR without cloud VAD")
		}
		select {
		case event := <-d.events:
			t.Fatalf("unexpected output for rejected listen: %+v", event)
		case <-time.After(200 * time.Millisecond):
		}
		d.speak(t, "manual")
		d.roundtrip(t)
	})
	if f.asrBytes.Load() == 0 || f.vadStops.Load() == 0 || f.llmCalls.Load() == 0 || f.ttsCalls.Load() == 0 || f.capabilityReports.Load() == 0 {
		t.Fatalf("missing upstream stages pcm=%d vad=%d llm=%d tts=%d capabilities=%d", f.asrBytes.Load(), f.vadStops.Load(), f.llmCalls.Load(), f.ttsCalls.Load(), f.capabilityReports.Load())
	}
	t.Logf("real process, fixture cloud: pcm_bytes=%d cloud_vad_stops=%d llm=%d tts=%d", f.asrBytes.Load(), f.vadStops.Load(), f.llmCalls.Load(), f.ttsCalls.Load())
}
