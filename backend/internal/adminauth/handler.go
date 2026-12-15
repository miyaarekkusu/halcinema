// Package adminauth は管理者認証（02-A）を実装する。会員認証（internal/auth）には手を入れない。
package adminauth

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// TokenTTL は管理者 JWT の有効期限（02-A：8時間）。
const TokenTTL = 8 * time.Hour

// tokenType は管理者 JWT の typ クレーム。会員 JWT と区別するために必須。
const tokenType = "admin"

type Handler struct{ DB *gorm.DB }

func NewHandler(db *gorm.DB) *Handler { return &Handler{DB: db} }

// Admin は t_ADMIN の1行。
type Admin struct {
	ID          int64      `gorm:"column:f_admin_id;primaryKey"`
	Code        string     `gorm:"column:f_admin_code"`
	Name        string     `gorm:"column:f_admin_name"`
	Password    string     `gorm:"column:f_password"`
	Role        string     `gorm:"column:f_role"`
	IsActive    int16      `gorm:"column:f_is_active"`     // 1:有効 0:無効
	LastLoginAt *time.Time `gorm:"column:f_last_login_at"` // 最終ログイン日時
}

func (Admin) TableName() string { return "t_admin" }

// Active は有効なアカウントかどうか。
func (a Admin) Active() bool { return a.IsActive == 1 }

func jsonResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func errorResponse(w http.ResponseWriter, status int, msg string) {
	jsonResponse(w, status, map[string]string{"error": msg})
}

func readLogin(w http.ResponseWriter, r *http.Request) (string, string, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		return "", "", err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return "", "", errors.New("extra data")
	}
	code := strings.TrimSpace(req.Code)
	if code == "" || len(code) > 64 || req.Password == "" || len(req.Password) > 1024 {
		return "", "", errors.New("invalid fields")
	}
	return code, req.Password, nil
}

func validRole(role string) bool { return role == "manager" || role == "accounting" || role == "staff" }

func signingSecret() ([]byte, bool) {
	secret := os.Getenv("JWT_SECRET")
	return []byte(secret), len(secret) >= 32
}

// 存在しない ID でも bcrypt 照合を1回行い、応答時間から ID の有無を推測されにくくする。
var (
	dummyHashOnce sync.Once
	dummyHash     []byte
)

func getDummyHash() []byte {
	dummyHashOnce.Do(func() {
		h, err := bcrypt.GenerateFromPassword([]byte("halcinema-dummy-password"), bcrypt.DefaultCost)
		if err == nil {
			dummyHash = h
		}
	})
	return dummyHash
}

// issueToken は管理者 JWT（HS256）を発行する。
func issueToken(a Admin, secret []byte, now time.Time) (string, error) {
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"admin_id": a.ID,
		"role":     a.Role,
		"typ":      tokenType,
		"iat":      now.Unix(),
		"nbf":      now.Unix(),
		"exp":      now.Add(TokenTTL).Unix(),
	})
	return token.SignedString(secret)
}

// Login は POST /api/admin/auth/login。
// ID 不明・パスワード違い・無効アカウントはすべて同じ 401 "invalid credentials"（M01）を返す。
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	code, password, err := readLogin(w, r)
	if err != nil {
		errorResponse(w, http.StatusBadRequest, "invalid request")
		return
	}
	secret, ok := signingSecret()
	if !ok || h.DB == nil {
		errorResponse(w, http.StatusServiceUnavailable, "authentication unavailable")
		return
	}
	var a Admin
	err = h.DB.Where("f_admin_code = ?", code).First(&a).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			_ = bcrypt.CompareHashAndPassword(getDummyHash(), []byte(password))
			errorResponse(w, http.StatusUnauthorized, "invalid credentials")
		} else {
			errorResponse(w, http.StatusServiceUnavailable, "authentication unavailable")
		}
		return
	}
	// パスワード照合を先に必ず行い、無効・ロール不正でも同じメッセージにする（アカウントの状態を漏らさない）
	pwErr := bcrypt.CompareHashAndPassword([]byte(a.Password), []byte(password))
	if pwErr != nil || !a.Active() || !validRole(a.Role) {
		errorResponse(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	now := time.Now()
	signed, err := issueToken(a, secret, now)
	if err != nil {
		errorResponse(w, http.StatusInternalServerError, "token error")
		return
	}
	// 最終ログイン日時と操作ログ。失敗してもログイン自体は成功させる（サーバーログに残す）
	if err := h.DB.Model(&Admin{}).Where("f_admin_id = ?", a.ID).Update("f_last_login_at", now).Error; err != nil {
		log.Printf("adminauth: update last_login_at failed admin_id=%d: %v", a.ID, err)
	}
	if err := WriteLog(h.DB, a.ID, "login", "", nil); err != nil {
		log.Printf("adminauth: write login log failed admin_id=%d: %v", a.ID, err)
	}
	jsonResponse(w, http.StatusOK, map[string]any{"token": signed, "code": a.Code, "name": a.Name, "role": a.Role})
}

// validateToken は管理者 JWT を検証し admin_id を返す。
// HS256 のみ・exp 必須・typ=="admin" 必須（会員トークンは拒否）。
func validateToken(raw string, secret []byte) (int64, error) {
	parsed, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) { return secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !parsed.Valid {
		return 0, errors.New("invalid token")
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok || claims["typ"] != tokenType {
		return 0, errors.New("not admin")
	}
	id, ok := claims["admin_id"].(float64)
	if !ok || id < 1 || id > 9007199254740991 || id != float64(int64(id)) {
		return 0, errors.New("invalid id")
	}
	return int64(id), nil
}

// authenticate は Authorization ヘッダーから管理者を特定する（AdminOnly と Me で共通）。
// ロールは DB の値を正とする。戻り値の status が 0 以外ならそのままエラー応答する。
func authenticate(db *gorm.DB, r *http.Request) (Admin, int, string) {
	secret, ok := signingSecret()
	if !ok || db == nil {
		return Admin{}, http.StatusServiceUnavailable, "authentication unavailable"
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		return Admin{}, http.StatusUnauthorized, "unauthorized"
	}
	id, err := validateToken(strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")), secret)
	if err != nil {
		return Admin{}, http.StatusUnauthorized, "unauthorized"
	}
	var a Admin
	if err := db.First(&a, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Admin{}, http.StatusUnauthorized, "unauthorized"
		}
		return Admin{}, http.StatusServiceUnavailable, "authentication unavailable"
	}
	if !a.Active() {
		// 無効化されたアカウントは発行済みトークンも使えない
		return Admin{}, http.StatusUnauthorized, "unauthorized"
	}
	if !validRole(a.Role) {
		return Admin{}, http.StatusForbidden, "forbidden"
	}
	return a, 0, ""
}

// Me は GET /api/admin/me。フロントは logged_in を見る。
func (h *Handler) Me(w http.ResponseWriter, r *http.Request) {
	a, status, msg := authenticate(h.DB, r)
	if status != 0 {
		errorResponse(w, status, msg)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"logged_in": true, "code": a.Code, "name": a.Name, "role": a.Role})
}
