package adminmovies

import (
	"strings"
	"testing"
)

func sp(s string) *string      { return &s }
func ip(n int) *int            { return &n }
func i64(n int64) *int64       { return &n }
func fp(f float64) *float64    { return &f }
func bp(b bool) *bool          { return &b }
func sl(s ...string) *[]string { return &s }

func validMovie() movieInput {
	return movieInput{
		Title: sp("テスト作品"), Genre: sp("ドラマ"), Duration: ip(120), Rating: sp("G"), ReleaseDate: sp("2026-12-10"),
	}
}

func TestMovieColumnsCreate(t *testing.T) {
	tests := []struct {
		name      string
		mod       func(*movieInput)
		wantField string // "" = OK
	}{
		{"最小構成", func(*movieInput) {}, ""},
		{"上映時間なし（01 4-1 で必須）", func(m *movieInput) { m.Duration = nil }, "duration"},
		{"上映時間 0", func(m *movieInput) { m.Duration = ip(0) }, "duration"},
		{"上映時間 301", func(m *movieInput) { m.Duration = ip(301) }, "duration"},
		{"上映時間 300", func(m *movieInput) { m.Duration = ip(300) }, ""},
		{"タイトルなし", func(m *movieInput) { m.Title = nil }, "title"},
		{"タイトル空白のみ", func(m *movieInput) { m.Title = sp("   ") }, "title"},
		{"タイトル201文字", func(m *movieInput) { m.Title = sp(strings.Repeat("あ", 201)) }, "title"},
		{"タイトル200文字", func(m *movieInput) { m.Title = sp(strings.Repeat("あ", 200)) }, ""},
		{"タイトルに制御文字", func(m *movieInput) { m.Title = sp("a\x00b") }, "title"},
		{"ジャンルなし", func(m *movieInput) { m.Genre = nil }, "genre"},
		{"レーティング不正", func(m *movieInput) { m.Rating = sp("R21") }, "rating"},
		{"レーティング R15+", func(m *movieInput) { m.Rating = sp("R15+") }, ""},
		{"公開日の形式", func(m *movieInput) { m.ReleaseDate = sp("2026/12/10") }, "release_date"},
		{"公開日が存在しない日", func(m *movieInput) { m.ReleaseDate = sp("2026-02-30") }, "release_date"},
		{"予告編ID 11文字", func(m *movieInput) { m.TrailerID = sp("x7ythIm0834") }, ""},
		{"予告編ID 10文字", func(m *movieInput) { m.TrailerID = sp("x7ythIm083") }, "trailer_id"},
		{"予告編ID 空は NULL", func(m *movieInput) { m.TrailerID = sp("") }, ""},
		{"ポスター slug", func(m *movieInput) { m.Poster = sp("godzilla-minus-one") }, ""},
		{"ポスターにパス", func(m *movieInput) { m.Poster = sp("../etc/passwd") }, "poster"},
		{"キャスト301文字", func(m *movieInput) { m.CastInfo = sp(strings.Repeat("a", 301)) }, "cast_info"},
		{"あらすじは改行可", func(m *movieInput) { m.Synopsis = sp("1行目\n2行目") }, ""},
		{"上映形式", func(m *movieInput) { m.Formats = sl("2D", "IMAX", "2D") }, ""},
		{"上映形式にカンマ", func(m *movieInput) { m.Formats = sl("2D,3D") }, "formats"},
		{"上映形式が空文字", func(m *movieInput) { m.Formats = sl("") }, "formats"},
		{"上映形式が多すぎ", func(m *movieInput) { m.Formats = sl("a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k") }, "formats"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validMovie()
			tc.mod(&in)
			cols, fe := movieColumns(in, true)
			if tc.wantField == "" {
				if fe != nil {
					t.Fatalf("unexpected error %v", fe)
				}
				if cols["f_title"] == nil || cols["f_duration"] == nil {
					t.Errorf("missing columns: %v", cols)
				}
				return
			}
			if fe == nil || fe.Field != tc.wantField {
				t.Errorf("got %v, want field %q", fe, tc.wantField)
			}
		})
	}
}

func TestMovieColumnsPatch(t *testing.T) {
	// 何も送らないのは 400
	if _, fe := movieColumns(movieInput{}, false); fe == nil {
		t.Error("empty patch: want error")
	}
	// 送った項目だけ
	cols, fe := movieColumns(movieInput{Duration: ip(95)}, false)
	if fe != nil || len(cols) != 1 || cols["f_duration"] != 95 {
		t.Errorf("duration only: cols=%v fe=%v", cols, fe)
	}
	// 任意項目は "" で NULL
	cols, fe = movieColumns(movieInput{Director: sp(""), Formats: sl()}, false)
	if fe != nil || cols["f_director"] != nil || cols["f_formats"] != nil {
		t.Errorf("clear: cols=%v fe=%v", cols, fe)
	}
	if _, ok := cols["f_director"]; !ok {
		t.Error("f_director should be set to NULL")
	}
	// 必須項目を空にはできない
	if _, fe := movieColumns(movieInput{Title: sp("")}, false); fe == nil || fe.Field != "title" {
		t.Errorf("empty title: %v", fe)
	}
	// 形式の結合
	cols, _ = movieColumns(movieInput{Formats: sl(" 2D ", "IMAX", "2D")}, false)
	if cols["f_formats"] != "2D,IMAX" {
		t.Errorf("formats = %v", cols["f_formats"])
	}
}

