package admingate

import (
	"testing"
	"time"
)

// at は 2026-12-02（gate-sample.json の「今日」）の JST 時刻を作る。
func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation("2006-01-02 15:04:05", s, jst)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func show(t *testing.T, date, start string, minutes int) (time.Time, time.Time) {
	t.Helper()
	s, e, err := ShowTimes(date, start, &minutes)
	if err != nil {
		t.Fatal(err)
	}
	return s, e
}

func TestJudge(t *testing.T) {
	// 14:40 開始・125分（gate-sample の HAL-483920：14:40〜16:45）→ 入場 14:25〜15:10
	s1440, e1440 := show(t, "2026-12-02", "14:40:00", 125)
	// 13:50 開始（HAL-483880）→ 途中入場は 14:20 まで
	s1350, e1350 := show(t, "2026-12-02", "13:50:00", 120)
	// 12:00 開始・終了済み（HAL-483870）
	s1200, e1200 := show(t, "2026-12-02", "12:00:00", 100)
	// 翌日の上映（HAL-483950）
	s1203, e1203 := show(t, "2026-12-03", "10:00:00", 120)
	// 17:30 開始（HAL-483990）→ 入場は 17:15 から
	s1730, e1730 := show(t, "2026-12-02", "17:30:00", 120)
	// 25分の短編：開始30分後より先に終わる
	sShort, eShort := show(t, "2026-12-02", "14:00:00", 25)
	// 日付をまたぐ深夜の回（12/02 23:55 開始）
	sLate, eLate := show(t, "2026-12-02", "23:55:00", 120)
	used := at(t, "2026-12-02 14:31:00")

	base := func(s, e time.Time) JudgeInput {
		return JudgeInput{ReservationStatus: 0, HasTicket: true, TicketStatus: 0, Start: s, End: e}
	}
	with := func(in JudgeInput, f func(*JudgeInput)) JudgeInput { f(&in); return in }

	tests := []struct {
		name       string
		in         JudgeInput
		now        string
		wantResult string
		wantReason string
	}{
		// ── 4-1 の表：入場可 ──
		{"入場可（未発券0）", base(s1440, e1440), "2026-12-02 14:30:00", ResultOK, ""},
		{"入場可（発券済1）", with(base(s1440, e1440), func(i *JudgeInput) { i.TicketStatus = ticketIssued }), "2026-12-02 14:30:00", ResultOK, ""},
		{"入場可（予約1:発券済）", with(base(s1440, e1440), func(i *JudgeInput) { i.ReservationStatus = 1 }), "2026-12-02 14:30:00", ResultOK, ""},

		// ── 入場済み（M21） ──
		{"入場済み（状態2）", with(base(s1440, e1440), func(i *JudgeInput) { i.TicketStatus = ticketEntered; i.UsedAt = &used }), "2026-12-02 14:35:00", ResultAlreadyEntered, ""},
		{"入場済み（入場時刻だけある）", with(base(s1440, e1440), func(i *JudgeInput) { i.UsedAt = &used }), "2026-12-02 14:35:00", ResultAlreadyEntered, ""},
		{"入場済みは時間外より優先", with(base(s1200, e1200), func(i *JudgeInput) { i.TicketStatus = ticketEntered }), "2026-12-02 18:00:00", ResultAlreadyEntered, ""},

		// ── キャンセル済み（M22） ──
		{"予約キャンセル", with(base(s1440, e1440), func(i *JudgeInput) { i.ReservationStatus = reservationCancelled }), "2026-12-02 14:30:00", ResultCancelled, ReasonReservationCancelled},
		{"チケット無効", with(base(s1440, e1440), func(i *JudgeInput) { i.TicketStatus = ticketInvalid }), "2026-12-02 14:30:00", ResultCancelled, ReasonTicketInvalid},
		{"チケットなし", with(base(s1440, e1440), func(i *JudgeInput) { i.HasTicket = false }), "2026-12-02 14:30:00", ResultCancelled, ReasonNoTicket},
		{"キャンセルは入場済みより優先", with(base(s1440, e1440), func(i *JudgeInput) { i.ReservationStatus = reservationCancelled; i.UsedAt = &used }), "2026-12-02 14:30:00", ResultCancelled, ReasonReservationCancelled},

		// ── 日付・時間外（M23） ──
		{"本日の上映ではない（翌日）", base(s1203, e1203), "2026-12-02 14:30:00", ResultOutOfTime, ReasonNotToday},
		{"本日の上映ではない（前日）", base(s1440, e1440), "2026-12-03 14:30:00", ResultOutOfTime, ReasonNotToday},
		{"上映終了", base(s1200, e1200), "2026-12-02 14:30:00", ResultOutOfTime, ReasonEnded},
		{"上映終了（終了時刻ちょうど）", base(s1200, e1200), "2026-12-02 13:40:00", ResultOutOfTime, ReasonEnded},
		{"開場前", base(s1730, e1730), "2026-12-02 14:30:00", ResultOutOfTime, ReasonTooEarly},
		{"途中入場の締切後（HAL-483880）", base(s1350, e1350), "2026-12-02 14:30:00", ResultOutOfTime, ReasonTooLate},

		// ── 15分前の境界 ──
		{"開始16分前は開場前", base(s1440, e1440), "2026-12-02 14:24:00", ResultOutOfTime, ReasonTooEarly},
		{"開始15分1秒前は開場前", base(s1440, e1440), "2026-12-02 14:24:59", ResultOutOfTime, ReasonTooEarly},
		{"開始15分前ちょうどは入場可", base(s1440, e1440), "2026-12-02 14:25:00", ResultOK, ""},
		{"開始ちょうどは入場可", base(s1440, e1440), "2026-12-02 14:40:00", ResultOK, ""},

		// ── 30分後の境界（13:50 開始 → 14:20 まで） ──
		{"開始30分後ちょうどは入場可", base(s1350, e1350), "2026-12-02 14:20:00", ResultOK, ""},
		{"14:20:59 は 14:20 までに含む", base(s1350, e1350), "2026-12-02 14:20:59", ResultOK, ""},
		{"開始31分後は締切後", base(s1350, e1350), "2026-12-02 14:21:00", ResultOutOfTime, ReasonTooLate},

		// ── そのほか ──
		{"短編は締切前でも終了後は ended", base(sShort, eShort), "2026-12-02 14:26:00", ResultOutOfTime, ReasonEnded},
		{"短編の終了前は入場可", base(sShort, eShort), "2026-12-02 14:24:00", ResultOK, ""},
		{"深夜の回：日付をまたいだ途中入場は可", base(sLate, eLate), "2026-12-03 00:10:00", ResultOK, ""},
		{"深夜の回：締切後は本日の上映ではない", base(sLate, eLate), "2026-12-03 00:30:00", ResultOutOfTime, ReasonNotToday},
		{"UTC の now でも JST で判定する", base(s1440, e1440), "", ResultOK, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var now time.Time
			if tc.now == "" {
				now = time.Date(2026, 12, 2, 5, 30, 0, 0, time.UTC) // = JST 14:30
			} else {
				now = at(t, tc.now)
			}
			got := Judge(tc.in, now)
			if got.Result != tc.wantResult || got.Reason != tc.wantReason {
				t.Fatalf("got %s/%s, want %s/%s", got.Result, got.Reason, tc.wantResult, tc.wantReason)
			}
			if got.OK() != (tc.wantResult == ResultOK) {
				t.Fatalf("OK() = %v", got.OK())
			}
		})
	}
}

