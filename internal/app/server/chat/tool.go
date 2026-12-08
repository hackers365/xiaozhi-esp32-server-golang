package chat

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	data_client "xiaozhi-esp32-server-golang/internal/data/client"
	"xiaozhi-esp32-server-golang/internal/domain/eventbus"
	"xiaozhi-esp32-server-golang/internal/domain/mcp"
	log "xiaozhi-esp32-server-golang/logger"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	mcp_go "github.com/mark3labs/mcp-go/mcp"
)

type toolCallResponseSummary struct {
	invokeToolSuccess bool
	hasMediaOutput    bool
}

// handleToolCallResponse 处理工具调用响应
func (l *LLMManager) handleToolCallResponse(ctx context.Context, respMsg *schema.Message, tools []schema.ToolCall, executor *toolCallExecutor) (toolCallResponseSummary, error) {
	if len(tools) == 0 {
		return toolCallResponseSummary{}, nil
	}

	if executor == nil {
		executor = newToolCallExecutor(l, ctx)
	}
	resolvedTools := make([]schema.ToolCall, 0, len(tools))
	for _, tc := range tools {
		if strings.TrimSpace(tc.ID) != "" {
			executor.Submit([]schema.ToolCall{tc})
			resolvedTools = append(resolvedTools, tc)
			continue
		}
		submitted := executor.Submit([]schema.ToolCall{tc})
		resolvedTools = append(resolvedTools, submitted...)
	}
	tools = resolvedTools

	log.Infof("处理 %d 个工具调用", len(tools))

	invokeToolSuccess := false
	findExitTool := false
	shouldStopLLMProcessing := false
	hasMediaOutput := false

	results := executor.Wait()
	resultByID := make(map[string]*schema.Message, len(results))
	toolMessages := make([]*schema.Message, 0, len(results))
	for _, result := range results {
		if result.invokeToolSuccess {
			invokeToolSuccess = true
		}
		if result.findExitTool {
			findExitTool = true
		}
		if result.shouldStopLLMProcessing {
			shouldStopLLMProcessing = true
		}
		if result.hasMediaOutput {
			hasMediaOutput = true
		}
		if result.message != nil && strings.TrimSpace(result.message.ToolCallID) != "" {
			if _, exists := resultByID[result.message.ToolCallID]; !exists {
				resultByID[result.message.ToolCallID] = result.message
				toolMessages = append(toolMessages, result.message)
			}
		}
	}

	// 严格对齐 assistant.ToolCalls 与实际产出的 tool 消息，避免重复 ID 或缺失响应导致后续 LLM 400 错误
	var messageList []*schema.Message
	if respMsg != nil {
		sourceCalls := respMsg.ToolCalls
		if len(sourceCalls) == 0 {
			sourceCalls = tools
		} else {
			sourceCalls = backfillEmptyToolCallIDs(sourceCalls, tools)
		}

		matchedCalls := make([]schema.ToolCall, 0, len(sourceCalls))
		orderedTools := make([]*schema.Message, 0, len(sourceCalls))
		seenCallIDs := make(map[string]struct{}, len(sourceCalls))
		for _, tc := range sourceCalls {
			callID := strings.TrimSpace(tc.ID)
			if callID == "" {
				continue
			}
			if _, dup := seenCallIDs[callID]; dup {
				continue
			}
			toolMsg, ok := resultByID[callID]
			if !ok {
				continue
			}
			seenCallIDs[callID] = struct{}{}
			matchedCalls = append(matchedCalls, tc)
			orderedTools = append(orderedTools, toolMsg)
		}

		assistantMsg := *respMsg
		assistantMsg.ToolCalls = matchedCalls
		if assistantMsg.Content != "" || len(assistantMsg.ToolCalls) > 0 {
			messageList = append(messageList, &assistantMsg)
		}
		if len(orderedTools) > 0 {
			messageList = append(messageList, orderedTools...)
		}
	} else if len(toolMessages) > 0 {
		messageList = append(messageList, toolMessages...)
	}

	if len(messageList) > 0 {
		for _, msg := range messageList {
			// 过滤掉Content为空的assistant消息，避免保存到历史记录中
			// 空的assistant消息会导致后续LLM调用时出现400错误
			if msg != nil && msg.Role == schema.Assistant && msg.Content == "" && len(msg.ToolCalls) == 0 {
				log.Debugf("跳过保存空的assistant消息")
				continue
			}
			l.AddLlmMessage(ctx, msg)
		}
	}

	if l.clientState.GetMemoryMode() == data_client.MemoryModeNone {
		ctx = appendToolRoundMessagesToContext(ctx, messageList)
	}

	executor.WaitMedia()

	if findExitTool {
		// 发布退出聊天事件
		eventbus.Get().Publish(eventbus.TopicExitChat, &eventbus.ExitChatEvent{
			ClientState: l.clientState,
			Reason:      "工具调用退出",
			TriggerType: "tool_call",
			UserText:    "",
			Timestamp:   time.Now(),
		})

		return toolCallResponseSummary{
			invokeToolSuccess: invokeToolSuccess,
			hasMediaOutput:    hasMediaOutput,
		}, nil
	}

	// 如果工具调用成功且没有被标记为停止处理，则继续LLM调用
	if invokeToolSuccess && !shouldStopLLMProcessing {
		l.DoLLmRequest(ctx, nil, l.einoTools, true, nil)
	}

	return toolCallResponseSummary{
		invokeToolSuccess: invokeToolSuccess,
		hasMediaOutput:    hasMediaOutput,
	}, nil
}