func TestSplitFormats(t *testing.T) {
	if got := splitFormats(nil); len(got) != 0 {
		t.Errorf("nil: %v", got)
	}
	if got := splitFormats(sp("字幕,吹替")); len(got) != 2 || got[0] != "字幕" || got[1] != "吹替" {
		t.Errorf("got %v", got)
	}
}

func TestDistributorColumns(t *testing.T) {
	tests := []struct {
		name      string
		in        distributorInput
		create    bool
		wantField string
	}{
		{"登録OK", distributorInput{Name: sp("東邦映画配給"), Phone: sp("03-1234-5678"), Email: sp("sato@example.jp")}, true, ""},
		{"社名なし", distributorInput{Phone: sp("03")}, true, "name"},
		{"社名空", distributorInput{Name: sp(" ")}, true, "name"},
		{"社名101文字", distributorInput{Name: sp(strings.Repeat("a", 101))}, true, "name"},
		{"電話に文字", distributorInput{Name: sp("a"), Phone: sp("03-abcd")}, true, "phone"},
		{"電話21文字", distributorInput{Name: sp("a"), Phone: sp(strings.Repeat("1", 21))}, true, "phone"},
		{"メール形式", distributorInput{Name: sp("a"), Email: sp("not-an-email")}, true, "email"},
		{"担当者51文字", distributorInput{Name: sp("a"), Contact: sp(strings.Repeat("a", 51))}, true, "contact"},
		{"更新：無効化だけ", distributorInput{Active: bp(false)}, false, ""},
		{"更新：何もなし", distributorInput{}, false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cols, fe := distributorColumns(tc.in, tc.create)
			if tc.name == "更新：何もなし" {
				if fe == nil {
					t.Error("want error")
				}
				return
			}
			if tc.wantField == "" {
				if fe != nil {
					t.Fatalf("unexpected %v", fe)
				}
				if tc.create && cols["f_is_active"] != 1 {
					t.Errorf("default active: %v", cols)
				}
				return
			}
			if fe == nil || fe.Field != tc.wantField {
				t.Errorf("got %v, want %q", fe, tc.wantField)
			}
		})
	}
	cols, _ := distributorColumns(distributorInput{Active: bp(false)}, false)
	if cols["f_is_active"] != 0 {
		t.Errorf("active false → %v", cols["f_is_active"])
	}
}

func validContract() contractCreateInput {
	return contractCreateInput{
		MovieID: i64(1), DistID: i64(1), Start: sp("2026-12-01"), End: sp("2026-12-31"), Share: fp(50),
	}
}

func TestValidateContractCreate(t *testing.T) {
	tests := []struct {
		name      string
		mod       func(*contractCreateInput)
		wantField string
	}{
		{"OK", func(*contractCreateInput) {}, ""},
		{"作品なし", func(c *contractCreateInput) { c.MovieID = nil }, "movie_id"},
		{"作品ID 0", func(c *contractCreateInput) { c.MovieID = i64(0) }, "movie_id"},
		{"配給会社ID 範囲外", func(c *contractCreateInput) { c.DistID = i64(1 << 40) }, "dist_id"},
		{"開始日なし", func(c *contractCreateInput) { c.Start = nil }, "start"},
		{"終了日の形式", func(c *contractCreateInput) { c.End = sp("12/31") }, "end"},
		{"終了日が開始日より前", func(c *contractCreateInput) { c.End = sp("2026-11-30") }, "end"},
		{"同じ日は可", func(c *contractCreateInput) { c.End = sp("2026-12-01") }, ""},
		{"歩合なし", func(c *contractCreateInput) { c.Share = nil }, "share"},
		{"歩合 -1", func(c *contractCreateInput) { c.Share = fp(-1) }, "share"},
		{"歩合 100.1", func(c *contractCreateInput) { c.Share = fp(100.1) }, "share"},
		{"歩合 小数2桁", func(c *contractCreateInput) { c.Share = fp(50.25) }, "share"},
		{"歩合 小数1桁", func(c *contractCreateInput) { c.Share = fp(45.5) }, ""},
		{"最低保証 マイナス", func(c *contractCreateInput) { c.MG = i64(-1) }, "mg"},
		{"最低保証 30万", func(c *contractCreateInput) { c.MG = i64(300000) }, ""},
		{"備考256文字", func(c *contractCreateInput) { c.Note = sp(strings.Repeat("a", 256)) }, "note"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := validContract()
			tc.mod(&in)
			_, fe := validateContractCreate(in)
			if tc.wantField == "" && fe != nil {
				t.Fatalf("unexpected %v", fe)
			}
			if tc.wantField != "" && (fe == nil || fe.Field != tc.wantField) {
				t.Errorf("got %v, want %q", fe, tc.wantField)
			}
		})
	}
	v, _ := validateContractCreate(validContract())
	if v.MG != 0 || v.Note != nil {
		t.Errorf("defaults: %+v", v)
	}
}

