package adminauth

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestValidRole(t *testing.T) {
	for _, v := range []string{"manager", "accounting", "staff"} {
		if !validRole(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"member", "planner", ""} {
		if validRole(v) {
			t.Fatalf("%q accepted", v)
		}
	}
}

func TestLoginBody(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"code":" A1 ","password":"pw"}`))
	c, p, e := readLogin(w, r)
	if e != nil || c != "A1" || p != "pw" {
		t.Fatalf("%q %q %v", c, p, e)
	}
	for _, body := range []string{
		`{"code":"A","password":"pw","unknown":1}`,
		`{"code":"A","password":"pw"} {}`,
		`{"code":"  ","password":"pw"}`,
		`{"code":"A","password":""}`,
	} {
		_, _, e = readLogin(httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if e == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestIssueTokenClaims(t *testing.T) {
	secret := []byte(strings.Repeat("s", 40))
	now := time.Now()
	signed, err := issueToken(Admin{ID: 3, Role: "staff"}, secret, now)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jwt.Parse(signed, func(*jwt.Token) (any, error) { return secret, nil })
	if err != nil {
		t.Fatal(err)
	}
	c := parsed.Claims.(jwt.MapClaims)
	if parsed.Method.Alg() != "HS256" || c["typ"] != "admin" || c["role"] != "staff" || c["admin_id"] != float64(3) {
		t.Fatalf("claims=%v alg=%s", c, parsed.Method.Alg())
	}
	if exp := int64(c["exp"].(float64)); exp != now.Add(8*time.Hour).Unix() {
		t.Fatalf("exp=%d", exp)
	}
	for _, k := range []string{"iat", "nbf"} {
		if _, ok := c[k]; !ok {
			t.Fatalf("missing %s", k)
		}
	}
	id, err := validateToken(signed, secret)
	if err != nil || id != 3 {
		t.Fatalf("id=%d err=%v", id, err)
	}
}

func TestTokenValidation(t *testing.T) {
	secret := []byte(strings.Repeat("s", 40))
	future := time.Now().Add(time.Hour).Unix()
	past := time.Now().Add(-time.Hour).Unix()
	cases := []struct {
		name   string
		method jwt.SigningMethod
		claims jwt.MapClaims
		valid  bool
	}{
		{"有効", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "role": "manager", "typ": "admin", "exp": future}, true},
		{"会員トークン", jwt.SigningMethodHS256, jwt.MapClaims{"member_id": 7, "exp": future}, false},
		{"会員トークン+admin_id", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "member_id": 7, "exp": future}, false},
		{"typ違い", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "typ": "member", "exp": future}, false},
		{"旧token_type", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "token_type": "admin", "exp": future}, false},
		{"期限切れ", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "typ": "admin", "exp": past}, false},
		{"exp無し", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 7, "typ": "admin"}, false},
		{"HS512", jwt.SigningMethodHS512, jwt.MapClaims{"admin_id": 7, "typ": "admin", "exp": future}, false},
		{"admin_id 0", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 0, "typ": "admin", "exp": future}, false},
		{"admin_id 小数", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": 1.5, "typ": "admin", "exp": future}, false},
		{"admin_id 文字列", jwt.SigningMethodHS256, jwt.MapClaims{"admin_id": "7", "typ": "admin", "exp": future}, false},
	}
	for _, c := range cases {
		signed, e := jwt.NewWithClaims(c.method, c.claims).SignedString(secret)
		if e != nil {
			t.Fatal(e)
		}
		_, e = validateToken(signed, secret)
		if (e == nil) != c.valid {
			t.Errorf("%s: err=%v", c.name, e)
		}
	}
	// 別の秘密鍵で署名
	signed, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, cases[0].claims).SignedString([]byte(strings.Repeat("x", 40)))
	if _, e := validateToken(signed, secret); e == nil {
		t.Error("wrong secret accepted")
	}
	// alg=none
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, cases[0].claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, e := validateToken(none, secret); e == nil {
		t.Error("alg none accepted")
	}
}

func TestAdminActive(t *testing.T) {
	if !(Admin{IsActive: 1}).Active() || (Admin{IsActive: 0}).Active() {
		t.Fatal("Active() wrong")
	}
}

func TestDummyHash(t *testing.T) {
	if len(getDummyHash()) == 0 {
		t.Fatal("dummy hash not generated")
	}
}