type toolCallExecutionResult struct {
	order                   int
	message                 *schema.Message
	invokeToolSuccess       bool
	findExitTool            bool
	shouldStopLLMProcessing bool
	hasMediaOutput          bool
}

type toolCallExecutor struct {
	manager *LLMManager
	ctx     context.Context
	toolCtx context.Context

	mu             sync.Mutex
	submittedCall  map[string]struct{}
	submitSequence int
	results        []toolCallExecutionResult

	wg      sync.WaitGroup
	mediaWg sync.WaitGroup
}

func newToolCallExecutor(manager *LLMManager, ctx context.Context) *toolCallExecutor {
	toolCtx := ctx
	if chatSessionOperator, ok := ctx.Value("chat_session_operator").(ChatSessionOperator); ok {
		toolCtx = context.WithValue(ctx, "chat_session_operator", chatSessionOperator)
	}

	return &toolCallExecutor{
		manager:       manager,
		ctx:           ctx,
		toolCtx:       toolCtx,
		submittedCall: make(map[string]struct{}),
	}
}

func (e *toolCallExecutor) Submit(toolCalls []schema.ToolCall) []schema.ToolCall {
	submitted := make([]schema.ToolCall, 0, len(toolCalls))
	for _, tc := range toolCalls {
		e.mu.Lock()
		toolCall := tc
		if strings.TrimSpace(toolCall.ID) == "" {
			toolCall = ensureUniqueToolCallID(toolCall, e.submitSequence)
		}
		callID := strings.TrimSpace(toolCall.ID)
		if _, exists := e.submittedCall[callID]; exists {
			e.mu.Unlock()
			continue
		}
		toolCall.ID = callID
		e.submittedCall[callID] = struct{}{}
		order := e.submitSequence
		e.submitSequence++
		e.wg.Add(1)
		e.mu.Unlock()

		submitted = append(submitted, toolCall)

		go func(order int, toolCall schema.ToolCall) {
			defer e.wg.Done()
			result := e.executeToolCall(order, toolCall)

			e.mu.Lock()
			e.results = append(e.results, result)
			e.mu.Unlock()
		}(order, toolCall)
	}
	return submitted
}

func ensureUniqueToolCallID(toolCall schema.ToolCall, seq int) schema.ToolCall {
	if strings.TrimSpace(toolCall.ID) != "" {
		return toolCall
	}

	toolName := strings.TrimSpace(toolCall.Function.Name)
	if toolName == "" {
		toolName = "tool"
	}

	fingerprint := md5.Sum([]byte(fmt.Sprintf("%d\n%s\n%s", seq, toolName, strings.TrimSpace(toolCall.Function.Arguments))))
	toolCall.ID = fmt.Sprintf("auto_call_%s_%d_%s", toolName, seq, hex.EncodeToString(fingerprint[:6]))
	return toolCall
}

