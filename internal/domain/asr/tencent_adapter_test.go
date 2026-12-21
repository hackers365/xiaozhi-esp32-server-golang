package asr

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"xiaozhi-esp32-server-golang/constants"
	"xiaozhi-esp32-server-golang/internal/domain/asr/types"
)

func newTestTencentAdapter(t *testing.T, serverURL string, extra map[string]interface{}) *tencentASR {
	t.Helper()
	config := map[string]interface{}{
		"appid":      "123",
		"secret_id":  "test-id",
		"secret_key": "test-key",
		"provider":   constants.AsrTypeTencent,
	}
	for k, v := range extra {
		config[k] = v
	}
	provider, err := NewAsrProvider("", config)
	if err != nil {
		t.Fatalf("NewAsrProvider failed: %v", err)
	}
	adapter, ok := provider.(*tencentASR)
	if !ok {
		t.Fatalf("unexpected provider type %T", provider)
	}
	if serverURL != "" {
		local, err := url.Parse(serverURL)
		if err != nil {
			t.Fatalf("parse server url: %v", err)
		}
		adapter.endpoint.Scheme = "ws"
		adapter.endpoint.Host = local.Host
	}
	return adapter
}

func computeExpectedTencentSignature(secretKey, host, path string, params url.Values) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(host)
	b.WriteString(path)
	b.WriteByte('?')
	first := true
	for _, k := range keys {
		for _, v := range params[k] {
			if !first {
				b.WriteByte('&')
			}
			first = false
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(v)
		}
	}
	mac := hmac.New(sha1.New, []byte(secretKey))
	mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func TestNewTencentASRConfigValidation(t *testing.T) {
	tests := []struct {
		name      string
		config    map[string]interface{}
		wantErr   bool
		wantPath  string
		wantModel string
		wantTO    time.Duration
	}{
		{
			name:      "string appid defaults",
			config:    map[string]interface{}{"appid": " 1234567890 ", "secret_id": "id", "secret_key": "key"},
			wantPath:  "/asr/v2/1234567890",
			wantModel: "16k_zh",
			wantTO:    30 * time.Second,
		},
		{
			name:      "float64 large appid from json",
			config:    map[string]interface{}{"appid": float64(1301234567), "secret_id": "id", "secret_key": "key", "timeout": float64(45)},
			wantPath:  "/asr/v2/1301234567",
			wantModel: "16k_zh",
			wantTO:    45 * time.Second,
		},
		{
			name:      "int appid and custom model",
			config:    map[string]interface{}{"appid": 98765, "secret_id": "id", "secret_key": "key", "engine_model_type": "16k_en", "timeout": 12},
			wantPath:  "/asr/v2/98765",
			wantModel: "16k_en",
			wantTO:    12 * time.Second,
		},
		{
			name:    "non-numeric appid",
			config:  map[string]interface{}{"appid": "abc", "secret_id": "id", "secret_key": "key"},
			wantErr: true,
		},
		{
			name:    "missing secret_id",
			config:  map[string]interface{}{"appid": "123", "secret_key": "key"},
			wantErr: true,
		},
		{
			name:    "missing secret_key",
			config:  map[string]interface{}{"appid": "123", "secret_id": "id"},
			wantErr: true,
		},
		{
			name:    "reject 8k model",
			config:  map[string]interface{}{"appid": "123", "secret_id": "id", "secret_key": "key", "engine_model_type": "8k_zh"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider, err := NewAsrProvider(constants.AsrTypeTencent, tt.config)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			adapter := provider.(*tencentASR)
			if adapter.endpoint.Path != tt.wantPath {
				t.Fatalf("path = %q, want %q", adapter.endpoint.Path, tt.wantPath)
			}
			if got := adapter.params.Get("engine_model_type"); got != tt.wantModel {
				t.Fatalf("engine_model_type = %q, want %q", got, tt.wantModel)
			}
			if adapter.timeout != tt.wantTO {
				t.Fatalf("timeout = %v, want %v", adapter.timeout, tt.wantTO)
			}
		})
	}
}

