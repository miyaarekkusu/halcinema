// Package adminusers は G06 設定（管理者アカウント管理）の API（docs/admin/02 API 一覧、03 G06）。
//
//	GET   /api/admin/admins        管理者アカウントの一覧（パスワードのハッシュは返さない）
//	POST  /api/admin/admins        追加 {code, name, role, password, is_active?}
//	PATCH /api/admin/admins/{id}   変更 {name?, role?, is_active?, password?}（管理者IDは変更不可）
//
// すべて adminauth.AdminOnly ＋ RequireRoles("manager") で保護する。
// adminauth は毎リクエスト DB から管理者を読み直すため、無効化・ロール変更は
// 発行済みのトークンにも即時に効く（無効化された人の次のリクエストは 401）。
package adminusers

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

// maxBodyBytes はリクエスト本文の上限（アカウント1件分の JSON は小さい）。
const maxBodyBytes = 4 << 10

// queryTimeout は1リクエストあたりの DB 処理の上限時間。
const queryTimeout = 5 * time.Second

// Handler は管理者アカウント API のハンドラ。
type Handler struct {
	db *gorm.DB
}

// NewHandler はハンドラを作る。
func NewHandler(db *gorm.DB) *Handler { return &Handler{db: db} }

// RegisterRoutes は /api/admin/admins 以下を登録する（backend/cmd/api/api.go から呼ぶ）。
func RegisterRoutes(r chi.Router, db *gorm.DB) {
	h := NewHandler(db)
	r.Route("/api/admin/admins", func(ar chi.Router) {
		ar.Use(noStore)
		ar.Use(adminauth.AdminOnly(db))
		ar.Use(adminauth.RequireRoles("manager"))

		ar.Get("/", h.List)
		ar.Post("/", h.Create)
		ar.Patch("/{id}", h.Update)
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

// apiError はトランザクションの中・入力チェックから HTTP の応答を指定して抜けるためのエラー。
type apiError struct {
	status int
	body   map[string]any
}

func (e *apiError) Error() string { return http.StatusText(e.status) }

// newAPIError は {"error": msg, "code": code, ...extra} の応答を作る。code が空なら付けない。
func newAPIError(status int, code, msg string, extra map[string]any) *apiError {
	body := map[string]any{"error": msg}
	if code != "" {
		body["code"] = code
	}
	for k, v := range extra {
		body[k] = v
	}
	return &apiError{status: status, body: body}
}

// replyErr は apiError ならその内容、それ以外は 500 を返す（DB の詳細は返さない）。
func replyErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		reply(w, ae.status, ae.body)
		return
	}
	replyError(w, http.StatusInternalServerError, "database error")
}

// ── 入力 ─────────────────────────────

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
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
