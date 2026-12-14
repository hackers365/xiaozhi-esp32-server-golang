package controllers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"xiaozhi/manager/backend/models"

	"github.com/gin-gonic/gin"
	"xiaozhi/manager/backend/services/runtimecapabilities"
)

const speakerHealthCacheTTL = 3 * time.Second

type speakerHealthCache struct {
	mu  sync.Mutex
	url string
	at  time.Time
	ok  bool
}

type RuntimeCapabilities struct {
	LocalVAD bool `json:"local_vad"`
	Speaker  bool `json:"speaker"`
}

func (ctrl *WebSocketController) localVADAvailable() bool {
	available, known := runtimecapabilities.Embedded()
	for item := range ctrl.clientsMap.IterBuffered() {
		// Capabilities belong to this authenticated connection and expire with it.
		if !known {
			available, known = item.Val.cgoEnabled, true
		} else {
			available = available && item.Val.cgoEnabled
		}
	}
	return known && available
}

func (ctrl *WebSocketController) speakerAvailable(speakerURL string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(speakerURL), "/")
	if trimmed == "" {
		return false
	}

	ctrl.speakerHealth.mu.Lock()
	if ctrl.speakerHealth.url == trimmed && time.Since(ctrl.speakerHealth.at) < speakerHealthCacheTTL {
		ok := ctrl.speakerHealth.ok
		ctrl.speakerHealth.mu.Unlock()
		return ok
	}
	ctrl.speakerHealth.mu.Unlock()

	speaker := false
	client := http.Client{Timeout: 500 * time.Millisecond}
	if res, err := client.Get(trimmed + "/health"); err == nil {
		defer res.Body.Close()
		var health struct {
			Components struct{ Speaker *struct{ Status string } }
		}
		speaker = res.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&health) == nil && health.Components.Speaker != nil && health.Components.Speaker.Status != "disabled"
	}

	ctrl.speakerHealth.mu.Lock()
	ctrl.speakerHealth.url = trimmed
	ctrl.speakerHealth.at = time.Now()
	ctrl.speakerHealth.ok = speaker
	ctrl.speakerHealth.mu.Unlock()
	return speaker
}

func (ctrl *WebSocketController) RuntimeCapabilities(speakerURL string) RuntimeCapabilities {
	return RuntimeCapabilities{
		LocalVAD: ctrl.localVADAvailable(),
		Speaker:  ctrl.speakerAvailable(speakerURL),
	}
}

func parseRealtimeMode(v interface{}) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func extractChatRealtimeMode(kind string, data map[string]interface{}) (int, bool) {
	if chat, ok := data["chat"].(map[string]interface{}); ok {
		if mode, ok := parseRealtimeMode(chat["realtime_mode"]); ok {
			return mode, true
		}
	}
	if kind == "chat" {
		if raw, ok := data["json_data"].(string); ok && strings.TrimSpace(raw) != "" {
			var chat map[string]interface{}
			if json.Unmarshal([]byte(raw), &chat) == nil {
				if mode, ok := parseRealtimeMode(chat["realtime_mode"]); ok {
					return mode, true
				}
			}
		}
	}
	return 0, false
}

func (ctrl *WebSocketController) validateImportConfigCapabilities(importConfig map[string]interface{}, speakerURL string) error {
	local := ctrl.localVADAvailable()
	if !local {
		if vad, exists := importConfig["vad"]; exists && vad != nil {
			return fmt.Errorf("local VAD requires cgo_enable=1")
		}
	}
	mode, hasMode := extractChatRealtimeMode("", importConfig)
	if !local && hasMode && mode == 1 {
		return fmt.Errorf("local VAD interrupt requires cgo_enable=1")
	}
	needsSpeaker := false
	if voiceIdentify, exists := importConfig["voice_identify"]; exists && voiceIdentify != nil {
		needsSpeaker = true
	}
	if hasMode && mode == 3 {
		needsSpeaker = true
	}
	if needsSpeaker && !ctrl.speakerAvailable(speakerURL) {
		return fmt.Errorf("speaker service is unavailable")
	}
	return nil
}

// GuardRuntimeCapabilities also protects callers that bypass the console.
func (ctrl *WebSocketController) GuardRuntimeCapabilities(speakerURL string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodDelete {
			c.Next()
			return
		}
		path := c.FullPath()
		if strings.Contains(path, "speaker") {
			if !ctrl.RuntimeCapabilities(speakerURL).Speaker {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "speaker service is unavailable"})
				return
			}
			c.Next()
			return
		}
		if !strings.Contains(path, "config") && !strings.Contains(path, "chat-settings") && !strings.Contains(path, "agents") && !strings.Contains(path, "speaker") {
			c.Next()
			return
		}
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		var data map[string]interface{}
		if len(body) > 0 && json.Unmarshal(body, &data) != nil {
			c.Next()
			return
		}
		local := ctrl.localVADAvailable()
		kind, _ := data["type"].(string)
		if strings.Contains(path, "/configs/:id") && ctrl.DB != nil {
			var config models.Config
			if ctrl.DB.Select("type").Where("id = ?", c.Param("id")).First(&config).Error == nil {
				kind = config.Type
			}
		}
		if !local {
			err = validateLocalVADRequest(path, kind, data)
		}
		needsSpeaker := strings.Contains(path, "speaker") || kind == "voice_identify"
		if mode, ok := data["speaker_chat_mode"].(string); ok && mode != "" && mode != "off" {
			needsSpeaker = true
		}
		if mode, ok := extractChatRealtimeMode(kind, data); ok && mode == 3 {
			needsSpeaker = true
		}
		if err == nil && needsSpeaker && !ctrl.RuntimeCapabilities(speakerURL).Speaker {
			err = fmt.Errorf("speaker service is unavailable")
		}
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.Next()
	}
}

func validateLocalVADRequest(path, kind string, data map[string]interface{}) error {
	if strings.Contains(path, "vad-configs") || kind == "vad" {
		return fmt.Errorf("local VAD requires cgo_enable=1")
	}
	if types, ok := data["types"].([]interface{}); ok {
		for _, typ := range types {
			if typ == "vad" {
				return fmt.Errorf("local VAD requires cgo_enable=1")
			}
		}
	}
	if mode, ok := extractChatRealtimeMode(kind, data); ok && mode == 1 {
		return fmt.Errorf("local VAD interrupt requires cgo_enable=1")
	}
	return nil
}
