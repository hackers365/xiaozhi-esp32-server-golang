package doubao

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"xiaozhi-esp32-server-golang/internal/domain/doubaoapi"
	"xiaozhi-esp32-server-golang/internal/util"
	log "xiaozhi-esp32-server-golang/logger"

	"github.com/gorilla/websocket"
)

const (
	doubaoTTS3FinalReasonClosed  = "TTS_STREAM_FINAL_REASON_CLOSED"
	doubaoTTS3FinalReasonFlushed = "TTS_STREAM_FINAL_REASON_FLUSHED"
)

type doubaoTTS3OutputFormat struct {
	Format     string `json:"format"`
	SampleRate int    `json:"sample_rate"`
	BitRate    int    `json:"bit_rate,omitempty"`
}

type doubaoTTS3HTTPRequest struct {
	Text         string                 `json:"text"`
	ModelID      string                 `json:"model_id"`
	LanguageCode string                 `json:"language_code,omitempty"`
	OutputFormat doubaoTTS3OutputFormat `json:"output_format"`
}

type doubaoTTS3WSInitEvent struct {
	Event        string                 `json:"event"`
	ModelID      string                 `json:"model_id"`
	LanguageCode string                 `json:"language_code,omitempty"`
	OutputFormat doubaoTTS3OutputFormat `json:"output_format"`
}

type doubaoTTS3WSTextEvent struct {
	Event   string `json:"event"`
	Content string `json:"content"`
}

type doubaoTTS3WSControlEvent struct {
	Event string `json:"event"`
}

type doubaoTTS3ErrorDetail struct {
	Type      string  `json:"type"`
	Code      string  `json:"code"`
	Message   string  `json:"message"`
	Param     *string `json:"param,omitempty"`
	RequestID string  `json:"request_id,omitempty"`
}

func (e *doubaoTTS3ErrorDetail) format() string {
	if e == nil {
		return "豆包 3.0 TTS 返回未知错误"
	}
	parts := make([]string, 0, 4)
	if strings.TrimSpace(e.Type) != "" {
		parts = append(parts, "type="+strings.TrimSpace(e.Type))
	}
	if strings.TrimSpace(e.Code) != "" {
		parts = append(parts, "code="+strings.TrimSpace(e.Code))
	}
	if strings.TrimSpace(e.Message) != "" {
		parts = append(parts, "message="+strings.TrimSpace(e.Message))
	}
	if strings.TrimSpace(e.RequestID) != "" {
		parts = append(parts, "request_id="+strings.TrimSpace(e.RequestID))
	}
	if len(parts) == 0 {
		return "豆包 3.0 TTS 返回未知错误"
	}
	return "豆包 3.0 TTS 错误(" + strings.Join(parts, ", ") + ")"
}

type doubaoTTS3StreamEvent struct {
	Event     string                 `json:"event"`
	SessionID string                 `json:"session_id,omitempty"`
	Audio     string                 `json:"audio,omitempty"`
	IsFinal   bool                   `json:"is_final,omitempty"`
	Reason    string                 `json:"reason,omitempty"`
	Error     *doubaoTTS3ErrorDetail `json:"error,omitempty"`
}

func newDoubaoTTS3OutputFormat(sampleRate int) doubaoTTS3OutputFormat {
	return doubaoTTS3OutputFormat{
		Format:     defaultDoubaoAudioFmt,
		SampleRate: normalizeDoubaoTTS3SampleRate(sampleRate),
		BitRate:    defaultDoubaoTTS3Bitbps,
	}
}

func newDoubaoTTS3HTTPRequest(text, modelID, languageCode string, sampleRate int) doubaoTTS3HTTPRequest {
	if strings.TrimSpace(modelID) == "" {
		modelID = modelSeedTTS30
	}
	return doubaoTTS3HTTPRequest{
		Text:         text,
		ModelID:      modelID,
		LanguageCode: strings.TrimSpace(languageCode),
		OutputFormat: newDoubaoTTS3OutputFormat(sampleRate),
	}
}

func newDoubaoTTS3WSInitEvent(modelID, languageCode string, sampleRate int) doubaoTTS3WSInitEvent {
	if strings.TrimSpace(modelID) == "" {
		modelID = modelSeedTTS30
	}
	return doubaoTTS3WSInitEvent{
		Event:        "init",
		ModelID:      modelID,
		LanguageCode: strings.TrimSpace(languageCode),
		OutputFormat: newDoubaoTTS3OutputFormat(sampleRate),
	}
}