func TestValidateContractPatch(t *testing.T) {
	tests := []struct {
		name    string
		in      contractPatchInput
		wantErr bool
	}{
		{"延長", contractPatchInput{End: sp("2027-01-15")}, false},
		{"打ち切り", contractPatchInput{Status: ip(2)}, false},
		{"打ち切り＋備考", contractPatchInput{Status: ip(2), Note: sp("興行不振")}, false},
		{"状態 0 は不可", contractPatchInput{Status: ip(0)}, true},
		{"状態 1 は不可", contractPatchInput{Status: ip(1)}, true},
		{"打ち切り＋終了日変更は不可", contractPatchInput{Status: ip(2), End: sp("2027-01-15")}, true},
		{"備考だけ", contractPatchInput{Note: sp("")}, false},
		{"何もなし", contractPatchInput{}, true},
		{"終了日の形式", contractPatchInput{End: sp("2027-1-15")}, true},
		{"歩合", contractPatchInput{Share: fp(55)}, false},
	}
	for _, tc := range tests {
		_, fe := validateContractPatch(tc.in)
		if (fe != nil) != tc.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", tc.name, fe, tc.wantErr)
		}
	}
}

func TestApplyContractPatch(t *testing.T) {
	const today = "2026-12-02"
	running := p(1, "2026-11-01", "2026-12-31", 0)
	future := p(2, "2026-12-10", "2026-12-31", 0)
	cancelled := p(3, "2026-11-01", "2026-12-31", 2)

	mustPatch := func(in contractPatchInput) contractPatch {
		pt, fe := validateContractPatch(in)
		if fe != nil {
			t.Fatalf("validate: %v", fe)
		}
		return pt
	}
	tests := []struct {
		name         string
		cur          period
		in           contractPatchInput
		wantConflict string
		wantField    string
		wantEnd      string
		wantStatus   int
	}{
		{"上映中の延長", running, contractPatchInput{End: sp("2027-01-15")}, "", "", "2027-01-15", 0},
		{"上映中の短縮", running, contractPatchInput{End: sp("2026-12-20")}, "", "", "2026-12-20", 0},
		{"開始日より前の終了日", running, contractPatchInput{End: sp("2026-10-31")}, "", "end", "", 0},
		{"上映中の打ち切り", running, contractPatchInput{Status: ip(2)}, "", "", "2026-12-31", 2},
		{"上映中の開始日変更は不可", running, contractPatchInput{Start: sp("2026-11-05")}, "contract already started", "", "", 0},
		{"上映中の歩合変更は不可", running, contractPatchInput{Share: fp(40)}, "contract already started", "", "", 0},
		{"開始前の開始日変更", future, contractPatchInput{Start: sp("2026-12-15")}, "", "", "2026-12-31", 0},
		{"開始前の歩合変更", future, contractPatchInput{Share: fp(40)}, "", "", "2026-12-31", 0},
		{"打ち切り済みの延長は不可", cancelled, contractPatchInput{End: sp("2027-01-15")}, "contract is not active", "", "", 2},
		{"打ち切り済みの再打ち切りは不可", cancelled, contractPatchInput{Status: ip(2)}, "contract is not active", "", "", 2},
		{"打ち切り済みでも備考は可", cancelled, contractPatchInput{Note: sp("メモ")}, "", "", "2026-12-31", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, conflict, fe := applyContractPatch(tc.cur, mustPatch(tc.in), today)
			if conflict != tc.wantConflict {
				t.Fatalf("conflict = %q, want %q", conflict, tc.wantConflict)
			}
			if tc.wantField != "" {
				if fe == nil || fe.Field != tc.wantField {
					t.Fatalf("fe = %v, want %q", fe, tc.wantField)
				}
				return
			}
			if fe != nil {
				t.Fatalf("unexpected %v", fe)
			}
			if conflict != "" {
				return
			}
			if next.End != tc.wantEnd || next.Status != tc.wantStatus {
				t.Errorf("next = %+v", next)
			}
		})
	}
}