func TestTencentASRSignedURLUsesRawCanonicalParams(t *testing.T) {
	adapter := newTestTencentAdapter(t, "", nil)
	adapter.params.Set("hotword_list", "小智|10,hello world+1")

	now := time.Unix(1700000000, 123456)
	rawURL := adapter.signedURL(now, "voice-id-1")
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse signedURL: %v", err)
	}
	query := parsed.Query()
	gotSig := query.Get("signature")
	if gotSig == "" {
		t.Fatal("signature missing")
	}
	query.Del("signature")

	wantSig := computeExpectedTencentSignature(adapter.secretKey, adapter.endpoint.Host, adapter.endpoint.EscapedPath(), query)
	if gotSig != wantSig {
		t.Fatalf("signature = %q, want %q (raw unencoded canonical)", gotSig, wantSig)
	}
	// Ensure query string actually URL-encoded special characters.
	if !strings.Contains(parsed.RawQuery, "hello+world%2B1") && !strings.Contains(parsed.RawQuery, "hello%20world%2B1") {
		t.Fatalf("expected encoded hotword_list in RawQuery, got %q", parsed.RawQuery)
	}
	// Verify signature computed with url.Values.Encode() differs for this input.
	macEncoded := hmac.New(sha1.New, []byte(adapter.secretKey))
	macEncoded.Write([]byte(adapter.endpoint.Host + adapter.endpoint.EscapedPath() + "?" + query.Encode()))
	encodedSig := base64.StdEncoding.EncodeToString(macEncoded.Sum(nil))
	if gotSig == encodedSig {
		t.Fatal("test input did not distinguish raw canonical signing from URL-encoded signing")
	}
}

func TestTencentASRLazyConnectSkipsDialOnEmptyOrCanceledStream(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	adapter := newTestTencentAdapter(t, server.URL, nil)

	t.Run("close before audio", func(t *testing.T) {
		audio := make(chan []float32, 2)
		audio <- nil
		audio <- []float32{}
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatalf("StreamingRecognize error: %v", err)
		}
		for res := range results {
			t.Fatalf("expected no results, got %+v", res)
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 websocket dials, got %d", hits.Load())
		}
	})

	t.Run("cancel before audio", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		audio := make(chan []float32)
		results, err := adapter.StreamingRecognize(ctx, audio)
		if err != nil {
			t.Fatalf("StreamingRecognize error: %v", err)
		}
		cancel()
		for res := range results {
			t.Fatalf("expected no results, got %+v", res)
		}
		if hits.Load() != 0 {
			t.Fatalf("expected 0 websocket dials, got %d", hits.Load())
		}
	})
}

func TestTencentASRWebSocketMultiSliceAndNoBurstThrottle(t *testing.T) {
	var receivedBytes []int
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		params := request.URL.Query()
		signature := params.Get("signature")
		params.Del("signature")
		wantSig := computeExpectedTencentSignature("test-key", request.Host, "/asr/v2/123", params)
		if request.URL.Path != "/asr/v2/123" || signature != wantSig || params.Get("voice_format") != "1" || params.Get("voice_id") == "" {
			t.Error("invalid signed request")
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if params.Get("engine_model_type") != "16k_zh" {
			t.Error("invalid recognition model")
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(writer, request, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if err := conn.WriteJSON(map[string]int{"code": 0}); err != nil {
			t.Error(err)
			return
		}
		for {
			kind, data, err := conn.ReadMessage()
			if err != nil {
				t.Errorf("read message: %v", err)
				return
			}
			if kind == websocket.BinaryMessage {
				receivedBytes = append(receivedBytes, len(data))
				continue
			}
			if kind == websocket.TextMessage && string(data) == `{"type":"end"}` {
				break
			}
			t.Errorf("unexpected message: kind=%d body=%s", kind, data)
			return
		}
		for _, payload := range []string{
			`{"code":0,"result":{"slice_type":0,"voice_text_str":"你"}}`,
			`{"code":0,"result":{"slice_type":1,"voice_text_str":"你好"}}`,
			`{"code":0,"result":{"slice_type":2,"voice_text_str":"你好，"}}`,
			`{"code":0,"result":{"slice_type":1,"voice_text_str":"世界"}}`,
			`{"code":0,"final":1}`,
		} {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
				t.Error(err)
				return
			}
		}
	}))
	defer server.Close()

	adapter := newTestTencentAdapter(t, server.URL, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// 4160 samples mimics VAD first speech burst (200ms pre-audio + 60ms frame).
	audio := make(chan []float32, 1)
	audio <- make([]float32, 4160)
	close(audio)

	start := time.Now()
	results, err := adapter.StreamingRecognize(ctx, audio)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	var final bool
	for result := range results {
		if result.Error != nil {
			t.Fatal(result.Error)
		}
		if result.AsrType != constants.AsrTypeTencent {
			t.Fatalf("AsrType = %q, want %q", result.AsrType, constants.AsrTypeTencent)
		}
		texts = append(texts, result.Text)
		final = result.IsFinal
	}
	elapsed := time.Since(start)
	if elapsed >= 150*time.Millisecond {
		t.Fatalf("expected burst streaming without 200ms sleep, elapsed=%v", elapsed)
	}
	if len(receivedBytes) != 2 || receivedBytes[0] != 6400 || receivedBytes[1] != 1920 {
		t.Fatalf("receivedBytes = %v, want [6400 1920]", receivedBytes)
	}
	wantTexts := []string{"你", "你好", "你好，", "你好，世界", "你好，世界"}
	if !final || len(texts) != len(wantTexts) {
		t.Fatalf("results=%q, final=%t, want %q", texts, final, wantTexts)
	}
	for i := range wantTexts {
		if texts[i] != wantTexts[i] {
			t.Fatalf("results[%d] = %q, want %q", i, texts[i], wantTexts[i])
		}
	}
}