func ensureToolCallID(toolCall schema.ToolCall) schema.ToolCall {
	if strings.TrimSpace(toolCall.ID) != "" {
		return toolCall
	}

	toolName := strings.TrimSpace(toolCall.Function.Name)
	if toolName == "" {
		toolName = "tool"
	}

	fingerprint := md5.Sum([]byte(toolName + "\n" + strings.TrimSpace(toolCall.Function.Arguments)))
	toolCall.ID = fmt.Sprintf("auto_call_%s_%s", toolName, hex.EncodeToString(fingerprint[:8]))
	return toolCall
}

func backfillEmptyToolCallIDs(sourceCalls []schema.ToolCall, submittedTools []schema.ToolCall) []schema.ToolCall {
	if len(sourceCalls) == 0 {
		return sourceCalls
	}

	explicitIDs := make(map[string]struct{}, len(sourceCalls))
	for _, tc := range sourceCalls {
		if id := strings.TrimSpace(tc.ID); id != "" {
			explicitIDs[id] = struct{}{}
		}
	}

	usedToolIdx := make([]bool, len(submittedTools))
	resolved := make([]schema.ToolCall, len(sourceCalls))
	for i, tc := range sourceCalls {
		if strings.TrimSpace(tc.ID) != "" {
			resolved[i] = tc
			continue
		}
		matched := false
		for j, candidate := range submittedTools {
			candID := strings.TrimSpace(candidate.ID)
			if usedToolIdx[j] || candID == "" {
				continue
			}
			if _, explicit := explicitIDs[candID]; explicit {
				continue
			}
			if candidate.Function.Name == tc.Function.Name && candidate.Function.Arguments == tc.Function.Arguments {
				usedToolIdx[j] = true
				tc.ID = candID
				matched = true
				break
			}
		}
		if !matched {
			tc = ensureToolCallID(tc)
		}
		resolved[i] = tc
	}
	return resolved
}

func normalizeToolCallIDs(toolCalls []schema.ToolCall) []schema.ToolCall {
	if len(toolCalls) == 0 {
		return toolCalls
	}

	normalized := make([]schema.ToolCall, len(toolCalls))
	for i, tc := range toolCalls {
		normalized[i] = ensureToolCallID(tc)
	}
	return normalized
}

func (e *toolCallExecutor) Wait() []toolCallExecutionResult {
	e.wg.Wait()

	e.mu.Lock()
	defer e.mu.Unlock()

	results := append([]toolCallExecutionResult(nil), e.results...)
	sort.Slice(results, func(i, j int) bool {
		return results[i].order < results[j].order
	})
	return results
}

func (e *toolCallExecutor) WaitMedia() {
	e.mediaWg.Wait()
}

