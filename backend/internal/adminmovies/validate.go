package adminmovies

import (
	"math"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 入力チェック（03 G03 の登録・編集モーダルの表と schema.sql の列の長さに合わせる）。
// DB を使わないので単体テストできる。

// fieldError は入力チェックのエラー（応答 400 の field / error）。
type fieldError struct {
	Field string
	Msg   string
}

func (e *fieldError) Error() string { return e.Field + ": " + e.Msg }

func badField(field, msg string) *fieldError { return &fieldError{Field: field, Msg: msg} }

// 作品の上映時間（分）の範囲（03 G03-1：1〜300）
const (
	minDuration = 1
	maxDuration = 300
)

// 作品・配給会社・契約の列の長さ（schema.sql）
const (
	maxTitleLen     = 200  // f_title / f_title_en VARCHAR(200)
	maxGenreLen     = 50   // f_genre VARCHAR(50)
	maxRatingLen    = 10   // f_rating VARCHAR(10)
	maxDirectorLen  = 100  // f_director VARCHAR(100)
	maxCastLen      = 300  // f_cast_info VARCHAR(300)
	maxSynopsisLen  = 5000 // f_synopsis TEXT（画面の想定に合わせて上限を置く）
	maxFormatsLen   = 100  // f_formats VARCHAR(100)（カンマ区切り）
	maxFormatItems  = 10
	maxFormatLen    = 20
	maxPosterLen    = 100 // f_poster_slug VARCHAR(100)
	maxDistNameLen  = 100 // f_name VARCHAR(100)
	maxContactLen   = 50  // f_contact_name VARCHAR(50)
	maxEmailLen     = 255 // f_email VARCHAR(255)
	maxPhoneLen     = 20  // f_phone VARCHAR(20)
	maxNoteLen      = 255 // f_note VARCHAR(255)
	maxMinGuarantee = maxInt32
)

// allowedRatings は登録・変更で選べるレーティング（03 G03-1）。既存データの「未定」はそのまま残せる。
var allowedRatings = map[string]bool{"G": true, "PG12": true, "R15+": true, "R18+": true}

var (
	trailerIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	posterPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	phonePattern     = regexp.MustCompile(`^[0-9-]+$`)
	emailPattern     = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

// cleanText は前後の空白を除き、文字数上限と制御文字をチェックする。multiline は改行を許す（あらすじ）。
func cleanText(field, s string, max int, multiline bool) (string, *fieldError) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		return "", badField(field, "invalid text")
	}
	if utf8.RuneCountInString(s) > max {
		return "", badField(field, "too long")
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(multiline && (r == '\n' || r == '\r' || r == '\t')) {
			return "", badField(field, "invalid character")
		}
	}
	return s, nil
}

// nullable は空文字を NULL（nil）にする。
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ── 作品 ─────────────────────────────

// movieInput は作品の登録・更新の本文（キー名はモック admin/movies.js の作品オブジェクトに合わせる）。
// 更新（PATCH）では送られた項目だけを変える。任意項目は "" で NULL に戻す。
type movieInput struct {
	Title       *string   `json:"title"`
	TitleEn     *string   `json:"title_en"`
	Genre       *string   `json:"genre"`
	Duration    *int      `json:"duration"`
	Rating      *string   `json:"rating"`
	ReleaseDate *string   `json:"release_date"`
	Director    *string   `json:"director"`
	CastInfo    *string   `json:"cast_info"`
	Synopsis    *string   `json:"synopsis"`
	Formats     *[]string `json:"formats"`
	Poster      *string   `json:"poster"`
	TrailerID   *string   `json:"trailer_id"`
}

