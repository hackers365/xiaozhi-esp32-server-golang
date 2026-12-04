package eino_llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func intPtr(v int) *int {
	return &v
}

func TestStreamingToolCallAccumulatorScenarios(t *testing.T) {
	tests := []struct {
		name   string
		chunks [][]schema.ToolCall
		want   []schema.ToolCall
	}{
		{
			name: "interleaved deltas by index",
			chunks: [][]schema.ToolCall{
				{
					{Index: intPtr(0), ID: "call_0", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":`}},
					{Index: intPtr(1), ID: "call_1", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"sh"}`}},
				},
				{
					{Index: intPtr(0), Function: schema.FunctionCall{Arguments: `"bj"}`}},
				},
			},
			want: []schema.ToolCall{
				{ID: "call_1", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"sh"}`}},
				{ID: "call_0", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"bj"}`}},
			},
		},
		{
			name: "reused index zero with distinct IDs",
			chunks: [][]schema.ToolCall{
				{{Index: intPtr(0), ID: "call_a", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"a"}`}}},
				{{Index: intPtr(0), ID: "call_b", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"b"}`}}},
			},
			want: []schema.ToolCall{
				{ID: "call_a", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"a"}`}},
				{ID: "call_b", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"b"}`}},
			},
		},
		{
			name: "reused index zero with empty IDs does not drop subsequent calls",
			chunks: [][]schema.ToolCall{
				{{Index: intPtr(0), Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"first"}`}}},
				{{Index: intPtr(0), Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"second"}`}}},
			},
			want: []schema.ToolCall{
				{Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"first"}`}},
				{Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"second"}`}},
			},
		},
		{
			name: "ollama style nil index and empty ID parallel calls",
			chunks: [][]schema.ToolCall{
				{
					{Type: "function", Function: schema.FunctionCall{Name: "get_weather", Arguments: `{"city":"Beijing"}`}},
					{Type: "function", Function: schema.FunctionCall{Name: "get_weather", Arguments: `{"city":"Shanghai"}`}},
				},
			},
			want: []schema.ToolCall{
				{Type: "function", Function: schema.FunctionCall{Name: "get_weather", Arguments: `{"city":"Beijing"}`}},
				{Type: "function", Function: schema.FunctionCall{Name: "get_weather", Arguments: `{"city":"Shanghai"}`}},
			},
		},
		{
			name: "parameterless tool with empty arguments normalized to empty JSON object on flush",
			chunks: [][]schema.ToolCall{
				{{Index: intPtr(0), ID: "call_time", Type: "function", Function: schema.FunctionCall{Name: "get_time", Arguments: ""}}},
			},
			want: []schema.ToolCall{
				{ID: "call_time", Type: "function", Function: schema.FunctionCall{Name: "get_time", Arguments: "{}"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			acc := newStreamingToolCallAccumulator()
			var got []schema.ToolCall
			for _, chunk := range tt.chunks {
				got = append(got, acc.Append(chunk)...)
			}
			got = append(got, acc.FlushRemaining()...)

			if len(got) != len(tt.want) {
				t.Fatalf("got %d tool calls (%+v), want %d (%+v)", len(got), got, len(tt.want), tt.want)
			}
			for i := range tt.want {
				if got[i].ID != tt.want[i].ID ||
					got[i].Function.Name != tt.want[i].Function.Name ||
					got[i].Function.Arguments != tt.want[i].Function.Arguments {
					t.Fatalf("got[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestEinoResponseWithToolsPreservesSameChunkTextAndNormalizesEmptyArgs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		// 同一 chunk 同时携带 content 文本 + 无参工具调用（arguments 为 ""）
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-mix\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"稍等，正在查询时间\",\"tool_calls\":[{\"index\":0,\"id\":\"call_time_1\",\"type\":\"function\",\"function\":{\"name\":\"get_time\",\"arguments\":\"\"}}]},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"cmpl-mix\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer server.Close()

	provider, err := NewEinoLLMProvider(map[string]interface{}{
		"type":       "openai",
		"model_name": "gpt-4o-mini",
		"api_key":    "test-key",
		"base_url":   server.URL + "/v1",
		"streamable": true,
	})
	if err != nil {
		t.Fatalf("NewEinoLLMProvider failed: %v", err)
	}

	tools := []*schema.ToolInfo{
		{
			Name:        "get_time",
			Desc:        "获取当前时间",
			ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
		},
	}

	ch := provider.EinoResponseWithTools(context.Background(), "mix-session", []*schema.Message{
		schema.UserMessage("现在几点"),
	}, tools)

	var textContent string
	var gotToolCalls []schema.ToolCall
	for msg := range ch {
		if msg == nil {
			continue
		}
		if msg.Content != "" {
			textContent += msg.Content
		}
		if len(msg.ToolCalls) > 0 {
			gotToolCalls = append(gotToolCalls, msg.ToolCalls...)
		}
	}

	if textContent != "稍等，正在查询时间" {
		t.Fatalf("textContent = %q, want %q", textContent, "稍等，正在查询时间")
	}
	if len(gotToolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d (%+v)", len(gotToolCalls), gotToolCalls)
	}
	if gotToolCalls[0].ID != "call_time_1" || gotToolCalls[0].Function.Name != "get_time" || gotToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("got tool call = %+v, want call_time_1 get_time with arguments \"{}\"", gotToolCalls[0])
	}
}
