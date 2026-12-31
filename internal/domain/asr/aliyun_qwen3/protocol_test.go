package aliyun_qwen3

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestServerEventUnmarshalConversationItemCreatedStringID(t *testing.T) {
	raw := []byte(`{"event_id":"event_1","type":"conversation.item.created","item":{"id":"item_123","object":"realtime.item","type":"message","status":"in_progress","role":"assistant","content":[{"type":"input_audio"}]}}`)

	var event ServerEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}

	if event.Item == nil {
		t.Fatal("expected item to be parsed")
	}
	if event.Item.ID != "item_123" {
		t.Fatalf("expected string item id, got %q", event.Item.ID)
	}
}

func TestStreamingRecognizeRedialsAfterFinishedSession(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		connections.Add(1)
		finished := false
		for {
			var event ClientEvent
			if conn.ReadJSON(&event) != nil {
				return
			}
			if finished {
				_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1007, "recognition session already finished"), time.Now().Add(time.Second))
				return
			}
			switch event.Type {
			case "session.update":
				_ = conn.WriteJSON(ServerEvent{Type: "session.updated"})
			case "input_audio_buffer.commit":
				_ = conn.WriteJSON(ServerEvent{Type: "input_audio_buffer.committed"})
				_ = conn.WriteJSON(ServerEvent{Type: "conversation.item.input_audio_transcription.completed", Transcript: "测试"})
			case "session.finish":
				finished = true
				_ = conn.WriteJSON(ServerEvent{Type: "session.finished"})
			}
		}
	}))
	defer server.Close()
	engine, err := NewAliyunQwen3ASR(Config{APIKey: "test-key", WsURL: "ws" + strings.TrimPrefix(server.URL, "http"), Model: "qwen3-asr-flash-realtime", Format: "pcm", SampleRate: 16000, Language: "zh", Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	for turn := 0; turn < 2; turn++ {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		audio := make(chan []float32, 1)
		audio <- []float32{0.1, 0.2}
		close(audio)
		results, err := engine.StreamingRecognize(ctx, audio)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		text := ""
		for result := range results {
			if result.Error != nil {
				cancel()
				t.Fatalf("turn %d: %v", turn+1, result.Error)
			}
			if result.IsFinal {
				text = result.Text
			}
		}
		// Keep the previous context alive until the second recognition starts:
		// the old cancellation watcher must not hide a completed-socket reuse.
		t.Cleanup(cancel)
		if text != "测试" {
			t.Fatalf("turn %d: final text=%q", turn+1, text)
		}
	}
	if got := connections.Load(); got != 2 {
		t.Fatalf("connections=%d, want one fresh socket per recognition", got)
	}
}

func TestStreamingRecognizeSessionFinishTimeoutUnblocksNextTurn(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		turn := connections.Add(1)
		for {
			var event ClientEvent
			if conn.ReadJSON(&event) != nil {
				return
			}
			switch event.Type {
			case "session.update":
				_ = conn.WriteJSON(ServerEvent{Type: "session.updated"})
			case "input_audio_buffer.commit":
				_ = conn.WriteJSON(ServerEvent{Type: "input_audio_buffer.committed"})
				_ = conn.WriteJSON(ServerEvent{Type: "conversation.item.input_audio_transcription.completed", Transcript: "测试"})
			case "session.finish":
				if turn == 2 {
					_ = conn.WriteJSON(ServerEvent{Type: "session.finished"})
					return
				}
				// Turn 1 intentionally never replies with session.finished and keeps the socket open.
			}
		}
	}))
	defer server.Close()

	engine, err := NewAliyunQwen3ASR(Config{
		APIKey:     "test-key",
		WsURL:      "ws" + strings.TrimPrefix(server.URL, "http"),
		Model:      "qwen3-asr-flash-realtime",
		Format:     "pcm",
		SampleRate: 16000,
		Language:   "zh",
		Timeout:    150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	for turn := 0; turn < 2; turn++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		t.Cleanup(cancel)
		audio := make(chan []float32, 1)
		audio <- []float32{0.1, 0.2}
		close(audio)

		results, err := engine.StreamingRecognize(ctx, audio)
		if err != nil {
			t.Fatalf("turn %d start failed: %v", turn+1, err)
		}

		done := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			text := ""
			for result := range results {
				if result.Error != nil {
					errCh <- result.Error
					return
				}
				if result.IsFinal {
					text = result.Text
				}
			}
			done <- text
		}()

		select {
		case err := <-errCh:
			t.Fatalf("turn %d unexpected error: %v", turn+1, err)
		case text := <-done:
			if text != "测试" {
				t.Fatalf("turn %d final text=%q, want 测试", turn+1, text)
			}
		case <-time.After(1 * time.Second):
			t.Fatalf("turn %d hung waiting for recognition cleanup after session.finish timeout", turn+1)
		}
	}
}

