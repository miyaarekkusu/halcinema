package adminsales

// DB を使わない計算・入力チェック（テーブル駆動テストの対象）。

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

var jst = loadJST()

// loadJST は Asia/Tokyo を返す。読めない場合は UTC+9 固定にする（日本は夏時間なし）。
func loadJST() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
		return loc
	}
	return time.FixedZone("JST", 9*60*60)
}

const dateLayout = "2006-01-02"

// parseDate は "YYYY-MM-DD" を厳密に読む（2026-2-1 や 2026-02-30 は不可）。
func parseDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation(dateLayout, s, jst)
	if err != nil || t.Format(dateLayout) != s {
		return time.Time{}, errors.New("invalid date")
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return time.Time{}, errors.New("date out of range")
	}
	return t, nil
}

// parseMonth は "YYYY-MM" を読み、その月の1日と末日（"YYYY-MM-DD"）を返す。
func parseMonth(s string) (first, last string, err error) {
	if len(s) != 7 || s[4] != '-' {
		return "", "", errors.New("invalid month")
	}
	t, perr := time.ParseInLocation("2006-01", s, jst)
	if perr != nil || t.Format("2006-01") != s {
		return "", "", errors.New("invalid month")
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return "", "", errors.New("month out of range")
	}
	return t.Format(dateLayout), t.AddDate(0, 1, -1).Format(dateLayout), nil
}

// addDays は "YYYY-MM-DD" に n 日足す（入力は検証済みの前提）。
func addDays(date string, n int) string {
	t, err := time.ParseInLocation(dateLayout, date, jst)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format(dateLayout)
}

// daysBetween は from から to までの日付（両端含む）。from > to なら空。
func daysBetween(from, to string) []string {
	var out []string
	for d := from; d <= to; d = addDays(d, 1) {
		out = append(out, d)
		if len(out) > 400 { // 念のための上限（呼び出し側で期間は1年以内に制限している）
			break
		}
	}
	return out
}

// ── 配給支払額 ─────────────────────────────

// parseShare は NUMERIC(5,2) の歩合率（"50.00" / "45.5" / "100"）を 1/100% 単位の整数にする。
// float を使わないことで 0.1 などの丸め誤差を避ける。
func parseShare(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return 0, errors.New("invalid share")
	}
	intPart, frac, _ := strings.Cut(s, ".")
	if intPart == "" || len(frac) > 2 {
		return 0, errors.New("invalid share")
	}
	for len(frac) < 2 {
		frac += "0"
	}
	ip, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, errors.New("invalid share")
	}
	fp, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, errors.New("invalid share")
	}
	v := ip*100 + fp
	if v < 0 || v > 10000 {
		return 0, errors.New("share out of range")
	}
	return v, nil
}

// formatShare は 1/100% 単位の整数を "50.00" 形式にする（NUMERIC(5,2) にそのまま入れる）。
func formatShare(bp int64) string {
	return strconv.FormatInt(bp/100, 10) + "." + leftPad2(bp%100)
}

func leftPad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

// shareFloat は JSON 表示用の歩合率（%）。
func shareFloat(bp int64) float64 { return float64(bp) / 100 }

// Payment は支払額の計算結果。
type Payment struct {
	ByShare   int64 // 興収 × 歩合率（円未満は四捨五入）
	Amount    int64 // 支払額 = max(ByShare, 最低保証)
	MGApplied bool  // 最低保証で決まったか（ByShare < 最低保証）
}

// calcPayment は 02 C の「支払額 = max(興収 × 歩合率, 最低保証額)」。
// 円未満は **四捨五入**（0.5 円は切り上げ。モックの Math.round と同じ）。整数演算のみ。
func calcPayment(boxOffice, shareBP, minimumGuarantee int64) (Payment, error) {
	if boxOffice < 0 || minimumGuarantee < 0 || shareBP < 0 || shareBP > 10000 {
		return Payment{}, errors.New("invalid payment input")
	}
	if boxOffice > math.MaxInt64/10000 {
		return Payment{}, errors.New("box office too large")
	}
	byShare := (boxOffice*shareBP + 5000) / 10000
	p := Payment{ByShare: byShare, Amount: byShare}
	if minimumGuarantee > byShare {
		p.Amount = minimumGuarantee
		p.MGApplied = true
	}
	return p, nil
}

