package adminusers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var adminRoutes = []struct{ method, path, pattern string }{
	{http.MethodGet, "/api/admin/admins", "/api/admin/admins"},
	{http.MethodPost, "/api/admin/admins", "/api/admin/admins"},
	{http.MethodPatch, "/api/admin/admins/1", "/api/admin/admins/{id}"},
}

// ルートがすべて登録されていること（chi.Walk で確認）
func TestRoutesRegistered(t *testing.T) {
	r := chi.NewRouter()
	RegisterRoutes(r, nil)
	got := map[string]bool{}
	if err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		got[method+" "+strings.TrimSuffix(route, "/")] = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, rt := range adminRoutes {
		if !got[rt.method+" "+rt.pattern] {
			t.Errorf("route not registered: %s %s (registered: %v)", rt.method, rt.pattern, got)
		}
	}
}

// DB 未接続・JWT_SECRET 未設定では 503（認証できないので中へ通さない）
func TestRoutesFailClosedWithoutDB(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	r := chi.NewRouter()
	RegisterRoutes(r, nil)
	for _, rt := range adminRoutes {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s: got %d, want 503", rt.method, rt.path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s %s: Cache-Control = %q", rt.method, rt.path, cc)
		}
	}
}

// JWT_SECRET あり・DB（未接続のハンドル）ありで、トークンなし／不正トークンは 401
func TestRoutesRequireAdminToken(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("s", 48))
	db, err := gorm.Open(postgres.New(postgres.Config{
		DSN: "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable connect_timeout=1",
	}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Skipf("gorm handle unavailable: %v", err)
	}
	r := chi.NewRouter()
	RegisterRoutes(r, db)
	for _, rt := range adminRoutes {
		for _, auth := range []string{"", "Bearer not-a-jwt", "Basic abc"} {
			req := httptest.NewRequest(rt.method, rt.path, strings.NewReader(`{}`))
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s (auth=%q): got %d, want 401", rt.method, rt.path, auth, rec.Code)
			}
		}
	}
}

// 認証を通った後の入力チェック（ハンドラ単体。DB を使う前に返すもの）
func TestHandlerInputValidation(t *testing.T) {
	h := NewHandler(nil)
	r := chi.NewRouter()
	r.Get("/admins", h.List)
	r.Post("/admins", h.Create)
	r.Patch("/admins/{id}", h.Update)

	okCreate := `{"code":"staff04","name":"佐藤","role":"staff","password":"abcd1234"}`
	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/admins", "", 503},
		{"POST", "/admins", `not json`, 400},
		{"POST", "/admins", `{"code":"staff04","name":"a","role":"staff","password":"abcd1234","extra":1}`, 400},
		{"POST", "/admins", okCreate + `{}`, 400},
		{"POST", "/admins", `{"code":"ab","name":"a","role":"staff","password":"abcd1234"}`, 400},
		{"POST", "/admins", `{"code":"staff04","name":"a","role":"root","password":"abcd1234"}`, 400},
		{"POST", "/admins", `{"code":"staff04","name":"a","role":"staff","password":"weak"}`, 400},
		{"POST", "/admins", `{"code":"staff04","name":"` + strings.Repeat("a", 5000) + `","role":"staff","password":"abcd1234"}`, 400},
		{"POST", "/admins", okCreate, 401}, // 認証ミドルウェアを通っていない（Principal なし）
		{"PATCH", "/admins/abc", `{"name":"a"}`, 400},
		{"PATCH", "/admins/0", `{"name":"a"}`, 400},
		{"PATCH", "/admins/99999999999", `{"name":"a"}`, 400},
		{"PATCH", "/admins/1", `{}`, 400},
		{"PATCH", "/admins/1", `{"code":"newcode"}`, 400}, // 管理者IDは変更不可（未知のフィールド）
		{"PATCH", "/admins/1", `{"role":"owner"}`, 400},
		{"PATCH", "/admins/1", `{"password":"short"}`, 400},
		{"PATCH", "/admins/1", `{"is_active":"no"}`, 400},
		{"PATCH", "/admins/1", `{"is_active":false}`, 401},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %.60s: got %d, want %d (%s)", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s: Content-Type = %q", tc.method, tc.path, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("%s %s: Cache-Control = %q", tc.method, tc.path, cc)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == nil {
			t.Errorf("%s %s: error body = %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

// 項目エラーは fields に入る（フロントが項目の下に出せるように）
func TestCreateFieldErrors(t *testing.T) {
	h := NewHandler(nil)
	req := httptest.NewRequest("POST", "/admins", strings.NewReader(`{"code":"a","name":"","role":"","password":""}`)).
		WithContext(context.Background())
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d", rec.Code)
	}
	var body struct {
		Error  string            `json:"error"`
		Code   string            `json:"code"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != codeInvalidInput || len(body.Fields) != 4 {
		t.Errorf("body = %+v", body)
	}
}

// 応答の形（パスワードの項目が無いこと、active と is_active が同じ値）
func TestAdminViewJSON(t *testing.T) {
	last := "2026-12-02T09:02:00"
	v := adminRow{ID: 1, Code: "admin", Name: "山田", Role: "manager", IsActive: 1, LastLoginAt: &last, CreatedAt: "2026-12-01T00:00:00"}.view()
	b, _ := json.Marshal(v)
	s := string(b)
	for _, k := range []string{`"id":1`, `"code":"admin"`, `"role":"manager"`, `"is_active":true`, `"active":true`, `"last_login_at":"2026-12-02T09:02:00"`, `"created_at"`} {
		if !strings.Contains(s, k) {
			t.Errorf("missing %s in %s", k, s)
		}
	}
	if strings.Contains(strings.ToLower(s), "password") {
		t.Errorf("view leaks password field: %s", s)
	}
	off := adminRow{IsActive: 0}.view()
	if off.IsActive || off.Active || off.LastLoginAt != nil {
		t.Errorf("inactive view: %+v", off)
	}
}
