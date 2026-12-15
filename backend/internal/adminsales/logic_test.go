package adminsales

import (
	"bytes"
	"encoding/csv"
	"reflect"
	"strings"
	"testing"
)

func TestParseMonth(t *testing.T) {
	tests := []struct {
		in          string
		first, last string
		ok          bool
	}{
		{"2026-12", "2026-12-01", "2026-12-31", true},
		{"2026-02", "2026-02-01", "2026-02-28", true},
		{"2028-02", "2028-02-01", "2028-02-29", true}, // うるう年
		{"2026-04", "2026-04-01", "2026-04-30", true},
		{"2026-13", "", "", false},
		{"2026-00", "", "", false},
		{"2026-1", "", "", false},
		{"2026/12", "", "", false},
		{"26-12", "", "", false},
		{"2026-12-01", "", "", false},
		{"1999-12", "", "", false},
		{"", "", "", false},
		{"abcd-ef", "", "", false},
	}
	for _, tc := range tests {
		first, last, err := parseMonth(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("parseMonth(%q) err = %v, want ok=%v", tc.in, err, tc.ok)
			continue
		}
		if tc.ok && (first != tc.first || last != tc.last) {
			t.Errorf("parseMonth(%q) = %s, %s; want %s, %s", tc.in, first, last, tc.first, tc.last)
		}
	}
}

func TestParseDate(t *testing.T) {
	tests := []struct {
		in string
		ok bool
	}{
		{"2026-12-15", true},
		{"2028-02-29", true},
		{"2026-02-29", false},
		{"2026-02-30", false},
		{"2026-2-1", false},
		{"2026-12-15T00:00:00", false},
		{"today", false},
		{"", false},
		{"1999-12-31", false},
	}
	for _, tc := range tests {
		_, err := parseDate(tc.in)
		if (err == nil) != tc.ok {
			t.Errorf("parseDate(%q) err = %v, want ok=%v", tc.in, err, tc.ok)
		}
	}
}

func TestDaysBetweenAndAddDays(t *testing.T) {
	if got := daysBetween("2026-12-30", "2027-01-02"); !reflect.DeepEqual(got, []string{"2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02"}) {
		t.Errorf("daysBetween = %v", got)
	}
	if got := daysBetween("2026-12-02", "2026-12-01"); len(got) != 0 {
		t.Errorf("daysBetween reversed = %v", got)
	}
	if got := addDays("2026-03-01", -1); got != "2026-02-28" {
		t.Errorf("addDays = %s", got)
	}
}