func TestJudgeOpenCloseTimes(t *testing.T) {
	s, e := show(t, "2026-12-02", "13:50:00", 120)
	j := Judge(JudgeInput{HasTicket: true, Start: s, End: e}, at(t, "2026-12-02 14:30:00"))
	if j.OpenAt != "13:35" || j.CloseAt != "14:20" {
		t.Fatalf("open/close = %s/%s, want 13:35/14:20", j.OpenAt, j.CloseAt)
	}
	// 05 4-1 の例：14:40 開始なら 14:25〜15:10
	s, e = show(t, "2026-12-02", "14:40", 120)
	j = Judge(JudgeInput{HasTicket: true, Start: s, End: e}, at(t, "2026-12-02 14:30:00"))
	if j.OpenAt != "14:25" || j.CloseAt != "15:10" {
		t.Fatalf("open/close = %s/%s, want 14:25/15:10", j.OpenAt, j.CloseAt)
	}
}

func TestSeatChangeBlocker(t *testing.T) {
	s, e := show(t, "2026-12-02", "14:40:00", 120)
	used := at(t, "2026-12-02 14:31:00")
	ok := JudgeInput{HasTicket: true, Start: s, End: e}
	tests := []struct {
		name string
		in   JudgeInput
		now  string
		want string
	}{
		{"変更できる（上映前）", ok, "2026-12-02 10:00:00", ""},
		{"変更できる（上映中）", ok, "2026-12-02 15:30:00", ""},
		{"変更できる（前日）", ok, "2026-12-01 10:00:00", ""},
		{"キャンセル済み", func() JudgeInput { i := ok; i.ReservationStatus = 2; return i }(), "2026-12-02 10:00:00", ReasonReservationCancelled},
		{"チケット無効", func() JudgeInput { i := ok; i.TicketStatus = 3; return i }(), "2026-12-02 10:00:00", ReasonTicketInvalid},
		{"チケットなし", func() JudgeInput { i := ok; i.HasTicket = false; return i }(), "2026-12-02 10:00:00", ReasonNoTicket},
		{"入場済み", func() JudgeInput { i := ok; i.TicketStatus = 2; i.UsedAt = &used; return i }(), "2026-12-02 14:35:00", ResultAlreadyEntered},
		{"上映終了（終了時刻ちょうど）", ok, "2026-12-02 16:40:00", ReasonEnded},
		{"上映終了（翌日）", ok, "2026-12-03 09:00:00", ReasonEnded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SeatChangeBlocker(tc.in, at(t, tc.now)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestShowTimes(t *testing.T) {
	d := 125
	s, e, err := ShowTimes("2026-12-02", "14:40:00", &d)
	if err != nil || s.Format("2006-01-02 15:04") != "2026-12-02 14:40" || e.Format("15:04") != "16:45" {
		t.Fatalf("got %v %v %v", s, e, err)
	}
	if _, off := s.Zone(); off != 9*3600 {
		t.Fatalf("zone offset = %d, want JST", off)
	}
	// 上映時間 NULL → DefaultDuration
	s, e, err = ShowTimes("2026-12-02", "14:40", nil)
	if err != nil || e.Sub(s) != DefaultDuration {
		t.Fatalf("default duration: %v %v %v", s, e, err)
	}
	// 小数秒つき
	if _, _, err := ShowTimes("2026-12-02", "14:40:00.000000", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ShowTimes("2026/12/02", "14:40", nil); err == nil {
		t.Fatal("want error for bad date")
	}
}

func TestLookupCandidates(t *testing.T) {
	tests := []struct {
		key       string
		wantCodes []string
		wantQR    string
		wantOK    bool
	}{
		{"483920", []string{"HAL-483920"}, "483920", true},
		{" 483920 ", []string{"HAL-483920"}, "483920", true},
		{"HAL-483920", []string{"HAL-483920"}, "HAL-483920", true},
		{"hal-483920", []string{"hal-483920", "HAL-483920"}, "hal-483920", true},
		{"20261215143000", []string{"HAL20261215143000"}, "20261215143000", true},
		{"HAL20261215143000", []string{"HAL20261215143000"}, "HAL20261215143000", true},
		{"3f2c1b6e-1d2a-4c55-9a0b-1234567890ab", []string{"3f2c1b6e-1d2a-4c55-9a0b-1234567890ab", "3F2C1B6E-1D2A-4C55-9A0B-1234567890AB"}, "3f2c1b6e-1d2a-4c55-9a0b-1234567890ab", true},
		{"", nil, "", false},
		{"   ", nil, "", false},
		{"abc\x00def", nil, "", false},
		{string(make([]byte, 501)), nil, "", false},
	}
	for _, tc := range tests {
		codes, qr, ok := LookupCandidates(tc.key)
		if ok != tc.wantOK || qr != tc.wantQR || len(codes) != len(tc.wantCodes) {
			t.Errorf("%q: got %v %q %v", tc.key, codes, qr, ok)
			continue
		}
		for i := range codes {
			if codes[i] != tc.wantCodes[i] {
				t.Errorf("%q: codes[%d] = %q, want %q", tc.key, i, codes[i], tc.wantCodes[i])
			}
		}
	}
}

func TestMapStatus(t *testing.T) {
	tests := []struct {
		stock int
		res   bool
		want  string
	}{
		{stockEmpty, false, "empty"},
		{stockReserved, false, "reserved"},
		{stockReserved, true, "reserved"},
		{stockEmpty, true, "reserved"}, // 在庫と明細の不整合は予約ありを優先
		{stockUnusable, true, "unusable"},
		{stockUnusable, false, "unusable"},
		{stockHeld, false, "held"},
	}
	for _, tc := range tests {
		if got := mapStatus(tc.stock, tc.res); got != tc.want {
			t.Errorf("mapStatus(%d,%v) = %s, want %s", tc.stock, tc.res, got, tc.want)
		}
	}
}

func TestReservationRowStateAndName(t *testing.T) {
	str := func(s string) *string { return &s }
	i64 := func(n int64) *int64 { return &n }
	in := func(n int) *int { return &n }
	member := reservationRow{MemberID: i64(1), LastName: str("山田"), FirstName: str("太郎"), TicketID: i64(1), TicketStatus: in(0)}
	if n, g := member.name(); n != "山田 太郎" || g {
		t.Fatalf("member name = %q guest=%v", n, g)
	}
	guest := reservationRow{GuestName: str("鈴木"), TicketID: i64(2), TicketStatus: in(1)}
	if n, g := guest.name(); n != "鈴木" || !g {
		t.Fatalf("guest name = %q guest=%v", n, g)
	}
	if member.state() != "not_entered" || guest.state() != "not_entered" {
		t.Fatal("want not_entered")
	}
	entered := reservationRow{TicketID: i64(3), TicketStatus: in(2), UsedAt: str("2026-12-02T14:31:00")}
	if entered.state() != "entered" {
		t.Fatal("want entered")
	}
	if u := entered.usedAt(); u == nil || u.Format(time.RFC3339) != "2026-12-02T14:31:00+09:00" {
		t.Fatalf("usedAt = %v", u)
	}
	cancelled := reservationRow{ReservationStatus: 2, TicketID: i64(4), TicketStatus: in(0)}
	invalid := reservationRow{TicketID: i64(5), TicketStatus: in(3)}
	noTicket := reservationRow{}
	for _, r := range []reservationRow{cancelled, invalid, noTicket} {
		if r.state() != "cancelled" {
			t.Fatalf("want cancelled: %+v", r)
		}
	}
}
