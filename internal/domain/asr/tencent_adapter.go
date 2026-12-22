package asr

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"xiaozhi-esp32-server-golang/constants"
	"xiaozhi-esp32-server-golang/internal/domain/asr/types"
	"xiaozhi-esp32-server-golang/internal/util"
	log "xiaozhi-esp32-server-golang/logger"
)

const (
	defaultTencentModel            = "16k_zh"
	defaultTencentTimeout          = 30 * time.Second
	defaultTencentDialTimeout      = 10 * time.Second
	defaultTencentHandshakeTimeout = 10 * time.Second
	defaultTencentWriteTimeout     = 5 * time.Second
	defaultTencentSampleRate       = 16000
	tencentChunkSamples            = 3200
)

type tencentASR struct {
	endpoint  url.URL
	secretID  string
	secretKey string
	params    url.Values
	timeout   time.Duration
}

func configString(config map[string]interface{}, key string) string {
	if config == nil {
		return ""
	}
	switch v := config[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case int:
		return strconv.Itoa(v)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return ""
	}
}

func configTimeout(config map[string]interface{}, key string, fallback time.Duration) time.Duration {
	if config == nil {
		return fallback
	}
	switch v := config[key].(type) {
	case int:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case int32:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case int64:
		if v > 0 {
			return time.Duration(v) * time.Second
		}
	case float32:
		if v > 0 {
			return time.Duration(float64(v) * float64(time.Second))
		}
	case float64:
		if v > 0 {
			return time.Duration(v * float64(time.Second))
		}
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil && parsed > 0 {
			return time.Duration(parsed * float64(time.Second))
		}
	}
	return fallback
}

func newTencentASR(config map[string]interface{}) (*tencentASR, error) {
	appID := configString(config, "appid")
	secretID := configString(config, "secret_id")
	secretKey := configString(config, "secret_key")
	if _, err := strconv.ParseUint(appID, 10, 64); err != nil || secretID == "" || secretKey == "" {
		return nil, errors.New("腾讯云 ASR 需要数字 AppID、SecretId 和 SecretKey")
	}
	params := url.Values{"voice_format": {"1"}}
	adapter := &tencentASR{
		endpoint:  url.URL{Scheme: "wss", Host: "asr.cloud.tencent.com", Path: "/asr/v2/" + appID},
		secretID:  secretID,
		secretKey: secretKey,
		params:    params,
		timeout:   configTimeout(config, "timeout", defaultTencentTimeout),
	}
	model := configString(config, "engine_model_type")
	if model == "" {
		model = defaultTencentModel
	}
	if strings.HasPrefix(model, "8k_") {
		return nil, errors.New("腾讯云 ASR 需要支持 16 kHz PCM 的模型")
	}
	params.Set("engine_model_type", model)
	return adapter, nil
}

