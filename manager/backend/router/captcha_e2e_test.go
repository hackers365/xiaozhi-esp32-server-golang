package router

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"xiaozhi/manager/backend/config"
	"xiaozhi/manager/backend/database"
	"xiaozhi/manager/backend/middleware"
	"xiaozhi/manager/backend/models"

	"github.com/gin-gonic/gin"
)

func solvePrompt(t *testing.T, prompt string) string {
	t.Helper()
	fields := strings.Fields(prompt)
	if len(fields) != 5 || fields[3] != "=" || fields[4] != "?" {
		t.Fatalf("unexpected captcha prompt format: %q", prompt)
	}
	left, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatalf("parse left operand %q: %v", fields[0], err)
	}
	right, err := strconv.Atoi(fields[2])
	if err != nil {
		t.Fatalf("parse right operand %q: %v", fields[2], err)
	}
	switch fields[1] {
	case "+":
		return strconv.Itoa(left + right)
	case "-":
		return strconv.Itoa(left - right)
	default:
		t.Fatalf("unexpected operator %q in prompt %q", fields[1], prompt)
		return ""
	}
}

func TestCaptchaAndPersistentJWTSecretEndToEnd(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("JWT_SECRET", "")

	workDir := t.TempDir()
	configPath := filepath.Join(workDir, "config.json")
	dbPath := filepath.Join(workDir, "xiaozhi.db")
	rawConfig := map[string]any{
		"server": map[string]any{"port": "8080", "mode": "test"},
		"database": map[string]any{
			"type":   "sqlite",
			"sqlite": map[string]any{"file_path": dbPath},
		},
		"jwt": map[string]any{"secret": "", "expire_hour": 24},
		"storage": map[string]any{
			"speaker_audio_path": filepath.Join(workDir, "speakers"),
			"max_file_size":      10485760,
		},
		"history": map[string]any{
			"enabled":         true,
			"audio_base_path": filepath.Join(workDir, "chat_audio"),
			"max_file_size":   10485760,
		},
	}
	configBytes, err := json.Marshal(rawConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, configBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 首次启动：空 jwt.secret 自动生成并持久化同级 jwt_secret.key
	cfg := config.LoadWithPath(configPath)
	secret1, err := config.ResolveOrCreateJWTSecret(configPath, cfg.JWT.Secret)
	if err != nil {
		t.Fatalf("ResolveOrCreateJWTSecret failed: %v", err)
	}
	if err := middleware.ConfigureJWT(secret1, cfg.JWT.ExpireHour); err != nil {
		t.Fatalf("ConfigureJWT failed: %v", err)
	}

	db := database.Init(cfg.Database)
	if db == nil {
		t.Fatal("database.Init returned nil")
	}
	t.Cleanup(func() { database.Close(db) })

	r := Setup(db, cfg)

	// 2. 初始化管理员账号
	initBody, _ := json.Marshal(map[string]string{
		"admin_username": "admin",
		"admin_password": "password123",
		"admin_email":    "admin@example.com",
	})
	initRec := httptest.NewRecorder()
	initReq := httptest.NewRequest(http.MethodPost, "/api/setup/initialize", bytes.NewReader(initBody))
	initReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(initRec, initReq)
	if initRec.Code != http.StatusOK {
		t.Fatalf("setup initialize status = %d, body = %s", initRec.Code, initRec.Body.String())
	}

	// 3. 查询验证码开关与题目
	statusRec := httptest.NewRecorder()
	r.ServeHTTP(statusRec, httptest.NewRequest(http.MethodGet, "/api/captcha/status", nil))
	if statusRec.Code != http.StatusOK {
		t.Fatalf("captcha status = %d, body = %s", statusRec.Code, statusRec.Body.String())
	}
	var statusResp struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &statusResp); err != nil || !statusResp.Enabled {
		t.Fatalf("unexpected captcha status response: %s (err=%v)", statusRec.Body.String(), err)
	}

	challengeRec := httptest.NewRecorder()
	r.ServeHTTP(challengeRec, httptest.NewRequest(http.MethodGet, "/api/captcha/challenge", nil))
	if challengeRec.Code != http.StatusOK {
		t.Fatalf("captcha challenge status = %d, body = %s", challengeRec.Code, challengeRec.Body.String())
	}
	var challengeResp struct {
		CaptchaID string `json:"captchaId"`
		Prompt    string `json:"prompt"`
	}
	if err := json.Unmarshal(challengeRec.Body.Bytes(), &challengeResp); err != nil {
		t.Fatalf("unmarshal captcha challenge failed: %v", err)
	}
	if challengeResp.CaptchaID == "" || challengeResp.Prompt == "" {
		t.Fatalf("empty captcha challenge fields: %+v", challengeResp)
	}

	// 4. 答题登录获取 JWT
	answer := solvePrompt(t, challengeResp.Prompt)
	loginBody, _ := json.Marshal(map[string]string{
		"username":      "admin",
		"password":      "password123",
		"captchaId":     challengeResp.CaptchaID,
		"captchaAnswer": answer,
	})
	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil || loginResp.Token == "" {
		t.Fatalf("unexpected login response: %s (err=%v)", loginRec.Body.String(), err)
	}

	// 5. 模拟进程重启：重新加载配置和 jwt_secret.key，原 JWT 依然有效且密钥未写入数据库或 config.json
	cfgRestart := config.LoadWithPath(configPath)
	if cfgRestart.JWT.Secret != "" {
		t.Fatalf("expected config.json jwt.secret to remain empty, got %q", cfgRestart.JWT.Secret)
	}
	secret2, err := config.ResolveOrCreateJWTSecret(configPath, cfgRestart.JWT.Secret)
	if err != nil {
		t.Fatalf("restart ResolveOrCreateJWTSecret failed: %v", err)
	}
	if secret2 != secret1 {
		t.Fatalf("restart loaded different secret: %q vs %q", secret2, secret1)
	}
	if err := middleware.ConfigureJWT(secret2, cfgRestart.JWT.ExpireHour); err != nil {
		t.Fatalf("restart ConfigureJWT failed: %v", err)
	}

	profileRec := httptest.NewRecorder()
	profileReq := httptest.NewRequest(http.MethodGet, "/api/profile", nil)
	profileReq.Header.Set("Authorization", "Bearer "+loginResp.Token)
	r.ServeHTTP(profileRec, profileReq)
	if profileRec.Code != http.StatusOK {
		t.Fatalf("profile after restart status = %d, body = %s", profileRec.Code, profileRec.Body.String())
	}

	// 确认密钥未写入数据库 configs 表
	var cfgCount int64
	if err := db.Model(&models.Config{}).Where("json_data LIKE ?", "%"+secret1+"%").Count(&cfgCount).Error; err != nil {
		t.Fatalf("query configs table: %v", err)
	}
	if cfgCount != 0 {
		t.Fatalf("JWT secret must not be stored in database, found %d matching rows", cfgCount)
	}
}
