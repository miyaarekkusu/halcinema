package adminauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminOnlyWithoutDB(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("a", 40))
	called := false
	h := AdminOnly(nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/admin", nil))
	if rec.Code != 503 || called {
		t.Fatalf("status=%d called=%v", rec.Code, called)
	}
}

func TestAdminOnlyShortSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "short")
	rec := httptest.NewRecorder()
	AdminOnly(nil)(http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest("GET", "/admin", nil))
	if rec.Code != 503 {
		t.Fatalf("status=%d", rec.Code)
	}
}

func TestRequireRoles(t *testing.T) {
	h := RequireRoles("manager", "staff")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	cases := []struct {
		name string
		ctx  context.Context
		want int
	}{
		{"principal無し", context.Background(), 401},
		{"ロール外", context.WithValue(context.Background(), adminContextKey{}, Principal{ID: 1, Role: "accounting"}), 403},
		{"許可", context.WithValue(context.Background(), adminContextKey{}, Principal{ID: 1, Role: "staff"}), 204},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil).WithContext(c.ctx))
		if rec.Code != c.want {
			t.Errorf("%s: status=%d want=%d", c.name, rec.Code, c.want)
		}
		if c.want != 204 && !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s: content-type=%q", c.name, rec.Header().Get("Content-Type"))
		}
	}
}

func TestPrincipalFromContext(t *testing.T) {
	if _, ok := PrincipalFromContext(context.Background()); ok {
		t.Fatal("empty ctx returned principal")
	}
	p := Principal{ID: 2, Role: "manager", Code: "M01"}
	got, ok := PrincipalFromContext(context.WithValue(context.Background(), adminContextKey{}, p))
	if !ok || got != p {
		t.Fatalf("got=%v ok=%v", got, ok)
	}
}