func parseDoubaoTTS3StreamEvent(raw []byte) (*doubaoTTS3StreamEvent, []byte, bool, error) {
	line := strings.TrimSpace(string(raw))
	if line == "" {
		return nil, nil, false, nil
	}

	var event doubaoTTS3StreamEvent
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return nil, nil, false, fmt.Errorf("解析豆包 3.0 TTS 事件失败: %w", err)
	}

	switch strings.ToLower(strings.TrimSpace(event.Event)) {
	case "error":
		return &event, nil, false, fmt.Errorf("%s", event.Error.format())
	case "audio":
		if strings.TrimSpace(event.Audio) == "" {
			return &event, nil, false, nil
		}
		chunk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(event.Audio))
		if err != nil {
			return &event, nil, false, fmt.Errorf("解码豆包 3.0 TTS 音频失败: %w", err)
		}
		return &event, chunk, false, nil
	case "final":
		isClosed := event.IsFinal || strings.TrimSpace(event.Reason) == doubaoTTS3FinalReasonClosed
		return &event, nil, isClosed, nil
	case "ready", "alignment":
		return &event, nil, false, nil
	default:
		if event.Error != nil {
			return &event, nil, false, fmt.Errorf("%s", event.Error.format())
		}
		return &event, nil, false, nil
	}
}

func formatDoubaoTTS3HTTPError(statusCode int, body []byte) error {
	trimmed := strings.TrimSpace(string(body))
	if trimmed != "" {
		var event doubaoTTS3StreamEvent
		if err := json.Unmarshal([]byte(trimmed), &event); err == nil && event.Error != nil {
			return fmt.Errorf("豆包 3.0 HTTP TTS 返回状态码 %d: %s", statusCode, event.Error.format())
		}
	}
	return fmt.Errorf("豆包 3.0 HTTP TTS 返回错误: status=%d body=%s", statusCode, trimmed)
}

func (p *DoubaoTTSProvider) streamHTTPV3(ctx context.Context, text, voice string, sampleRate, frameDuration int, resolved resolvedTTSModel) (chan []byte, error) {
	apiKey := strings.TrimSpace(p.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("豆包语音合成大模型 3.0 仅支持 X-Api-Key 鉴权，请配置 api_key")
	}

	effectiveSampleRate := normalizeDoubaoTTS3SampleRate(sampleRate)
	endpoint := buildDoubaoTTS3Endpoint(p.APIURL, defaultDoubaoTTS3HTTP, voice, false)
	reqBody := newDoubaoTTS3HTTPRequest(text, resolved.RequestModel, p.LanguageCode, effectiveSampleRate)
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("序列化豆包 3.0 TTS 请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("创建豆包 3.0 TTS 请求失败: %w", err)
	}
	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", doubaoapi.NewRequestID())

	client := getHTTPClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("豆包 3.0 HTTP TTS 请求失败: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		return nil, formatDoubaoTTS3HTTPError(resp.StatusCode, body)
	}

	outputChan := make(chan []byte, 1000)
	go func() {
		defer resp.Body.Close()
		p.decodeStreamResponseV3(ctx, resp.Body, outputChan, effectiveSampleRate, frameDuration)
	}()
	return outputChan, nil
}

func (p *DoubaoTTSProvider) decodeStreamResponseV3(ctx context.Context, body io.Reader, outputChan chan []byte, sampleRate, frameDuration int) {
	pipeReader, pipeWriter := io.Pipe()
	startTs := time.Now().UnixMilli()

	decoder, err := util.CreateAudioDecoderWithSampleRate(ctx, pipeReader, outputChan, frameDuration, defaultDoubaoAudioFmt, sampleRate)
	if err != nil {
		log.Errorf("创建豆包 3.0 音频解码器失败: %v", err)
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		close(outputChan)
		return
	}
	go func() {
		if err := decoder.Run(startTs); err != nil {
			log.Errorf("豆包 3.0 音频解码失败: %v", err)
		}
	}()

	reader := bufio.NewReader(body)
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			_ = pipeWriter.CloseWithError(err)
			return
		}

		line = strings.TrimSpace(line)
		if line != "" {
			_, chunk, isFinal, parseErr := parseDoubaoTTS3StreamEvent([]byte(line))
			if parseErr != nil {
				log.Errorf("豆包 3.0 HTTP TTS 流错误: %v", parseErr)
				_ = pipeWriter.CloseWithError(parseErr)
				return
			}
			if len(chunk) > 0 {
				if _, writeErr := pipeWriter.Write(chunk); writeErr != nil {
					_ = pipeWriter.CloseWithError(writeErr)
					return
				}
			}
			if isFinal {
				_ = pipeWriter.Close()
				return
			}
		}

		if err == io.EOF {
			_ = pipeWriter.Close()
			return
		}
	}
}

