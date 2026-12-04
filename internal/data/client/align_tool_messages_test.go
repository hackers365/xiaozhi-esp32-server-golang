package client

import (
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestAlignToolMessagesParallelToolCallsDoesNotDuplicateAssistant(t *testing.T) {
	user := schema.UserMessage("帮我同时搜一下北京和上海天气")
	assistant := schema.AssistantMessage("", []schema.ToolCall{
		{
			ID:   "call_search_1",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "web_search",
				Arguments: `{"query":"北京天气"}`,
			},
		},
		{
			ID:   "call_search_2",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "web_search",
				Arguments: `{"query":"上海天气"}`,
			},
		},
		{
			ID:   "call_search_3",
			Type: "function",
			Function: schema.FunctionCall{
				Name:      "web_search",
				Arguments: `{"query":"广州天气"}`,
			},
		},
	})
	tool1 := schema.ToolMessage("北京晴 15度", "call_search_1")
	tool2 := schema.ToolMessage("上海多云 18度", "call_search_2")
	tool3 := schema.ToolMessage("广州小雨 22度", "call_search_3")

	got := AlignToolMessages([]*schema.Message{user, assistant, tool1, tool2, tool3})
	if len(got) != 5 {
		t.Fatalf("expected 5 aligned messages, got %d", len(got))
	}
	if got[0].Role != schema.User {
		t.Fatalf("got[0].Role = %s, want user", got[0].Role)
	}
	if got[1].Role != schema.Assistant || len(got[1].ToolCalls) != 3 {
		t.Fatalf("got[1] = role=%s tool_calls=%d, want assistant with 3 tool_calls", got[1].Role, len(got[1].ToolCalls))
	}
	if got[2].Role != schema.Tool || got[2].ToolCallID != "call_search_1" {
		t.Fatalf("got[2] = %+v, want tool call_search_1", got[2])
	}
	if got[3].Role != schema.Tool || got[3].ToolCallID != "call_search_2" {
		t.Fatalf("got[3] = %+v, want tool call_search_2", got[3])
	}
	if got[4].Role != schema.Tool || got[4].ToolCallID != "call_search_3" {
		t.Fatalf("got[4] = %+v, want tool call_search_3", got[4])
	}
}

func TestAlignToolMessagesTrimsPartialAndOrphanedToolMessages(t *testing.T) {
	orphanLeading := schema.ToolMessage("orphan", "call_old")
	assistant := schema.AssistantMessage("", []schema.ToolCall{
		{ID: "call_1", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"a"}`}},
		{ID: "call_2", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"b"}`}},
	})
	tool1 := schema.ToolMessage("result a", "call_1")
	danglingAssistantWithText := schema.AssistantMessage("我先查一下", []schema.ToolCall{
		{ID: "call_missing", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"c"}`}},
	})
	danglingAssistantEmpty := schema.AssistantMessage("", []schema.ToolCall{
		{ID: "call_missing_2", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"d"}`}},
	})
	userNext := schema.UserMessage("谢谢")

	got := AlignToolMessages([]*schema.Message{
		orphanLeading,
		assistant,
		tool1,
		danglingAssistantWithText,
		danglingAssistantEmpty,
		userNext,
	})

	// 原始 assistant.ToolCalls 不应被原地修改
	if len(assistant.ToolCalls) != 2 {
		t.Fatalf("expected original assistant.ToolCalls untouched (len=2), got %d", len(assistant.ToolCalls))
	}

	if len(got) != 4 {
		t.Fatalf("expected 4 aligned messages, got %d", len(got))
	}
	if got[0].Role != schema.Assistant || len(got[0].ToolCalls) != 1 || got[0].ToolCalls[0].ID != "call_1" {
		t.Fatalf("got[0] = %+v, want trimmed assistant with only call_1", got[0])
	}
	if got[1].Role != schema.Tool || got[1].ToolCallID != "call_1" {
		t.Fatalf("got[1] = %+v, want tool call_1", got[1])
	}
	if got[2].Role != schema.Assistant || got[2].Content != "我先查一下" || len(got[2].ToolCalls) != 0 {
		t.Fatalf("got[2] = %+v, want assistant text with stripped tool_calls", got[2])
	}
	if got[3].Role != schema.User || got[3].Content != "谢谢" {
		t.Fatalf("got[3] = %+v, want user message", got[3])
	}
}

func TestAlignToolMessagesDropsOutOfOrderToolSeparatedByNonTool(t *testing.T) {
	assistant := schema.AssistantMessage("", []schema.ToolCall{
		{ID: "call_1", Type: "function", Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"a"}`}},
	})
	userInterrupt := schema.UserMessage("算了")
	lateTool := schema.ToolMessage("late result", "call_1")

	got := AlignToolMessages([]*schema.Message{assistant, userInterrupt, lateTool})
	if len(got) != 1 || got[0].Role != schema.User || got[0].Content != "算了" {
		t.Fatalf("expected only user message after dropping separated tool pair, got %+v", got)
	}
}
