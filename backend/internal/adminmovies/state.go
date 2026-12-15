package adminmovies

import (
	"fmt"
	"sort"
	"time"
)

// DB を使わない判定ロジック（公開状態・契約の重なり・期間外になる上映日・精算済み月）。
// 日付はすべて "YYYY-MM-DD" の文字列で扱う（この形式なら文字列の大小＝日付の前後）。

const dateLayout = "2006-01-02"

const maxInt32 = 1<<31 - 1

var jst = loadJST()

func loadJST() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
		return loc
	}
	return time.FixedZone("JST", 9*60*60)
}

// 契約の状態（t_SCREENING_CONTRACT.f_status）
const (
	contractActive    = 0 // 有効
	contractEnded     = 1 // 終了
	contractCancelled = 2 // 打ち切り
)

// 公開状態（02 B「公開状態の判定」）
const (
	stateShowing  = "showing"  // 上映中
	stateUpcoming = "upcoming" // 公開予定
	stateEnded    = "ended"    // 終映
)

var stateLabels = map[string]string{
	stateShowing:  "上映中",
	stateUpcoming: "公開予定",
	stateEnded:    "終映",
}

// period は判定に使う契約の最小限の情報。
type period struct {
	ID     int64
	Start  string
	End    string
	Status int
}

// parseDate は YYYY-MM-DD を厳密に読む（2026-02-30 などは不可）。
func parseDate(s string) (time.Time, bool) {
	if len(s) != len(dateLayout) {
		return time.Time{}, false
	}
	t, err := time.Parse(dateLayout, s)
	if err != nil || t.Format(dateLayout) != s {
		return time.Time{}, false
	}
	return t, true
}

func validDate(s string) bool { _, ok := parseDate(s); return ok }

// addDays は日付に n 日足す（不正な日付はそのまま返す）。
func addDays(s string, n int) string {
	t, ok := parseDate(s)
	if !ok {
		return s
	}
	return t.AddDate(0, 0, n).Format(dateLayout)
}

// daysBetween は a から b までの日数（b が後なら正）。モックの O.daysBetween と同じ。
func daysBetween(a, b string) int {
	ta, ok1 := parseDate(a)
	tb, ok2 := parseDate(b)
	if !ok1 || !ok2 {
		return 0
	}
	return int(tb.Sub(ta).Hours() / 24)
}

// mmdd は M05・M06 の文言用の "MM/DD"（モックの O.md と同じ）。
func mmdd(s string) string {
	if len(s) != len(dateLayout) {
		return s
	}
	return s[5:7] + "/" + s[8:10]
}

// PublicState は作品の公開状態を契約から判定する（今日 = Asia/Tokyo の日付）。
//
//	上映中  ：有効な契約（f_status=0）で f_start_date ≦ 今日 ≦ f_end_date のものがある
//	公開予定：上映中ではなく、有効な契約で 今日 < f_start_date のものがある
//	終映    ：それ以外（すべての契約が終了・打ち切り・終了日を過ぎた、または契約なし）
func PublicState(contracts []period, today string) string {
	upcoming := false
	for _, c := range contracts {
		if c.Status != contractActive {
			continue
		}
		if c.Start <= today && today <= c.End {
			return stateShowing
		}
		if today < c.Start {
			upcoming = true
		}
	}
	if upcoming {
		return stateUpcoming
	}
	return stateEnded
}

// isShowingFlag は t_MOVIE.f_is_showing に入れる値（利用者側の「上映中」= 1）。
func isShowingFlag(state string) int {
	if state == stateShowing {
		return 1
	}
	return 0
}

// EffectiveStatus は表示用の契約状態。有効（0）でも終了日を過ぎていれば終了（1）とみなす。
func EffectiveStatus(c period, today string) int {
	if c.Status == contractActive && c.End < today {
		return contractEnded
	}
	return c.Status
}

// coversDate は契約がその日に有効か（f_status=0 かつ期間内）。枠割り当て（G04）の候補判定。
func coversDate(c period, date string) bool {
	return c.Status == contractActive && c.Start <= date && date <= c.End
}

// ShowableContract は date を含む有効な契約を返す（無ければ ok=false）。
// 有効な契約は重ならない前提だが、念のため開始日の早いものを返す。
func ShowableContract(contracts []period, date string) (period, bool) {
	var found period
	ok := false
	for _, c := range contracts {
		if coversDate(c, date) && (!ok || c.Start < found.Start) {
			found, ok = c, true
		}
	}
	return found, ok
}

// PrimaryContract は一覧に出す代表の契約（上映中 → 公開予定 → 開始日の新しい順の先頭）。モックの primaryContract と同じ。
func PrimaryContract(contracts []period, today string) (period, bool) {
	if len(contracts) == 0 {
		return period{}, false
	}
	list := append([]period(nil), contracts...)
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Start != list[j].Start {
			return list[i].Start > list[j].Start
		}
		return list[i].ID > list[j].ID
	})
	for _, c := range list {
		if coversDate(c, today) {
			return c, true
		}
	}
	for _, c := range list {
		if c.Status == contractActive && today < c.Start {
			return c, true
		}
	}
	return list[0], true
}

