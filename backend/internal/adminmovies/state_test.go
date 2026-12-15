package adminmovies

import (
	"reflect"
	"testing"
)

func p(id int64, start, end string, status int) period {
	return period{ID: id, Start: start, End: end, Status: status}
}

// 公開状態の判定（02 B）：上映中 > 公開予定 > 終映
func TestPublicState(t *testing.T) {
	const today = "2026-12-02"
	tests := []struct {
		name string
		in   []period
		want string
	}{
		{"契約なし", nil, stateEnded},
		{"期間中", []period{p(1, "2026-11-01", "2026-12-05", 0)}, stateShowing},
		{"開始日当日", []period{p(1, "2026-12-02", "2026-12-31", 0)}, stateShowing},
		{"終了日当日", []period{p(1, "2026-11-01", "2026-12-02", 0)}, stateShowing},
		{"開始前", []period{p(1, "2026-12-10", "2027-01-31", 0)}, stateUpcoming},
		{"終了日の翌日", []period{p(1, "2026-11-01", "2026-12-01", 0)}, stateEnded},
		{"打ち切り（期間中でも終映）", []period{p(1, "2026-11-01", "2026-12-31", 2)}, stateEnded},
		{"終了（f_status=1）", []period{p(1, "2026-11-01", "2026-12-31", 1)}, stateEnded},
		{"打ち切り＋開始前の有効契約", []period{p(1, "2026-11-01", "2026-12-31", 2), p(2, "2027-01-10", "2027-01-31", 0)}, stateUpcoming},
		{"終わった契約＋期間中の契約", []period{p(1, "2026-09-01", "2026-10-31", 0), p(2, "2026-11-15", "2026-12-15", 0)}, stateShowing},
		{"開始前と期間中（期間中が優先）", []period{p(1, "2027-01-01", "2027-01-31", 0), p(2, "2026-11-15", "2026-12-15", 0)}, stateShowing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PublicState(tc.in, today); got != tc.want {
				t.Errorf("PublicState = %q, want %q", got, tc.want)
			}
			wantFlag := 0
			if tc.want == stateShowing {
				wantFlag = 1
			}
			if got := isShowingFlag(PublicState(tc.in, today)); got != wantFlag {
				t.Errorf("isShowingFlag = %d, want %d", got, wantFlag)
			}
		})
	}
}

