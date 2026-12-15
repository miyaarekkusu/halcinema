package adminmovies

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var movieRoutes = []struct{ method, path, pattern string }{
	{http.MethodGet, "/api/admin/movies", "/api/admin/movies"},
	{http.MethodGet, "/api/admin/movies?showable_on=2026-12-01", "/api/admin/movies"},
	{http.MethodPost, "/api/admin/movies", "/api/admin/movies"},
	{http.MethodPatch, "/api/admin/movies/1", "/api/admin/movies/{id}"},
	{http.MethodDelete, "/api/admin/movies/1", "/api/admin/movies/{id}"},
	{http.MethodGet, "/api/admin/distributors", "/api/admin/distributors"},
	{http.MethodPost, "/api/admin/distributors", "/api/admin/distributors"},
	{http.MethodPatch, "/api/admin/distributors/1", "/api/admin/distributors/{id}"},
	{http.MethodGet, "/api/admin/contracts?movie_id=1", "/api/admin/contracts"},
	{http.MethodPost, "/api/admin/contracts", "/api/admin/contracts"},
	{http.MethodPatch, "/api/admin/contracts/1", "/api/admin/contracts/{id}"},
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
	for _, rt := range movieRoutes {
		if !got[rt.method+" "+rt.pattern] {
			t.Errorf("route not registered: %s %s (registered: %v)", rt.method, rt.pattern, got)
		}
	}
}

// 他の管理 API と同じルーターに登録しても衝突しない（/api/admin を Mount しない）
func TestRoutesCoexistWithOtherAdminRoutes(t *testing.T) {
	r := chi.NewRouter()
	r.Route("/api/admin/gate", func(chi.Router) {})
	r.Get("/api/admin/me", func(http.ResponseWriter, *http.Request) {})
	defer func() {
		if v := recover(); v != nil {
			t.Fatalf("panic: %v", v)
		}
	}()
	RegisterRoutes(r, nil)
}

