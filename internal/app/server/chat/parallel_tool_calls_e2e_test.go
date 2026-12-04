package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	data_client "xiaozhi-esp32-server-golang/internal/data/client"
	config_types "xiaozhi-esp32-server-golang/internal/domain/config/types"
	"xiaozhi-esp32-server-golang/internal/domain/eventbus"
	"xiaozhi-esp32-server-golang/internal/domain/mcp"

	"github.com/cloudwego/eino/schema"
)

type openAIChatRequest struct {
	Model    string                 `json:"model"`
	Messages []openAIRequestMessage `json:"messages"`
	Stream   bool                   `json:"stream"`
}

type openAIRequestMessage struct {
	Role       string                  `json:"role"`
	Content    any                     `json:"content"`
	ToolCallID string                  `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIRequestToolCall `json:"tool_calls,omitempty"`
}

type openAIRequestToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// validateOpenAIToolCallSequence 严格校验 OpenAI 兼容接口的 tool_calls / tool 配对规则。
func validateOpenAIToolCallSequence(messages []openAIRequestMessage) error {
	for i := 0; i < len(messages); {
		msg := messages[i]
		if msg.Role == "tool" {
			return fmt.Errorf("orphan tool message at index %d (tool_call_id=%q)", i, msg.ToolCallID)
		}
		if msg.Role == "assistant" && len(msg.ToolCalls) > 0 {
			expected := make(map[string]bool, len(msg.ToolCalls))
			for _, tc := range msg.ToolCalls {
				if strings.TrimSpace(tc.ID) == "" {
					return fmt.Errorf("assistant message at index %d has empty tool_call id", i)
				}
				if expected[tc.ID] {
					return fmt.Errorf("assistant message at index %d has duplicate tool_call id %q", i, tc.ID)
				}
				expected[tc.ID] = true
			}

			seen := make(map[string]bool, len(expected))
			j := i + 1
			for j < len(messages) && messages[j].Role == "tool" {
				id := messages[j].ToolCallID
				if !expected[id] {
					return fmt.Errorf("unexpected tool_call_id %q at index %d", id, j)
				}
				if seen[id] {
					return fmt.Errorf("duplicate tool message for tool_call_id %q at index %d", id, j)
				}
				seen[id] = true
				j++
			}

			if len(seen) != len(expected) {
				return fmt.Errorf("An assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'. (insufficient tool messages following tool_calls message: want %d, got %d)", len(expected), len(seen))
			}

			i = j
			continue
		}
		i++
	}
	return nil
}

func runParallelToolCallsE2E(t *testing.T, memoryMode string) {
	t.Helper()

	toolName := fmt.Sprintf("e2e_parallel_search_%s_%d", memoryMode, time.Now().UnixNano())
	var toolCallCount atomic.Int32
	if err := mcp.GetLocalMCPManager().RegisterToolFunc(
		toolName,
		"E2E 并行搜索测试工具",
		struct {
			Query string `json:"query"`
		}{},
		func(ctx context.Context, argumentsInJSON string) (string, error) {
			toolCallCount.Add(1)
			var parsed struct {
				Query string `json:"query"`
			}
			_ = json.Unmarshal([]byte(argumentsInJSON), &parsed)
			// 制造不同耗时以覆盖乱序完成的并发场景
			switch parsed.Query {
			case "北京":
				time.Sleep(30 * time.Millisecond)
			case "上海":
				time.Sleep(10 * time.Millisecond)
			default:
				time.Sleep(20 * time.Millisecond)
			}
			return fmt.Sprintf("搜索结果:%s=晴", parsed.Query), nil
		},
	); err != nil {
		t.Fatalf("RegisterToolFunc failed: %v", err)
	}
	t.Cleanup(func() {
		mcp.GetLocalMCPManager().UnregisterTool(toolName)
	})

	var (
		mu              sync.Mutex
		requestCount    int
		receivedTurns   [][]openAIRequestMessage
		validationError error
	)

	writeSSE := func(w http.ResponseWriter, flusher http.Flusher, payload string) {
		_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if err := validateOpenAIToolCallSequence(req.Messages); err != nil {
			mu.Lock()
			validationError = err
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]any{
					"message": err.Error(),
					"type":    "invalid_request_error",
				},
			})
			return
		}

		mu.Lock()
		requestCount++
		turn := requestCount
		receivedTurns = append(receivedTurns, req.Messages)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		flusher, _ := w.(http.Flusher)

		switch turn {
		case 1:
			// 模拟一次性并发调用 3 个工具：
			// - index 0: 参数分片到达
			// - index 1: 单分片即带完整 JSON 参数
			// - index 2: 在同一分片后继续流式发送参数
			writeSSE(w, flusher, fmt.Sprintf(`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_bj","type":"function","function":{"name":%q,"arguments":"{\"query\":"}}]},"finish_reason":null}]}`, toolName))
			writeSSE(w, flusher, `{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"北京\"}"}}]},"finish_reason":null}]}`)
			writeSSE(w, flusher, fmt.Sprintf(`{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_sh","type":"function","function":{"name":%q,"arguments":"{\"query\":\"上海\"}"}},{"index":2,"id":"call_gz","type":"function","function":{"name":%q,"arguments":"{\"query\":"}}]},"finish_reason":null}]}`, toolName, toolName))
			writeSSE(w, flusher, `{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"function":{"arguments":"\"广州\"}"}}]},"finish_reason":null}]}`)
			writeSSE(w, flusher, `{"id":"cmpl-1","object":"chat.completion.chunk","created":1,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`)
			writeSSE(w, flusher, "[DONE]")
		case 2:
			writeSSE(w, flusher, `{"id":"cmpl-2","object":"chat.completion.chunk","created":2,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":"北京、上海、广州都是晴天。"},"finish_reason":null}]}`)
			writeSSE(w, flusher, `{"id":"cmpl-2","object":"chat.completion.chunk","created":2,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
			writeSSE(w, flusher, "[DONE]")
		default:
			writeSSE(w, flusher, `{"id":"cmpl-3","object":"chat.completion.chunk","created":3,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{"role":"assistant","content":"好的，随时为你效劳。"},"finish_reason":null}]}`)
			writeSSE(w, flusher, `{"id":"cmpl-3","object":"chat.completion.chunk","created":3,"model":"gpt-4o-mini","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
			writeSSE(w, flusher, "[DONE]")
		}
	}))
	defer server.Close()

	clientState := &data_client.ClientState{
		DeviceID:  fmt.Sprintf("e2e-dev-%s", memoryMode),
		AgentID:   fmt.Sprintf("e2e-agent-%s", memoryMode),
		SessionID: fmt.Sprintf("e2e-sess-%s-%d", memoryMode, time.Now().UnixNano()),
		Dialogue:  &data_client.Dialogue{},
		DeviceConfig: config_types.UConfig{
			MemoryMode: memoryMode,
			Llm: config_types.LlmConfig{
				Provider: "openai",
				Config: map[string]interface{}{
					"type":       "openai",
					"model_name": "gpt-4o-mini",
					"api_key":    "test-key",
					"base_url":   server.URL + "/v1",
					"streamable": true,
				},
			},
		},
		SystemPrompt: "你是一个测试助手",
	}

	ttsManager := NewTTSManager(clientState, nil, nil)
	llmManager := NewLLMManager(clientState, nil, ttsManager, nil, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	userMsg := schema.UserMessage("请同时查询北京、上海、广州的天气")
	if memoryMode != data_client.MemoryModeNone {
		if err := llmManager.AddMessage(ctx, userMsg); err != nil {
			t.Fatalf("AddMessage(user) failed: %v", err)
		}
	}

	einoTools := []*schema.ToolInfo{
		{
			Name: toolName,
			Desc: "搜索天气",
			ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
				"query": {Type: schema.String, Required: true},
			}),
		},
	}

	reqCtx := context.WithValue(ctx, "nest", 2)
	if err := llmManager.DoLLmRequest(reqCtx, userMsg, einoTools, true, nil); err != nil {
		t.Fatalf("DoLLmRequest turn 1 failed: %v", err)
	}

	mu.Lock()
	valErr := validationError
	turns := append([][]openAIRequestMessage(nil), receivedTurns...)
	mu.Unlock()

	if valErr != nil {
		t.Fatalf("OpenAI validator rejected request: %v", valErr)
	}
	if len(turns) != 2 {
		t.Fatalf("expected 2 LLM requests (tool_calls + final answer), got %d", len(turns))
	}
	if got := toolCallCount.Load(); got != 3 {
		t.Fatalf("expected all 3 parallel tools to execute, got %d", got)
	}

	// 检查第 2 次请求中仅包含 1 条带 3 个 tool_calls 的 assistant 消息，且紧跟 3 条对应 tool 响应
	turn2 := turns[1]
	assistantToolMsgCount := 0
	toolIDs := make(map[string]string)
	for _, msg := range turn2 {
		if msg.Role == "assistant" && len(msg.ToolCalls) > 0 {
			assistantToolMsgCount++
			if len(msg.ToolCalls) != 3 {
				t.Fatalf("expected 3 tool_calls in assistant message, got %d", len(msg.ToolCalls))
			}
		}
		if msg.Role == "tool" {
			content, _ := msg.Content.(string)
			toolIDs[msg.ToolCallID] = content
		}
	}
	if assistantToolMsgCount != 1 {
		t.Fatalf("expected exactly 1 assistant tool_calls message, got %d", assistantToolMsgCount)
	}
	for _, want := range []struct {
		id   string
		city string
	}{
		{"call_bj", "北京"},
		{"call_sh", "上海"},
		{"call_gz", "广州"},
	} {
		content, ok := toolIDs[want.id]
		if !ok {
			t.Fatalf("missing tool response for %s in turn 2", want.id)
		}
		if !strings.Contains(content, want.city) {
			t.Fatalf("tool response for %s = %q, want containing %q", want.id, content, want.city)
		}
	}

	// 验证下一轮继续对话（历史中已包含多工具并发轮次）同样通过严格校验
	followUp := schema.UserMessage("谢谢")
	if memoryMode != data_client.MemoryModeNone {
		if err := llmManager.AddMessage(ctx, followUp); err != nil {
			t.Fatalf("AddMessage(followUp) failed: %v", err)
		}
	}
	if err := llmManager.DoLLmRequest(reqCtx, followUp, einoTools, true, nil); err != nil {
		t.Fatalf("DoLLmRequest follow-up turn failed: %v", err)
	}

	mu.Lock()
	valErr = validationError
	reqTotal := requestCount
	mu.Unlock()
	if valErr != nil {
		t.Fatalf("OpenAI validator rejected follow-up request: %v", valErr)
	}
	if reqTotal != 3 {
		t.Fatalf("expected 3 total LLM requests after follow-up turn, got %d", reqTotal)
	}
}

