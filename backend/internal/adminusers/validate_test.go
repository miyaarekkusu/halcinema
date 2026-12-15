package adminusers

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }

func TestCheckCode(t *testing.T) {
	tests := []struct {
		code string
		ok   bool
	}{
		{"admin", true},
		{"abcd", true},
		{"Staff03", true},
		{strings.Repeat("a", 20), true},
		{"", false},
		{"abc", false},
		{strings.Repeat("a", 21), false},
		{"staff-01", false},
		{"staff_01", false},
		{"ｓｔａｆｆ", false},
		{"st aff", false},
	}
	for _, tc := range tests {
		if got := checkCode(tc.code) == ""; got != tc.ok {
			t.Errorf("checkCode(%q) ok=%v, want %v", tc.code, got, tc.ok)
		}
	}
}

func TestCheckName(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"山田 太郎", true},
		{strings.Repeat("あ", 50), true},
		{strings.Repeat("あ", 51), false},
		{"", false},
		{"a\nb", false},
		{"a\x00b", false},
		{string([]byte{0xff, 0xfe}), false},
	}
	for _, tc := range tests {
		if got := checkName(tc.name) == ""; got != tc.ok {
			t.Errorf("checkName(%q) ok=%v, want %v", tc.name, got, tc.ok)
		}
	}
}

