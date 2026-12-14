package aliyun_funasr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"xiaozhi-esp32-server-golang/internal/domain/asr/types"
)

func TestStreamingRecognizeSendsLanguageHintsInRunTask(t *testing.T) {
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
		_ = conn.WriteJSON(Event{Header: Header{Event: "task-started"}})
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	asr, err := NewAliyunFunASR(Config{
		APIKey:        "test-key",
		WsURL:         "ws" + strings.TrimPrefix(server.URL, "http"),
		Model:         "fun-asr-realtime",
		Format:        "pcm",
		SampleRate:    16000,
		LanguageHints: []string{"zh"},
		Timeout:       time.Second,
	})
	if err != nil {
		t.Fatalf("create asr failed: %v", err)
	}
	defer asr.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	audioStream := make(chan []float32)
	resultChan, err := asr.StreamingRecognize(ctx, audioStream)
	if err != nil {
		t.Fatalf("streaming recognize failed: %v", err)
	}
	defer func() {
		cancel()
		close(audioStream)
		for range resultChan {
		}
	}()

	select {
	case message := <-firstMessage:
		var event Event
		if err := json.Unmarshal(message, &event); err != nil {
			t.Fatalf("unmarshal first message failed: %v, raw=%s", err, string(message))
		}
		if got := event.Header.Action; got != "run-task" {
			t.Fatalf("first websocket action = %q, want run-task; raw=%s", got, string(message))
		}
		if got := event.Payload.Parameters.LanguageHints; len(got) != 1 || got[0] != "zh" {
			t.Fatalf("language_hints = %#v, want [zh]; raw=%s", got, string(message))
		}
	case <-ctx.Done():
		t.Fatalf("timed out waiting for first websocket message: %v", ctx.Err())
	}
}

func sentenceEvent(text string, final, heartbeat bool) Event {
	e := Event{Header: Header{Event: "result-generated"}}
	e.Payload.Output.Sentence.Text = text
	e.Payload.Output.Sentence.SentenceEnd = final
	e.Payload.Output.Sentence.Heartbeat = heartbeat
	return e
}

// A cloud sentence boundary must finish an open input stream, emit one final,
// and leave the same connection ready for a second task.
func TestAutomaticSentenceEndAndConnectionReuse(t *testing.T) {
	for _, text := range []string{"云端断句。", ""} {
		t.Run("text="+text, func(t *testing.T) {
			var connections atomic.Int32
			upgrader := websocket.Upgrader{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				connections.Add(1)
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
				for task := 0; task < 2; task++ {
					var run Event
					if err := c.ReadJSON(&run); err != nil {
						t.Errorf("run-task: %v", err)
						return
					}
					if run.Header.Action != "run-task" || run.Payload.Parameters.SemanticPunctuationEnabled || run.Payload.Parameters.MaxSentenceSilence != 800 {
						t.Errorf("unexpected run-task parameters: %+v", run.Payload.Parameters)
						return
					}
					_ = c.WriteJSON(Event{Header: Header{Event: "task-started"}})
					_ = c.WriteJSON(sentenceEvent("heartbeat", true, true))
					_ = c.WriteJSON(sentenceEvent("中间结果", false, false))
					_ = c.WriteJSON(sentenceEvent(text, true, false))
					_ = c.WriteJSON(sentenceEvent(text, true, false))
					_ = c.WriteJSON(sentenceEvent("迟到的另一句", false, false))
					var finish Event
					if err := c.ReadJSON(&finish); err != nil {
						t.Errorf("automatic finish-task: %v", err)
						return
					}
					if finish.Header.Action != "finish-task" || finish.Header.TaskID != run.Header.TaskID {
						t.Errorf("invalid finish-task: %+v", finish.Header)
						return
					}
					_ = c.WriteJSON(Event{Header: Header{Event: "task-finished"}})
				}
				// Keep the socket alive until the client explicitly closes it.
				_, _, _ = c.ReadMessage()
			}))
			defer server.Close()
			cfg := DefaultConfig()
			cfg.APIKey, cfg.WsURL = "test", "ws"+strings.TrimPrefix(server.URL, "http")
			cfg.AutoEnd, cfg.SemanticPunctuationEnabled, cfg.MaxSentenceSilence = true, true, 800
			a, err := NewAliyunFunASR(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for task := 0; task < 2; task++ {
				// Deliberately never close audio: only the cloud can end the task.
				results, err := a.StreamingRecognize(ctx, make(chan []float32))
				if err != nil {
					t.Fatal(err)
				}
				finals := 0
				for result := range results {
					if result.Error != nil {
						t.Fatal(result.Error)
					}
					if !result.IsFinal {
						continue
					}
					finals++
					if result.Text != text {
						t.Fatalf("final=%q want %q", result.Text, text)
					}
					if text == "" && result.EmptyReason != types.EmptyReasonProviderEmptyFinal {
						t.Fatal("missing empty final reason")
					}
				}
				if finals != 1 {
					t.Fatalf("final count=%d", finals)
				}
			}
			if connections.Load() != 1 {
				t.Fatalf("connections=%d; expected reuse", connections.Load())
			}
		})
	}
}

