package doubao

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// buildSilentMP3Frames 构造可直接被 go-mp3 解码并重采样编码为 Opus 的最小合法静音 MP3 帧序列。
// MPEG-1 Layer III, 128 kbps, 44100 Hz, mono, frame length = 417 bytes.
func buildSilentMP3Frames(frameCount int) []byte {
	const frameSize = 417
	frame := make([]byte, frameSize)
	frame[0] = 0xFF
	frame[1] = 0xFB
	frame[2] = 0x90
	frame[3] = 0xC4
	out := make([]byte, 0, frameSize*frameCount)
	for i := 0; i < frameCount; i++ {
		out = append(out, frame...)
	}
	return out
}

func TestResolveDoubaoTTSModelV3(t *testing.T) {
	got, err := resolveDoubaoTTSModel("doubao-seed-tts-3.0", "multi_female_tuanzi_v3_uranus_bigtts")
	if err != nil {
		t.Fatalf("resolveDoubaoTTSModel 3.0 error = %v", err)
	}
	if !got.IsV3API || got.ConfigModel != modelSeedTTS30 || got.RequestModel != modelSeedTTS30 || got.VoiceFamily != "tts3" {
		t.Fatalf("resolved = %+v", got)
	}

	// 支持 seed-tts-3.0 别名
	alias, err := resolveDoubaoTTSModel("seed-tts-3.0", "multi_female_vv_v3_uranus_bigtts")
	if err != nil {
		t.Fatalf("resolveDoubaoTTSModel alias error = %v", err)
	}
	if !alias.IsV3API || alias.ConfigModel != modelSeedTTS30 {
		t.Fatalf("alias resolved = %+v", alias)
	}

	// 3.0 音色在模型留空或旧模型值时自动路由到 3.0
	auto, err := resolveDoubaoTTSModel("seed-tts-2.0-standard", "multi_female_tuanzi_v3_uranus_bigtts")
	if err != nil {
		t.Fatalf("resolveDoubaoTTSModel auto upgrade error = %v", err)
	}
	if !auto.IsV3API || auto.ConfigModel != modelSeedTTS30 {
		t.Fatalf("auto resolved = %+v", auto)
	}

	// 3.0 自定义复刻音色名（无固定前缀）也应放行
	custom, err := resolveDoubaoTTSModel("doubao-seed-tts-3.0", "StudioVoice_01")
	if err != nil {
		t.Fatalf("resolveDoubaoTTSModel custom 3.0 voice error = %v", err)
	}
	if !custom.IsV3API || custom.RequestModel != modelSeedTTS30 {
		t.Fatalf("custom resolved = %+v", custom)
	}

	// 3.0 明确拒绝 2.0/1.0 公版音色
	if _, err := resolveDoubaoTTSModel("doubao-seed-tts-3.0", "zh_female_vv_uranus_bigtts"); err == nil {
		t.Fatal("expected 2.0 preset voice to be rejected under 3.0 model")
	}
}

func TestBuildDoubaoTTS3Endpoint(t *testing.T) {
	voice := "multi_female_tuanzi_v3_uranus_bigtts"

	if got := buildDoubaoTTS3Endpoint("", defaultDoubaoTTS3HTTP, voice, false); got != "https://voice.cn-beijing.volces.com/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming" {
		t.Fatalf("default http endpoint = %q", got)
	}
	if got := buildDoubaoTTS3Endpoint(defaultDoubaoHTTPURL, defaultDoubaoTTS3HTTP, voice, false); got != "https://voice.cn-beijing.volces.com/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming" {
		t.Fatalf("legacy http fallback endpoint = %q", got)
	}
	if got := buildDoubaoTTS3Endpoint(defaultDoubaoWSURL, defaultDoubaoTTS3WS, voice, true); got != "wss://voice.cn-beijing.volces.com/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming-input" {
		t.Fatalf("legacy ws fallback endpoint = %q", got)
	}
	if got := buildDoubaoTTS3Endpoint("http://127.0.0.1:8080", defaultDoubaoTTS3HTTP, voice, false); got != "http://127.0.0.1:8080/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming" {
		t.Fatalf("base url http endpoint = %q", got)
	}
	if got := buildDoubaoTTS3Endpoint("ws://127.0.0.1:8080/api/v3/text-to-speech/{voice_id}/streaming-input", defaultDoubaoTTS3WS, voice, true); got != "ws://127.0.0.1:8080/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming-input" {
		t.Fatalf("template ws endpoint = %q", got)
	}

	for _, tc := range []struct {
		name, raw, want string
		isWS            bool
	}{
		{
			name: "custom HTTP proxy",
			raw:  "https://proxy.example.com/api/v3/tts/unidirectional",
			want: "https://proxy.example.com/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming",
		},
		{
			name: "custom WebSocket proxy",
			raw:  "wss://proxy.example.com/api/v3/tts/unidirectional/stream",
			want: "wss://proxy.example.com/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming-input",
			isWS: true,
		},
		{
			name: "proxy path prefix and query",
			raw:  "https://proxy.example.com/volc/api/v3/tts/unidirectional?tenant=one",
			want: "https://proxy.example.com/volc/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming?tenant=one",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := buildDoubaoTTS3Endpoint(tc.raw, defaultDoubaoTTS3HTTP, voice, tc.isWS)
			if got != tc.want {
				t.Fatalf("endpoint = %q, want %q", got, tc.want)
			}
		})
	}
	if got := buildDoubaoTTS3Endpoint("https://proxy.example.com/team%20one/api/v3/tts/unidirectional", defaultDoubaoTTS3HTTP, "Studio Voice/01", false); got != "https://proxy.example.com/team%20one/api/v3/text-to-speech/Studio%20Voice%2F01/streaming" {
		t.Fatalf("escaped proxy endpoint = %q", got)
	}
}