func TestTencentASRErrorScenarios(t *testing.T) {
	t.Run("dial http failure wraps error and status", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer server.Close()

		adapter := newTestTencentAdapter(t, server.URL, nil)
		audio := make(chan []float32, 1)
		audio <- make([]float32, 320)
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		res := <-results
		if !res.IsFinal || res.Error == nil {
			t.Fatalf("expected final error result, got %+v", res)
		}
		if !strings.Contains(res.Error.Error(), "HTTP 403") {
			t.Fatalf("expected HTTP 403 in error, got %v", res.Error)
		}
		if errors.Unwrap(res.Error) == nil {
			t.Fatalf("expected wrapped underlying error, got %v", res.Error)
		}
	})

	t.Run("handshake ack non-zero code", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]interface{}{"code": 4002, "message": "auth failed"})
		}))
		defer server.Close()

		adapter := newTestTencentAdapter(t, server.URL, nil)
		audio := make(chan []float32, 1)
		audio <- make([]float32, 320)
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		res := <-results
		if !res.IsFinal || res.Error == nil || !strings.Contains(res.Error.Error(), "4002") || !strings.Contains(res.Error.Error(), "auth failed") {
			t.Fatalf("unexpected ack error result: %+v", res)
		}
	})

	t.Run("handshake ack invalid json preserves error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteMessage(websocket.TextMessage, []byte("not-json"))
		}))
		defer server.Close()

		adapter := newTestTencentAdapter(t, server.URL, nil)
		audio := make(chan []float32, 1)
		audio <- make([]float32, 320)
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		res := <-results
		if !res.IsFinal || res.Error == nil || errors.Unwrap(res.Error) == nil {
			t.Fatalf("expected wrapped JSON error, got %+v", res)
		}
	})

	t.Run("streaming non-zero code", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]int{"code": 0})
			_, _, _ = conn.ReadMessage()
			_ = conn.WriteJSON(map[string]interface{}{"code": 4008, "message": "audio timeout"})
		}))
		defer server.Close()

		adapter := newTestTencentAdapter(t, server.URL, nil)
		audio := make(chan []float32, 1)
		audio <- make([]float32, 320)
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		res := <-results
		if !res.IsFinal || res.Error == nil || !strings.Contains(res.Error.Error(), "4008") {
			t.Fatalf("unexpected streaming error result: %+v", res)
		}
	})

	t.Run("empty final result sets EmptyReasonProviderEmptyFinal", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upgrader := websocket.Upgrader{}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.WriteJSON(map[string]int{"code": 0})
			_, _, _ = conn.ReadMessage()
			_, _, _ = conn.ReadMessage()
			_ = conn.WriteJSON(map[string]int{"code": 0, "final": 1})
		}))
		defer server.Close()

		adapter := newTestTencentAdapter(t, server.URL, nil)
		audio := make(chan []float32, 1)
		audio <- make([]float32, 320)
		close(audio)

		results, err := adapter.StreamingRecognize(context.Background(), audio)
		if err != nil {
			t.Fatal(err)
		}
		res := <-results
		if !res.IsFinal || res.Error != nil || res.Text != "" || res.EmptyReason != types.EmptyReasonProviderEmptyFinal {
			t.Fatalf("unexpected empty final result: %+v", res)
		}
	})
}

func TestTencentASRContextCancelCleanup(t *testing.T) {
	connClosed := make(chan struct{})
	connected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		defer close(connClosed)
		_ = conn.WriteJSON(map[string]int{"code": 0})
		close(connected)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	adapter := newTestTencentAdapter(t, server.URL, nil)
	ctx, cancel := context.WithCancel(context.Background())
	audio := make(chan []float32, 1)
	audio <- make([]float32, 320)

	results, err := adapter.StreamingRecognize(ctx, audio)
	if err != nil {
		t.Fatal(err)
	}
	<-connected
	cancel()

	select {
	case _, ok := <-results:
		if ok {
			t.Fatal("expected results channel closed on cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("results channel did not close after cancel")
	}

	select {
	case <-connClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not close after cancel")
	}
}

func TestTencentASRProcessRespectsTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]int{"code": 0})
		time.Sleep(time.Second)
	}))
	defer server.Close()

	adapter := newTestTencentAdapter(t, server.URL, map[string]interface{}{"timeout": 0.15})
	start := time.Now()
	_, err := adapter.Process(make([]float32, 320))
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if time.Since(start) >= 800*time.Millisecond {
		t.Fatalf("Process did not honor timeout, took %v", time.Since(start))
	}
}