func (e *toolCallExecutor) executeToolCall(order int, toolCall schema.ToolCall) toolCallExecutionResult {
	resultMessage := &schema.Message{
		Role:       schema.Tool,
		ToolCallID: toolCall.ID,
	}

	state := e.manager.clientState
	toolName := toolCall.Function.Name
	transportType := ""
	if e.manager != nil && e.manager.serverTransport != nil {
		transportType = e.manager.serverTransport.GetTransportType()
	}
	toolObj, ok := mcp.GetToolByNameWithTransport(state.DeviceID, state.AgentID, transportType, toolName, state.DeviceConfig.MCPServiceNames)
	if !ok || toolObj == nil {
		log.Errorf("未找到工具: %s", toolName)
		resultMessage.Content = fmt.Sprintf("未找到工具: %s", toolName)
		return toolCallExecutionResult{order: order, message: resultMessage}
	}

	log.Infof("进行工具调用请求: %s, 参数: %+v", toolName, toolCall.Function.Arguments)
	startTs := time.Now().UnixMilli()
	fcResult, err := toolObj.InvokableRun(e.toolCtx, toolCall.Function.Arguments)
	if err != nil {
		log.Errorf("工具调用失败: %v", err)
		resultMessage.Content = fmt.Sprintf("工具 %s 调用失败: %v", toolName, err)
		return toolCallExecutionResult{order: order, message: resultMessage}
	}
	costTs := time.Now().UnixMilli() - startTs
	if len(fcResult) > 2048 {
		log.Infof("工具调用结果 len: %d, 耗时: %dms", len(fcResult), costTs)
	} else {
		log.Infof("工具调用结果 %s, 耗时: %dms", fcResult, costTs)
	}

	execResult := toolCallExecutionResult{
		order:             order,
		message:           resultMessage,
		invokeToolSuccess: true,
	}
	normalizedContent := fcResult

	var contentList []mcp_go.Content
	if mcpResp, ok := e.manager.handleLocalToolResult(fcResult); ok {
		if mcpResp.GetType() == MCPResponseTypeAction && mcpResp.GetAction() == "exit_conversation" {
			execResult.findExitTool = true
		}
		if actionResp, ok := mcpResp.(*MCPActionResponse); ok {
			if actionResp.FinalAction || actionResp.NoFurtherResponse || actionResp.SilenceLLM {
				execResult.shouldStopLLMProcessing = true
			}
		}
		contentList = mcpResp.GetContent()
	} else if toolCallResult, ok := e.manager.handleToolResult(fcResult); ok {
		if toolCallResult.IsError {
			log.Errorf("工具调用失败: %s, 错误标记: %t", fcResult, toolCallResult.IsError)
		}
		contentList = toolCallResult.Content
	}

	if len(contentList) > 0 {
		var mcpContent string
		for _, content := range contentList {
			if audioContent, ok := content.(mcp_go.AudioContent); ok {
				log.Debugf("调用工具 %s 返回音频资源长度: %d", toolName, len(audioContent.Data))
				mcpContent = "执行成功"
				if err := e.manager.handleAudioContent(e.ctx, toolName, audioContent, &e.mediaWg); err != nil {
					log.Errorf("mcp播放音频资源失败: %v", err)
					mcpContent = "执行失败"
				}
				execResult.shouldStopLLMProcessing = true
				execResult.hasMediaOutput = true
				break
			}
			if resourceLink, ok := content.(mcp_go.ResourceLink); ok {
				log.Debugf("调用工具 %s 返回资源链接: %+v", toolName, resourceLink)
				mcpContent = "执行成功"
				if err := e.manager.handleResourceLink(e.ctx, resourceLink, toolObj, &e.mediaWg); err != nil {
					log.Errorf("mcp播放资源链接失败: %v", err)
					mcpContent = "执行失败"
				}
				execResult.shouldStopLLMProcessing = true
				execResult.hasMediaOutput = true
				break
			}
			if textContent, ok := content.(mcp_go.TextContent); ok {
				log.Debugf("调用工具 %s 返回文本资源长度: %s", toolName, textContent.Text)
				mcpContent += textContent.Text
			}
		}
		if mcpContent != "" {
			normalizedContent = mcpContent
		}
	}

	execResult.message.Content = normalizedContent
	return execResult
}

func (l *LLMManager) handleResourceLink(ctx context.Context, resourceLink mcp_go.ResourceLink, toolCall tool.InvokableTool, wg *sync.WaitGroup) error {
	wg.Add(1)

	source, err := buildMediaSourceFromResourceLink(resourceLink, toolCall)
	if err != nil {
		wg.Done()
		return err
	}

	if l.session == nil || l.session.mediaPlayer == nil {
		wg.Done()
		return fmt.Errorf("session media player 未初始化")
	}

	handle, err := l.session.mediaPlayer.PlaySourceWithHandle(ctx, source)
	if err != nil {
		wg.Done()
		return err
	}

	go func() {
		defer wg.Done()
		_ = handle.Wait(ctx)
	}()

	return nil
}