// movieColumns は入力をチェックして t_MOVIE の列 → 値 にする。create なら必須項目（タイトル・ジャンル・
// 上映時間・レーティング・公開日）が揃っていること。上映時間は枠割り当てに必須（01 4-1）なので更新でも NULL にできない。
func movieColumns(in movieInput, create bool) (map[string]any, *fieldError) {
	cols := map[string]any{}

	required := func(field string, p *string, col string, max int) *fieldError {
		if p == nil {
			if create {
				return badField(field, "required")
			}
			return nil
		}
		v, fe := cleanText(field, *p, max, false)
		if fe != nil {
			return fe
		}
		if v == "" {
			return badField(field, "required")
		}
		cols[col] = v
		return nil
	}
	optional := func(field string, p *string, col string, max int, multiline bool) *fieldError {
		if p == nil {
			return nil
		}
		v, fe := cleanText(field, *p, max, multiline)
		if fe != nil {
			return fe
		}
		cols[col] = nullable(v)
		return nil
	}

	if fe := required("title", in.Title, "f_title", maxTitleLen); fe != nil {
		return nil, fe
	}
	if fe := optional("title_en", in.TitleEn, "f_title_en", maxTitleLen, false); fe != nil {
		return nil, fe
	}
	if fe := required("genre", in.Genre, "f_genre", maxGenreLen); fe != nil {
		return nil, fe
	}

	if in.Duration == nil {
		if create {
			return nil, badField("duration", "required")
		}
	} else {
		if *in.Duration < minDuration || *in.Duration > maxDuration {
			return nil, badField("duration", "must be 1-300")
		}
		cols["f_duration"] = *in.Duration
	}

	if fe := required("rating", in.Rating, "f_rating", maxRatingLen); fe != nil {
		return nil, fe
	}
	if v, ok := cols["f_rating"].(string); ok && !allowedRatings[v] {
		return nil, badField("rating", "must be G, PG12, R15+ or R18+")
	}

	if fe := required("release_date", in.ReleaseDate, "f_release_date", len(dateLayout)); fe != nil {
		return nil, fe
	}
	if v, ok := cols["f_release_date"].(string); ok && !validDate(v) {
		return nil, badField("release_date", "must be YYYY-MM-DD")
	}

	if fe := optional("director", in.Director, "f_director", maxDirectorLen, false); fe != nil {
		return nil, fe
	}
	if fe := optional("cast_info", in.CastInfo, "f_cast_info", maxCastLen, false); fe != nil {
		return nil, fe
	}
	if fe := optional("synopsis", in.Synopsis, "f_synopsis", maxSynopsisLen, true); fe != nil {
		return nil, fe
	}

	if in.Formats != nil {
		joined, fe := joinFormats(*in.Formats)
		if fe != nil {
			return nil, fe
		}
		cols["f_formats"] = nullable(joined)
	}

	if fe := optional("poster", in.Poster, "f_poster_slug", maxPosterLen, false); fe != nil {
		return nil, fe
	}
	if v, ok := cols["f_poster_slug"].(string); ok && !posterPattern.MatchString(v) {
		return nil, badField("poster", "letters, digits, '-' and '_' only")
	}

	if fe := optional("trailer_id", in.TrailerID, "f_trailer_id", 11, false); fe != nil {
		return nil, fe
	}
	if v, ok := cols["f_trailer_id"].(string); ok && !trailerIDPattern.MatchString(v) {
		return nil, badField("trailer_id", "must be an 11-character YouTube id")
	}

	if !create && len(cols) == 0 {
		return nil, badField("", "no fields to update")
	}
	return cols, nil
}

