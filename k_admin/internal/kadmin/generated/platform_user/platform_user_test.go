package platform_user

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/GoAdminGroup/go-admin/internal/kadmin/platform/avatar"
	"github.com/GoAdminGroup/go-admin/modules/db"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

type fakePlatformUserRow struct {
	UserID     int64
	UserName   string
	Password   string
	Avatar     string
	Count      int64
	Status     string
	CreatBy    string
	CreateTime string
	UpdateBy   string
	UpdateTime string
	Remark     string
}

type fakePlatformUserConn struct {
	db.Connection
	nextID int64
	rows   map[int64]*fakePlatformUserRow
}

func newFakePlatformUserConn() *fakePlatformUserConn {
	return &fakePlatformUserConn{
		nextID: 100,
		rows:   make(map[int64]*fakePlatformUserRow),
	}
}

func (c *fakePlatformUserConn) Name() string { return "postgresql" }

func (c *fakePlatformUserConn) Query(query string, args ...interface{}) ([]map[string]interface{}, error) {
	switch {
	case strings.Contains(query, "FROM goadmin_permissions"):
		return []map[string]interface{}{{"id": int64(1)}}, nil
	case strings.Contains(query, "FROM goadmin_menu"):
		return []map[string]interface{}{{"id": int64(10)}}, nil
	case strings.Contains(query, "INSERT INTO public.ptmj_user"):
		// 校验调用方传入完整的 10 列参数（含哈希后的密码列）。
		userName := toString(args[0])
		for _, r := range c.rows {
			if r.UserName == userName {
				return nil, errors.New("duplicate key value violates unique constraint")
			}
		}
		c.nextID++
		id := c.nextID
		c.rows[id] = &fakePlatformUserRow{
			UserID:     id,
			UserName:   userName,
			Password:   toString(args[1]),
			Avatar:     toString(args[2]),
			Count:      toInt64(args[3]),
			Status:     toString(args[4]),
			CreatBy:    toString(args[5]),
			CreateTime: toString(args[6]),
			UpdateBy:   toString(args[7]),
			UpdateTime: toString(args[8]),
			Remark:     toString(args[9]),
		}
		return []map[string]interface{}{{"user_id": id}}, nil
	case strings.Contains(query, "SELECT count(*) AS count FROM public.ptmj_user"):
		if strings.Contains(strings.ToLower(query), "cast(password as text)") {
			return nil, errors.New("password column must not be searchable in WHERE")
		}
		matched := c.filterRows(query, args)
		return []map[string]interface{}{{"count": int64(len(matched))}}, nil
	case strings.Contains(query, "SELECT password AS current_password_hash FROM public.ptmj_user WHERE user_id = ?"):
		id := toInt64(args[0])
		r, ok := c.rows[id]
		if !ok {
			return nil, nil
		}
		return []map[string]interface{}{{"current_password_hash": r.Password}}, nil
	case strings.Contains(query, "FROM public.ptmj_user WHERE user_id = ?"):
		if strings.Contains(strings.ToLower(query), "password") {
			return nil, errors.New("SELECT projection must not include password")
		}
		id := toInt64(args[0])
		r, ok := c.rows[id]
		if !ok {
			return nil, nil
		}
		return []map[string]interface{}{rowMapWithoutPassword(r)}, nil
	case strings.Contains(query, "FROM public.ptmj_user"):
		if strings.Contains(strings.ToLower(query), "password") {
			return nil, errors.New("SELECT projection must not include password")
		}
		matched := c.filterRows(query, args[:len(args)-2])
		out := make([]map[string]interface{}, 0, len(matched))
		for _, r := range matched {
			out = append(out, rowMapWithoutPassword(r))
		}
		return out, nil
	default:
		return nil, nil
	}
}