func TestParseShare(t *testing.T) {
	tests := []struct {
		in   string
		want int64
		ok   bool
	}{
		{"50.00", 5000, true},
		{"45.5", 4550, true},
		{"100", 10000, true},
		{"100.00", 10000, true},
		{"0.00", 0, true},
		{"33.33", 3333, true},
		{"0.01", 1, true},
		{"100.01", 0, false},
		{"-1.00", 0, false},
		{"+1.00", 0, false},
		{"1.234", 0, false},
		{".5", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		got, err := parseShare(tc.in)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("parseShare(%q) = %d, %v; want %d ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
	for _, bp := range []int64{0, 1, 99, 4550, 5000, 10000} {
		back, err := parseShare(formatShare(bp))
		if err != nil || back != bp {
			t.Errorf("formatShare(%d) = %q → %d, %v", bp, formatShare(bp), back, err)
		}
	}
	if formatShare(4505) != "45.05" {
		t.Errorf("formatShare(4505) = %q", formatShare(4505))
	}
}

func TestCalcPayment(t *testing.T) {
	tests := []struct {
		name          string
		box, bp, mg   int64
		byShare, pay  int64
		mgApplied, ok bool
	}{
		{"歩合 50%", 2480000, 5000, 300000, 1240000, 1240000, false, true},
		{"最低保証を適用", 420000, 4500, 300000, 189000, 300000, true, true},
		{"最低保証なし（0）", 420000, 4500, 0, 189000, 189000, false, true},
		{"興収×歩合 = 最低保証 は歩合扱い", 600000, 5000, 300000, 300000, 300000, false, true},
		{"0.5 円は切り上げ（四捨五入）", 1000001, 5000, 0, 500001, 500001, false, true},
		{"0.4 円は切り捨て", 7, 4200, 0, 3, 3, false, true},    // 2.94 → 3
		{"端数 33.33%", 100, 3333, 0, 33, 33, false, true}, // 33.33 → 33
		{"端数 45.5% × 3", 3, 4550, 0, 1, 1, false, true},  // 1.365 → 1
		{"0.5 ちょうど", 1, 5000, 0, 1, 1, false, true},      // 0.5 → 1
		{"興収 0・最低保証あり", 0, 5000, 100000, 0, 100000, true, true},
		{"歩合 100%", 12345, 10000, 0, 12345, 12345, false, true},
		{"歩合 0%", 12345, 0, 0, 0, 0, false, true},
		{"興収が負", -1, 5000, 0, 0, 0, false, false},
		{"最低保証が負", 1, 5000, -1, 0, 0, false, false},
		{"歩合が 100% 超", 1, 10001, 0, 0, 0, false, false},
	}
	for _, tc := range tests {
		p, err := calcPayment(tc.box, tc.bp, tc.mg)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
			continue
		}
		if !tc.ok {
			continue
		}
		if p.ByShare != tc.byShare || p.Amount != tc.pay || p.MGApplied != tc.mgApplied {
			t.Errorf("%s: got %+v, want byShare=%d pay=%d mg=%v", tc.name, p, tc.byShare, tc.pay, tc.mgApplied)
		}
	}
}

func TestPickContract(t *testing.T) {
	contracts := []contractPeriod{
		{ID: 1, MovieID: 10, Start: "2026-11-01", End: "2026-12-10"}, // 当初の契約
		{ID: 2, MovieID: 10, Start: "2026-12-11", End: "2026-12-31"}, // 延長（条件変更）
		{ID: 3, MovieID: 20, Start: "2026-12-01", End: "2026-12-31"},
		{ID: 4, MovieID: 30, Start: "2026-12-01", End: "2026-12-31"}, // 30 は重なっている（本来はアプリで弾く）
		{ID: 5, MovieID: 30, Start: "2026-12-15", End: "2026-12-31"},
		{ID: 6, MovieID: 40, Start: "2026-12-01", End: "2026-12-31"}, // 開始日が同じ重なり
		{ID: 7, MovieID: 40, Start: "2026-12-01", End: "2026-12-20"},
	}
	tests := []struct {
		movie int64
		date  string
		want  int64
	}{
		{10, "2026-12-01", 1},
		{10, "2026-12-10", 1}, // 終了日を含む
		{10, "2026-12-11", 2}, // 開始日を含む
		{10, "2026-12-31", 2},
		{10, "2027-01-01", 0}, // 期間外
		{10, "2026-10-31", 0},
		{20, "2026-12-05", 3},
		{30, "2026-12-14", 4},
		{30, "2026-12-15", 5}, // 重なり → 開始日が新しい方
		{40, "2026-12-10", 7}, // 開始日が同じ → ID が大きい方
		{99, "2026-12-05", 0}, // 契約のない作品
	}
	for _, tc := range tests {
		if got := pickContract(contracts, tc.movie, tc.date); got != tc.want {
			t.Errorf("pickContract(movie=%d, %s) = %d, want %d", tc.movie, tc.date, got, tc.want)
		}
	}
}

func TestBucketByContract(t *testing.T) {
	contracts := []contractPeriod{
		{ID: 1, MovieID: 10, Start: "2026-11-01", End: "2026-12-10"},
		{ID: 2, MovieID: 10, Start: "2026-12-11", End: "2027-01-31"},
		{ID: 3, MovieID: 20, Start: "2026-12-01", End: "2026-12-31"},
	}
	rows := []dayMovieSales{
		{Date: "2026-11-30", MovieID: 10, Ticket: 999, Admitted: 9}, // 対象月の外 → 無視
		{Date: "2026-12-01", MovieID: 10, Ticket: 1000, Admitted: 5},
		{Date: "2026-12-10", MovieID: 10, Ticket: 2000, Admitted: 10},
		{Date: "2026-12-11", MovieID: 10, Ticket: 3000, Admitted: 15},
		{Date: "2026-12-31", MovieID: 10, Ticket: 4000, Admitted: 20},
		{Date: "2026-12-05", MovieID: 20, Ticket: 500, Admitted: 2},
		{Date: "2026-12-06", MovieID: 30, Ticket: 700, Admitted: 3}, // 契約なし
		{Date: "2027-01-01", MovieID: 10, Ticket: 888, Admitted: 8}, // 対象月の外 → 無視
	}
	got, un := bucketByContract(contracts, rows, "2026-12-01", "2026-12-31")
	want := map[int64]bucketTotal{
		1: {BoxOffice: 3000, Admitted: 15},
		2: {BoxOffice: 7000, Admitted: 35},
		3: {BoxOffice: 500, Admitted: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buckets = %+v, want %+v", got, want)
	}
	if un != (bucketTotal{BoxOffice: 700, Admitted: 3}) {
		t.Errorf("unassigned = %+v", un)
	}
}

func TestCanTransition(t *testing.T) {
	tests := []struct {
		from, to int
		want     bool
	}{
		{0, 1, true},
		{1, 2, true},
		{0, 2, false}, // 承認を飛ばして支払済にはできない
		{0, 0, false},
		{1, 1, false},
		{1, 0, false}, // 差し戻し（確定 → 下書き）は不可
		{2, 0, false},
		{2, 1, false},
		{2, 2, false},
		{0, 3, false},
	}
	for _, tc := range tests {
		if got := canTransition(tc.from, tc.to); got != tc.want {
			t.Errorf("canTransition(%d, %d) = %v", tc.from, tc.to, got)
		}
	}
}

func TestCSVSafe(t *testing.T) {
	tests := []struct{ in, want string }{
		{"ゴジラ-1.0", "ゴジラ-1.0"},
		{"=HYPERLINK(\"http://x\")", "'=HYPERLINK(\"http://x\")"},
		{"+81", "'+81"},
		{"-1+1", "'-1+1"},
		{"@SUM(A1)", "'@SUM(A1)"},
		{"\t=1", "'\t=1"},
		{"\r=1", "'\r=1"},
		{"", ""},
		{"東邦映画配給", "東邦映画配給"},
		{"a=b", "a=b"},
	}
	for _, tc := range tests {
		if got := csvSafe(tc.in); got != tc.want {
			t.Errorf("csvSafe(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildSettlementCSV(t *testing.T) {
	approved := "2026-12-03T10:00:00"
	paid := "2026-12-20"
	rows := []SettlementView{
		{ID: 1, Movie: "下書きの作品", Dist: "A", Box: 100, Status: 0},
		{ID: 2, Movie: "=cmd|' /C calc'!A0", Dist: "配給, \"引用\"\n改行", Box: 420000, Adm: 310, Share: 45, ByShare: 189000, MG: 300000, Pay: 300000, MGApplied: true, Status: 1, ApprovedAt: &approved},
		{ID: 3, Movie: "ゴジラ-1.0", Dist: "東邦映画配給", Box: 2480000, Adm: 1820, Share: 50, ByShare: 1240000, Pay: 1240000, Status: 2, ApprovedAt: &approved, PaidAt: &paid},
	}
	b, err := buildSettlementCSV("2026-12", rows)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("BOM がない: % x", b[:3])
	}
	if !bytes.Contains(b, []byte("\r\n")) {
		t.Error("改行が CRLF でない")
	}
	recs, err := csv.NewReader(bytes.NewReader(b[3:])).ReadAll()
	if err != nil {
		t.Fatalf("CSV として読めない: %v", err)
	}
	if len(recs) != 3 { // 見出し＋確定＋支払済（下書きは出さない）
		t.Fatalf("rows = %d: %v", len(recs), recs)
	}
	if !reflect.DeepEqual(recs[0], csvHeader) {
		t.Errorf("header = %v", recs[0])
	}
	r1 := recs[1]
	if r1[1] != "'=cmd|' /C calc'!A0" {
		t.Errorf("数式インジェクション対策がない: %q", r1[1])
	}
	if r1[2] != "配給, \"引用\"\r\n改行" && r1[2] != "配給, \"引用\"\n改行" {
		t.Errorf("エスケープ: %q", r1[2])
	}
	if r1[5] != "45.00" || r1[8] != "300000" || r1[9] != "※" || r1[10] != "確定" || r1[11] != "2026-12-03" || r1[12] != "" {
		t.Errorf("確定行 = %v", r1)
	}
	r2 := recs[2]
	if r2[1] != "ゴジラ-1.0" || r2[10] != "支払済" || r2[12] != "2026-12-20" || r2[9] != "" {
		t.Errorf("支払済行 = %v", r2)
	}

	empty, err := buildSettlementCSV("2026-11", rows[:1])
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(empty), "\r\n"); lines != 1 {
		t.Errorf("下書きのみの月は見出し行だけ: %q", empty)
	}
}

func TestShowState(t *testing.T) {
	today := "2026-12-15"
	tests := []struct {
		date            string
		start, end, now int
		cancelled       bool
		want            string
	}{
		{"2026-12-14", 600, 720, 0, false, "done"},
		{"2026-12-16", 600, 720, 900, false, "onsale"},
		{today, 600, 720, 599, false, "onsale"},
		{today, 600, 720, 600, false, "playing"},
		{today, 600, 720, 719, false, "playing"},
		{today, 600, 720, 720, false, "done"},
		{today, 600, 720, 650, true, "cancelled"},
	}
	for _, tc := range tests {
		if got := showState(tc.date, today, tc.start, tc.end, tc.now, tc.cancelled); got != tc.want {
			t.Errorf("showState(%s %d-%d now=%d) = %s, want %s", tc.date, tc.start, tc.end, tc.now, got, tc.want)
		}
	}
}

func TestTimeHelpers(t *testing.T) {
	if hhmmToMin("09:30") != 570 || hhmmToMin("x") != -1 || hhmmToMin("25:61") != -1 {
		t.Error("hhmmToMin")
	}
	if minToHHMM(570) != "09:30" || minToHHMM(24*60+15) != "00:15" {
		t.Error("minToHHMM")
	}
}

func TestAvgPriceAndRate(t *testing.T) {
	if avgPrice(0, 0) != 0 || avgPrice(3000, 2) != 1500 || avgPrice(1001, 2) != 501 || avgPrice(1000, 3) != 333 {
		t.Error("avgPrice")
	}
	if rate1(1, 0) != 0 || rate1(312, 420) != 74.3 || rate1(1, 3) != 33.3 {
		t.Errorf("rate1 = %v %v", rate1(312, 420), rate1(1, 3))
	}
}

func TestDailyTotalsAndUnclosed(t *testing.T) {
	shows := []showRow{
		{ShowDate: "2026-12-01", MovieID: 1, ScreenID: 1, Seats: 120, Ticket: 3600, Sold: 2, Admitted: 1},
		{ShowDate: "2026-12-01", MovieID: 2, ScreenID: 2, Seats: 80, Ticket: 1800, Sold: 1, Admitted: 1},
		{ShowDate: "2026-12-01", MovieID: 2, ScreenID: 2, Seats: 80, Status: 2},  // 中止
		{ShowDate: "2026-12-03", MovieID: 1, ScreenID: 1, Seats: 120},            // 売上なし
		{ShowDate: "2026-12-09", MovieID: 1, ScreenID: 1, Seats: 120, Ticket: 1}, // 期間外
	}
	goods := map[string]goodsDay{
		"2026-12-02": {Day: "2026-12-02", Food: 500, Goods: 1200},
	}
	got := dailyTotals(shows, goods, "2026-12-01", "2026-12-04")
	if len(got) != 4 {
		t.Fatalf("days = %d", len(got))
	}
	want1 := DayTotals{Ticket: 5400, Total: 5400, Sold: 3, Admitted: 2, Capacity: 200, Shows: 2}
	if got["2026-12-01"] != want1 {
		t.Errorf("12/01 = %+v, want %+v", got["2026-12-01"], want1)
	}
	if g := got["2026-12-02"]; g.Food != 500 || g.Goods != 1200 || g.Total != 1700 {
		t.Errorf("12/02 = %+v", g)
	}
	closings := map[string]closingRow{"2026-12-02": {Date: "2026-12-02"}}
	un := unclosedDates(got, closings, "2026-12-01", "2026-12-04")
	if !reflect.DeepEqual(un, []string{"2026-12-01"}) { // 12/02 は締め済み、12/03・04 は売上なし
		t.Errorf("unclosed = %v", un)
	}
}

func TestGroupShows(t *testing.T) {
	shows := []showRow{
		{MovieID: 1, Title: "A", ScreenID: 1, ScreenName: "SCREEN 1", Seats: 100, Ticket: 3000, Sold: 2},
		{MovieID: 1, Title: "A", ScreenID: 2, ScreenName: "SCREEN 2", Seats: 50, Ticket: 1500, Sold: 1},
		{MovieID: 2, Title: "B", ScreenID: 2, ScreenName: "SCREEN 2", Seats: 50, Ticket: 9000, Sold: 5, Admitted: 4},
		{MovieID: 2, Title: "B", ScreenID: 2, ScreenName: "SCREEN 2", Seats: 50, Status: 2},
	}
	byMovie := groupShows(shows, true)
	if len(byMovie) != 2 || byMovie[0].Key != 2 || byMovie[0].Shows != 1 || byMovie[0].Capacity != 50 ||
		byMovie[0].AvgPrice != 1800 || byMovie[0].Occupancy != 10 {
		t.Errorf("byMovie = %+v", byMovie)
	}
	if byMovie[1].Key != 1 || byMovie[1].Shows != 2 || byMovie[1].Ticket != 4500 || byMovie[1].Occupancy != 2 {
		t.Errorf("byMovie[1] = %+v", byMovie[1])
	}
	byScreen := groupShows(shows, false)
	if len(byScreen) != 2 || byScreen[0].Name != "SCREEN 2" || byScreen[0].Ticket != 10500 || byScreen[0].Shows != 2 {
		t.Errorf("byScreen = %+v", byScreen)
	}
}
