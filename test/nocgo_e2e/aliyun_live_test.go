//go:build e2e && aliyun_live

package nocgo_e2e

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-audio/wav"
	"xiaozhi-esp32-server-golang/internal/codec/opus"
	"xiaozhi-esp32-server-golang/internal/util"
)

func liveEnv(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

// TestAliyunLive uses real ASR, LLM and TTS endpoints. Only the device's
// configuration/control plane is local. Explicit tags prevent billable CI calls.
func TestAliyunLive(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("DASHSCOPE_API_KEY"))
	if path := os.Getenv("DASHSCOPE_API_KEY_FILE"); key == "" && path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("cannot read DASHSCOPE_API_KEY_FILE")
		}
		key = strings.TrimSpace(string(data))
	}
	if key == "" {
		t.Fatal("real Aliyun test requires DASHSCOPE_API_KEY or a plaintext DASHSCOPE_API_KEY_FILE; no cloud calls were made")
	}
	host := "dashscope.aliyuncs.com"
	switch region := liveEnv("ALIYUN_REGION", "beijing"); region {
	case "beijing":
	case "singapore":
		host = "dashscope-intl.aliyuncs.com"
	default:
		t.Fatalf("unsupported ALIYUN_REGION %q; use beijing or singapore", region)
	}
	// Workspace-scoped URLs supplied by the console take precedence over the
	// legacy regional endpoints. Keep all three services in the same region.
	baseURL := strings.TrimRight(liveEnv("DASHSCOPE_BASE_URL", "https://"+host+"/compatible-mode/v1"), "/")
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme != "https" || !strings.HasSuffix(base.Hostname(), ".aliyuncs.com") || base.User != nil {
		t.Fatal("DASHSCOPE_BASE_URL must be an official Aliyun HTTPS API URL")
	}
	host = base.Host
	asrModel := liveEnv("ALIYUN_ASR_MODEL", "qwen3-asr-flash-realtime")
	llmModel := liveEnv("ALIYUN_LLM_MODEL", "qwen-plus")
	ttsModel := liveEnv("ALIYUN_TTS_MODEL", "qwen3-tts-flash")
	voice := liveEnv("ALIYUN_TTS_VOICE", "Cherry")
	f := newCloudFixture(t)
	f.redactKeys = []string{key}
	f.deviceConfig = func(id string) map[string]any {
		return map[string]any{
			"asr":    configItem("aliyun_qwen3", map[string]any{"api_key": key, "ws_url": "wss://" + host + "/api-ws/v1/realtime", "model": asrModel, "sample_rate": 16000, "format": "pcm", "language": "zh", "auto_end": !strings.Contains(id, "manual")}),
			"llm":    configItem("openai", map[string]any{"type": "openai", "api_key": key, "base_url": baseURL, "model_name": llmModel, "streamable": true, "max_tokens": 100}),
			"tts":    configItem("aliyun_qwen", map[string]any{"api_key": key, "api_url": "https://" + host + "/api/v1/services/aigc/multimodal-generation/generation", "model": ttsModel, "voice": voice, "language_type": "Chinese", "stream": true, "frame_duration": 20, "format": "pcm"}),
			"memory": configItem("nomemo", map[string]any{}), "vad": configItem("ten_vad", map[string]any{}), "memory_mode": "none", "speaker_chat_mode": "off", "agent_id": "1",
			"prompt": "你正在参与语音链路测试。根据用户的语音内容，用一句不超过十五个汉字的中文简短回复。不要使用工具。",
		}
	}
	url := startServer(t, f, serverOptions{mqtt: true})
	input := liveEnv("ALIYUN_E2E_WAV", "../../asr_server/test/asr/test_wavs/zh.wav")
	data, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	decoder := wav.NewDecoder(bytes.NewReader(data))
	buffer, err := decoder.FullPCMBuffer()
	if err != nil || buffer == nil || buffer.Format.NumChannels != 1 || buffer.SourceBitDepth != 16 {
		t.Fatal("ALIYUN_E2E_WAV must be a mono PCM16 WAV")
	}
	inputPCM := make([]float32, len(buffer.Data))
	for i, sample := range buffer.Data {
		inputPCM[i] = float32(sample) / 32768
	}
	if len(inputPCM) == 0 || len(inputPCM) > buffer.Format.SampleRate*15 {
		t.Fatal("speech sample must contain 0-15 seconds of audio")
	}
	t.Logf("real cloud host=%s ASR=%s LLM=%s TTS=%s input=%dHz/%.2fs", host, asrModel, llmModel, ttsModel, buffer.Format.SampleRate, float64(len(inputPCM))/float64(buffer.Format.SampleRate))
	for _, profile := range []struct {
		transport, mode string
		rate, turns     int
	}{
		{"websocket", "manual", 16000, 2}, {"websocket", "auto", 16000, 2}, {"websocket", "auto", 24000, 1}, {"websocket", "realtime", 16000, 1},
		{"mqtt_udp", "manual", 16000, 1}, {"mqtt_udp", "auto", 16000, 1},
	} {
		t.Run(fmt.Sprintf("%s_%s_%d", profile.transport, profile.mode, profile.rate), func(t *testing.T) {
			var d *device
			if profile.transport == "mqtt_udp" {
				d = connectMQTTDevice(t, url, profile.mode, profile.rate)
			} else {
				d = connectDevice(t, url, profile.mode, profile.rate)
			}
			pcm := util.ResampleLinearFloat32(inputPCM, buffer.Format.SampleRate, profile.rate)
			for turn := 0; turn < profile.turns; turn++ {
				liveVoiceTurn(t, d, profile.mode, pcm, turn)
			}
		})
		if t.Failed() {
			break
		}
	}
	if f.asrBytes.Load() != 0 || f.llmCalls.Load() != 0 || f.ttsCalls.Load() != 0 {
		t.Fatal("live run unexpectedly called a simulated cloud endpoint")
	}
}

