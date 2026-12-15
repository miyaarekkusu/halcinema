package adminauth

import (
	"context"
	"net/http"

	"gorm.io/gorm"
)

type adminContextKey struct{}

// Principal は認証済み管理者（ctx に入る）。Role は DB の値。
type Principal struct {
	ID   int64
	Role string
	Code string
}

// AdminOnly は保護対象の管理APIにのみ適用する。
// 会員用JWT（typ が admin でない）・無効アカウントは 401、ロール不正は 403。
func AdminOnly(db *gorm.DB) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a, status, msg := authenticate(db, r)
			if status != 0 {
				errorResponse(w, status, msg)
				return
			}
			principal := Principal{ID: a.ID, Role: a.Role, Code: a.Code}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), adminContextKey{}, principal)))
		})
	}
}

// PrincipalFromContext は AdminOnly が ctx に入れた管理者を取り出す。
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(adminContextKey{}).(Principal)
	return p, ok
}

// RequireRoles はAdminOnlyの内側で使用する。principal が無ければ 401、ロール外は 403。
func RequireRoles(roles ...string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(roles))
	for _, role := range roles {
		allowed[role] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := PrincipalFromContext(r.Context())
			if !ok {
				errorResponse(w, http.StatusUnauthorized, "unauthorized")
				return
			}
			if !allowed[principal.Role] {
				errorResponse(w, http.StatusForbidden, "forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