// ── 契約への振り分け ─────────────────────────────

// contractPeriod は振り分けに使う契約の情報。
type contractPeriod struct {
	ID      int64
	MovieID int64
	Start   string // YYYY-MM-DD
	End     string // YYYY-MM-DD
}

// pickContract は「その作品・その上映日」の売上をどの契約に計上するかを決める。
// 上映日が契約期間（両端含む）に入る契約のうち、開始日が一番新しいもの（同じなら ID が大きいもの）。
// 期間が重なる有効な契約はアプリ側で弾く前提だが、万一重なっても二重計上しない。
// 該当なしは 0。
func pickContract(contracts []contractPeriod, movieID int64, date string) int64 {
	var best *contractPeriod
	for i := range contracts {
		c := &contracts[i]
		if c.MovieID != movieID || date < c.Start || date > c.End {
			continue
		}
		if best == nil || c.Start > best.Start || (c.Start == best.Start && c.ID > best.ID) {
			best = c
		}
	}
	if best == nil {
		return 0
	}
	return best.ID
}

// dayMovieSales は上映日×作品の興収・入場者数。
type dayMovieSales struct {
	Date     string
	MovieID  int64
	Ticket   int64
	Admitted int64
}

// bucketTotal は契約ごとの集計結果。
type bucketTotal struct {
	BoxOffice int64
	Admitted  int64
}

// bucketByContract は上映日×作品の売上を契約へ振り分ける。
// 対象月の外の日付は無視する。どの契約にも入らない売上は unassigned に合計する。
func bucketByContract(contracts []contractPeriod, rows []dayMovieSales, monthFirst, monthLast string) (map[int64]bucketTotal, bucketTotal) {
	out := map[int64]bucketTotal{}
	var unassigned bucketTotal
	for _, r := range rows {
		if r.Date < monthFirst || r.Date > monthLast {
			continue
		}
		id := pickContract(contracts, r.MovieID, r.Date)
		if id == 0 {
			unassigned.BoxOffice += r.Ticket
			unassigned.Admitted += r.Admitted
			continue
		}
		b := out[id]
		b.BoxOffice += r.Ticket
		b.Admitted += r.Admitted
		out[id] = b
	}
	return out, unassigned
}

// ── 精算の状態遷移 ─────────────────────────────

const (
	settlementDraft    = 0 // 下書き
	settlementApproved = 1 // 確定
	settlementPaid     = 2 // 支払済
)

var settlementStatusLabel = map[int]string{
	settlementDraft:    "下書き",
	settlementApproved: "確定",
	settlementPaid:     "支払済",
}

// canTransition は 0→1（承認）・1→2（支払済）だけを許す。
func canTransition(from, to int) bool {
	return (from == settlementDraft && to == settlementApproved) ||
		(from == settlementApproved && to == settlementPaid)
}

// ── CSV ─────────────────────────────

// csvSafe は Excel などで数式として解釈されないよう、危険な先頭文字の前に ' を付ける
// （CSV インジェクション対策。= + - @ とタブ・CR で始まるセル）。
// カンマ・改行・ダブルクォートのエスケープは encoding/csv が行う。
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

// ── 集計の小物 ─────────────────────────────

// avgPrice は平均単価（円未満四捨五入）。枚数 0 は 0。
func avgPrice(ticket, sold int64) int64 {
	if sold <= 0 {
		return 0
	}
	return (ticket*2 + sold) / (sold * 2)
}

// rate1 は割合（%）を小数1桁に丸める。分母 0 は 0。
func rate1(num, den int64) float64 {
	if den <= 0 {
		return 0
	}
	return math.Round(float64(num)*1000/float64(den)) / 10
}

// sortedKeys は map のキーを昇順に並べる（応答の順序を安定させる）。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