// joinFormats は上映形式の配列を f_formats（カンマ区切り）にする。重複は1つにまとめる。
// 既存データは「字幕,吹替」、管理画面は「2D / 3D / IMAX / 4DX」を使うため値の種類は限定しない。
func joinFormats(list []string) (string, *fieldError) {
	if len(list) > maxFormatItems {
		return "", badField("formats", "too many items")
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range list {
		v, fe := cleanText("formats", f, maxFormatLen, false)
		if fe != nil {
			return "", fe
		}
		if v == "" || strings.Contains(v, ",") {
			return "", badField("formats", "invalid format")
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	joined := strings.Join(out, ",")
	if utf8.RuneCountInString(joined) > maxFormatsLen {
		return "", badField("formats", "too long")
	}
	return joined, nil
}

// splitFormats は f_formats を配列にする（NULL・空は []）。
func splitFormats(s *string) []string {
	out := []string{}
	if s == nil {
		return out
	}
	for _, f := range strings.Split(*s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// ── 配給会社 ─────────────────────────────

// distributorInput は配給会社の登録・更新の本文（キー名はモックの distributors に合わせる）。
type distributorInput struct {
	Name    *string `json:"name"`
	Contact *string `json:"contact"`
	Phone   *string `json:"phone"`
	Email   *string `json:"email"`
	Active  *bool   `json:"active"`
}

// distributorColumns は入力をチェックして t_DISTRIBUTOR の列 → 値 にする（社名の重複は DB で確認する）。
func distributorColumns(in distributorInput, create bool) (map[string]any, *fieldError) {
	cols := map[string]any{}
	if in.Name == nil {
		if create {
			return nil, badField("name", "required")
		}
	} else {
		v, fe := cleanText("name", *in.Name, maxDistNameLen, false)
		if fe != nil {
			return nil, fe
		}
		if v == "" {
			return nil, badField("name", "required")
		}
		cols["f_name"] = v
	}
	if in.Contact != nil {
		v, fe := cleanText("contact", *in.Contact, maxContactLen, false)
		if fe != nil {
			return nil, fe
		}
		cols["f_contact_name"] = nullable(v)
	}
	if in.Phone != nil {
		v, fe := cleanText("phone", *in.Phone, maxPhoneLen, false)
		if fe != nil {
			return nil, fe
		}
		if v != "" && !phonePattern.MatchString(v) {
			return nil, badField("phone", "digits and '-' only")
		}
		cols["f_phone"] = nullable(v)
	}
	if in.Email != nil {
		v, fe := cleanText("email", *in.Email, maxEmailLen, false)
		if fe != nil {
			return nil, fe
		}
		if v != "" && !emailPattern.MatchString(v) {
			return nil, badField("email", "invalid email")
		}
		cols["f_email"] = nullable(v)
	}
	if in.Active != nil {
		cols["f_is_active"] = boolToSmallint(*in.Active)
	} else if create {
		cols["f_is_active"] = 1
	}
	if !create && len(cols) == 0 {
		return nil, badField("", "no fields to update")
	}
	return cols, nil
}

func boolToSmallint(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ── 契約 ─────────────────────────────

// contractCreateInput は契約登録の本文（キー名はモックの contracts に合わせる：dist_id / start / end / share / mg）。
type contractCreateInput struct {
	MovieID *int64   `json:"movie_id"`
	DistID  *int64   `json:"dist_id"`
	Start   *string  `json:"start"`
	End     *string  `json:"end"`
	Share   *float64 `json:"share"`
	MG      *int64   `json:"mg"`
	Note    *string  `json:"note"`
}

// contractValues は契約登録の値（チェック済み）。
type contractValues struct {
	MovieID int64
	DistID  int64
	Start   string
	End     string
	Share   float64
	MG      int64
	Note    *string
}

func checkRefID(field string, p *int64) (int64, *fieldError) {
	if p == nil {
		return 0, badField(field, "required")
	}
	if *p <= 0 || *p > maxInt32 {
		return 0, badField(field, "invalid id")
	}
	return *p, nil
}

func checkDate(field string, p *string) (string, *fieldError) {
	if p == nil || strings.TrimSpace(*p) == "" {
		return "", badField(field, "required")
	}
	v := strings.TrimSpace(*p)
	if !validDate(v) {
		return "", badField(field, "must be YYYY-MM-DD")
	}
	return v, nil
}

// checkShare は歩合率（0〜100、小数1桁まで。03 G03-3）。
func checkShare(v float64) (float64, *fieldError) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
		return 0, badField("share", "must be 0-100")
	}
	tenth := math.Round(v * 10)
	if math.Abs(v*10-tenth) > 1e-6 {
		return 0, badField("share", "at most 1 decimal place")
	}
	return tenth / 10, nil
}

func checkMG(v int64) (int64, *fieldError) {
	if v < 0 || v > maxMinGuarantee {
		return 0, badField("mg", "must be 0 or more")
	}
	return v, nil
}

func checkNote(p *string) (*string, *fieldError) {
	if p == nil {
		return nil, nil
	}
	v, fe := cleanText("note", *p, maxNoteLen, false)
	if fe != nil {
		return nil, fe
	}
	if v == "" {
		return nil, nil
	}
	return &v, nil
}

// validateContractCreate は契約登録の本文をチェックする（作品・配給会社の存在と期間の重なりは DB で確認する）。
func validateContractCreate(in contractCreateInput) (contractValues, *fieldError) {
	var out contractValues
	var fe *fieldError
	if out.MovieID, fe = checkRefID("movie_id", in.MovieID); fe != nil {
		return out, fe
	}
	if out.DistID, fe = checkRefID("dist_id", in.DistID); fe != nil {
		return out, fe
	}
	if out.Start, fe = checkDate("start", in.Start); fe != nil {
		return out, fe
	}
	if out.End, fe = checkDate("end", in.End); fe != nil {
		return out, fe
	}
	if out.End < out.Start {
		return out, badField("end", "must be on or after start")
	}
	if in.Share == nil {
		return out, badField("share", "required")
	}
	if out.Share, fe = checkShare(*in.Share); fe != nil {
		return out, fe
	}
	if in.MG != nil {
		if out.MG, fe = checkMG(*in.MG); fe != nil {
			return out, fe
		}
	}
	if out.Note, fe = checkNote(in.Note); fe != nil {
		return out, fe
	}
	return out, nil
}

// contractPatchInput は契約更新の本文。
//
//	end    ：延長・短縮（有効な契約のみ）
//	status ：2（打ち切り）のみ指定できる。打ち切りは元に戻せない。他の変更（note 以外）と同時には指定できない
//	start / share / mg / dist_id：まだ始まっていない有効な契約のみ（モックの［編集］）
//	note   ：いつでも変更可（"" で NULL）
type contractPatchInput struct {
	Start  *string  `json:"start"`
	End    *string  `json:"end"`
	Share  *float64 `json:"share"`
	MG     *int64   `json:"mg"`
	DistID *int64   `json:"dist_id"`
	Status *int     `json:"status"`
	Note   *string  `json:"note"`
}

// contractPatch はチェック済みの契約更新（nil は変更なし）。
type contractPatch struct {
	Start    *string
	End      *string
	Share    *float64
	MG       *int64
	DistID   *int64
	Cancel   bool
	Note     *string // 変更後の値（NoteSet のときだけ有効。nil は NULL）
	NoteSet  bool
	Schedule bool // 期間・状態が変わる（M06 の計算が必要）
}

// validateContractPatch は本文だけで判断できるチェックをする（契約の今の状態に関するチェックは applyContractPatch）。
func validateContractPatch(in contractPatchInput) (contractPatch, *fieldError) {
	var p contractPatch
	if in.Start != nil {
		v, fe := checkDate("start", in.Start)
		if fe != nil {
			return p, fe
		}
		p.Start = &v
	}
	if in.End != nil {
		v, fe := checkDate("end", in.End)
		if fe != nil {
			return p, fe
		}
		p.End = &v
	}
	if in.Share != nil {
		v, fe := checkShare(*in.Share)
		if fe != nil {
			return p, fe
		}
		p.Share = &v
	}
	if in.MG != nil {
		v, fe := checkMG(*in.MG)
		if fe != nil {
			return p, fe
		}
		p.MG = &v
	}
	if in.DistID != nil {
		v, fe := checkRefID("dist_id", in.DistID)
		if fe != nil {
			return p, fe
		}
		p.DistID = &v
	}
	if in.Status != nil {
		if *in.Status != contractCancelled {
			return p, badField("status", "only 2 (cancel) can be set")
		}
		if p.Start != nil || p.End != nil || p.Share != nil || p.MG != nil || p.DistID != nil {
			return p, badField("status", "cancel cannot be combined with other changes")
		}
		p.Cancel = true
	}
	if in.Note != nil {
		v, fe := checkNote(in.Note)
		if fe != nil {
			return p, fe
		}
		p.Note, p.NoteSet = v, true
	}
	p.Schedule = p.Start != nil || p.End != nil || p.Cancel
	if !p.Schedule && p.Share == nil && p.MG == nil && p.DistID == nil && !p.NoteSet {
		return p, badField("", "no fields to update")
	}
	return p, nil
}

// financial は精算額に関わる変更（歩合・最低保証・配給会社）があるか。
func (p contractPatch) financial() bool { return p.Share != nil || p.MG != nil || p.DistID != nil }

// applyContractPatch は今の契約に変更を当てた後の期間・状態を返す。契約の状態によってできない変更は 409 用のメッセージを返す。
func applyContractPatch(cur period, p contractPatch, today string) (period, string, *fieldError) {
	next := cur
	onlyNote := !p.Schedule && !p.financial()
	if cur.Status != contractActive && !onlyNote {
		return cur, "contract is not active", nil
	}
	if (p.Start != nil || p.financial()) && cur.Start <= today {
		return cur, "contract already started", nil
	}
	if p.Start != nil {
		next.Start = *p.Start
	}
	if p.End != nil {
		next.End = *p.End
	}
	if next.End < next.Start {
		return cur, "", badField("end", "must be on or after start")
	}
	if p.Cancel {
		next.Status = contractCancelled
	}
	return next, "", nil
}