func TestDoubaoTTS3RequiresAPIKey(t *testing.T) {
	httpProvider := NewDoubaoTTSProvider(map[string]interface{}{
		"model": "doubao-seed-tts-3.0",
		"voice": "multi_female_tuanzi_v3_uranus_bigtts",
	})
	if _, err := httpProvider.TextToSpeechStream(context.Background(), "你好", 24000, 1, 60); err == nil {
		t.Fatal("expected missing api_key error for 3.0 HTTP provider")
	}

	wsProvider := NewDoubaoWSProvider(map[string]interface{}{
		"model": "doubao-seed-tts-3.0",
		"voice": "multi_female_tuanzi_v3_uranus_bigtts",
	})
	if _, err := wsProvider.TextToSpeechStream(context.Background(), "你好", 24000, 1, 60); err == nil {
		t.Fatal("expected missing api_key error for 3.0 WS provider")
	}
}

func TestDoubaoTTS3HTTPStreamEndToEnd(t *testing.T) {
	mp3Data := buildSilentMP3Frames(10)
	mid := len(mp3Data) / 2

	var (
		gotPath       string
		gotAPIKey     string
		gotRequestID  string
		gotReqPayload doubaoTTS3HTTPRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-Api-Key")
		gotRequestID = r.Header.Get("X-Request-Id")
		if err := json.NewDecoder(r.Body).Decode(&gotReqPayload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"event":"ready","session_id":"sess-http-1"}` + "\n"))
		_, _ = w.Write([]byte(`{"event":"audio","audio":"` + base64.StdEncoding.EncodeToString(mp3Data[:mid]) + `"}` + "\n"))
		_, _ = w.Write([]byte(`{"event":"alignment","text":"你好，欢迎体验豆包3.0","words":[]}` + "\n"))
		_, _ = w.Write([]byte(`{"event":"audio","audio":"` + base64.StdEncoding.EncodeToString(mp3Data[mid:]) + `"}` + "\n"))
		_, _ = w.Write([]byte(`{"event":"final","is_final":true,"reason":"TTS_STREAM_FINAL_REASON_CLOSED"}` + "\n"))
	}))
	defer srv.Close()

	provider := NewDoubaoTTSProvider(map[string]interface{}{
		"api_key":       "v3-test-key",
		"model":         "doubao-seed-tts-3.0",
		"voice":         "multi_female_tuanzi_v3_uranus_bigtts",
		"language_code": "zh-CN",
		"api_url":       srv.URL + "/gateway/api/v3/tts/unidirectional",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	frames, err := provider.TextToSpeech(ctx, "你好，欢迎体验豆包3.0", 24000, 1, 60)
	if err != nil {
		t.Fatalf("TextToSpeech 3.0 HTTP E2E error = %v", err)
	}
	if len(frames) == 0 {
		t.Fatal("expected non-empty Opus frames from 3.0 HTTP stream")
	}
	if gotPath != "/gateway/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAPIKey != "v3-test-key" || gotRequestID == "" {
		t.Fatalf("headers apiKey=%q requestID=%q", gotAPIKey, gotRequestID)
	}
	if gotReqPayload.ModelID != modelSeedTTS30 || gotReqPayload.LanguageCode != "zh-CN" || gotReqPayload.Text != "你好，欢迎体验豆包3.0" {
		t.Fatalf("payload = %+v", gotReqPayload)
	}
	if gotReqPayload.OutputFormat.Format != "mp3" || gotReqPayload.OutputFormat.SampleRate != 24000 || gotReqPayload.OutputFormat.BitRate != 64000 {
		t.Fatalf("output_format = %+v", gotReqPayload.OutputFormat)
	}
}

func TestDoubaoTTS3HTTPErrorEvent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"event":"error","error":{"type":"authentication_error","code":"invalid_api_key","message":"bad key","request_id":"req-1"}}`))
	}))
	defer srv.Close()

	provider := NewDoubaoTTSProvider(map[string]interface{}{
		"api_key": "bad-key",
		"model":   "doubao-seed-tts-3.0",
		"voice":   "multi_female_tuanzi_v3_uranus_bigtts",
		"api_url": srv.URL,
	})
	_, err := provider.TextToSpeechStream(context.Background(), "测试", 24000, 1, 60)
	if err == nil || !strings.Contains(err.Error(), "invalid_api_key") {
		t.Fatalf("expected invalid_api_key error, got %v", err)
	}
}

