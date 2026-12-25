package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

func TestCapabilityGuardChecksGenericChatConfigAndOpenAPIAgents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})
	r := gin.New()
	r.Use(ctrl.GuardRuntimeCapabilities(""))
	r.POST("/api/admin/configs", func(c *gin.Context) { c.Status(200) })
	r.POST("/api/open/v1/agents", func(c *gin.Context) { c.Status(200) })

	for _, tc := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/api/admin/configs", `{"type":"chat","json_data":"{\"realtime_mode\":1}"}`, 400},
		{"POST", "/api/admin/configs", `{"type":"chat","json_data":"{\"realtime_mode\":3}"}`, 400},
		{"POST", "/api/admin/configs", `{"type":"chat","json_data":"{\"realtime_mode\":4}"}`, 200},
		{"POST", "/api/open/v1/agents", `{"name":"a","speaker_chat_mode":"identified_only"}`, 400},
		{"POST", "/api/open/v1/agents", `{"name":"a","speaker_chat_mode":"off"}`, 200},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s %s: got %d want %d (%s)", tc.path, tc.body, w.Code, tc.status, w.Body.String())
		}
	}
}

func TestValidateImportConfigCapabilities(t *testing.T) {
	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})

	for _, tc := range []struct {
		name    string
		cfg     map[string]interface{}
		wantErr bool
	}{
		{"vad_blocked", map[string]interface{}{"vad": map[string]interface{}{"provider": "ten_vad"}}, true},
		{"voice_identify_blocked", map[string]interface{}{"voice_identify": map[string]interface{}{"provider": "asr_server"}}, true},
		{"chat_mode_1_blocked", map[string]interface{}{"chat": map[string]interface{}{"realtime_mode": 1}}, true},
		{"chat_mode_3_blocked", map[string]interface{}{"chat": map[string]interface{}{"realtime_mode": 3}}, true},
		{"chat_mode_4_allowed", map[string]interface{}{"chat": map[string]interface{}{"realtime_mode": 4}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ctrl.validateImportConfigCapabilities(tc.cfg, "")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestRuntimeCapabilitiesCachesSpeakerHealth(t *testing.T) {
	var hits atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"components":{"speaker":{"groups":1}}}`))
	}))
	defer service.Close()

	ctrl := NewWebSocketController(nil, "")
	ctrl.clientsMap.Set("pure", &WebSocketClient{cgoEnabled: false})
	if !ctrl.RuntimeCapabilities(service.URL).Speaker {
		t.Fatal("expected speaker available on first probe")
	}
	if !ctrl.RuntimeCapabilities(service.URL).Speaker {
		t.Fatal("expected speaker available on cached probe")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("health hits=%d, want 1 (cached)", got)
	}
}