func uploadLiveAudio(d *device, pcm []float32, tailMS int) error {
	encoder, err := opus.NewEncoder(d.rate, 1, opus.AppAudio)
	if err != nil {
		return err
	}
	frame := make([]int16, d.rate/50)
	packet := make([]byte, 2000)
	for offset := 0; offset < len(pcm)+d.rate*tailMS/1000; offset += len(frame) {
		for i := range frame {
			frame[i] = 0
			if offset+i < len(pcm) {
				frame[i] = int16(pcm[offset+i] * 32767)
			}
		}
		n, err := encoder.Encode(frame, packet)
		if err != nil {
			return err
		}
		if err = d.writeAudio(packet[:n]); err != nil {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

func liveVoiceTurn(t *testing.T, d *device, mode string, pcm []float32, turn int) {
	t.Helper()
	d.send(t, map[string]any{"type": "listen", "state": "start", "mode": mode})
	time.Sleep(150 * time.Millisecond)
	tailMS, err := strconv.Atoi(liveEnv("CLOUD_VAD_TAIL_SILENCE_MS", "1000"))
	if err != nil || tailMS < 0 || tailMS > 10000 {
		t.Fatal("invalid CLOUD_VAD_TAIL_SILENCE_MS")
	}
	if err := uploadLiveAudio(d, pcm, tailMS); err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if mode == "manual" {
		d.send(t, map[string]any{"type": "listen", "state": "stop", "mode": mode})
	}
	wait, err := time.ParseDuration(liveEnv("CLOUD_VAD_REPLY_TIMEOUT", "90s"))
	if err != nil || wait <= 0 {
		t.Fatal("invalid CLOUD_VAD_REPLY_TIMEOUT")
	}
	deadline := time.After(wait)
	var recognized, reply strings.Builder
	var output []int16
	frames := 0
	firstAudio := time.Time{}
	for {
		select {
		case event := <-d.events:
			if event.err != nil {
				t.Fatal(event.err)
			}
			if event.typ == "stt" {
				recognized.WriteString(event.text)
			}
			if event.typ == "tts" && event.state == "sentence_start" {
				reply.WriteString(event.text)
			}
			if len(event.audio) > 0 {
				decoded := make([]int16, d.outputRate*120/1000)
				n, err := d.decoder.Decode(event.audio, decoded)
				if err != nil || n == 0 {
					t.Fatalf("decode real cloud reply: %v", err)
				}
				output = append(output, decoded[:n]...)
				frames++
				if firstAudio.IsZero() {
					firstAudio = event.at
				}
			}
			if event.typ == "tts" && event.state == "stop" {
				// This sample contains a natural pause. In realtime mode its
				// second phrase can cancel the first response before any audio is
				// played. Wait for the subsequent response to finish.
				if mode == "realtime" && (frames == 0 || event.at.Before(ended)) {
					t.Log("observed realtime response interruption; waiting for final playback")
					continue
				}
				signal := false
				for _, v := range output {
					if v != 0 {
						signal = true
						break
					}
				}
				if recognized.Len() == 0 || reply.Len() == 0 || !signal {
					t.Fatalf("incomplete real voice turn: STT=%q reply=%q frames=%d signal=%v", recognized.String(), reply.String(), frames, signal)
				}
				t.Logf("real STT=%q reply=%q Opus_frames=%d audio=%dHz/%dms upload_end_to_first_audio=%s", recognized.String(), reply.String(), frames, d.outputRate, len(output)*1000/d.outputRate, firstAudio.Sub(ended))
				if dir := os.Getenv("ALIYUN_E2E_OUTPUT_DIR"); dir != "" {
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
					payload := append(wave(d.outputRate, 0), make([]byte, len(output)*2)...)
					binary.LittleEndian.PutUint32(payload[4:], uint32(len(payload)-8))
					binary.LittleEndian.PutUint32(payload[40:], uint32(len(output)*2))
					for i, v := range output {
						binary.LittleEndian.PutUint16(payload[44+i*2:], uint16(v))
					}
					name := strings.NewReplacer("/", "_", "\\", "_").Replace(t.Name()) + fmt.Sprintf("_turn%d.wav", turn+1)
					if err := os.WriteFile(filepath.Join(dir, name), payload, 0600); err != nil {
						t.Fatal(err)
					}
				}
				return
			}
		case <-deadline:
			t.Fatalf("real cloud timeout: STT=%q reply=%q frames=%d", recognized.String(), reply.String(), frames)
		}
	}
}

// Send a second utterance while real TTS is playing, with no abort, stop or
// second listen.start. A first-text interruption must precede the second final.
func liveVoiceInterruption(t *testing.T, d *device, pcm []float32, logPath string) {
	t.Helper()
	d.send(t, map[string]any{"type": "listen", "state": "start", "mode": "realtime"})
	time.Sleep(150 * time.Millisecond)
	if err := uploadLiveAudio(d, pcm, 2000); err != nil {
		t.Fatal(err)
	}
	callbackCount := func() int {
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(data, []byte("ChatSession.OnAsrFirstTextCallback realtime_mode=4"))
	}
	deadline := time.After(60 * time.Second)
	var speechStarted time.Time
	var interruptedAt time.Time
	var uploaded <-chan error
	finals, beforeFrames, afterFrames, callbacksBefore := 0, 0, 0, 0
	secondReply, secondSignal := false, false
	for {
		select {
		case err := <-uploaded:
			if err != nil {
				t.Fatal(err)
			}
			uploaded = nil
		case e := <-d.events:
			if e.err != nil {
				t.Fatal(e.err)
			}
			if e.typ == "stt" {
				finals++
				if e.text == "" {
					t.Fatal("empty STT")
				}
				if finals == 2 && interruptedAt.IsZero() {
					t.Fatal("second final arrived without first-text playback interruption")
				}
			}
			if e.typ == "tts" && e.state == "sentence_start" && finals >= 2 {
				secondReply = e.text != ""
			}
			if len(e.audio) > 0 {
				pcmOut := make([]int16, d.outputRate*120/1000)
				n, err := d.decoder.Decode(e.audio, pcmOut)
				if err != nil || n == 0 {
					t.Fatalf("decode real reply: %v", err)
				}
				signal := false
				for _, v := range pcmOut[:n] {
					if v != 0 {
						signal = true
						break
					}
				}
				if interruptedAt.IsZero() {
					beforeFrames++
					if speechStarted.IsZero() && signal {
						if finals != 1 {
							t.Fatalf("first playback without exactly one STT: %d", finals)
						}
						callbacksBefore = callbackCount()
						speechStarted = time.Now()
						done := make(chan error, 1)
						uploaded = done
						go func() { done <- uploadLiveAudio(d, pcm, 3000) }()
					}
				} else if finals >= 2 {
					afterFrames++
					secondSignal = secondSignal || signal
				}
			}
			if e.typ != "tts" || e.state != "stop" || speechStarted.IsZero() {
				continue
			}
			if interruptedAt.IsZero() {
				if e.at.Before(speechStarted) || e.at.Sub(speechStarted) > 4*time.Second || callbackCount() <= callbacksBefore {
					t.Fatal("could not verify ASR first-text interruption during playback")
				}
				interruptedAt = e.at
				t.Logf("cloud ASR interrupted active TTS after %s, before second STT; abort/stop/restart not sent", e.at.Sub(speechStarted))
			} else if finals >= 2 && afterFrames > 0 {
				if !secondReply || !secondSignal {
					t.Fatal("incomplete reply after interruption")
				}
				if uploaded != nil {
					if err := <-uploaded; err != nil {
						t.Fatal(err)
					}
				}
				t.Logf("realtime interruption recovery passed: STT=%d first_frames=%d new_reply_frames=%d", finals, beforeFrames, afterFrames)
				return
			}
		case <-deadline:
			t.Fatalf("realtime interruption timeout: STT=%d frames_before=%d frames_after=%d", finals, beforeFrames, afterFrames)
		}
	}
}
