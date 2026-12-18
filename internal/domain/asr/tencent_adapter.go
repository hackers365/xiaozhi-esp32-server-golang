package asr

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/spf13/cast"

	"xiaozhi-esp32-server-golang/internal/domain/asr/types"
	"xiaozhi-esp32-server-golang/internal/util"
)

type tencentASR struct {
	endpoint  url.URL
	secretID  string
	secretKey string
	params    url.Values
}

func newTencentASR(config map[string]interface{}) (*tencentASR, error) {
	appID := strings.TrimSpace(cast.ToString(config["appid"]))
	secretID := strings.TrimSpace(cast.ToString(config["secret_id"]))
	secretKey := strings.TrimSpace(cast.ToString(config["secret_key"]))
	if _, err := strconv.ParseUint(appID, 10, 64); err != nil || secretID == "" || secretKey == "" {
		return nil, errors.New("腾讯云 ASR 需要数字 AppID、SecretId 和 SecretKey")
	}
	params := url.Values{"voice_format": {"1"}}
	adapter := &tencentASR{
		endpoint: url.URL{Scheme: "wss", Host: "asr.cloud.tencent.com", Path: "/asr/v2/" + appID},
		secretID: secretID, secretKey: secretKey, params: params,
	}
	model := strings.TrimSpace(cast.ToString(config["engine_model_type"]))
	if model == "" {
		model = "16k_zh"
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
	mac := hmac.New(sha1.New, []byte(a.secretKey))
	mac.Write([]byte(a.endpoint.Host + a.endpoint.EscapedPath() + "?" + params.Encode()))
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
	audio := make(chan []float32, 1)
	audio <- samples
	close(audio)
	results, err := a.StreamingRecognize(context.Background(), audio)
	if err != nil {
		return "", err
	}
	for result := range results {
		if result.IsFinal {
			return result.Text, result.Error
		}
	}
	return "", errors.New("腾讯云 ASR 未返回最终结果")
}

func (a *tencentASR) StreamingRecognize(ctx context.Context, audio <-chan []float32) (chan types.StreamingResult, error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, 10*time.Second)
	defer cancelDial()
	conn, response, err := websocket.DefaultDialer.DialContext(dialCtx, a.signedURL(time.Now(), uuid.NewString()), nil)
	if err != nil {
		if response != nil {
			response.Body.Close()
			return nil, fmt.Errorf("腾讯云 ASR WebSocket 握手失败: HTTP %d", response.StatusCode)
		}
		return nil, errors.New("腾讯云 ASR WebSocket 连接失败")
	}
	streamCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(streamCtx, func() { conn.Close() })
	cleanup := func() { stop(); cancel(); conn.Close() }
	conn.SetReadLimit(1 << 20)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var ack tencentResponse
	if err := conn.ReadJSON(&ack); err != nil || ack.Code == nil || *ack.Code != 0 {
		cleanup()
		if ack.Code != nil {
			return nil, fmt.Errorf("腾讯云 ASR 握手失败 (%d): %s", *ack.Code, ack.Message)
		}
		return nil, errors.New("腾讯云 ASR 未收到握手确认")
	}
	results := make(chan types.StreamingResult, 8)
	go func() {
		if err := sendTencentAudio(streamCtx, conn, audio); err != nil {
			conn.Close()
		}
	}()
	go func() {
		defer close(results)
		defer cleanup()
		var stable strings.Builder
		var interim string
		emit := func(text string, final bool, err error) bool {
			result := types.StreamingResult{Text: text, IsFinal: final, Error: err, AsrType: "tencent", Mode: "streaming"}
			if final && err == nil && text == "" {
				result.EmptyReason = types.EmptyReasonProviderEmptyFinal
			}
			select {
			case results <- result:
				return true
			case <-streamCtx.Done():
				return false
			}
		}
		for {
			conn.SetReadDeadline(time.Now().Add(30 * time.Second))
			var message tencentResponse
			if err := conn.ReadJSON(&message); err != nil {
				if streamCtx.Err() == nil {
					emit("", true, fmt.Errorf("腾讯云 ASR 读取失败: %w", err))
				}
				return
			}
			if message.Code != nil && *message.Code != 0 {
				emit("", true, fmt.Errorf("腾讯云 ASR 返回错误 (%d): %s", *message.Code, message.Message))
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
				emit(stable.String()+interim, true, nil)
				return
			}
			if message.Result != nil && interim+stable.String() != "" && !emit(stable.String()+interim, false, nil) {
				return
			}
		}
	}()
	return results, nil
}

func sendTencentAudio(ctx context.Context, conn *websocket.Conn, audio <-chan []float32) error {
	const chunkSamples = 3200
	var next time.Time
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case samples, ok := <-audio:
			if !ok {
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				return conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"end"}`))
			}
			for len(samples) > 0 {
				size := min(len(samples), chunkSamples)
				if delay := time.Until(next); delay > 0 {
					timer := time.NewTimer(delay)
					select {
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						return ctx.Err()
					}
				}
				pcm := make([]byte, size*2)
				util.Float32ToPCMBytes(samples[:size], pcm)
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				next = time.Now().Add(time.Duration(size) * time.Second / 16000)
				if err := conn.WriteMessage(websocket.BinaryMessage, pcm); err != nil {
					return err
				}
				samples = samples[size:]
			}
		}
	}
}

func (*tencentASR) Close() error    { return nil }
func (a *tencentASR) IsValid() bool { return a != nil }
