// Package adminmovies は G03 作品・配給（docs/admin/02 B、03 G03）と
// G04 枠割り当ての作品候補（?showable_on=）の管理 API。
//
//	GET    /api/admin/movies                 作品一覧（公開状態つき。?showable_on=YYYY-MM-DD で契約期間内の作品だけ）
//	POST   /api/admin/movies                 作品登録（f_duration 必須）
//	PATCH  /api/admin/movies/{id}            作品更新
//	DELETE /api/admin/movies/{id}            作品削除（上映枠があれば 409。論理削除用の列が無いため）
//	GET    /api/admin/distributors           配給会社一覧（契約中の作品数つき）
//	POST   /api/admin/distributors           配給会社登録（社名の重複は 409）
//	PATCH  /api/admin/distributors/{id}      配給会社更新
//	GET    /api/admin/contracts              上映契約一覧（?movie_id= ?dist_id= ?active_on= ?status=）
//	POST   /api/admin/contracts              上映契約登録（期間が重なる有効契約は 409・M05）
//	PATCH  /api/admin/contracts/{id}         延長・短縮・打ち切り・未開始契約の編集（M06 警告つき。?dry_run=1 で保存せず確認）
//
// すべて adminauth.AdminOnly ＋ RequireRoles("manager") で保護する（02「作品・配給の登録は manager のみ」）。
// 書き込みはすべて同じトランザクションで adminauth.WriteLog（t_ADMIN_LOG）に記録する。
package adminmovies

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi"
	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// 本文の上限。作品はあらすじ（TEXT）を含むので大きめ、それ以外は小さい JSON。
const (
	maxMovieBodyBytes = 64 << 10
	maxSmallBodyBytes = 4 << 10
)

// queryTimeout は1リクエストあたりの DB 処理の上限時間。
const queryTimeout = 5 * time.Second

// Handler は作品・配給 API のハンドラ。now はテストで差し替えられる。
type Handler struct {
	db  *gorm.DB
	now func() time.Time
}

// NewHandler は現在時刻に time.Now を使うハンドラを作る。
func NewHandler(db *gorm.DB) *Handler { return NewHandlerWithClock(db, time.Now) }

// NewHandlerWithClock は「今」を差し替えたハンドラを作る（テスト・動作確認用）。
func NewHandlerWithClock(db *gorm.DB, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	return &Handler{db: db, now: now}
}

// today は Asia/Tokyo の今日（YYYY-MM-DD）。公開状態の判定はこの日付で行う。
func (h *Handler) today() string { return h.now().In(jst).Format(dateLayout) }

// RegisterRoutes は作品・配給会社・契約の管理 API を登録する（backend/cmd/api/api.go から呼ぶ）。
// 他の管理 API パッケージと /api/admin の Mount が衝突しないよう、Route ではなく Group で登録する。
func RegisterRoutes(r chi.Router, db *gorm.DB) {
	registerRoutes(r, db, NewHandler(db))
}

func registerRoutes(r chi.Router, db *gorm.DB, h *Handler) {
	r.Group(func(g chi.Router) {
		g.Use(noStore)
		g.Use(adminauth.AdminOnly(db))
		g.Use(adminauth.RequireRoles("manager"))

		g.Get("/api/admin/movies", h.ListMovies)
		g.Post("/api/admin/movies", h.CreateMovie)
		g.Patch("/api/admin/movies/{id}", h.UpdateMovie)
		g.Delete("/api/admin/movies/{id}", h.DeleteMovie)

		g.Get("/api/admin/distributors", h.ListDistributors)
		g.Post("/api/admin/distributors", h.CreateDistributor)
		g.Patch("/api/admin/distributors/{id}", h.UpdateDistributor)

		g.Get("/api/admin/contracts", h.ListContracts)
		g.Post("/api/admin/contracts", h.CreateContract)
		g.Patch("/api/admin/contracts/{id}", h.UpdateContract)
	})
}

// noStore は応答をキャッシュさせない（認証エラーの応答も含む）。
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// ── 応答 ─────────────────────────────

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func replyError(w http.ResponseWriter, code int, msg string) {
	reply(w, code, map[string]string{"error": msg})
}

// replyFieldError は入力チェックの 400（どの項目かを field で返す）。
func replyFieldError(w http.ResponseWriter, fe *fieldError) {
	reply(w, http.StatusBadRequest, map[string]string{"error": fe.Msg, "field": fe.Field})
}

// apiError はトランザクションの中から HTTP の応答を指定して抜けるためのエラー。
type apiError struct {
	code int
	body map[string]any
}

func (e *apiError) Error() string { return http.StatusText(e.code) }

func newAPIError(code int, msg string, extra map[string]any) *apiError {
	body := map[string]any{"error": msg}
	for k, v := range extra {
		body[k] = v
	}
	return &apiError{code: code, body: body}
}

// errDryRun は ?dry_run=1 のときにトランザクションをロールバックさせるための目印。
var errDryRun = errors.New("dry run")

// replyTxError はトランザクションのエラーを応答にする（apiError・fieldError 以外は 500。DB の詳細は返さない）。
func replyTxError(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		reply(w, ae.code, ae.body)
		return
	}
	var fe *fieldError
	if errors.As(err, &fe) {
		replyFieldError(w, fe)
		return
	}
	replyError(w, http.StatusInternalServerError, "database error")
}

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// ── 入力 ─────────────────────────────

// parseID は SERIAL（INTEGER）の範囲の正の整数か確かめる。
func parseID(s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 || id > maxInt32 {
		return 0, false
	}
	return id, true
}

func pathID(r *http.Request) (int64, bool) { return parseID(chi.URLParam(r, "id")) }

// decodeJSON は本文を1つの JSON として読む（サイズ上限・未知のフィールド拒否・余分な値の拒否）。
func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("unsupported content type")
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("extra json")
	}
	return nil
}

// boolQuery は ?x=1 / true を真とする。
func boolQuery(r *http.Request, name string) bool {
	v := strings.ToLower(r.URL.Query().Get(name))
	return v == "1" || v == "true"
}

// principalID は認証済み管理者の ID（AdminOnly を通っていなければ false）。
func principalID(r *http.Request) (int64, bool) {
	p, ok := adminauth.PrincipalFromContext(r.Context())
	if !ok || p.ID < 1 {
		return 0, false
	}
	return p.ID, true
}
