package client

import (
	"strings"

	"github.com/cloudwego/eino/schema"
)

// AlignToolMessages 保证每条包含 tool_calls 的 assistant 消息紧跟与之匹配的 tool 响应消息，
// 避免多工具并发调用时重复追加 assistant 消息、遗留孤立/乱序 tool 消息或缺失部分 tool_call_id 响应。
func AlignToolMessages(messages []*schema.Message) []*schema.Message {
	if len(messages) == 0 {
		return messages
	}

	aligned := make([]*schema.Message, 0, len(messages))
	for i := 0; i < len(messages); {
		msg := messages[i]
		if msg == nil {
			i++
			continue
		}

		// 孤立或未紧跟 assistant(tool_calls) 的 tool 消息直接丢弃
		if msg.Role == schema.Tool {
			i++
			continue
		}

		if msg.Role == schema.Assistant && len(msg.ToolCalls) > 0 {
			// 收集紧跟在当前 assistant 消息之后的一段连续 tool 消息
			j := i + 1
			toolResponses := make(map[string]*schema.Message)
			for j < len(messages) {
				next := messages[j]
				if next == nil {
					j++
					continue
				}
				if next.Role != schema.Tool {
					break
				}
				toolCallID := strings.TrimSpace(next.ToolCallID)
				if toolCallID != "" {
					if _, exists := toolResponses[toolCallID]; !exists {
						toolResponses[toolCallID] = next
					}
				}
				j++
			}

			// 仅保留在紧随 tool 消息中存在响应的 tool_call，并对重复 ID 去重
			matchedCalls := make([]schema.ToolCall, 0, len(msg.ToolCalls))
			matchedTools := make([]*schema.Message, 0, len(msg.ToolCalls))
			seenCallIDs := make(map[string]struct{}, len(msg.ToolCalls))
			for _, tc := range msg.ToolCalls {
				callID := strings.TrimSpace(tc.ID)
				if callID == "" {
					continue
				}
				if _, dup := seenCallIDs[callID]; dup {
					continue
				}
				toolMsg, ok := toolResponses[callID]
				if !ok {
					continue
				}
				seenCallIDs[callID] = struct{}{}
				matchedCalls = append(matchedCalls, tc)
				matchedTools = append(matchedTools, toolMsg)
			}

			if len(matchedCalls) > 0 {
				assistantMsg := msg
				if len(matchedCalls) != len(msg.ToolCalls) {
					cloned := *msg
					cloned.ToolCalls = matchedCalls
					assistantMsg = &cloned
				}
				aligned = append(aligned, assistantMsg)
				aligned = append(aligned, matchedTools...)
			} else if strings.TrimSpace(msg.Content) != "" {
				// 没有任何 tool 响应时保留纯文本内容，但剥离悬空的 tool_calls
				cloned := *msg
				cloned.ToolCalls = nil
				aligned = append(aligned, &cloned)
			}

			i = j
			continue
		}

		aligned = append(aligned, msg)
		i++
	}

	return aligned
}