func (p *DoubaoWSProvider) streamWSV3(ctx context.Context, text, voice string, sampleRate, frameDuration int, resolved resolvedTTSModel) (chan []byte, error) {
	apiKey := strings.TrimSpace(p.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("豆包语音合成大模型 3.0 仅支持 X-Api-Key 鉴权，请配置 api_key")
	}

	effectiveSampleRate := normalizeDoubaoTTS3SampleRate(sampleRate)
	endpoint := buildDoubaoTTS3Endpoint(p.WSURL, defaultDoubaoTTS3WS, voice, true)
	headers := http.Header{}
	headers.Set("X-Api-Key", apiKey)
	headers.Set("X-Request-Id", doubaoapi.NewRequestID())

	conn, resp, err := wsDialer.DialContext(ctx, endpoint, headers)
	if err != nil {
		return nil, formatDoubaoWSConnectError(err, resp)
	}

	initEvent := newDoubaoTTS3WSInitEvent(resolved.RequestModel, p.LanguageCode, effectiveSampleRate)
	if err := conn.WriteJSON(initEvent); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("发送豆包 3.0 WebSocket init 事件失败: %w", err)
	}

	// 按官方文档交互顺序：先等待服务端返回 ready
	for {
		_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
		_, payload, readErr := conn.ReadMessage()
		if readErr != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("等待豆包 3.0 WebSocket ready 失败: %w", readErr)
		}
		event, _, _, parseErr := parseDoubaoTTS3StreamEvent(payload)
		if parseErr != nil {
			_ = conn.Close()
			return nil, parseErr
		}
		if event != nil && strings.EqualFold(strings.TrimSpace(event.Event), "ready") {
			break
		}
	}

	if err := conn.WriteJSON(doubaoTTS3WSTextEvent{Event: "text", Content: text}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("发送豆包 3.0 WebSocket text 事件失败: %w", err)
	}
	if err := conn.WriteJSON(doubaoTTS3WSControlEvent{Event: "close"}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("发送豆包 3.0 WebSocket close 事件失败: %w", err)
	}

	outputChan := make(chan []byte, 1000)
	pipeReader, pipeWriter := io.Pipe()
	attemptResult := make(chan doubaoWSAttemptResult, 1)
	startTs := time.Now().UnixMilli()
	decoder, err := util.CreateAudioDecoderWithSampleRate(ctx, pipeReader, outputChan, frameDuration, defaultDoubaoAudioFmt, effectiveSampleRate)
	if err != nil {
		_ = conn.Close()
		_ = pipeReader.Close()
		_ = pipeWriter.Close()
		close(outputChan)
		return nil, fmt.Errorf("创建豆包 3.0 WebSocket 音频解码器失败: %w", err)
	}
	go func() {
		if err := decoder.Run(startTs); err != nil {
			log.Errorf("豆包 3.0 WebSocket 音频解码失败: %v", err)
		}
	}()

	go func() {
		defer conn.Close()
		defer pipeWriter.Close()

		audioReceived := false
		for {
			_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
			messageType, payload, readErr := conn.ReadMessage()
			if readErr != nil {
				if websocket.IsCloseError(readErr, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					if !audioReceived {
						trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{err: fmt.Errorf("豆包 3.0 WebSocket TTS 连接已关闭但未收到音频")})
					}
					return
				}
				trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{err: fmt.Errorf("读取豆包 3.0 WebSocket TTS 响应失败: %w", readErr)})
				_ = pipeWriter.CloseWithError(fmt.Errorf("读取豆包 3.0 WebSocket TTS 响应失败: %w", readErr))
				return
			}
			if messageType != websocket.TextMessage && messageType != websocket.BinaryMessage {
				continue
			}

			_, chunk, isClosed, parseErr := parseDoubaoTTS3StreamEvent(payload)
			if parseErr != nil {
				trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{err: parseErr})
				_ = pipeWriter.CloseWithError(parseErr)
				return
			}
			if len(chunk) > 0 {
				if !audioReceived {
					audioReceived = true
					trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{outputChan: outputChan})
				}
				if _, writeErr := pipeWriter.Write(chunk); writeErr != nil {
					trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{err: writeErr})
					_ = pipeWriter.CloseWithError(writeErr)
					return
				}
			}
			if isClosed {
				if !audioReceived {
					trySendDoubaoWSAttemptResult(attemptResult, doubaoWSAttemptResult{err: fmt.Errorf("豆包 3.0 WebSocket TTS 未收到有效音频")})
				}
				return
			}
		}
	}()

	select {
	case result := <-attemptResult:
		if result.err != nil {
			return nil, result.err
		}
		return result.outputChan, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