func (c *fakePlatformUserConn) filterRows(query string, args []interface{}) []*fakePlatformUserRow {
	var keyword string
	if strings.Contains(query, "ILIKE ?") && len(args) > 0 {
		keyword = strings.ToLower(strings.Trim(toString(args[0]), "%"))
	}
	out := make([]*fakePlatformUserRow, 0, len(c.rows))
	for _, r := range c.rows {
		if keyword != "" {
			haystack := strings.ToLower(r.UserName + " " + r.Avatar + " " + r.Status + " " + r.Remark)
			if !strings.Contains(haystack, keyword) {
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

func rowMapWithoutPassword(r *fakePlatformUserRow) map[string]interface{} {
	return map[string]interface{}{
		"user_id":     r.UserID,
		"user_name":   r.UserName,
		"avatar":      r.Avatar,
		"count":       r.Count,
		"status":      r.Status,
		"creat_by":    r.CreatBy,
		"create_time": r.CreateTime,
		"update_by":   r.UpdateBy,
		"update_time": r.UpdateTime,
		"remark":      r.Remark,
	}
}

type affectedResult int64

func (a affectedResult) LastInsertId() (int64, error) { return 0, nil }
func (a affectedResult) RowsAffected() (int64, error) { return int64(a), nil }

func (c *fakePlatformUserConn) Exec(query string, args ...interface{}) (sql.Result, error) {
	switch {
	case strings.Contains(query, "UPDATE public.ptmj_user SET user_name = ?, password = ?"):
		id := toInt64(args[10])
		r, ok := c.rows[id]
		if !ok {
			return affectedResult(0), nil
		}
		r.UserName = toString(args[0])
		r.Password = toString(args[1])
		r.Avatar = toString(args[2])
		r.Count = toInt64(args[3])
		r.Status = toString(args[4])
		r.CreatBy = toString(args[5])
		r.CreateTime = toString(args[6])
		r.UpdateBy = toString(args[7])
		r.UpdateTime = toString(args[8])
		r.Remark = toString(args[9])
		return affectedResult(1), nil
	case strings.Contains(query, "UPDATE public.ptmj_user SET user_name = ?, avatar = ?"):
		id := toInt64(args[9])
		r, ok := c.rows[id]
		if !ok {
			return affectedResult(0), nil
		}
		r.UserName = toString(args[0])
		r.Avatar = toString(args[1])
		r.Count = toInt64(args[2])
		r.Status = toString(args[3])
		r.CreatBy = toString(args[4])
		r.CreateTime = toString(args[5])
		r.UpdateBy = toString(args[6])
		r.UpdateTime = toString(args[7])
		r.Remark = toString(args[8])
		return affectedResult(1), nil
	case strings.Contains(query, "DELETE FROM public.ptmj_user"):
		id := toInt64(args[0])
		if _, ok := c.rows[id]; !ok {
			return affectedResult(0), nil
		}
		delete(c.rows, id)
		return affectedResult(1), nil
	default:
		return affectedResult(1), nil
	}
}

func setupTestRouter(t *testing.T) (*gin.Engine, *fakePlatformUserConn) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	conn := newFakePlatformUserConn()
	engine := gin.New()
	nop := func(c *gin.Context) { c.Next() }
	err := Register(engine.Group("/api"), Dependencies{
		Connection:              conn,
		RequireAuth:             nop,
		RequirePermission:       func(...string) gin.HandlerFunc { return nop },
		RegisterAuditResource:   func(string, string, func(string) interface{}) {},
		RegisterIdempotentRoute: func(string) {},
	})
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	return engine, conn
}

func doJSON(t *testing.T, engine *gin.Engine, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode json: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestPlatformUserMasksPasswordAndProvisionsDefaultMinIOAvatar(t *testing.T) {
	t.Setenv("KADMIN_MINIO_ENABLED", "true")
	t.Setenv("KADMIN_MINIO_BUCKET", "ptmj")
	t.Setenv("KADMIN_MINIO_PUBLIC_BASE", "http://files.example.com:29000")

	origPut := avatar.PutDefaultObject
	t.Cleanup(func() { avatar.PutDefaultObject = origPut })
	avatar.PutDefaultObject = func(_ context.Context, objectKey string, _ []byte, _ string) (string, error) {
		return "http://files.example.com:29000/ptmj/" + objectKey, nil
	}

	engine, conn := setupTestRouter(t)

	// 1. 新建未传头像：密码执行 BCrypt 哈希、写入纯公网 MinIO 默认头像，且响应清空密码字段。
	createRec := doJSON(t, engine, http.MethodPost, "/api/platform-users", map[string]interface{}{
		"userName": "alice",
		"password": "plain-password-1",
		"status":   "1",
	})
	if createRec.Code != http.StatusOK {
		t.Fatalf("create status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var createBody struct {
		Data PlatformUser `json:"data"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &createBody); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	created := createBody.Data
	if created.Password != "" {
		t.Fatalf("create response leaked password: %q", created.Password)
	}
	if !strings.HasPrefix(created.Avatar, "http://files.example.com:29000/ptmj/avatars/datum/default/") {
		t.Fatalf("default avatar not pure MinIO URL: %q", created.Avatar)
	}
	dbRow := conn.rows[created.UserId]
	if bcrypt.CompareHashAndPassword([]byte(dbRow.Password), []byte("plain-password-1")) != nil {
		t.Fatalf("stored password is not a valid BCrypt hash of input: %q", dbRow.Password)
	}
	if cost, costErr := bcrypt.Cost([]byte(dbRow.Password)); costErr != nil || cost != bcrypt.DefaultCost {
		t.Fatalf("stored BCrypt cost = (%d, %v), want %d", cost, costErr, bcrypt.DefaultCost)
	}

	// 1b. 调用方伪造 60 字符 "$2a$04$..." 弱成本/无效哈希串时不得直接透传落库，必须当作普通口令按 DefaultCost 重新哈希。
	spoofHash := "$2a$04$012345678901234567890123456789012345678901234567890123"
	spoofRec := doJSON(t, engine, http.MethodPost, "/api/platform-users", map[string]interface{}{
		"userName": "spoof_caller",
		"password": spoofHash,
		"status":   "1",
	})
	if spoofRec.Code != http.StatusOK {
		t.Fatalf("spoof create status=%d body=%s", spoofRec.Code, spoofRec.Body.String())
	}
	var spoofBody struct {
		Data PlatformUser `json:"data"`
	}
	_ = json.Unmarshal(spoofRec.Body.Bytes(), &spoofBody)
	spoofStored := conn.rows[spoofBody.Data.UserId].Password
	if spoofStored == spoofHash {
		t.Fatal("caller-supplied $2a$04$ string bypassed bcrypt.DefaultCost hashing")
	}
	if cost, costErr := bcrypt.Cost([]byte(spoofStored)); costErr != nil || cost != bcrypt.DefaultCost {
		t.Fatalf("spoof stored BCrypt cost = (%d, %v), want %d", cost, costErr, bcrypt.DefaultCost)
	}

	// 2. 预置带「本地前缀 + MinIO」拼接头像的历史记录，验证列表与详情读时兼容解析。
	legacyHash, _ := bcrypt.GenerateFromPassword([]byte("legacy-secret"), bcrypt.DefaultCost)
	conn.rows[42] = &fakePlatformUserRow{
		UserID:     42,
		UserName:   "legacy_user",
		Password:   string(legacyHash),
		Avatar:     "http://127.0.0.1:8080/prod-api/http://minio:9000/ptmj/avatars/legacy.png",
		Status:     "1",
		CreateTime: "2026-01-01 10:00:00",
	}

	detailRec := doJSON(t, engine, http.MethodGet, "/api/platform-users/42", nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("detail status=%d body=%s", detailRec.Code, detailRec.Body.String())
	}
	var detailBody struct {
		Data PlatformUser `json:"data"`
	}
	_ = json.Unmarshal(detailRec.Body.Bytes(), &detailBody)
	if detailBody.Data.Password != "" {
		t.Fatalf("detail leaked password: %q", detailBody.Data.Password)
	}
	if detailBody.Data.Avatar != "http://files.example.com:29000/ptmj/avatars/legacy.png" {
		t.Fatalf("legacy avatar read resolution = %q", detailBody.Data.Avatar)
	}
	// 读操作不得原地改写数据库中的历史头像值。
	if conn.rows[42].Avatar != "http://127.0.0.1:8080/prod-api/http://minio:9000/ptmj/avatars/legacy.png" {
		t.Fatal("read unexpectedly mutated stored legacy avatar")
	}

	// 按密码哈希前缀执行关键词检索必须返回 0 条记录，杜绝哈希盲探。
	listByHash := doJSON(t, engine, http.MethodGet, "/api/platform-users?keyword=$2a$10$", nil)
	if listByHash.Code != http.StatusOK {
		t.Fatalf("list keyword status=%d body=%s", listByHash.Code, listByHash.Body.String())
	}
	var pageBody struct {
		Data PlatformUserPage `json:"data"`
	}
	_ = json.Unmarshal(listByHash.Body.Bytes(), &pageBody)
	if pageBody.Data.Total != 0 {
		t.Fatalf("keyword search matched password hash, total=%d", pageBody.Data.Total)
	}

	// 3. 编辑时密码留空且携带历史拼接头像：原密码哈希保持不变，写回时头像统一收敛为纯公网 MinIO URL。
	updateBlank := doJSON(t, engine, http.MethodPut, "/api/platform-users/42", map[string]interface{}{
		"userName": "legacy_user",
		"password": "",
		"avatar":   "http://127.0.0.1:8080/prod-api/http://minio:9000/ptmj/avatars/legacy.png",
		"status":   "0",
		"remark":   "封禁测试",
	})
	if updateBlank.Code != http.StatusOK {
		t.Fatalf("update blank password status=%d body=%s", updateBlank.Code, updateBlank.Body.String())
	}
	if conn.rows[42].Password != string(legacyHash) {
		t.Fatal("blank password on update overwrote existing password hash")
	}
	if conn.rows[42].Avatar != "http://files.example.com:29000/ptmj/avatars/legacy.png" {
		t.Fatalf("legacy avatar was not canonicalized on write: %q", conn.rows[42].Avatar)
	}
	if conn.rows[42].Status != "0" {
		t.Fatalf("status = %q, want 0", conn.rows[42].Status)
	}

	// 4. 编辑时显式输入新密码 -> 重新执行 BCrypt 哈希后落库。
	updateNewPwd := doJSON(t, engine, http.MethodPut, "/api/platform-users/"+strconv.FormatInt(created.UserId, 10), map[string]interface{}{
		"userName": "alice",
		"password": "updated-password-9",
		"avatar":   created.Avatar,
		"status":   "1",
	})
	if updateNewPwd.Code != http.StatusOK {
		t.Fatalf("update explicit password status=%d body=%s", updateNewPwd.Code, updateNewPwd.Body.String())
	}
	if bcrypt.CompareHashAndPassword([]byte(conn.rows[created.UserId].Password), []byte("updated-password-9")) != nil {
		t.Fatal("explicit password update did not hash new password")
	}

	// 5. 建号时遇到 MinIO 故障 -> 降级为空头像并回传告警提示，绝不阻断账号创建。
	avatar.PutDefaultObject = func(_ context.Context, _ string, _ []byte, _ string) (string, error) {
		return "", errors.New("minio timeout")
	}
	degradedRec := doJSON(t, engine, http.MethodPost, "/api/platform-users", map[string]interface{}{
		"userName": "bob_degraded",
		"password": "bob-password-1",
	})
	if degradedRec.Code != http.StatusOK {
		t.Fatalf("degraded create status=%d body=%s", degradedRec.Code, degradedRec.Body.String())
	}
	var degradedBody struct {
		Data PlatformUser `json:"data"`
	}
	_ = json.Unmarshal(degradedRec.Body.Bytes(), &degradedBody)
	if degradedBody.Data.Avatar != "" || degradedBody.Data.AvatarWarning == "" {
		t.Fatalf("expected degraded empty avatar + warning, got %+v", degradedBody.Data)
	}
}
