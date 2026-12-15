package adminusers

import (
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 入力チェックと更新可否の判定（DB を使わない純粋なロジック。テストしやすいよう分離）。
//
// チェック内容（03 G06 の項目表・admin/settings.js のチェックに合わせる）：
//   - 管理者ID：半角英数 4〜20 文字（DB は VARCHAR(50)）。大文字小文字違いも重複とみなす
//   - 名前：前後の空白を除いて 1〜50 文字（VARCHAR(50)）。制御文字は不可
//   - ロール：manager／accounting／staff（ck_admin_role）
//   - パスワード：8 文字以上・英字と数字を両方含む・72 バイト以下（bcrypt の上限）・制御文字不可・
//     管理者IDと同じ文字列は不可。編集時は空欄（または省略）なら変更しない

// メッセージ（03 4章）
const (
	msgSaved        = "保存しました"                           // M12
	msgSelfChange   = "自分自身のロール変更・無効化はできません"             // M11
	msgLastManager  = "有効な支配人が1人だけのため、この管理者を無効化・降格できません" // settings.js と同じ文言
	msgDuplicate    = "この管理者IDはすでに使われています"
	msgInvalidInput = "入力内容を確認してください"
	msgNotFound     = "管理者が見つかりません"
)

// 応答の code（フロントが文言に頼らず分岐できるように）
const (
	codeSelfChange   = "M11"
	codeLastManager  = "last_manager"
	codeDuplicate    = "duplicate_code"
	codeInvalidInput = "invalid_input"
	codeNotFound     = "not_found"
)

const (
	minPasswordRunes = 8
	maxPasswordBytes = 72 // bcrypt は 72 バイトを超えるとエラー
	maxNameRunes     = 50
)

var codePattern = regexp.MustCompile(`^[A-Za-z0-9]{4,20}$`)

func validRole(role string) bool { return role == "manager" || role == "accounting" || role == "staff" }

// createBody は POST の本文。is_active は省略時 true。
type createBody struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	Password string `json:"password"`
	IsActive *bool  `json:"is_active"`
}

// patchBody は PATCH の本文。省略（または null）した項目は変更しない。password は空文字でも変更しない。
type patchBody struct {
	Name     *string `json:"name"`
	Role     *string `json:"role"`
	IsActive *bool   `json:"is_active"`
	Password *string `json:"password"`
}

// newAdmin は検証済みの追加内容。
type newAdmin struct {
	Code     string
	Name     string
	Role     string
	Password string
	Active   bool
}

// adminPatch は検証済みの変更内容（nil は変更なし）。
type adminPatch struct {
	Name     *string
	Role     *string
	Active   *bool
	Password *string
}

func (p adminPatch) empty() bool {
	return p.Name == nil && p.Role == nil && p.Active == nil && p.Password == nil
}

func checkCode(code string) string {
	switch {
	case code == "":
		return "管理者IDを入力してください"
	case !codePattern.MatchString(code):
		return "半角英数4〜20文字で入力してください"
	}
	return ""
}

func checkName(name string) string {
	switch {
	case name == "":
		return "名前を入力してください"
	case !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxNameRunes:
		return "50文字以内で入力してください"
	case hasControl(name):
		return "使用できない文字が含まれています"
	}
	return ""
}

func checkRole(role string) string {
	if role == "" {
		return "ロールを選択してください"
	}
	if !validRole(role) {
		return "ロールが正しくありません"
	}
	return ""
}

