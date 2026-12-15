// Package admingate は G07 窓口（入場ゲート）の管理 API（docs/admin/05_gate.md 4-1〜4-6）。
//
//	GET   /api/admin/gate/schedules?date=YYYY-MM-DD        上映回の一覧（予約一覧タブのプルダウン）
//	GET   /api/admin/gate/tickets/{key}                    照会（QR または予約番号）＋判定
//	POST  /api/admin/gate/tickets/lookup                   照会（キーを JSON 本文で渡す。QR をアクセスログに残さないため）
//	POST  /api/admin/gate/tickets/{id}/enter               入場を記録（入場可以外・二重入場は 409）
//	GET   /api/admin/gate/schedules/{id}/reservations      上映回の予約一覧
//	GET   /api/admin/gate/schedules/{id}/seats             座席マップ
//	PATCH /api/admin/gate/reservations/{id}/seats          座席変更（取られていたら 409）
//
// すべて adminauth.AdminOnly ＋ RequireRoles("manager", "staff") で保護する。
package admingate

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

// maxBodyBytes はリクエスト本文の上限（座席変更・照会の JSON は小さい）。
const maxBodyBytes = 4 << 10

// queryTimeout は1リクエストあたりの DB 処理の上限時間。
const queryTimeout = 5 * time.Second

// Handler は窓口 API のハンドラ。now はテストで差し替えられる。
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

func (h *Handler) nowJST() time.Time { return h.now().In(jst) }

// RegisterRoutes は /api/admin/gate 以下を登録する（backend/cmd/api/api.go から呼ぶ）。
func RegisterRoutes(r chi.Router, db *gorm.DB) {
	registerRoutes(r, db, NewHandler(db))
}

func registerRoutes(r chi.Router, db *gorm.DB, h *Handler) {
	r.Route("/api/admin/gate", func(gr chi.Router) {
		gr.Use(noStore)
		gr.Use(adminauth.AdminOnly(db))
		gr.Use(adminauth.RequireRoles("manager", "staff"))

		gr.Get("/schedules", h.ListSchedules)
		gr.Get("/schedules/{id}/reservations", h.ListReservations)
		gr.Get("/schedules/{id}/seats", h.SeatMap)
		gr.Post("/tickets/lookup", h.LookupByBody)
		gr.Get("/tickets/{key}", h.Lookup)
		gr.Post("/tickets/{id}/enter", h.Enter)
		gr.Patch("/reservations/{id}/seats", h.ChangeSeats)
	})
}

// noStore は窓口 API の応答をキャッシュさせない（認証エラーの応答も含む）。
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

// replyTxError はトランザクションのエラーを応答にする（apiError 以外は 500。DB の詳細は返さない）。
func replyTxError(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		reply(w, ae.code, ae.body)
		return
	}
	replyError(w, http.StatusInternalServerError, "database error")
}

// errNoSchedule は予約の上映回が見つからない（データ不整合）。500 にする。
var errNoSchedule = errors.New("schedule not found")

func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// ── 入力 ─────────────────────────────

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 || id > 1<<31-1 { // SERIAL（INTEGER）の範囲
		return 0, false
	}
	return id, true
}

// decodeJSON は本文を1つの JSON として読む（サイズ上限・未知のフィールド拒否・余分な値の拒否）。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("unsupported content type")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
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