func (l *LLMManager) handleAudioContent(ctx context.Context, realMusicName string, audioContent mcp_go.AudioContent, wg *sync.WaitGroup) error {
	wg.Add(1)

	source, err := buildMediaSourceFromAudioContent(realMusicName, audioContent)
	if err != nil {
		wg.Done()
		log.Errorf("解码音频数据失败: %v", err)
		return err
	}

	if l.session == nil || l.session.mediaPlayer == nil {
		wg.Done()
		return fmt.Errorf("session media player 未初始化")
	}

	handle, err := l.session.mediaPlayer.PlaySourceWithHandle(ctx, source)
	if err != nil {
		wg.Done()
		return err
	}

	go func() {
		defer wg.Done()
		_ = handle.Wait(ctx)
	}()

	return nil
}

func buildMediaSourceFromAudioContent(title string, audioContent mcp_go.AudioContent) (MediaSourceDescriptor, error) {
	rawAudioData, err := base64.StdEncoding.DecodeString(audioContent.Data)
	if err != nil {
		return MediaSourceDescriptor{}, fmt.Errorf("解码音频数据失败: %v", err)
	}

	title = strings.TrimSpace(title)
	if title == "" || title == "执行成功" {
		title = "工具音频"
	}

	return MediaSourceDescriptor{
		Title:      title,
		MIMEType:   audioContent.MIMEType,
		SourceType: MediaSourceTypeInlineAudio,
		Meta: map[string]string{
			"mime_type": audioContent.MIMEType,
			"source":    string(MediaSourceTypeInlineAudio),
		},
		Inline: &InlineAudioSource{
			Data: rawAudioData,
		},
	}, nil
}

func buildMediaSourceFromResourceLink(resourceLink mcp_go.ResourceLink, toolCall tool.InvokableTool) (MediaSourceDescriptor, error) {
	mcpTool, ok := toolCall.(*mcp.McpTool)
	if !ok || mcpTool == nil {
		return MediaSourceDescriptor{}, fmt.Errorf("resource link 播放仅支持 MCP 远程工具")
	}

	serverName := mcpTool.GetServerName()
	endpointSnapshot := mcp.GetServerEndpointSnapshotByName(serverName)
	directAudioURL := strings.TrimSpace(resourceLink.Description)
	readArgs := make(map[string]any)
	if directAudioURL != "" {
		readArgs["url"] = directAudioURL
	}

	title := strings.TrimSpace(resourceLink.Name)
	if title == "" {
		title = strings.TrimSpace(resourceLink.Description)
	}
	if title == "" {
		title = strings.TrimSpace(resourceLink.URI)
	}

	toolName := ""
	if info, err := mcpTool.Info(context.Background()); err == nil && info != nil {
		toolName = info.Name
	}

	return MediaSourceDescriptor{
		Title:      title,
		MIMEType:   resourceLink.MIMEType,
		SourceType: MediaSourceTypeMCPResource,
		Meta: map[string]string{
			"source":       string(MediaSourceTypeMCPResource),
			"server_name":  serverName,
			"endpoint":     endpointSnapshot,
			"resource_uri": resourceLink.URI,
			"audio_url":    directAudioURL,
			"tool_name":    toolName,
		},
		MCP: &MCPMediaSource{
			ServerName:       serverName,
			EndpointSnapshot: endpointSnapshot,
			ToolName:         toolName,
			ResourceURI:      resourceLink.URI,
			DirectAudioURL:   directAudioURL,
			Description:      resourceLink.Description,
			ReadArgs:         readArgs,
			PageSize:         McpReadResourcePageSize,
			Client:           mcpTool.GetClient(),
		},
	}, nil
}

func (l *LLMManager) handleLocalToolResult(toolResult string) (MCPResponse, bool) {
	// 如果是mcp返回格式, 则解析
	var response MCPResponse
	var err error
	if response, err = ParseMCPResponse(toolResult); err != nil {
		return nil, false
	}
	return response, true
}

func (l *LLMManager) handleToolResult(toolResultStr string) (mcp_go.CallToolResult, bool) {
	var toolResult mcp_go.CallToolResult
	if err := json.Unmarshal([]byte(toolResultStr), &toolResult); err != nil {
		log.Debugf("Failed to unmarshal tool result: %v", err)
		toolResult.Content = []mcp_go.Content{
			mcp_go.TextContent{
				Type: "text",
				Text: toolResultStr,
			},
		}
		return toolResult, true
	}

	return toolResult, true
}