// checkPassword はパスワードの方針をチェックする。code は管理者ID（同じ文字列を禁止するため。空なら比較しない）。
func checkPassword(pw, code string) string {
	if pw == "" {
		return "パスワードを入力してください"
	}
	if !utf8.ValidString(pw) || hasControl(pw) {
		return "使用できない文字が含まれています"
	}
	if utf8.RuneCountInString(pw) < minPasswordRunes || !hasASCIILetter(pw) || !hasDigit(pw) {
		return "8文字以上で、英字と数字を混在させてください"
	}
	if len(pw) > maxPasswordBytes {
		return "パスワードが長すぎます（72バイト以内）"
	}
	if code != "" && strings.EqualFold(pw, code) {
		return "管理者IDと同じパスワードは使えません"
	}
	return ""
}

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasASCIILetter(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

// invalid は項目ごとのエラーを 400 にする。
func invalid(fields map[string]string) *apiError {
	return newAPIError(http.StatusBadRequest, codeInvalidInput, msgInvalidInput, map[string]any{"fields": fields})
}

// validateCreate は POST の本文を検証する。
func validateCreate(b createBody) (newAdmin, *apiError) {
	code := strings.TrimSpace(b.Code)
	name := strings.TrimSpace(b.Name)
	role := strings.TrimSpace(b.Role)
	fields := map[string]string{}
	if m := checkCode(code); m != "" {
		fields["code"] = m
	}
	if m := checkName(name); m != "" {
		fields["name"] = m
	}
	if m := checkRole(role); m != "" {
		fields["role"] = m
	}
	if m := checkPassword(b.Password, code); m != "" {
		fields["password"] = m
	}
	if len(fields) > 0 {
		return newAdmin{}, invalid(fields)
	}
	active := true
	if b.IsActive != nil {
		active = *b.IsActive
	}
	return newAdmin{Code: code, Name: name, Role: role, Password: b.Password, Active: active}, nil
}

// validatePatch は PATCH の本文を検証する。password のチェックで管理者IDと比べるため、
// 対象の管理者IDが分かってから呼ぶ（code が空なら比較しない）。
func validatePatch(b patchBody, code string) (adminPatch, *apiError) {
	var p adminPatch
	fields := map[string]string{}
	if b.Name != nil {
		name := strings.TrimSpace(*b.Name)
		if m := checkName(name); m != "" {
			fields["name"] = m
		} else {
			p.Name = &name
		}
	}
	if b.Role != nil {
		role := strings.TrimSpace(*b.Role)
		if m := checkRole(role); m != "" {
			fields["role"] = m
		} else {
			p.Role = &role
		}
	}
	if b.IsActive != nil {
		v := *b.IsActive
		p.Active = &v
	}
	if b.Password != nil && *b.Password != "" { // 空欄なら変更しない（03 G06）
		if m := checkPassword(*b.Password, code); m != "" {
			fields["password"] = m
		} else {
			pw := *b.Password
			p.Password = &pw
		}
	}
	if len(fields) > 0 {
		return adminPatch{}, invalid(fields)
	}
	if p.empty() {
		return adminPatch{}, newAPIError(http.StatusBadRequest, codeInvalidInput, "変更する項目がありません", nil)
	}
	return p, nil
}

// adminState は更新可否の判定に使う「ロールと有効状態」。
type adminState struct {
	Role   string
	Active bool
}

func (s adminState) activeManager() bool { return s.Role == "manager" && s.Active }

// apply は変更を当てた後の状態を返す。
func (p adminPatch) apply(s adminState) adminState {
	if p.Role != nil {
		s.Role = *p.Role
	}
	if p.Active != nil {
		s.Active = *p.Active
	}
	return s
}

// checkUpdateGuard は変更してよいかを判定する（03 G06）。
//   - 自分自身のロール変更・無効化は不可 → 409 M11
//   - 有効な manager が1人だけのとき、その人を無効化・降格できない → 409 last_manager
//
// activeManagers は「ロックを取った時点の有効な manager の人数」（対象が有効な manager なら対象を含む）。
func checkUpdateGuard(actorID, targetID int64, before, after adminState, activeManagers int) *apiError {
	if actorID == targetID && (after.Role != before.Role || (before.Active && !after.Active)) {
		return newAPIError(http.StatusConflict, codeSelfChange, msgSelfChange, nil)
	}
	if before.activeManager() && !after.activeManager() && activeManagers <= 1 {
		return newAPIError(http.StatusConflict, codeLastManager, msgLastManager, nil)
	}
	return nil
}

// ── 操作ログの detail（パスワード・ハッシュは絶対に入れない） ──

// createLogDetail は admin.create の detail。
func createLogDetail(a newAdmin) map[string]any {
	return map[string]any{"code": a.Code, "name": a.Name, "role": a.Role, "is_active": a.Active}
}

// updateLogDetail は admin.update の detail。変わった項目の前後と、パスワード再設定の有無（値は入れない）。
func updateLogDetail(code, beforeName string, before adminState, p adminPatch) map[string]any {
	changes := map[string]any{}
	if p.Name != nil && *p.Name != beforeName {
		changes["name"] = map[string]any{"before": beforeName, "after": *p.Name}
	}
	if p.Role != nil && *p.Role != before.Role {
		changes["role"] = map[string]any{"before": before.Role, "after": *p.Role}
	}
	if p.Active != nil && *p.Active != before.Active {
		changes["is_active"] = map[string]any{"before": before.Active, "after": *p.Active}
	}
	return map[string]any{"code": code, "changes": changes, "password_reset": p.Password != nil}
}
