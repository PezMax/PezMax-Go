//go:build integration

// Package integration 在真实 PostgreSQL/Redis 上跑端到端链路。
//
// 覆盖：
//   - POST /api/auth/login 拿 accessToken；
//   - GET /api/user/info：带 token 返回正确身份，不带/错误 token 返回 401；
//   - GET /datum/file/tree：返回的树里包含 CI 预置的已过审文件节点。
//
// 运行方式：
//
//	PEZMAX_IT_BASE_URL=http://127.0.0.1:9033 \
//	PEZMAX_IT_USER=admin PEZMAX_IT_PASS=admin \
//	go test -tags=integration ./internal/integration/... -count=1 -v
package integration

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
)

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func TestLoginThenAuthenticatedInfoAndTree(t *testing.T) {
	base := requireEnv(t, "PEZMAX_IT_BASE_URL")
	user := envOr("PEZMAX_IT_USER", "admin")
	pass := envOr("PEZMAX_IT_PASS", "admin")
	seededFile := envOr("PEZMAX_IT_FILE_NAME", "ci-tree-probe.pdf")

	token := login(t, base, user, pass)
	if token == "" {
		t.Fatal("login returned an empty token")
	}

	// 不带 token：必须拒绝。
	status, body := doHTTP(t, http.MethodGet, base+"/api/user/info", "", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("no-token /api/user/info: status=%d body=%s, want 401", status, truncate(body))
	}

	// 错误 token：必须拒绝。
	status, body = doHTTP(t, http.MethodGet, base+"/api/user/info", "", "not-a-valid-token")
	if status != http.StatusUnauthorized {
		t.Fatalf("bad-token /api/user/info: status=%d body=%s, want 401", status, truncate(body))
	}

	// 正确 token：返回当前管理员身份。
	status, body = doHTTP(t, http.MethodGet, base+"/api/user/info", "", token)
	if status != http.StatusOK {
		t.Fatalf("valid-token /api/user/info: status=%d body=%s", status, truncate(body))
	}
	var info envelope
	if err := json.Unmarshal(body, &info); err != nil {
		t.Fatalf("decode user info: %v; body=%s", err, truncate(body))
	}
	if info.Code != 0 {
		t.Fatalf("user info code=%d message=%q body=%s", info.Code, info.Message, truncate(body))
	}
	var identity struct {
		Username string `json:"username"`
		UserID   int64  `json:"userId"`
	}
	if err := json.Unmarshal(info.Data, &identity); err != nil {
		t.Fatalf("decode user info data: %v; data=%s", err, truncate(info.Data))
	}
	if identity.Username != "wrong-admin" {
		t.Fatalf("user info username=%q, want %q", identity.Username, "wrong-admin")
	}
	if identity.UserID <= 0 {
		t.Fatalf("user info userId=%d, want positive", identity.UserID)
	}

	// 文件树：断言 CI 预置的已过审文件真的出现在树里。
	status, body = doHTTP(t, http.MethodGet, base+"/datum/file/tree", "", token)
	if status != http.StatusOK {
		t.Fatalf("file tree: status=%d body=%s", status, truncate(body))
	}
	var tree envelope
	if err := json.Unmarshal(body, &tree); err != nil {
		t.Fatalf("decode tree: %v; body=%s", err, truncate(body))
	}
	if tree.Code != 0 {
		t.Fatalf("tree code=%d message=%q body=%s", tree.Code, tree.Message, truncate(body))
	}
	var nodes interface{}
	if err := json.Unmarshal(tree.Data, &nodes); err != nil {
		t.Fatalf("decode tree data: %v; data=%s", err, truncate(tree.Data))
	}
	if !containsLabel(nodes, seededFile) {
		t.Fatalf("tree does not contain seeded file %q; body=%s", seededFile, truncate(body))
	}
	t.Logf("auth ok (no-token=401, bad-token=401, valid=%s); tree contains %q", identity.Username, seededFile)
}

func login(t *testing.T, base, user, pass string) string {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	status, body := doHTTP(t, http.MethodPost, base+"/api/auth/login", string(payload), "")
	if status != http.StatusOK {
		t.Fatalf("login: status=%d body=%s", status, truncate(body))
	}
	var resp envelope
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode login: %v; body=%s", err, truncate(body))
	}
	if resp.Code != 0 {
		t.Fatalf("login code=%d message=%q body=%s", resp.Code, resp.Message, truncate(body))
	}
	var data struct {
		AccessToken string `json:"accessToken"`
		Token       string `json:"token"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("decode login data: %v; data=%s", err, truncate(resp.Data))
	}
	if data.AccessToken != "" {
		return data.AccessToken
	}
	return data.Token
}

func doHTTP(t *testing.T, method, url, body, token string) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = bytes.NewBufferString(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s %s: %v", method, url, err)
	}
	return resp.StatusCode, raw
}

// containsLabel walks the nested file tree looking for a node with the given label.
func containsLabel(node interface{}, want string) bool {
	switch value := node.(type) {
	case []interface{}:
		for _, child := range value {
			if containsLabel(child, want) {
				return true
			}
		}
	case map[string]interface{}:
		if label, ok := value["label"].(string); ok && label == want {
			return true
		}
		if children, ok := value["children"]; ok {
			return containsLabel(children, want)
		}
	}
	return false
}

func requireEnv(t *testing.T, key string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		t.Fatalf("%s is required; run scripts/it.sh or the CI integration job", key)
	}
	return strings.TrimRight(value, "/")
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func truncate(raw []byte) string {
	const limit = 512
	if len(raw) <= limit {
		return string(raw)
	}
	return fmt.Sprintf("%s...(%d bytes)", raw[:limit], len(raw))
}
