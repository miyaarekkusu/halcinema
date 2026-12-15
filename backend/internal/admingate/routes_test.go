package admingate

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

var gateRoutes = []struct{ method, path, pattern string }{
	{http.MethodGet, "/api/admin/gate/schedules", "/api/admin/gate/schedules"},
	{http.MethodGet, "/api/admin/gate/schedules/1/reservations", "/api/admin/gate/schedules/{id}/reservations"},
	{http.MethodGet, "/api/admin/gate/schedules/1/seats", "/api/admin/gate/schedules/{id}/seats"},
	{http.MethodGet, "/api/admin/gate/tickets/HAL-483920", "/api/admin/gate/tickets/{key}"},
	{http.MethodPost, "/api/admin/gate/tickets/lookup", "/api/admin/gate/tickets/lookup"},
	{http.MethodPost, "/api/admin/gate/tickets/1/enter", "/api/admin/gate/tickets/{id}/enter"},
	{http.MethodPatch, "/api/admin/gate/reservations/1/seats", "/api/admin/gate/reservations/{id}/seats"},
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
	for _, rt := range gateRoutes {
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
	for _, rt := range gateRoutes {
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

// JWT_SECRET あり・DB（未接続のハンドル）ありで、トークンなし／会員風トークンは 401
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
	for _, rt := range gateRoutes {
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

// 認証を通った後の入力チェック（ハンドラ単体。DB を使う前に 400 を返すもの）
func TestHandlerInputValidation(t *testing.T) {
	h := NewHandler(nil)
	r := chi.NewRouter()
	r.Get("/schedules", h.ListSchedules)
	r.Get("/schedules/{id}/reservations", h.ListReservations)
	r.Get("/schedules/{id}/seats", h.SeatMap)
	r.Get("/tickets/{key}", h.Lookup)
	r.Post("/tickets/lookup", h.LookupByBody)
	r.Post("/tickets/{id}/enter", h.Enter)
	r.Patch("/reservations/{id}/seats", h.ChangeSeats)

	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/schedules?date=2026-13-01", "", 400},
		{"GET", "/schedules?date=today", "", 400},
		{"GET", "/schedules?date=2026-12-02", "", 503},
		{"GET", "/schedules/abc/reservations", "", 400},
		{"GET", "/schedules/0/reservations", "", 400},
		{"GET", "/schedules/1/reservations?status=bogus", "", 400},
		{"GET", "/schedules/1/reservations?status=entered", "", 503},
		{"GET", "/schedules/-1/seats", "", 400},
		{"GET", "/schedules/1/seats?reservation_id=x", "", 400},
		{"GET", "/tickets/%20", "", 400},
		{"GET", "/tickets/483920", "", 503},
		{"POST", "/tickets/lookup", `{"key":"483920","extra":1}`, 400},
		{"POST", "/tickets/lookup", `{"key":"483920"}{}`, 400},
		{"POST", "/tickets/lookup", `{"key":""}`, 400},
		{"POST", "/tickets/lookup", `{"key":"` + strings.Repeat("a", 5000) + `"}`, 400},
		{"POST", "/tickets/lookup", `{"key":"483920"}`, 503},
		{"POST", "/tickets/x/enter", "", 400},
		{"POST", "/tickets/1/enter", "", 401}, // 認証ミドルウェアを通っていない（Principal なし）
		{"PATCH", "/reservations/1/seats", `{"seat_ids":[]}`, 400},
		{"PATCH", "/reservations/1/seats", `{"seat_ids":[1,1]}`, 400},
		{"PATCH", "/reservations/1/seats", `{"seat_ids":[0]}`, 400},
		{"PATCH", "/reservations/1/seats", `{"seatIds":[1]}`, 400},
		{"PATCH", "/reservations/1/seats", `not json`, 400},
		{"PATCH", "/reservations/1/seats", `{"seat_ids":[1,2]}`, 401},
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
	}
}

// 「今」を差し替えられること
func TestNowInjectable(t *testing.T) {
	fixed := at(t, "2026-12-02 14:30:00")
	h := NewHandlerWithClock(nil, func() time.Time { return fixed })
	if got := h.nowJST(); !got.Equal(fixed) {
		t.Fatalf("nowJST = %v", got)
	}
}
