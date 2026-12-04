package controllers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"xiaozhi/manager/backend/models"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupChatHistoryTestController(t *testing.T) (*ChatHistoryController, models.Device) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&models.User{}, &models.Agent{}, &models.Device{}, &models.ChatMessage{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	user := models.User{
		Username: "hist-user",
		Email:    "hist@example.test",
		Password: "secret",
		Role:     "user",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	device := models.Device{
		UserID:     user.ID,
		DeviceName: "dev-parallel-tools",
		DeviceCode: "code-parallel-tools",
		AgentID:    101,
	}
	if err := db.Create(&device).Error; err != nil {
		t.Fatalf("create device: %v", err)
	}

	ctrl := &ChatHistoryController{
		DB:            db,
		AudioBasePath: t.TempDir(),
		MaxFileSize:   10 * 1024 * 1024,
	}
	return ctrl, device
}

func performSaveMessage(t *testing.T, ctrl *ChatHistoryController, payload map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/internal/history/messages", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	ctrl.SaveMessage(c)
	return w
}

func TestSaveMessageAllowsToolCallsAssistantWithEmptyContentAndEmptyToolOutput(t *testing.T) {
	ctrl, device := setupChatHistoryTestController(t)

	// 1. 保存 user 消息
	if w := performSaveMessage(t, ctrl, map[string]any{
		"message_id": "msg-user-1",
		"device_id":  device.DeviceName,
		"agent_id":   "101",
		"session_id": "sess-1",
		"role":       "user",
		"content":    "同时查询北京、上海天气并执行静音工具",
	}); w.Code != http.StatusCreated {
		t.Fatalf("save user message status = %d, body = %s", w.Code, w.Body.String())
	}

	// 2. 保存无文本但带并发 tool_calls_json 的 assistant 消息（最常见并发工具调用形态）
	toolCallsJSON := `[{"id":"call_1","type":"function","function":{"name":"weather","arguments":"{\"city\":\"北京\"}"}},{"id":"call_2","type":"function","function":{"name":"weather","arguments":"{\"city\":\"上海\"}"}},{"id":"call_3","type":"function","function":{"name":"mute","arguments":"{}"}}]`
	if w := performSaveMessage(t, ctrl, map[string]any{
		"message_id":      "msg-asst-tools-1",
		"device_id":       device.DeviceName,
		"agent_id":        "101",
		"session_id":      "sess-1",
		"role":            "assistant",
		"content":         "",
		"tool_calls_json": toolCallsJSON,
	}); w.Code != http.StatusCreated {
		t.Fatalf("save tool-only assistant message status = %d, want 201, body = %s", w.Code, w.Body.String())
	}

	// 3. 保存 3 条对应 tool 响应（其中第 3 条 content 为空字符串）
	for _, tc := range []struct {
		msgID   string
		callID  string
		content string
	}{
		{"msg-tool-1", "call_1", "北京晴"},
		{"msg-tool-2", "call_2", "上海多云"},
		{"msg-tool-3", "call_3", ""},
	} {
		if w := performSaveMessage(t, ctrl, map[string]any{
			"message_id":   tc.msgID,
			"device_id":    device.DeviceName,
			"agent_id":     "101",
			"session_id":   "sess-1",
			"role":         "tool",
			"content":      tc.content,
			"tool_call_id": tc.callID,
		}); w.Code != http.StatusCreated {
			t.Fatalf("save tool message %s status = %d, want 201, body = %s", tc.msgID, w.Code, w.Body.String())
		}
	}

	// 4. 验证 GetMessagesForInit 按顺序完整返回 user -> assistant(3 tool_calls) -> 3 tool
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/internal/history/messages?device_id="+device.DeviceName+"&agent_id=101&session_id=sess-1&limit=20", nil)
	ctrl.GetMessagesForInit(c)
	if w.Code != http.StatusOK {
		t.Fatalf("GetMessagesForInit status = %d, body = %s", w.Code, w.Body.String())
	}

	var resp struct {
		Messages []struct {
			MessageID  string `json:"message_id"`
			Role       string `json:"role"`
			Content    string `json:"content"`
			ToolCallID string `json:"tool_call_id"`
			ToolCalls  []any  `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal GetMessagesForInit response: %v", err)
	}
	if len(resp.Messages) != 5 {
		t.Fatalf("expected 5 persisted messages, got %d (%+v)", len(resp.Messages), resp.Messages)
	}
	if resp.Messages[1].Role != "assistant" || len(resp.Messages[1].ToolCalls) != 3 {
		t.Fatalf("expected persisted assistant with 3 tool_calls at index 1, got %+v", resp.Messages[1])
	}
	if resp.Messages[4].Role != "tool" || resp.Messages[4].ToolCallID != "call_3" || resp.Messages[4].Content != "" {
		t.Fatalf("expected empty-content tool message at index 4, got %+v", resp.Messages[4])
	}
}

func TestSaveMessageRejectsEmptyNonToolMessages(t *testing.T) {
	ctrl, device := setupChatHistoryTestController(t)

	// 空 user 消息仍应拒绝
	if w := performSaveMessage(t, ctrl, map[string]any{
		"message_id": "msg-empty-user",
		"device_id":  device.DeviceName,
		"agent_id":   "101",
		"role":       "user",
		"content":    "",
	}); w.Code != http.StatusBadRequest {
		t.Fatalf("empty user message status = %d, want 400", w.Code)
	}

	// 既无文本又无有效 tool_calls_json 的空 assistant 消息仍应拒绝
	for _, invalidToolCalls := range []any{nil, "", "[]", "   "} {
		payload := map[string]any{
			"message_id": "msg-empty-asst",
			"device_id":  device.DeviceName,
			"agent_id":   "101",
			"role":       "assistant",
			"content":    "",
		}
		if invalidToolCalls != nil {
			payload["tool_calls_json"] = invalidToolCalls
		}
		if w := performSaveMessage(t, ctrl, payload); w.Code != http.StatusBadRequest {
			t.Fatalf("empty assistant message (tool_calls_json=%v) status = %d, want 400", invalidToolCalls, w.Code)
		}
	}
}