func TestStreamingRecognizeCancelDuringDialClosesSocketWithoutLeak(t *testing.T) {
	upgraded := make(chan struct{}, 1)
	serverClosed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() {
			_ = conn.Close()
			select {
			case serverClosed <- struct{}{}:
			default:
			}
		}()
		select {
		case upgraded <- struct{}{}:
		default:
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	engine, err := NewAliyunQwen3ASR(Config{
		APIKey:     "test-key",
		WsURL:      "ws" + strings.TrimPrefix(server.URL, "http"),
		Model:      "qwen3-asr-flash-realtime",
		Format:     "pcm",
		SampleRate: 16000,
		Language:   "zh",
		Timeout:    time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		audio := make(chan []float32, 1)
		audio <- []float32{0.1, 0.2}
		results, err := engine.StreamingRecognize(ctx, audio)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		select {
		case <-upgraded:
		case <-time.After(time.Second):
			cancel()
			t.Fatal("timed out waiting for websocket upgrade")
		}
		cancel()
		for range results {
		}
		select {
		case <-serverClosed:
		case <-time.After(time.Second):
			t.Fatalf("iteration %d: websocket remained open after context cancel", i)
		}
		engine.connMu.Lock()
		leaked := engine.conn != nil
		engine.connMu.Unlock()
		if leaked {
			t.Fatalf("iteration %d: engine.conn leaked after cancel", i)
		}
	}
}

func TestGetTranscriptionTextPrefersTranscript(t *testing.T) {
	event := &ServerEvent{
		Transcript: "你们看花花呢？",
		Stash:      "你们看花花呢",
	}

	if got := GetTranscriptionText(event); got != "你们看花花呢？" {
		t.Fatalf("expected transcript text, got %q", got)
	}
}

func TestGetTranscriptionTextFallsBackToStash(t *testing.T) {
	event := &ServerEvent{
		Text:  "",
		Stash: "你们看花花呢",
	}

	if got := GetTranscriptionText(event); got != "你们看花花呢" {
		t.Fatalf("expected stash fallback, got %q", got)
	}
}

func TestStreamingRecognizeSendsSessionUpdateWithLanguageBeforeAudio(t *testing.T) {
	firstMessage := make(chan []byte, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade failed: %v", err)
			return
		}
		defer conn.Close()

		_, message, err := conn.ReadMessage()
		if err != nil {
			t.Errorf("read first message failed: %v", err)
			return
		}
		firstMessage <- message
		_ = conn.WriteJSON(ServerEvent{Type: "session.updated"})
	}))
	defer server.Close()

	asr, err := NewAliyunQwen3ASR(Config{
		APIKey:     "test-key",
		WsURL:      "ws" + strings.TrimPrefix(server.URL, "http"),
		Model:      "qwen3-asr-flash-realtime",
		Format:     "pcm",
		SampleRate: 16000,
		Language:   "zh",
		Timeout:    time.Second,
	})
	if err != nil {
		t.Fatalf("create asr failed: %v", err)
	}
	defer asr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	audioStream := make(chan []float32, 1)
	audioStream <- []float32{0.1, 0.2}

	resultChan, err := asr.StreamingRecognize(ctx, audioStream)
	if err != nil {
		t.Fatalf("streaming recognize failed: %v", err)
	}
	defer func() {
		cancel()
		for range resultChan {
		}
	}()

	select {
	case message := <-firstMessage:
		var event ClientEvent
		if err := json.Unmarshal(message, &event); err != nil {
			t.Fatalf("unmarshal first message failed: %v, raw=%s", err, string(message))
		}
		if event.Type != "session.update" {
			t.Fatalf("first websocket message = %q, want session.update; raw=%s", event.Type, string(message))
		}
		if event.Session == nil || event.Session.InputAudioTranscription == nil {
			t.Fatalf("session.update missing input_audio_transcription: raw=%s", string(message))
		}
		if got := event.Session.InputAudioTranscription.Language; got != "zh" {
			t.Fatalf("session.update language = %q, want zh; raw=%s", got, string(message))
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for first websocket message: %v", ctx.Err())
	}
}
