package main

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/miyaarekkusu/halcinema/backend/internal/ctxkeys"
)

// CORS：オリジンは "*" のまま（本番配置が決まるまでの未決事項。06 の 6-3 参照）。
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// parseMemberToken は会員 JWT を検証し member_id を返す。
// HS256 のみ。管理者トークン（typ=="admin"）や member_id が正の整数でないものは不可。
func parseMemberToken(tokenStr string) (int, bool) {
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		return []byte(os.Getenv("JWT_SECRET")), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		return 0, false
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return 0, false
	}
	if typ, _ := claims["typ"].(string); typ == "admin" {
		return 0, false
	}
	id, ok := claims["member_id"].(float64)
	if !ok || id < 1 || id > 2147483647 || id != float64(int64(id)) {
		return 0, false
	}
	return int(id), true
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
}

// optionalJWTMiddleware parses the JWT if present but doesn't reject requests without one.
// 管理者トークンや不正なトークンはゲスト扱いにする。
func optionalJWTMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			if id, ok := parseMemberToken(strings.TrimPrefix(authHeader, "Bearer ")); ok {
				r = r.WithContext(context.WithValue(r.Context(), ctxkeys.MemberIDKey, id))
			}
		}
		next.ServeHTTP(w, r)
	})
}

// jwtMiddleware は会員 JWT 必須。以前は member_id を無検査で型変換しており、
// 管理者トークンで panic（500）していたため、検証できなければ 401 を返す。
func jwtMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if !strings.HasPrefix(authHeader, "Bearer ") {
			writeUnauthorized(w)
			return
		}
		memberID, ok := parseMemberToken(strings.TrimPrefix(authHeader, "Bearer "))
		if !ok {
			writeUnauthorized(w)
			return
		}
		ctx := context.WithValue(r.Context(), ctxkeys.MemberIDKey, memberID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