func TestEffectiveStatus(t *testing.T) {
	const today = "2026-12-02"
	tests := []struct {
		in   period
		want int
	}{
		{p(1, "2026-11-01", "2026-12-02", 0), 0},
		{p(1, "2026-11-01", "2026-12-01", 0), 1},
		{p(1, "2026-11-01", "2026-12-31", 2), 2},
		{p(1, "2026-11-01", "2026-12-31", 1), 1},
		{p(1, "2027-01-01", "2027-01-31", 0), 0},
	}
	for _, tc := range tests {
		if got := EffectiveStatus(tc.in, today); got != tc.want {
			t.Errorf("EffectiveStatus(%+v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

// 重なり判定：同じ作品の有効な契約だけ。両端を含む。
func TestFindOverlap(t *testing.T) {
	existing := []period{
		p(1, "2026-11-01", "2026-12-05", 0),
		p(2, "2027-01-10", "2027-01-31", 0),
		p(3, "2026-12-10", "2026-12-20", 2), // 打ち切りは対象外
		p(4, "2026-09-01", "2026-09-30", 1), // 終了は対象外
	}
	tests := []struct {
		name       string
		start, end string
		except     int64
		wantID     int64 // 0 = 重ならない
	}{
		{"前の契約の後", "2026-12-06", "2026-12-31", 0, 0},
		{"終了日と同じ日に開始", "2026-12-05", "2026-12-31", 0, 1},
		{"中に含まれる", "2026-11-10", "2026-11-20", 0, 1},
		{"全体を含む", "2026-10-01", "2027-02-28", 0, 1},
		{"次の契約の開始日に終了", "2026-12-06", "2027-01-10", 0, 2},
		{"打ち切りとだけ重なる", "2026-12-10", "2026-12-20", 0, 0},
		{"終了とだけ重なる", "2026-09-10", "2026-09-20", 0, 0},
		{"自分自身は除く（延長）", "2026-11-01", "2026-12-31", 1, 0},
		{"自分を除いても次と重なる", "2026-11-01", "2027-01-15", 1, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FindOverlap(existing, tc.start, tc.end, tc.except)
			if tc.wantID == 0 {
				if ok {
					t.Errorf("overlap with %+v, want none", got)
				}
				return
			}
			if !ok || got.ID != tc.wantID {
				t.Errorf("FindOverlap = %+v (%v), want id %d", got, ok, tc.wantID)
			}
		})
	}
}

func TestOverlapMessage(t *testing.T) {
	got := overlapMessage(p(1, "2026-11-01", "2026-12-05", 0))
	if want := "期間が既存の契約（11/01〜12/05）と重なっています"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// 枠割り当て（G04）の候補：その日を含む有効な契約
func TestShowableContract(t *testing.T) {
	list := []period{
		p(1, "2026-11-01", "2026-12-05", 0),
		p(2, "2026-12-10", "2026-12-31", 2),
		p(3, "2027-01-10", "2027-01-31", 0),
	}
	tests := []struct {
		date   string
		wantID int64
	}{
		{"2026-11-01", 1},
		{"2026-12-05", 1},
		{"2026-12-06", 0},
		{"2026-12-15", 0}, // 打ち切りの期間内
		{"2027-01-31", 3},
		{"2027-02-01", 0},
	}
	for _, tc := range tests {
		got, ok := ShowableContract(list, tc.date)
		if tc.wantID == 0 && ok {
			t.Errorf("%s: got %+v, want none", tc.date, got)
		}
		if tc.wantID != 0 && (!ok || got.ID != tc.wantID) {
			t.Errorf("%s: got %+v (%v), want id %d", tc.date, got, ok, tc.wantID)
		}
	}
}

func TestPrimaryContract(t *testing.T) {
	const today = "2026-12-02"
	tests := []struct {
		name   string
		in     []period
		wantID int64
	}{
		{"なし", nil, 0},
		{"期間中を優先", []period{p(1, "2026-11-01", "2026-12-05", 0), p(2, "2027-01-01", "2027-01-31", 0)}, 1},
		{"期間中が無ければ開始前", []period{p(1, "2026-09-01", "2026-10-31", 0), p(2, "2027-01-01", "2027-01-31", 0)}, 2},
		{"どちらも無ければ開始日が新しいもの", []period{p(1, "2026-09-01", "2026-10-31", 0), p(2, "2026-10-01", "2026-12-31", 2)}, 2},
	}
	for _, tc := range tests {
		got, ok := PrimaryContract(tc.in, today)
		if tc.wantID == 0 {
			if ok {
				t.Errorf("%s: got %+v", tc.name, got)
			}
			continue
		}
		if !ok || got.ID != tc.wantID {
			t.Errorf("%s: got %+v, want id %d", tc.name, got, tc.wantID)
		}
	}
}

// M06 の対象範囲（今日以降で契約期間外になる日付）
func TestLostRanges(t *testing.T) {
	const today = "2026-12-02"
	base := p(1, "2026-11-01", "2026-12-31", 0)
	tests := []struct {
		name  string
		after period
		want  []dateRange
	}{
		{"延長（失う日なし）", p(1, "2026-11-01", "2027-01-15", 0), nil},
		{"短縮", p(1, "2026-11-01", "2026-12-20", 0), []dateRange{{"2026-12-21", "2026-12-31"}}},
		{"今日より前に短縮（過去分は含めない）", p(1, "2026-11-01", "2026-11-20", 0), []dateRange{{"2026-12-02", "2026-12-31"}}},
		{"打ち切り（今日以降の全部）", p(1, "2026-11-01", "2026-12-31", 2), []dateRange{{"2026-12-02", "2026-12-31"}}},
		{"変更なし", base, nil},
	}
	for _, tc := range tests {
		got := LostRanges(base, tc.after, today)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}

	// 開始前の契約の開始日を後ろにずらす → 前側が外れる
	future := p(2, "2026-12-10", "2026-12-31", 0)
	got := LostRanges(future, p(2, "2026-12-15", "2026-12-31", 0), today)
	want := []dateRange{{"2026-12-10", "2026-12-14"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("start shift: got %v, want %v", got, want)
	}
}

func TestSubtractRange(t *testing.T) {
	a := dateRange{"2026-12-01", "2026-12-31"}
	tests := []struct {
		b    dateRange
		want []dateRange
	}{
		{dateRange{}, []dateRange{a}},
		{dateRange{"2027-01-01", "2027-01-05"}, []dateRange{a}},
		{dateRange{"2026-12-10", "2026-12-20"}, []dateRange{{"2026-12-01", "2026-12-09"}, {"2026-12-21", "2026-12-31"}}},
		{dateRange{"2026-11-01", "2027-01-31"}, nil},
		{dateRange{"2026-12-01", "2026-12-15"}, []dateRange{{"2026-12-16", "2026-12-31"}}},
	}
	for _, tc := range tests {
		if got := subtractRange(a, tc.b); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("subtract %v: got %v, want %v", tc.b, got, tc.want)
		}
	}
}

// 精算済みの月にかかる変更は不可（03 G03-3）
func TestSettledConflict(t *testing.T) {
	const today = "2026-12-02"
	before := p(1, "2026-11-01", "2026-12-31", 0)
	settled := []string{"2026-11-01"}
	tests := []struct {
		name      string
		after     period
		financial bool
		wantMonth string
	}{
		{"12月内の延長は可", p(1, "2026-11-01", "2027-01-15", 0), false, ""},
		{"12月内の短縮は可", p(1, "2026-11-01", "2026-12-15", 0), false, ""},
		{"11月まで短縮は不可", p(1, "2026-11-01", "2026-11-20", 0), false, "2026-11"},
		{"打ち切り（今日以降だけ対象）は可", p(1, "2026-11-01", "2026-12-31", 2), false, ""},
		{"歩合の変更は期間全体が対象", before, true, "2026-11"},
	}
	for _, tc := range tests {
		m, ok := SettledConflict(settled, ChangedRanges(before, tc.after, today, tc.financial))
		if tc.wantMonth == "" && ok {
			t.Errorf("%s: conflict %s, want none", tc.name, m)
		}
		if tc.wantMonth != "" && m != tc.wantMonth {
			t.Errorf("%s: got %q (%v), want %s", tc.name, m, ok, tc.wantMonth)
		}
	}
	if _, ok := SettledConflict(nil, []dateRange{{"2026-01-01", "2026-12-31"}}); ok {
		t.Error("no settlements: want no conflict")
	}
}

func TestBuildLostWarning(t *testing.T) {
	if w := buildLostWarning(nil); w != nil {
		t.Fatalf("want nil, got %+v", w)
	}
	w := buildLostWarning([]string{"2026-12-07", "2026-12-06", "2026-12-06"})
	if w == nil || w.Code != "M06" || w.From != "2026-12-06" || w.Count != 3 {
		t.Fatalf("got %+v", w)
	}
	if want := "12/06以降の上映 3回 が契約期間外になります"; w.Message != want {
		t.Errorf("message = %q, want %q", w.Message, want)
	}
}

func TestDateHelpers(t *testing.T) {
	for _, s := range []string{"2026-12-01", "2028-02-29"} {
		if !validDate(s) {
			t.Errorf("validDate(%q) = false", s)
		}
	}
	for _, s := range []string{"", "2026-13-01", "2026-02-30", "2026-1-01", "2026/12/01", "2026-12-01T00:00:00", "2027-02-29"} {
		if validDate(s) {
			t.Errorf("validDate(%q) = true", s)
		}
	}
	if got := daysBetween("2026-12-02", "2026-12-05"); got != 3 {
		t.Errorf("daysBetween = %d", got)
	}
	if got := daysBetween("2026-12-31", "2027-01-01"); got != 1 {
		t.Errorf("daysBetween year = %d", got)
	}
	if got := addDays("2026-12-31", 1); got != "2027-01-01" {
		t.Errorf("addDays = %s", got)
	}
}
