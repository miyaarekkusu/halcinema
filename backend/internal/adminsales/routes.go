// Package adminsales は G02 ダッシュボード・G05 売上・精算の管理 API（docs/admin/02 C、03 G02・G05）。
//
//	GET    /api/admin/dashboard?date=YYYY-MM-DD              全ロール        その日の速報・上映・アラート
//	GET    /api/admin/sales?from=&to=&group=day|movie|screen manager,accounting 売上集計
//	GET    /api/admin/closings?month=YYYY-MM                 manager,accounting 日次締めタブの一覧
//	POST   /api/admin/closings/{date}                        manager,accounting 日次締め（締め済みは 409）
//	DELETE /api/admin/closings/{date}                        manager            締め解除
//	POST   /api/admin/settlements/calculate?month=YYYY-MM    manager,accounting 下書きの作成・再計算
//	GET    /api/admin/settlements?month=YYYY-MM              manager,accounting 精算一覧
//	GET    /api/admin/settlements/export?month=YYYY-MM       manager,accounting 精算書 CSV（確定・支払済のみ）
//	PATCH  /api/admin/settlements/{id}                       manager            承認（0→1）／支払済（1→2）
//
// 売上の定義（02 C）：
//   - チケット = t_RESERVATION_DETAIL.f_ticket_price（t_RESERVATION.f_payment_status = 1）、上映日 t_SCHEDULE.f_show_date に計上
//   - フード／グッズ = f_quantity × f_unit_price（t_GOODS_ORDER.f_order_status <> 3）、f_ordered_at の日付、f_category で区別
//   - 入場者数 = t_TICKET.f_ticket_status = 2 の予約の明細行数（上映日）
//
// 「今日」は Asia/Tokyo。
package adminsales

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi"
	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// queryTimeout は1リクエストあたりの DB 処理の上限時間（集計は少し重いので長め）。
const queryTimeout = 10 * time.Second

// maxBodyBytes はリクエスト本文の上限（PATCH の JSON は小さい）。
const maxBodyBytes = 4 << 10

// ロール
const (
	roleManager    = "manager"
	roleAccounting = "accounting"
	roleStaff      = "staff"
)

// Handler は売上・精算 API のハンドラ。now はテストで差し替えられる。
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

func (h *Handler) todayJST() string { return h.nowJST().Format(dateLayout) }

// RegisterRoutes はダッシュボード・売上・締め・精算のルートを登録する（backend/cmd/api/api.go から呼ぶ）。
// 他パッケージと /api/admin を共有するため r.Route ではなく r.Group＋フルパスで登録する。
func RegisterRoutes(r chi.Router, db *gorm.DB) {
	registerRoutes(r, db, NewHandler(db))
}

func registerRoutes(r chi.Router, db *gorm.DB, h *Handler) {
	r.Group(func(g chi.Router) {
		g.Use(noStore)
		g.Use(adminauth.AdminOnly(db))

		all := adminauth.RequireRoles(roleManager, roleAccounting, roleStaff)
		money := adminauth.RequireRoles(roleManager, roleAccounting)
		manager := adminauth.RequireRoles(roleManager)

		g.With(all).Get("/api/admin/dashboard", h.Dashboard)

		g.With(money).Get("/api/admin/sales", h.Sales)

		g.With(money).Get("/api/admin/closings", h.ListClosings)
		g.With(money).Post("/api/admin/closings/{date}", h.CreateClosing)
		g.With(manager).Delete("/api/admin/closings/{date}", h.DeleteClosing)

		g.With(money).Post("/api/admin/settlements/calculate", h.CalculateSettlements)
		g.With(money).Get("/api/admin/settlements", h.ListSettlements)
		g.With(money).Get("/api/admin/settlements/export", h.ExportSettlements)
		g.With(manager).Patch("/api/admin/settlements/{id}", h.UpdateSettlement)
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

// replyTxError はエラーを応答にする（apiError 以外は 500。DB の詳細は返さない）。
func replyTxError(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		reply(w, ae.code, ae.body)
		return
	}
	replyError(w, http.StatusInternalServerError, "database error")
}

// 書き込んだ直後に読み直せなかった（同じトランザクション内なので通常は起きない）。500 にする。
var (
	errClosingVanished    = errors.New("closing not found after insert")
	errSettlementVanished = errors.New("settlement not found after update")
)

// ── 入力 ─────────────────────────────

func pathID(r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 || id > 1<<31-1 { // SERIAL（INTEGER）の範囲
		return 0, false
	}
	return id, true
}

// monthParam は ?month=YYYY-MM（省略時は今月 JST）。
func (h *Handler) monthParam(r *http.Request) (month, first, last string, err error) {
	month = r.URL.Query().Get("month")
	if month == "" {
		month = h.nowJST().Format("2006-01")
	}
	first, last, err = parseMonth(month)
	return month, first, last, err
}