func (a *tencentASR) signedURL(now time.Time, voiceID string) string {
	params := make(url.Values, len(a.params)+6)
	for key, values := range a.params {
		params[key] = values
	}
	params.Set("secretid", a.secretID)
	params.Set("timestamp", strconv.FormatInt(now.Unix(), 10))
	params.Set("expired", strconv.FormatInt(now.Add(time.Hour).Unix(), 10))
	params.Set("nonce", strconv.FormatInt(now.UnixNano()%1000000000+1, 10))
	params.Set("voice_id", voiceID)

	// 腾讯云 V2 规范要求签名原文按参数名字典序拼接原始值（不做 URL Encode），仅对 signature 做 URL Encode。
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var canonical strings.Builder
	canonical.WriteString(a.endpoint.Host)
	canonical.WriteString(a.endpoint.EscapedPath())
	canonical.WriteByte('?')
	first := true
	for _, key := range keys {
		for _, value := range params[key] {
			if !first {
				canonical.WriteByte('&')
			}
			first = false
			canonical.WriteString(key)
			canonical.WriteByte('=')
			canonical.WriteString(value)
		}
	}

	mac := hmac.New(sha1.New, []byte(a.secretKey))
	mac.Write([]byte(canonical.String()))
	params.Set("signature", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	endpoint := a.endpoint
	endpoint.RawQuery = params.Encode()
	return endpoint.String()
}

type tencentResponse struct {
	Code    *int   `json:"code"`
	Message string `json:"message"`
	Final   int    `json:"final"`
	Result  *struct {
		Text      string `json:"voice_text_str"`
		SliceType int    `json:"slice_type"`
	} `json:"result"`
}

func (a *tencentASR) Process(samples []float32) (string, error) {
	timeout := a.timeout
	if timeout <= 0 {
		timeout = defaultTencentTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	audio := make(chan []float32, 1)
	go func() {
		defer close(audio)
		if len(samples) == 0 {
			return
		}
		start := time.Now()
		sent := 0
		for sent < len(samples) {
			if sent > 0 {
				target := start.Add(time.Duration(sent) * time.Second / defaultTencentSampleRate)
				if delay := time.Until(target); delay > 0 {
					timer := time.NewTimer(delay)
					select {
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						return
					}
				}
			}
			end := min(sent+tencentChunkSamples, len(samples))
			select {
			case audio <- samples[sent:end]:
				sent = end
			case <-ctx.Done():
				return
			}
		}
	}()

	results, err := a.StreamingRecognize(ctx, audio)
	if err != nil {
		return "", err
	}
	for result := range results {
		if result.IsFinal {
			return result.Text, result.Error
		}
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("腾讯云 ASR 处理超时或已取消: %w", err)
	}
	return "", errors.New("腾讯云 ASR 未返回最终结果")
}

func (a *tencentASR) StreamingRecognize(ctx context.Context, audio <-chan []float32) (chan types.StreamingResult, error) {
	results := make(chan types.StreamingResult, 8)
	readTimeout := a.timeout
	if readTimeout <= 0 {
		readTimeout = defaultTencentTimeout
	}

	go func() {
		defer close(results)

		emit := func(emitCtx context.Context, text string, final bool, err error) bool {
			result := types.StreamingResult{
				Text:    text,
				IsFinal: final,
				Error:   err,
				AsrType: constants.AsrTypeTencent,
				Mode:    "streaming",
			}
			if final && err == nil && text == "" {
				result.EmptyReason = types.EmptyReasonProviderEmptyFinal
			}
			select {
			case results <- result:
				return true
			case <-emitCtx.Done():
				return false
			}
		}

		// 延迟建连：等待首帧有效音频后再建立 WebSocket 连接，避免静音期间触发服务端超时或空耗并发。
		var firstSamples []float32
		for len(firstSamples) == 0 {
			select {
			case <-ctx.Done():
				return
			case samples, ok := <-audio:
				if !ok {
					return
				}
				firstSamples = samples
			}
		}

		voiceID := uuid.NewString()
		log.Debugf(
			"[tencent-asr:%s] 收到首帧音频，开始建立连接: host=%s, path=%s, model=%s, first_samples=%d",
			voiceID,
			a.endpoint.Host,
			a.endpoint.EscapedPath(),
			a.params.Get("engine_model_type"),
			len(firstSamples),
		)

		dialCtx, cancelDial := context.WithTimeout(ctx, defaultTencentDialTimeout)
		conn, response, err := websocket.DefaultDialer.DialContext(dialCtx, a.signedURL(time.Now(), voiceID), nil)
		cancelDial()
		if err != nil {
			if ctx.Err() != nil {
				log.Debugf("[tencent-asr:%s] 建连被取消: %v", voiceID, ctx.Err())
				return
			}
			if response != nil {
				_ = response.Body.Close()
				dialErr := fmt.Errorf("腾讯云 ASR WebSocket 握手失败 (voice_id=%s): HTTP %d: %w", voiceID, response.StatusCode, err)
				log.Errorf("[tencent-asr:%s] %v", voiceID, dialErr)
				emit(ctx, "", true, dialErr)
				return
			}
			dialErr := fmt.Errorf("腾讯云 ASR WebSocket 连接失败 (voice_id=%s): %w", voiceID, err)
			log.Errorf("[tencent-asr:%s] %v", voiceID, dialErr)
			emit(ctx, "", true, dialErr)
			return
		}

		streamCtx, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(streamCtx, func() { _ = conn.Close() })
		defer func() {
			stop()
			cancel()
			_ = conn.Close()
		}()

		conn.SetReadLimit(1 << 20)
		_ = conn.SetReadDeadline(time.Now().Add(defaultTencentHandshakeTimeout))
		var ack tencentResponse
		if err := conn.ReadJSON(&ack); err != nil {
			if streamCtx.Err() != nil {
				return
			}
			ackErr := fmt.Errorf("腾讯云 ASR 未收到握手确认 (voice_id=%s): %w", voiceID, err)
			log.Errorf("[tencent-asr:%s] %v", voiceID, ackErr)
			emit(streamCtx, "", true, ackErr)
			return
		}
		if ack.Code == nil {
			ackErr := fmt.Errorf("腾讯云 ASR 握手确认缺少 code 字段 (voice_id=%s)", voiceID)
			log.Errorf("[tencent-asr:%s] %v", voiceID, ackErr)
			emit(streamCtx, "", true, ackErr)
			return
		}
		if *ack.Code != 0 {
			ackErr := fmt.Errorf("腾讯云 ASR 握手失败 (voice_id=%s, code=%d): %s", voiceID, *ack.Code, ack.Message)
			log.Errorf("[tencent-asr:%s] %v", voiceID, ackErr)
			emit(streamCtx, "", true, ackErr)
			return
		}
		log.Debugf("[tencent-asr:%s] WebSocket 握手成功", voiceID)

		writeErrCh := make(chan error, 1)
		go func() {
			if err := sendTencentAudio(streamCtx, conn, firstSamples, audio); err != nil {
				if streamCtx.Err() == nil {
					log.Errorf("[tencent-asr:%s] 发送音频失败: %v", voiceID, err)
					writeErrCh <- err
					_ = conn.Close()
				}
			}
		}()

		var stable strings.Builder
		var interim string
		for {
			_ = conn.SetReadDeadline(time.Now().Add(readTimeout))
			var message tencentResponse
			if err := conn.ReadJSON(&message); err != nil {
				if streamCtx.Err() != nil {
					return
				}
				select {
				case writeErr := <-writeErrCh:
					emit(streamCtx, "", true, fmt.Errorf("腾讯云 ASR 发送失败 (voice_id=%s): %w", voiceID, writeErr))
				default:
					readErr := fmt.Errorf("腾讯云 ASR 读取失败 (voice_id=%s): %w", voiceID, err)
					log.Errorf("[tencent-asr:%s] %v", voiceID, readErr)
					emit(streamCtx, "", true, readErr)
				}
				return
			}
			if message.Code != nil && *message.Code != 0 {
				apiErr := fmt.Errorf("腾讯云 ASR 返回错误 (voice_id=%s, code=%d): %s", voiceID, *message.Code, message.Message)
				log.Errorf("[tencent-asr:%s] %v", voiceID, apiErr)
				emit(streamCtx, "", true, apiErr)
				return
			}
			if message.Result != nil {
				interim = message.Result.Text
				if message.Result.SliceType == 2 {
					stable.WriteString(interim)
					interim = ""
				}
			}
			if message.Final == 1 {
				finalText := stable.String() + interim
				log.Debugf("[tencent-asr:%s] 收到最终结果: len=%d", voiceID, len([]rune(finalText)))
				emit(streamCtx, finalText, true, nil)
				return
			}
			if message.Result != nil {
				if current := stable.String() + interim; current != "" && !emit(streamCtx, current, false, nil) {
					return
				}
			}
		}
	}()

	return results, nil
}

func sendTencentAudio(ctx context.Context, conn *websocket.Conn, firstSamples []float32, audio <-chan []float32) error {
	writeChunks := func(samples []float32) error {
		for len(samples) > 0 {
			size := min(len(samples), tencentChunkSamples)
			pcm := make([]byte, size*2)
			util.Float32ToPCMBytes(samples[:size], pcm)
			_ = conn.SetWriteDeadline(time.Now().Add(defaultTencentWriteTimeout))
			if err := conn.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
				return err
			}
			samples = samples[size:]
		}
		return nil
	}

	if len(firstSamples) > 0 {
		if err := writeChunks(firstSamples); err != nil {
			return err
		}
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case samples, ok := <-audio:
			if !ok {
				_ = conn.SetWriteDeadline(time.Now().Add(defaultTencentWriteTimeout))
				return conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"end"}`))
			}
			if err := writeChunks(samples); err != nil {
				return err
			}
		}
	}
}

func (*tencentASR) Close() error    { return nil }
func (a *tencentASR) IsValid() bool { return a != nil }