func TestCheckRole(t *testing.T) {
	for _, r := range []string{"manager", "accounting", "staff"} {
		if m := checkRole(r); m != "" {
			t.Errorf("checkRole(%q) = %q", r, m)
		}
	}
	for _, r := range []string{"", "Manager", "admin", "staff "} {
		if checkRole(r) == "" {
			t.Errorf("checkRole(%q) should fail", r)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	tests := []struct {
		pw, code string
		ok       bool
	}{
		{"abcd1234", "", true},
		{"パスワードabc12345", "", true},
		{"Abcdefg1", "staff01", true},
		{"", "", false},
		{"abc1234", "", false},                     // 7文字
		{"abcdefgh", "", false},                    // 数字なし
		{"12345678", "", false},                    // 英字なし
		{"ａｂｃｄ１２３４", "", false},                    // 全角英数は英字・数字に数えない
		{"abcd123\t", "", false},                   // 制御文字
		{strings.Repeat("a", 72) + "1", "", false}, // 73 バイト
		{strings.Repeat("a", 71) + "1", "", true},  // 72 バイト
		{"Staff0123", "staff0123", false},          // 管理者IDと同じ
	}
	for _, tc := range tests {
		if got := checkPassword(tc.pw, tc.code) == ""; got != tc.ok {
			t.Errorf("checkPassword(%q,%q) ok=%v, want %v (%s)", tc.pw, tc.code, got, tc.ok, checkPassword(tc.pw, tc.code))
		}
	}
}

func TestValidateCreate(t *testing.T) {
	good := createBody{Code: " staff04 ", Name: " 佐藤 ", Role: "staff", Password: "abcd1234"}
	in, err := validateCreate(good)
	if err != nil {
		t.Fatalf("unexpected error: %v", err.body)
	}
	if in.Code != "staff04" || in.Name != "佐藤" || !in.Active {
		t.Errorf("got %+v", in)
	}
	in, err = validateCreate(createBody{Code: "staff04", Name: "a", Role: "staff", Password: "abcd1234", IsActive: boolp(false)})
	if err != nil || in.Active {
		t.Errorf("is_active=false not applied: %+v %v", in, err)
	}

	tests := []struct {
		name   string
		body   createBody
		fields []string
	}{
		{"all empty", createBody{}, []string{"code", "name", "role", "password"}},
		{"bad code", createBody{Code: "a!", Name: "a", Role: "staff", Password: "abcd1234"}, []string{"code"}},
		{"bad role", createBody{Code: "abcd", Name: "a", Role: "root", Password: "abcd1234"}, []string{"role"}},
		{"weak password", createBody{Code: "abcd", Name: "a", Role: "staff", Password: "password"}, []string{"password"}},
		{"password = code", createBody{Code: "abcd1234", Name: "a", Role: "staff", Password: "ABCD1234"}, []string{"password"}},
	}
	for _, tc := range tests {
		_, err := validateCreate(tc.body)
		if err == nil {
			t.Errorf("%s: expected error", tc.name)
			continue
		}
		if err.status != http.StatusBadRequest {
			t.Errorf("%s: status %d", tc.name, err.status)
		}
		fields, _ := err.body["fields"].(map[string]string)
		if len(fields) != len(tc.fields) {
			t.Errorf("%s: fields %v, want %v", tc.name, fields, tc.fields)
		}
		for _, f := range tc.fields {
			if fields[f] == "" {
				t.Errorf("%s: missing field error %q (%v)", tc.name, f, fields)
			}
		}
	}
}

func TestValidatePatch(t *testing.T) {
	tests := []struct {
		name    string
		body    patchBody
		wantErr bool
		check   func(adminPatch) bool
	}{
		{"empty body", patchBody{}, true, nil},
		{"empty password only = no change", patchBody{Password: strp("")}, true, nil},
		{"name only", patchBody{Name: strp(" 新しい名前 ")}, false, func(p adminPatch) bool { return *p.Name == "新しい名前" && p.Role == nil }},
		{"blank name", patchBody{Name: strp("  ")}, true, nil},
		{"bad role", patchBody{Role: strp("owner")}, true, nil},
		{"deactivate", patchBody{IsActive: boolp(false)}, false, func(p adminPatch) bool { return p.Active != nil && !*p.Active }},
		{"weak password", patchBody{Password: strp("short1")}, true, nil},
		{"password reset", patchBody{Password: strp("newpass123")}, false, func(p adminPatch) bool { return *p.Password == "newpass123" }},
		{"empty password ignored with name", patchBody{Name: strp("a"), Password: strp("")}, false, func(p adminPatch) bool { return p.Password == nil }},
	}
	for _, tc := range tests {
		p, err := validatePatch(tc.body, "")
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", tc.name, err, tc.wantErr)
			continue
		}
		if err == nil && tc.check != nil && !tc.check(p) {
			t.Errorf("%s: unexpected patch %+v", tc.name, p)
		}
	}
	if _, err := validatePatch(patchBody{Password: strp("Staff0123")}, "staff0123"); err == nil {
		t.Error("password equal to code should be rejected")
	}
}

func TestCheckUpdateGuard(t *testing.T) {
	mgr := adminState{Role: "manager", Active: true}
	mgrOff := adminState{Role: "manager", Active: false}
	staff := adminState{Role: "staff", Active: true}
	staffOff := adminState{Role: "staff", Active: false}
	acct := adminState{Role: "accounting", Active: true}

	tests := []struct {
		name           string
		actor, target  int64
		before, after  adminState
		activeManagers int
		wantCode       string // "" = 許可
	}{
		{"self name/password only", 1, 1, mgr, mgr, 1, ""},
		{"self demote", 1, 1, mgr, staff, 3, codeSelfChange},
		{"self deactivate", 1, 1, mgr, mgrOff, 3, codeSelfChange},
		{"self demote+deactivate", 1, 1, mgr, staffOff, 3, codeSelfChange},
		{"other manager demote, 2 managers", 1, 2, mgr, acct, 2, ""},
		{"other manager deactivate, 2 managers", 1, 2, mgr, mgrOff, 2, ""},
		{"last manager demote", 1, 2, mgr, staff, 1, codeLastManager},
		{"last manager deactivate", 1, 2, mgr, mgrOff, 1, codeLastManager},
		{"count 0 (stale) still blocks", 1, 2, mgr, staff, 0, codeLastManager},
		{"inactive manager demote is fine", 1, 2, mgrOff, staffOff, 1, ""},
		{"promote staff", 1, 3, staff, mgr, 1, ""},
		{"deactivate staff", 1, 3, staff, staffOff, 1, ""},
		{"reactivate staff", 1, 3, staffOff, staff, 1, ""},
		{"reactivate manager", 1, 2, mgrOff, mgr, 1, ""},
		{"manager stays manager", 1, 2, mgr, mgr, 1, ""},
	}
	for _, tc := range tests {
		err := checkUpdateGuard(tc.actor, tc.target, tc.before, tc.after, tc.activeManagers)
		got := ""
		if err != nil {
			got, _ = err.body["code"].(string)
			if err.status != http.StatusConflict {
				t.Errorf("%s: status %d, want 409", tc.name, err.status)
			}
		}
		if got != tc.wantCode {
			t.Errorf("%s: code=%q, want %q", tc.name, got, tc.wantCode)
		}
	}
	// M11 の文言
	err := checkUpdateGuard(1, 1, mgr, staff, 3)
	if err == nil || err.body["error"] != "自分自身のロール変更・無効化はできません" {
		t.Errorf("M11 message: %v", err)
	}
}

func TestPatchApply(t *testing.T) {
	s := adminState{Role: "manager", Active: true}
	if got := (adminPatch{}).apply(s); got != s {
		t.Errorf("empty patch changed state: %+v", got)
	}
	got := adminPatch{Role: strp("staff"), Active: boolp(false)}.apply(s)
	if got.Role != "staff" || got.Active {
		t.Errorf("apply: %+v", got)
	}
}

// 操作ログの detail にパスワード・ハッシュが入らないこと
func TestLogDetailHasNoPassword(t *testing.T) {
	const pw = "SecretPw123"
	in := newAdmin{Code: "staff09", Name: "テスト", Role: "staff", Password: pw, Active: true}
	before := adminState{Role: "staff", Active: true}
	details := []map[string]any{
		createLogDetail(in),
		updateLogDetail("staff09", "テスト", before, adminPatch{Password: strp(pw)}),
		updateLogDetail("staff09", "テスト", before, adminPatch{Name: strp("新"), Role: strp("manager"), Active: boolp(false), Password: strp(pw)}),
	}
	for i, d := range details {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if strings.Contains(s, pw) || strings.Contains(strings.ToLower(s), "$2a$") || strings.Contains(s, `"password"`) {
			t.Errorf("detail %d leaks password: %s", i, s)
		}
	}
	d := details[2]
	if d["password_reset"] != true {
		t.Errorf("password_reset flag missing: %v", d)
	}
	changes := d["changes"].(map[string]any)
	for _, k := range []string{"name", "role", "is_active"} {
		if _, ok := changes[k]; !ok {
			t.Errorf("change %q missing: %v", k, changes)
		}
	}
	// 変わっていない項目は changes に入れない
	d2 := updateLogDetail("staff09", "テスト", before, adminPatch{Name: strp("テスト"), Role: strp("staff")})
	if len(d2["changes"].(map[string]any)) != 0 || d2["password_reset"] != false {
		t.Errorf("unchanged fields logged: %v", d2)
	}
}
