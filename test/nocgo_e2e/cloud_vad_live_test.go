//go:build e2e && aliyun_live

package nocgo_e2e

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-audio/wav"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"xiaozhi-esp32-server-golang/internal/domain/asr/aliyun_funasr"
	"xiaozhi-esp32-server-golang/internal/util"
)

// Explicitly selected, billable tests. Keep credentials outside the repository.
func TestCloudVADLive(t *testing.T) {
	var config struct {
		Profiles []struct {
			Name, Provider, Mode string
			Transport            string
			SampleRate, Turns    int
			Config               map[string]any
			Realtime             bool
			Interrupt            bool
		}
		LLM, TTS, BaselineASR map[string]any
	}
	data, err := os.ReadFile(os.Getenv("CLOUD_VAD_CONFIG_FILE"))
	if err != nil {
		t.Fatal("CLOUD_VAD_CONFIG_FILE is required")
	}
	if json.Unmarshal(data, &config) != nil || len(config.Profiles) == 0 {
		t.Fatal("invalid cloud VAD profiles")
	}
	input, err := os.ReadFile("../../asr_server/test/asr/test_wavs/zh.wav")
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := wav.NewDecoder(bytes.NewReader(input)).FullPCMBuffer()
	if err != nil || pcm.Format.SampleRate != 16000 || pcm.Format.NumChannels != 1 {
		t.Fatal("invalid speech fixture")
	}
	audio := make([]float32, len(pcm.Data))
	for i, v := range pcm.Data {
		audio[i] = float32(v) / 32768
	}
	var secrets []string
	var collect func(any)
	collect = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for k, x := range v {
				if s, ok := x.(string); ok && len(s) > 6 && (strings.Contains(strings.ToLower(k), "key") || strings.Contains(strings.ToLower(k), "token") || strings.Contains(strings.ToLower(k), "secret")) {
					secrets = append(secrets, s)
				}
				collect(x)
			}
		case []any:
			for _, x := range v {
				collect(x)
			}
		}
	}
	var raw any
	_ = json.Unmarshal(data, &raw)
	collect(raw)
	for _, profile := range config.Profiles {
		t.Run(profile.Name, func(t *testing.T) {
			f := newCloudFixture(t)
			f.redactKeys = secrets
			f.deviceConfig = func(string) map[string]any {
				provider, asr := profile.Provider, profile.Config
				if profile.Realtime {
					provider, asr = "aliyun_qwen3", config.BaselineASR
				}
				result := map[string]any{"asr": configItem(provider, asr), "llm": configItem("openai", config.LLM), "tts": configItem("aliyun_qwen", config.TTS), "vad": configItem("ten_vad", map[string]any{}), "memory": configItem("nomemo", map[string]any{}), "memory_mode": "none", "speaker_chat_mode": "off", "agent_id": "1", "prompt": "请用一句不超过十五个字的中文简短回复，不使用工具。"}
				if profile.Interrupt {
					// Keep the first reply playing long enough for new speech to interrupt it.
					result["prompt"] = "这是语音打断测试。每次回答请逐字朗读以下完整文字，不要概括，不要添加标点和工具调用：清晨的阳光照亮安静的山谷小鸟在树林间飞翔溪水沿着石头缓缓流向远方人们收拾行装准备开始新的旅程一路欣赏蓝天白云与绿色田野并且带着轻松愉快的心情走向更美好的明天"
				}
				if profile.Realtime {
					result["realtime_enabled"] = true
					result["realtime"] = configItem(profile.Provider, profile.Config)
				}
				return result
			}
			url := startServer(t, f, serverOptions{mqtt: profile.Transport == "mqtt_udp"})
			rate := profile.SampleRate
			if rate == 0 {
				rate = 16000
			}
			var d *device
			if profile.Transport == "mqtt_udp" {
				d = connectMQTTDevice(t, url, "cloud-vad-"+profile.Name, rate)
			} else {
				d = connectDevice(t, url, "cloud-vad-"+profile.Name, rate)
			}
			mode := profile.Mode
			if mode == "" {
				mode = "auto"
			}
			t.Logf("provider=%s realtime=%v listen=%s client_stop=%v", profile.Provider, profile.Realtime, mode, mode == "manual")
			turns := profile.Turns
			if turns == 0 {
				turns = 1
			}
			input := util.ResampleLinearFloat32(audio, 16000, rate)
			if profile.Interrupt {
				if mode != "realtime" || profile.Realtime {
					t.Fatal("Interrupt requires ASR realtime listening")
				}
				liveVoiceInterruption(t, d, input, f.serverLogPath)
			} else {
				for turn := 0; turn < turns; turn++ {
					liveVoiceTurn(t, d, mode, input, turn)
				}
			}
			if f.asrBytes.Load() != 0 || f.llmCalls.Load() != 0 || f.ttsCalls.Load() != 0 {
				t.Fatal("unexpected simulated cloud request")
			}
		})
	}
}

