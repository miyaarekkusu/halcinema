package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/miyaarekkusu/halcinema/backend/internal/ctxkeys"
)

const testSecret = "test-secret-0123456789-0123456789-abcdef"

func sign(t *testing.T, m jwt.SigningMethod, c jwt.MapClaims) string {
	t.Helper()
	s, err := jwt.NewWithClaims(m, c).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// memberEcho は ctx の member_id の有無を返すハンドラー。
func memberEcho(got *any) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*got = r.Context().Value(ctxkeys.MemberIDKey)
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestJWTMiddleware(t *testing.T) {
	t.Setenv("JWT_SECRET", testSecret)
	exp := time.Now().Add(time.Hour).Unix()
	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"会員トークン", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 42, "exp": exp}), 204},
		{"管理者トークン", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 1, "role": "manager", "typ": "admin", "exp": exp}), 401},
		{"typ=admin+member_id", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 42, "typ": "admin", "exp": exp}), 401},
		{"member_id 文字列", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": "42", "exp": exp}), 401},
		{"member_id 0", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 0, "exp": exp}), 401},
		{"HS512", "Bearer " + sign(t, jwt.SigningMethodHS512, jwt.MapClaims{"member_id": 42, "exp": exp}), 401},
		{"期限切れ", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 42, "exp": time.Now().Add(-time.Hour).Unix()}), 401},
		{"ヘッダー無し", "", 401},
		{"壊れたトークン", "Bearer abc.def.ghi", 401},
	}
	for _, c := range cases {
		var got any
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/me", nil)
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("%s: panic %v", c.name, p)
				}
			}()
			jwtMiddleware(memberEcho(&got)).ServeHTTP(rec, req)
		}()
		if rec.Code != c.want {
			t.Errorf("%s: status=%d want=%d", c.name, rec.Code, c.want)
			continue
		}
		if c.want == 204 && got != 42 {
			t.Errorf("%s: member_id=%v", c.name, got)
		}
		if c.want == 401 {
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("%s: content-type=%q", c.name, ct)
			}
			if body := strings.TrimSpace(rec.Body.String()); body != `{"error":"unauthorized"}` {
				t.Errorf("%s: body=%q", c.name, body)
			}
		}
	}
}

func TestOptionalJWTMiddleware(t *testing.T) {
	t.Setenv("JWT_SECRET", testSecret)
	exp := time.Now().Add(time.Hour).Unix()
	cases := []struct {
		name   string
		header string
		want   any
	}{
		{"会員", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 42, "exp": exp}), 42},
		{"管理者はゲスト扱い", "Bearer " + sign(t, jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 1, "typ": "admin", "exp": exp}), nil},
		{"HS512はゲスト扱い", "Bearer " + sign(t, jwt.SigningMethodHS512, jwt.MapClaims{"member_id": 42, "exp": exp}), nil},
		{"ゲスト", "", nil},
	}
	for _, c := range cases {
		var got any
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/movies", nil)
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		optionalJWTMiddleware(memberEcho(&got)).ServeHTTP(rec, req)
		if rec.Code != 204 || got != c.want {
			t.Errorf("%s: status=%d member_id=%v want=%v", c.name, rec.Code, got, c.want)
		}
	}
}

func TestCORSAllowsPatch(t *testing.T) {
	rec := httptest.NewRecorder()
	corsMiddleware(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/", nil))
	if rec.Code != 204 || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "PATCH") {
		t.Fatalf("status=%d methods=%q", rec.Code, rec.Header().Get("Access-Control-Allow-Methods"))
	}
}