func TestDoubaoTTS3WSStreamEndToEnd(t *testing.T) {
	mp3Data := buildSilentMP3Frames(10)
	mid := len(mp3Data) / 2

	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}

	var (
		gotPath      string
		gotAPIKey    string
		gotEvents    []string
		gotInitModel string
		gotText      string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("X-Api-Key")
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		// 1. 接收 init 并回复 ready
		var initMsg doubaoTTS3WSInitEvent
		if err := conn.ReadJSON(&initMsg); err != nil {
			return
		}
		gotEvents = append(gotEvents, initMsg.Event)
		gotInitModel = initMsg.ModelID
		if err := conn.WriteJSON(map[string]any{"event": "ready", "session_id": "sess-ws-1"}); err != nil {
			return
		}

		// 2. 接收 text 与 close
		var textMsg doubaoTTS3WSTextEvent
		if err := conn.ReadJSON(&textMsg); err != nil {
			return
		}
		gotEvents = append(gotEvents, textMsg.Event)
		gotText = textMsg.Content

		var closeMsg doubaoTTS3WSControlEvent
		if err := conn.ReadJSON(&closeMsg); err != nil {
			return
		}
		gotEvents = append(gotEvents, closeMsg.Event)

		// 3. 分片下发 audio + alignment + final
		_ = conn.WriteJSON(map[string]any{"event": "audio", "audio": base64.StdEncoding.EncodeToString(mp3Data[:mid])})
		_ = conn.WriteJSON(map[string]any{"event": "alignment", "text": textMsg.Content, "words": []any{}})
		_ = conn.WriteJSON(map[string]any{"event": "audio", "audio": base64.StdEncoding.EncodeToString(mp3Data[mid:])})
		_ = conn.WriteJSON(map[string]any{"event": "final", "is_final": true, "reason": doubaoTTS3FinalReasonClosed})
	}))
	defer srv.Close()

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")
	provider := NewDoubaoWSProvider(map[string]interface{}{
		"api_key": "v3-ws-key",
		"model":   "doubao-seed-tts-3.0",
		"voice":   "multi_female_tuanzi_v3_uranus_bigtts",
		"ws_url":  wsBase + "/gateway/api/v3/tts/unidirectional/stream",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	frames, err := provider.TextToSpeech(ctx, "你好，豆包3.0双向流式", 24000, 1, 60)
	if err != nil {
		t.Fatalf("TextToSpeech 3.0 WS E2E error = %v", err)
	}
	if len(frames) == 0 {
		t.Fatal("expected non-empty Opus frames from 3.0 WS stream")
	}
	if gotPath != "/gateway/api/v3/text-to-speech/multi_female_tuanzi_v3_uranus_bigtts/streaming-input" {
		t.Fatalf("ws path = %q", gotPath)
	}
	if gotAPIKey != "v3-ws-key" {
		t.Fatalf("X-Api-Key = %q", gotAPIKey)
	}
	if gotInitModel != modelSeedTTS30 || gotText != "你好，豆包3.0双向流式" {
		t.Fatalf("initModel=%q text=%q", gotInitModel, gotText)
	}
	if strings.Join(gotEvents, ",") != "init,text,close" {
		t.Fatalf("ws client event sequence = %v, want [init text close]", gotEvents)
	}
}

func TestDoubaoTTS3WSErrorEvent(t *testing.T) {
	upgrader := websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool { return true },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var initMsg map[string]any
		_ = conn.ReadJSON(&initMsg)
		_ = conn.WriteJSON(map[string]any{
			"event": "error",
			"error": map[string]any{
				"type":       "authorization_error",
				"code":       "voice_access_denied",
				"message":    "no permission for voice",
				"request_id": "req-ws-err",
			},
		})
	}))
	defer srv.Close()

	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")
	provider := NewDoubaoWSProvider(map[string]interface{}{
		"api_key": "v3-ws-key",
		"model":   "doubao-seed-tts-3.0",
		"voice":   "multi_female_tuanzi_v3_uranus_bigtts",
		"ws_url":  wsBase,
	})

	_, err := provider.TextToSpeechStream(context.Background(), "测试", 24000, 1, 60)
	if err == nil || !strings.Contains(err.Error(), "voice_access_denied") {
		t.Fatalf("expected voice_access_denied error, got %v", err)
	}
}