// Separately verify the provider's sentence boundary before sending finish-task.
// This distinguishes a working cloud VAD from a missing application adapter.
func TestCloudVADFunASRUpstream(t *testing.T) {
	var config struct {
		Profiles []struct {
			Provider string
			Config   map[string]any
		}
	}
	data, err := os.ReadFile(os.Getenv("CLOUD_VAD_CONFIG_FILE"))
	if err != nil || json.Unmarshal(data, &config) != nil {
		t.Fatal("CLOUD_VAD_CONFIG_FILE is required")
	}
	var cfg map[string]any
	for _, profile := range config.Profiles {
		if profile.Provider == "aliyun_funasr" {
			cfg = profile.Config
			break
		}
	}
	if cfg == nil {
		t.Fatal("FunASR profile missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	key, _ := cfg["api_key"].(string)
	endpoint, _ := cfg["ws_url"].(string)
	c, _, err := websocket.DefaultDialer.DialContext(ctx, endpoint, http.Header{"Authorization": {"Bearer " + key}})
	if err != nil {
		t.Fatal("FunASR handshake failed")
	}
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Second))
	id := uuid.NewString()
	run := map[string]any{"header": map[string]any{"action": "run-task", "task_id": id, "streaming": "duplex"}, "payload": map[string]any{"task_group": "audio", "task": "asr", "function": "recognition", "model": cfg["model"], "parameters": map[string]any{"format": "pcm", "sample_rate": 16000, "semantic_punctuation_enabled": false}, "input": map[string]any{}}}
	if c.WriteJSON(run) != nil {
		t.Fatal("run-task failed")
	}
	var event aliyun_funasr.Event
	if c.ReadJSON(&event) != nil || event.Header.Event != "task-started" {
		t.Fatal("task did not start")
	}
	final := make(chan string, 8)
	readError := make(chan struct{}, 1)
	go func() {
		for {
			var e aliyun_funasr.Event
			if c.ReadJSON(&e) != nil {
				readError <- struct{}{}
				return
			}
			if e.Header.Event == "result-generated" && e.Payload.Output.Sentence.SentenceEnd {
				select {
				case final <- e.Payload.Output.Sentence.Text:
				default:
				}
			}
		}
	}()
	wavData, err := os.ReadFile("../../asr_server/test/asr/test_wavs/zh.wav")
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := wav.NewDecoder(bytes.NewReader(wavData)).FullPCMBuffer()
	if err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(pcm.Data)+16000*3; offset += 320 {
		chunk := make([]byte, 640)
		for i := 0; i < 320 && offset+i < len(pcm.Data); i++ {
			binary.LittleEndian.PutUint16(chunk[i*2:], uint16(int16(pcm.Data[offset+i])))
		}
		if c.WriteMessage(websocket.BinaryMessage, chunk) != nil {
			t.Fatal("audio send failed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case text := <-final:
		if text == "" {
			t.Fatal("empty cloud sentence boundary")
		}
		t.Logf("cloud VAD sentence_end=true before finish-task, text=%q", text)
	case <-readError:
		t.Fatal("cloud socket closed before sentence end")
	case <-ctx.Done():
		t.Fatal("cloud VAD did not emit sentence_end")
	}
	_ = c.WriteJSON(map[string]any{"header": map[string]any{"action": "finish-task", "task_id": id, "streaming": "duplex"}, "payload": map[string]any{"input": map[string]any{}}})
}
