package adminsales

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var salesRoutes = []struct{ method, path, pattern string }{
	{http.MethodGet, "/api/admin/dashboard?date=2026-12-15", "/api/admin/dashboard"},
	{http.MethodGet, "/api/admin/sales?group=movie", "/api/admin/sales"},
	{http.MethodGet, "/api/admin/closings?month=2026-12", "/api/admin/closings"},
	{http.MethodPost, "/api/admin/closings/2026-12-01", "/api/admin/closings/{date}"},
	{http.MethodDelete, "/api/admin/closings/2026-12-01", "/api/admin/closings/{date}"},
	{http.MethodPost, "/api/admin/settlements/calculate?month=2026-11", "/api/admin/settlements/calculate"},
	{http.MethodGet, "/api/admin/settlements?month=2026-11", "/api/admin/settlements"},
	{http.MethodGet, "/api/admin/settlements/export?month=2026-11", "/api/admin/settlements/export"},
	{http.MethodPatch, "/api/admin/settlements/1", "/api/admin/settlements/{id}"},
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
	for _, rt := range salesRoutes {
		if !got[rt.method+" "+rt.pattern] {
			t.Errorf("route not registered: %s %s (registered: %v)", rt.method, rt.pattern, got)
		}
	}
}

// 他パッケージのルートと同じルーターに登録しても衝突しないこと（r.Route("/api/admin") を使っていない）
func TestRoutesCoexist(t *testing.T) {
	r := chi.NewRouter()
	r.Route("/api/admin/gate", func(gr chi.Router) { gr.Get("/x", func(http.ResponseWriter, *http.Request) {}) })
	r.Post("/api/admin/auth/login", func(http.ResponseWriter, *http.Request) {})
	RegisterRoutes(r, nil) // panic しなければよい
}

// DB 未接続・JWT_SECRET 未設定では 503（認証できないので中へ通さない）
func TestRoutesFailClosedWithoutDB(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	r := chi.NewRouter()
	RegisterRoutes(r, nil)
	for _, rt := range salesRoutes {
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
	for _, rt := range salesRoutes {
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
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("%s %s: Cache-Control = %q", rt.method, rt.path, cc)
			}
		}
	}
}

// 認証を通った後の入力チェック（ハンドラ単体。DB を使う前に 400 を返すもの）。
// 「今」は 2026-12-15 14:30 JST に固定。DB は nil なので、入力が正しければ 503、
// Principal が要る書き込み系は 401（認証ミドルウェアを通していないため）になる。
func TestHandlerInputValidation(t *testing.T) {
	fixed := time.Date(2026, 12, 15, 14, 30, 0, 0, jst)
	h := NewHandlerWithClock(nil, func() time.Time { return fixed })
	r := chi.NewRouter()
	r.Get("/dashboard", h.Dashboard)
	r.Get("/sales", h.Sales)
	r.Get("/closings", h.ListClosings)
	r.Post("/closings/{date}", h.CreateClosing)
	r.Delete("/closings/{date}", h.DeleteClosing)
	r.Post("/settlements/calculate", h.CalculateSettlements)
	r.Get("/settlements", h.ListSettlements)
	r.Get("/settlements/export", h.ExportSettlements)
	r.Patch("/settlements/{id}", h.UpdateSettlement)

	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/dashboard?date=2026-13-01", "", 400},
		{"GET", "/dashboard?date=today", "", 400},
		{"GET", "/dashboard", "", 503},
		{"GET", "/dashboard?date=2026-12-20", "", 503},

		{"GET", "/sales?from=2026-12-10&to=2026-12-01", "", 400},
		{"GET", "/sales?from=2025-01-01&to=2026-12-31", "", 400}, // 1年超
		{"GET", "/sales?from=2026-01-01&to=2026-12-31", "", 503}, // 365日はよい
		{"GET", "/sales?group=week", "", 400},
		{"GET", "/sales?from=x", "", 400},
		{"GET", "/sales", "", 503},
		{"GET", "/sales?group=screen", "", 503},

		{"GET", "/closings?month=2026-13", "", 400},
		{"GET", "/closings", "", 503},
		{"POST", "/closings/2026-12-16", "", 400}, // 未来日
		{"POST", "/closings/2026-02-30", "", 400},
		{"POST", "/closings/2026-12-15", "", 401}, // 今日は締められる（Principal なし → 401）
		{"DELETE", "/closings/bad", "", 400},
		{"DELETE", "/closings/2026-12-01", "", 401},

		{"POST", "/settlements/calculate?month=2027-01", "", 400}, // 未来の月
		{"POST", "/settlements/calculate?month=2026/12", "", 400},
		{"POST", "/settlements/calculate?month=2026-12", "", 401},
		{"GET", "/settlements?month=x", "", 400},
		{"GET", "/settlements?month=2026-11", "", 503},
		{"GET", "/settlements/export?month=2026-1", "", 400},
		{"GET", "/settlements/export?month=2026-11", "", 503},

		{"PATCH", "/settlements/abc", `{"status":1}`, 400},
		{"PATCH", "/settlements/0", `{"status":1}`, 400},
		{"PATCH", "/settlements/1", `not json`, 400},
		{"PATCH", "/settlements/1", `{}`, 400},
		{"PATCH", "/settlements/1", `{"status":0}`, 400},
		{"PATCH", "/settlements/1", `{"status":3}`, 400},
		{"PATCH", "/settlements/1", `{"status":1,"extra":1}`, 400},
		{"PATCH", "/settlements/1", `{"status":1}{}`, 400},
		{"PATCH", "/settlements/1", `{"status":1,"paid_at":"2026-12-01"}`, 400},
		{"PATCH", "/settlements/1", `{"status":2,"paid_at":"2026-12-16"}`, 400}, // 未来日
		{"PATCH", "/settlements/1", `{"status":2,"paid_at":"12/01"}`, 400},
		{"PATCH", "/settlements/1", `{"status":1}`, 401},
		{"PATCH", "/settlements/1", `{"status":2,"paid_at":"2026-12-15"}`, 401},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %s: got %d, want %d (%s)", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s: Content-Type = %q", tc.method, tc.path, ct)
		}
		if !strings.Contains(rec.Body.String(), `"error"`) {
			t.Errorf("%s %s: error JSON がない: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

// 「今」を差し替えられること（JST で日付が変わる境目）
func TestTodayJST(t *testing.T) {
	utc := time.Date(2026, 12, 14, 15, 0, 0, 0, time.UTC) // = 12/15 00:00 JST
	h := NewHandlerWithClock(nil, func() time.Time { return utc })
	if got := h.todayJST(); got != "2026-12-15" {
		t.Fatalf("todayJST = %s", got)
	}
}
