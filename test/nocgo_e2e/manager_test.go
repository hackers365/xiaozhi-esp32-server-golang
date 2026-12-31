//go:build e2e

package nocgo_e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

const managerJWTSecret = "fixture-only-manager-jwt-secret-32-bytes"

func TestNoCGOEmbeddedManager(t *testing.T) {
	f := newCloudFixture(t)
	port := freeTCPPort(t)
	startServer(t, f, serverOptions{managerPort: port})
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	claims := jwt.MapClaims{"user_id": 1, "username": "fixture-admin", "role": "admin", "exp": time.Now().Add(time.Hour).Unix()}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(managerJWTSecret))
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, auth string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, base+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, data
	}
	status, _ := request("GET", "/api/runtime/capabilities", "", "")
	if status != 401 {
		t.Fatalf("unauthenticated capabilities returned %d", status)
	}
	status, data := request("GET", "/api/runtime/capabilities", "", token)
	var caps struct {
		Data struct {
			LocalVAD bool `json:"local_vad"`
			Speaker  bool `json:"speaker"`
		} `json:"data"`
	}
	if status != 200 || json.Unmarshal(data, &caps) != nil || !bytes.Contains(data, []byte("local_vad")) || caps.Data.LocalVAD || caps.Data.Speaker {
		t.Fatalf("capabilities: %d %s", status, data)
	}
	for _, path := range []string{"/api/admin/vad-configs", "/api/admin/speaker-configs"} {
		status, data = request("POST", path, `{"name":"blocked","provider":"ten_vad","json_data":"{}"}`, token)
		if status != 400 {
			t.Fatalf("unsupported capability %s: %d %s", path, status, data)
		}
	}
	// A cloud ASR remains editable. Reading it back exercises the pure-Go
	// SQLite driver and migrations inside the production process.
	status, data = request("POST", "/api/admin/asr-configs", `{"name":"fixture-cloud","provider":"aliyun_qwen3","json_data":"{\"auto_end\":true,\"api_key\":\"fixture\"}"}`, token)
	if status != 200 && status != 201 {
		t.Fatalf("create cloud ASR: %d %s", status, data)
	}
	status, data = request("GET", "/api/admin/asr-configs", "", token)
	if status != 200 || !bytes.Contains(data, []byte("fixture-cloud")) {
		t.Fatalf("read cloud ASR: %d %s", status, data)
	}
	if os.Getenv("NOCGO_E2E_SERVER") != "" {
		status, data = request("GET", "/", "", "")
		if status != 200 || !strings.Contains(string(data), "<html") {
			t.Fatalf("packaged console: %d %s", status, data)
		}
	}
	t.Log("real embedded Manager: JWT guard, capability API, VAD/speaker write guard and SQLite cloud ASR create/read passed")
}
