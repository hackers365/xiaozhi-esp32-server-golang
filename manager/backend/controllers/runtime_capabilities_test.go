package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRuntimeCapabilitiesFollowConnectedAudioServers(t *testing.T) {
	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})
	if ctrl.RuntimeCapabilities("").LocalVAD {
		t.Fatal("CGO-free server advertised local VAD")
	}
	ctrl.clientsMap.Set("native", &WebSocketClient{cgoEnabled: true})
	if ctrl.RuntimeCapabilities("").LocalVAD {
		t.Fatal("mixed servers advertised local VAD")
	}
	ctrl.clientsMap.Remove("pure")
	if !ctrl.RuntimeCapabilities("").LocalVAD {
		t.Fatal("CGO server did not advertise VAD")
	}
}

func TestRemoteSpeakerAvailableWithoutCGO(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"components":{"speaker":{"groups":1}}}`))
	}))
	defer service.Close()
	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})
	if !ctrl.RuntimeCapabilities(service.URL).Speaker {
		t.Fatal("remote speaker should remain available")
	}
}

func TestCapabilityGuardPreservesCloudVADAndRequestBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})
	r := gin.New()
	r.Use(ctrl.GuardRuntimeCapabilities(""))
	r.POST("/api/admin/vad-configs", func(c *gin.Context) { c.Status(200) })
	r.POST("/api/admin/asr-configs", func(c *gin.Context) {
		var body map[string]interface{}
		if c.ShouldBindJSON(&body) != nil {
			c.Status(500)
			return
		}
		c.JSON(200, body)
	})
	r.PUT("/api/admin/chat-settings", func(c *gin.Context) { c.Status(200) })
	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/admin/vad-configs", `{"provider":"ten_vad"}`, 400},
		{"POST", "/api/admin/asr-configs", `{"provider":"aliyun_qwen3","auto_end":true}`, 200},
		{"PUT", "/api/admin/chat-settings", `{"chat":{"realtime_mode":1}}`, 400},
		{"PUT", "/api/admin/chat-settings", `{"chat":{"realtime_mode":4}}`, 200},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
	}
}