// FindOverlap は同じ作品の有効な契約（f_status=0）で [start, end] と期間が重なるものを返す（exceptID は自分自身）。
// 重なりは両端を含む（前の契約の終了日と次の契約の開始日が同じ日も重なり）。
func FindOverlap(existing []period, start, end string, exceptID int64) (period, bool) {
	var found period
	ok := false
	for _, c := range existing {
		if c.ID == exceptID || c.Status != contractActive {
			continue
		}
		if c.Start <= end && start <= c.End && (!ok || c.Start < found.Start) {
			found, ok = c, true
		}
	}
	return found, ok
}

// overlapMessage は M05 の文言。
func overlapMessage(c period) string {
	return fmt.Sprintf("期間が既存の契約（%s〜%s）と重なっています", mmdd(c.Start), mmdd(c.End))
}

// dateRange は両端を含む日付の範囲。From > To なら空。
type dateRange struct {
	From string
	To   string
}

func (d dateRange) empty() bool { return d.From == "" || d.To == "" || d.From > d.To }

// coverage は契約が有効にしている日付の範囲（有効でなければ空）。
func coverage(c period) dateRange {
	if c.Status != contractActive {
		return dateRange{}
	}
	return dateRange{From: c.Start, To: c.End}
}

// subtractRange は a から b を除いた範囲（0〜2個）。
func subtractRange(a, b dateRange) []dateRange {
	if a.empty() {
		return nil
	}
	if b.empty() || b.To < a.From || a.To < b.From {
		return []dateRange{a}
	}
	var out []dateRange
	if a.From < b.From {
		out = append(out, dateRange{From: a.From, To: addDays(b.From, -1)})
	}
	if b.To < a.To {
		out = append(out, dateRange{From: addDays(b.To, 1), To: a.To})
	}
	return out
}

// clipFrom は範囲の開始を from 以降に切り詰める（空になったものは除く）。
func clipFrom(rs []dateRange, from string) []dateRange {
	var out []dateRange
	for _, r := range rs {
		if r.From < from {
			r.From = from
		}
		if !r.empty() {
			out = append(out, r)
		}
	}
	return out
}

// LostRanges は契約の変更（延長・短縮・開始日変更・打ち切り）で
// 「これから（今日以降）契約期間外になる日付」の範囲を返す。M06 の対象になる上映枠はこの範囲の上映日。
func LostRanges(before, after period, today string) []dateRange {
	return clipFrom(subtractRange(coverage(before), coverage(after)), today)
}

// ChangedRanges は契約の変更で精算対象が変わる日付の範囲（増えた日・減った日の両方）。
// 打ち切りは過去の上映分の精算は変わらない扱いとし、今日以降だけを対象にする。
// financial（歩合・最低保証・配給会社の変更）は契約期間全体が対象。
func ChangedRanges(before, after period, today string, financial bool) []dateRange {
	if financial {
		r := dateRange{From: before.Start, To: before.End}
		if !r.empty() {
			return []dateRange{r}
		}
		return nil
	}
	if before.Status == contractActive && after.Status == contractCancelled {
		return clipFrom([]dateRange{coverage(before)}, today)
	}
	out := subtractRange(coverage(before), coverage(after))
	return append(out, subtractRange(coverage(after), coverage(before))...)
}

// SettledConflict は精算済みの月（"YYYY-MM-01"）が変更範囲にかかるか調べ、最初にかかった月を返す。
// 03 G03-3「精算済み（t_SETTLEMENT.f_status ≧ 1）がある月にかかる変更は不可」。
func SettledConflict(settledMonths []string, ranges []dateRange) (string, bool) {
	months := append([]string(nil), settledMonths...)
	sort.Strings(months)
	for _, m := range months {
		t, ok := parseDate(m)
		if !ok {
			continue
		}
		first := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
		mr := dateRange{From: first.Format(dateLayout), To: first.AddDate(0, 1, -1).Format(dateLayout)}
		for _, r := range ranges {
			if r.empty() {
				continue
			}
			if r.From <= mr.To && mr.From <= r.To {
				return first.Format("2006-01"), true
			}
		}
	}
	return "", false
}

// lostWarning は M06（{日付}以降の上映 {n}回 が契約期間外になります）。
type lostWarning struct {
	Code    string `json:"code"`
	From    string `json:"from"`  // 最初に契約期間外になる上映日
	Count   int    `json:"count"` // 契約期間外になる上映回の数（中止済みを除く）
	Message string `json:"message"`
}

// buildLostWarning は契約期間外になる上映日の一覧（重複あり・昇順でなくてよい）から M06 を作る。無ければ nil。
func buildLostWarning(showDates []string) *lostWarning {
	if len(showDates) == 0 {
		return nil
	}
	first := showDates[0]
	for _, d := range showDates[1:] {
		if d < first {
			first = d
		}
	}
	return &lostWarning{
		Code:    "M06",
		From:    first,
		Count:   len(showDates),
		Message: fmt.Sprintf("%s以降の上映 %d回 が契約期間外になります", mmdd(first), len(showDates)),
	}
}