func TestManualSentenceEndWaitsForInputClose(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		var run Event
		if c.ReadJSON(&run) != nil {
			return
		}
		_ = c.WriteJSON(Event{Header: Header{Event: "task-started"}})
		_ = c.WriteJSON(sentenceEvent("手动结果。", true, false))
		// Input remains open until the client consumes this intermediate result.
		var finish Event
		if c.ReadJSON(&finish) != nil {
			return
		}
		if finish.Header.Action != "finish-task" {
			t.Error("missing manual finish-task")
		}
		_ = c.WriteJSON(Event{Header: Header{Event: "task-finished"}})
		_, _, _ = c.ReadMessage()
	}))
	defer server.Close()
	cfg := DefaultConfig()
	cfg.APIKey, cfg.WsURL = "test", "ws"+strings.TrimPrefix(server.URL, "http")
	a, err := NewAliyunFunASR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input := make(chan []float32)
	results, err := a.StreamingRecognize(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case result := <-results:
		if result.IsFinal || result.Text != "手动结果。" || result.Error != nil {
			t.Fatalf("unexpected intermediate result: %+v", result)
		}
	case <-ctx.Done():
		t.Fatal("no intermediate result")
	}
	close(input)
	finals := 0
	for result := range results {
		if result.Error != nil {
			t.Fatal(result.Error)
		}
		if result.IsFinal {
			finals++
			if result.Text != "手动结果。" {
				t.Fatal("lost final text")
			}
		}
	}
	if finals != 1 {
		t.Fatalf("final count=%d", finals)
	}
}

func TestCancelDuringAutomaticFinishAllowsNextTask(t *testing.T) {
	finishing := make(chan struct{})
	var connections atomic.Int32
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		first := connections.Add(1) == 1
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		var run Event
		if c.ReadJSON(&run) != nil {
			return
		}
		_ = c.WriteJSON(Event{Header: Header{Event: "task-started"}})
		_ = c.WriteJSON(sentenceEvent("完成。", true, false))
		var finish Event
		if c.ReadJSON(&finish) != nil {
			return
		}
		if finish.Header.Action != "finish-task" {
			t.Error("expected finish-task")
			return
		}
		if first {
			// Model a server that never acknowledges finish-task.
			close(finishing)
		} else {
			_ = c.WriteJSON(Event{Header: Header{Event: "task-finished"}})
		}
		_, _, _ = c.ReadMessage()
	}))
	defer server.Close()
	cfg := DefaultConfig()
	cfg.APIKey, cfg.WsURL, cfg.AutoEnd = "test", "ws"+strings.TrimPrefix(server.URL, "http"), true
	a, err := NewAliyunFunASR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results, err := a.StreamingRecognize(ctx, make(chan []float32))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-finishing:
	case <-ctx.Done():
		t.Fatal("finish-task not sent")
	}
	cancel()
	var cancelErr error
	for result := range results {
		if result.Error != nil {
			cancelErr = result.Error
		}
	}
	if !errors.Is(cancelErr, context.Canceled) {
		t.Fatalf("expected context.Canceled during finish cancel, got %v", cancelErr)
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	results, err = a.StreamingRecognize(ctx2, make(chan []float32))
	if err != nil {
		t.Fatal(err)
	}
	finals := 0
	for result := range results {
		if result.Error != nil {
			t.Fatal(result.Error)
		}
		if result.IsFinal {
			finals++
			if result.Text != "完成。" {
				t.Fatal("lost second task final")
			}
		}
	}
	if finals != 1 || connections.Load() != 2 {
		t.Fatalf("finals=%d connections=%d", finals, connections.Load())
	}
}