// DB 未接続・JWT_SECRET 未設定では 503（認証できないので中へ通さない）
func TestRoutesFailClosedWithoutDB(t *testing.T) {
	t.Setenv("JWT_SECRET", "")
	r := chi.NewRouter()
	RegisterRoutes(r, nil)
	for _, rt := range movieRoutes {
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

// JWT_SECRET あり・DB（未接続のハンドル）ありで、トークンなし／不正なトークンは 401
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
	for _, rt := range movieRoutes {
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

// 認証を通った後の入力チェック（ハンドラ単体。DB を使う前に 400 を返すもの）
func TestHandlerInputValidation(t *testing.T) {
	h := NewHandler(nil)
	r := chi.NewRouter()
	r.Get("/movies", h.ListMovies)
	r.Post("/movies", h.CreateMovie)
	r.Patch("/movies/{id}", h.UpdateMovie)
	r.Delete("/movies/{id}", h.DeleteMovie)
	r.Get("/distributors", h.ListDistributors)
	r.Post("/distributors", h.CreateDistributor)
	r.Patch("/distributors/{id}", h.UpdateDistributor)
	r.Get("/contracts", h.ListContracts)
	r.Post("/contracts", h.CreateContract)
	r.Patch("/contracts/{id}", h.UpdateContract)

	okMovie := `{"title":"テスト","genre":"ドラマ","duration":120,"rating":"G","release_date":"2026-12-10"}`
	okContract := `{"movie_id":1,"dist_id":1,"start":"2026-12-01","end":"2026-12-31","share":50}`

	tests := []struct {
		method, path, body string
		want               int
	}{
		{"GET", "/movies?showable_on=2026-13-01", "", 400},
		{"GET", "/movies?showable_on=today", "", 400},
		{"GET", "/movies?status=bogus", "", 400},
		{"GET", "/movies?showable_on=2026-12-01", "", 503},
		{"GET", "/movies", "", 503},
		{"POST", "/movies", `{"title":"テスト","genre":"ドラマ","rating":"G","release_date":"2026-12-10"}`, 400}, // duration なし
		{"POST", "/movies", `{"title":"テスト","genre":"ドラマ","duration":12.5,"rating":"G","release_date":"2026-12-10"}`, 400},
		{"POST", "/movies", strings.TrimSuffix(okMovie, "}") + `,"is_showing":1}`, 400}, // 未知のフィールド
		{"POST", "/movies", okMovie + `{}`, 400},
		{"POST", "/movies", `{"title":"` + strings.Repeat("a", 70000) + `"}`, 400}, // サイズ上限
		{"POST", "/movies", okMovie, 401},                                          // 認証ミドルウェアを通っていない（Principal なし）
		{"PATCH", "/movies/abc", `{"duration":100}`, 400},
		{"PATCH", "/movies/0", `{"duration":100}`, 400},
		{"PATCH", "/movies/1", `{}`, 400},
		{"PATCH", "/movies/1", `{"duration":0}`, 400},
		{"PATCH", "/movies/1", `{"duration":100}`, 401},
		{"DELETE", "/movies/-1", "", 400},
		{"DELETE", "/movies/1", "", 401},
		{"GET", "/distributors", "", 503},
		{"POST", "/distributors", `{"name":""}`, 400},
		{"POST", "/distributors", `{"name":"A","email":"bad"}`, 400},
		{"POST", "/distributors", `{"name":"A","fax":"1"}`, 400},
		{"POST", "/distributors", `{"name":"A"}`, 401},
		{"PATCH", "/distributors/x", `{"active":false}`, 400},
		{"PATCH", "/distributors/1", `{}`, 400},
		{"PATCH", "/distributors/1", `{"active":false}`, 401},
		{"GET", "/contracts?movie_id=x", "", 400},
		{"GET", "/contracts?dist_id=0", "", 400},
		{"GET", "/contracts?active_on=2026-02-30", "", 400},
		{"GET", "/contracts?status=3", "", 400},
		{"GET", "/contracts?movie_id=1&active_on=2026-12-01&status=0", "", 503},
		{"POST", "/contracts", `{"movie_id":1,"dist_id":1,"start":"2026-12-31","end":"2026-12-01","share":50}`, 400},
		{"POST", "/contracts", `{"movie_id":1,"dist_id":1,"start":"2026-12-01","end":"2026-12-31","share":150}`, 400},
		{"POST", "/contracts", `{"movie_id":1,"distributor_id":1,"start":"2026-12-01","end":"2026-12-31","share":50}`, 400},
		{"POST", "/contracts", okContract, 401},
		{"PATCH", "/contracts/1", `{"status":1}`, 400},
		{"PATCH", "/contracts/1", `{"status":2,"end":"2027-01-01"}`, 400},
		{"PATCH", "/contracts/1", `{}`, 400},
		{"PATCH", "/contracts/1", `not json`, 400},
		{"PATCH", "/contracts/1?dry_run=1", `{"end":"2027-01-15"}`, 401},
	}
	for _, tc := range tests {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %.80s: got %d, want %d (%s)", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s %s: Content-Type = %q", tc.method, tc.path, ct)
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == nil {
			t.Errorf("%s %s: body is not {\"error\":...}: %s", tc.method, tc.path, rec.Body.String())
		}
	}
}

// 「今日」は Asia/Tokyo で決まる（UTC 15:00 = JST 翌日 0:00）
func TestTodayIsJST(t *testing.T) {
	h := NewHandlerWithClock(nil, func() time.Time { return time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC) })
	if got := h.today(); got != "2026-12-02" {
		t.Errorf("today = %s, want 2026-12-02", got)
	}
	h = NewHandlerWithClock(nil, func() time.Time { return time.Date(2026, 12, 1, 14, 59, 59, 0, time.UTC) })
	if got := h.today(); got != "2026-12-01" {
		t.Errorf("today = %s, want 2026-12-01", got)
	}
}

// 作品一覧の組み立て：公開状態・代表の契約・?showable_on= の絞り込み（G04）
func TestBuildMovieList(t *testing.T) {
	const today = "2026-12-02"
	dur := 120
	movies := []movieRow{
		{ID: 1, Title: "上映中", Duration: &dur, Formats: sp("2D,IMAX"), IsShowing: 1},
		{ID: 2, Title: "公開予定", Duration: &dur},
		{ID: 3, Title: "打ち切り", Duration: &dur},
		{ID: 4, Title: "契約なし", Duration: &dur, IsShowing: 1},
	}
	contracts := []contractRow{
		{ID: 10, MovieID: 1, Start: "2026-11-01", End: "2026-12-05", Share: 50, Status: 0},
		{ID: 11, MovieID: 2, Start: "2026-12-10", End: "2027-01-31", Share: 45, Status: 0},
		{ID: 12, MovieID: 3, Start: "2026-11-01", End: "2026-12-31", Share: 50, Status: 2},
	}

	all := buildMovieList(movies, contracts, today, "", "")
	if len(all) != 4 {
		t.Fatalf("len = %d", len(all))
	}
	wantState := map[int64]string{1: stateShowing, 2: stateUpcoming, 3: stateEnded, 4: stateEnded}
	for _, m := range all {
		if m.Status != wantState[m.ID] {
			t.Errorf("movie %d: status %s, want %s", m.ID, m.Status, wantState[m.ID])
		}
		if m.StatusLabel != stateLabels[m.Status] {
			t.Errorf("movie %d: label %s", m.ID, m.StatusLabel)
		}
	}
	if all[0].Contract == nil || all[0].Contract.ID != 10 || all[0].Contract.DaysLeft == nil || *all[0].Contract.DaysLeft != 3 {
		t.Errorf("movie 1 contract: %+v", all[0].Contract)
	}
	if all[1].Contract == nil || all[1].Contract.DaysUntilStart == nil || *all[1].Contract.DaysUntilStart != 8 {
		t.Errorf("movie 2 contract: %+v", all[1].Contract)
	}
	if all[3].HasContract || all[3].Contract != nil {
		t.Errorf("movie 4: %+v", all[3])
	}
	if len(all[0].Formats) != 2 || all[3].Formats == nil {
		t.Errorf("formats: %v / %v", all[0].Formats, all[3].Formats)
	}

	// 枠割り当て（G04）：12/04 は作品1だけ、残り日数は表示日から
	show := buildMovieList(movies, contracts, today, "2026-12-04", "")
	if len(show) != 1 || show[0].ID != 1 || *show[0].Contract.DaysLeft != 1 {
		t.Errorf("showable 12/04: %+v", show)
	}
	// 12/07：作品1は終了後、作品2は開始前、作品3は打ち切りなので候補なし
	if show := buildMovieList(movies, contracts, today, "2026-12-07", ""); len(show) != 0 {
		t.Errorf("showable 12/07: %+v", show)
	}
	// 12/20：作品2だけ
	if show := buildMovieList(movies, contracts, today, "2026-12-20", ""); len(show) != 1 || show[0].ID != 2 {
		t.Errorf("showable 12/20: %+v", show)
	}
	// 公開状態で絞る
	if got := buildMovieList(movies, contracts, today, "", stateUpcoming); len(got) != 1 || got[0].ID != 2 {
		t.Errorf("status upcoming: %+v", got)
	}
	// 空でも [] を返す（null にしない）
	b, _ := json.Marshal(buildMovieList(nil, nil, today, "", ""))
	if string(b) != "[]" {
		t.Errorf("empty list json = %s", b)
	}
}

func TestContractView(t *testing.T) {
	const today = "2026-12-02"
	note := "延長あり"
	v := contractView(contractRow{ID: 1, Start: "2026-11-01", End: "2026-12-01", Status: 0, Note: &note}, today)
	if v.EffectiveStatus != 1 || v.DaysLeft != nil || v.Note != note {
		t.Errorf("ended: %+v", v)
	}
	v = contractView(contractRow{ID: 2, Start: "2026-12-01", End: "2026-12-09", Status: 0}, today)
	if v.EffectiveStatus != 0 || v.DaysLeft == nil || *v.DaysLeft != 7 {
		t.Errorf("active: %+v", v)
	}
	v = contractView(contractRow{ID: 3, Start: "2026-11-01", End: "2026-12-31", Status: 2}, today)
	if v.EffectiveStatus != 2 || v.DaysLeft != nil {
		t.Errorf("cancelled: %+v", v)
	}
}