func TestParallelToolCallsEndToEndShortMemory(t *testing.T) {
	runParallelToolCallsE2E(t, data_client.MemoryModeShort)
}

func TestParallelToolCallsEndToEndNoneMemory(t *testing.T) {
	runParallelToolCallsE2E(t, data_client.MemoryModeNone)
}

func TestAddMessageGeneratesUniqueIDsForBurstToolMessages(t *testing.T) {
	manager := newTestLLMManager(data_client.MemoryModeShort)
	manager.clientState.SessionID = fmt.Sprintf("burst-session-%d", time.Now().UnixNano())

	var (
		mu  sync.Mutex
		ids = make(map[string]struct{})
	)
	handler := func(ev *eventbus.AddMessageEvent) {
		if ev == nil || ev.ClientState != manager.clientState {
			return
		}
		mu.Lock()
		ids[ev.MessageID] = struct{}{}
		mu.Unlock()
	}
	if err := eventbus.Get().Subscribe(eventbus.TopicAddMessage, handler); err != nil {
		t.Fatalf("subscribe TopicAddMessage failed: %v", err)
	}
	t.Cleanup(func() {
		_ = eventbus.Get().Unsubscribe(eventbus.TopicAddMessage, handler)
	})

	const count = 8
	for i := 0; i < count; i++ {
		toolMsg := schema.ToolMessage(fmt.Sprintf("result-%d", i), fmt.Sprintf("call_%d", i))
		if err := manager.AddMessage(context.Background(), toolMsg); err != nil {
			t.Fatalf("AddMessage(%d) failed: %v", i, err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		got := len(ids)
		mu.Unlock()
		if got == count {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	got := len(ids)
	mu.Unlock()
	t.Fatalf("expected %d unique message IDs for burst tool messages, got %d", count, got)
}

func TestHandleToolCallResponseAlignsDuplicateAndEmptyToolCallIDs(t *testing.T) {
	toolName := fmt.Sprintf("e2e_dup_tool_%d", time.Now().UnixNano())
	var execCount atomic.Int32
	if err := mcp.GetLocalMCPManager().RegisterToolFunc(
		toolName,
		"重复ID对齐测试工具",
		struct {
			Query string `json:"query"`
		}{},
		func(ctx context.Context, argumentsInJSON string) (string, error) {
			n := execCount.Add(1)
			return fmt.Sprintf("ok-%d", n), nil
		},
	); err != nil {
		t.Fatalf("RegisterToolFunc failed: %v", err)
	}
	t.Cleanup(func() {
		mcp.GetLocalMCPManager().UnregisterTool(toolName)
	})

	var (
		mu            sync.Mutex
		receivedMsgs  []openAIRequestMessage
		validationErr error
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req openAIChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		validationErr = validateOpenAIToolCallSequence(req.Messages)
		receivedMsgs = req.Messages
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-dup\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"已完成\"},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-dup\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()

	newConfiguredManager := func(sessionID string) *LLMManager {
		cs := &data_client.ClientState{
			DeviceID:  "dup-dev-" + sessionID,
			AgentID:   "dup-agent-" + sessionID,
			SessionID: sessionID,
			Dialogue:  &data_client.Dialogue{},
			DeviceConfig: config_types.UConfig{
				MemoryMode: data_client.MemoryModeShort,
				Llm: config_types.LlmConfig{
					Provider: "openai",
					Config: map[string]interface{}{
						"type":       "openai",
						"model_name": "gpt-4o-mini",
						"api_key":    "test-key",
						"base_url":   server.URL + "/v1",
						"streamable": true,
					},
				},
			},
			SystemPrompt: "你是一个测试助手",
		}
		ttsMgr := NewTTSManager(cs, nil, nil)
		return NewLLMManager(cs, nil, ttsMgr, nil, nil)
	}

	// Case 1: executor == nil，包含 2 个同参空 ID + 2 个重复非空 ID，直接调用 handleToolCallResponse
	manager1 := newConfiguredManager("dup-id-nil-exec")
	ctx := context.WithValue(context.Background(), "nest", 2)
	_ = manager1.AddMessage(ctx, schema.UserMessage("执行重复与空ID测试"))

	rawCalls := []schema.ToolCall{
		{Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"same"}`}},
		{Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"same"}`}},
		{ID: "dup_call_1", Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"dup"}`}},
		{ID: "dup_call_1", Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"dup"}`}},
	}
	respMsg := schema.AssistantMessage("", append([]schema.ToolCall(nil), rawCalls...))
	if _, err := manager1.handleToolCallResponse(ctx, respMsg, rawCalls, nil); err != nil {
		t.Fatalf("handleToolCallResponse(executor=nil) failed: %v", err)
	}

	if got := execCount.Load(); got != 3 {
		t.Fatalf("expected 3 unique tool executions (2 empty IDs + 1 deduplicated ID), got %d", got)
	}
	mu.Lock()
	valErr := validationErr
	msgs := append([]openAIRequestMessage(nil), receivedMsgs...)
	mu.Unlock()
	if valErr != nil {
		t.Fatalf("OpenAI validator rejected aligned messages: %v", valErr)
	}

	var assistantToolCalls int
	var toolRespCount int
	for _, m := range msgs {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			assistantToolCalls = len(m.ToolCalls)
		}
		if m.Role == "tool" {
			toolRespCount++
		}
	}
	if assistantToolCalls != 3 || toolRespCount != 3 {
		t.Fatalf("expected assistant with 3 tool_calls and 3 tool responses, got assistant=%d tool=%d", assistantToolCalls, toolRespCount)
	}

	// Case 2: executor != nil，既有已提交调用，又有未提前提交的两个同参空 ID 调用
	execCount.Store(0)
	manager2 := newConfiguredManager("dup-id-nonnil-exec")
	_ = manager2.AddMessage(ctx, schema.UserMessage("执行非空executor混合测试"))

	executor := newToolCallExecutor(manager2, ctx)
	preSubmitted := executor.Submit([]schema.ToolCall{
		{ID: "pre_1", Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"pre"}`}},
	})
	mixedCalls := []schema.ToolCall{
		preSubmitted[0],
		{Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"same"}`}},
		{Type: "function", Function: schema.FunctionCall{Name: toolName, Arguments: `{"query":"same"}`}},
	}
	respMsg2 := schema.AssistantMessage("", append([]schema.ToolCall(nil), mixedCalls...))
	if _, err := manager2.handleToolCallResponse(ctx, respMsg2, mixedCalls, executor); err != nil {
		t.Fatalf("handleToolCallResponse(executor!=nil) failed: %v", err)
	}
	if got := execCount.Load(); got != 3 {
		t.Fatalf("expected 3 tool executions for executor!=nil mixed calls, got %d", got)
	}
	mu.Lock()
	valErr2 := validationErr
	msgs2 := append([]openAIRequestMessage(nil), receivedMsgs...)
	mu.Unlock()
	if valErr2 != nil {
		t.Fatalf("OpenAI validator rejected executor!=nil messages: %v", valErr2)
	}
	assistantToolCalls = 0
	toolRespCount = 0
	for _, m := range msgs2 {
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			assistantToolCalls = len(m.ToolCalls)
		}
		if m.Role == "tool" {
			toolRespCount++
		}
	}
	if assistantToolCalls != 3 || toolRespCount != 3 {
		t.Fatalf("expected assistant with 3 tool_calls and 3 tool responses in Case 2, got assistant=%d tool=%d", assistantToolCalls, toolRespCount)
	}
}
