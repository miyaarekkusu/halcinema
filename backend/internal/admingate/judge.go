package admingate

import (
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // tzdata が無い環境（Windows・軽量コンテナ）でも Asia/Tokyo を読めるようにする
)

// 入場できる時間（05_gate.md 4-1・4-6-2）：上映開始の15分前から、開始30分後まで。
const (
	OpenBefore = 15 * time.Minute
	LateLimit  = 30 * time.Minute
)

// DefaultDuration は t_MOVIE.f_duration が NULL（上映時間未定）のときに使う上映時間。
const DefaultDuration = 120 * time.Minute

// 判定結果（05_gate.md 4-1 の表）。入場を記録できるのは ResultOK のときだけ。
const (
	ResultOK             = "ok"              // 入場可
	ResultAlreadyEntered = "already_entered" // 入場済み（M21）
	ResultCancelled      = "cancelled"       // キャンセル済み／チケット無効（M22）
	ResultOutOfTime      = "out_of_time"     // 日付・時間外（M23）
)

// ResultOutOfTime の理由。
const (
	ReasonNotToday = "not_today" // 本日の上映ではない
	ReasonEnded    = "ended"     // 上映が終了している
	ReasonTooEarly = "too_early" // 開場前（開始15分前より前）
	ReasonTooLate  = "too_late"  // 途中入場の受付終了後（開始30分後より後）
)

// ResultCancelled の補足理由。
const (
	ReasonReservationCancelled = "reservation_cancelled" // 予約 2:キャンセル
	ReasonTicketInvalid        = "ticket_invalid"        // チケット 3:無効
	ReasonNoTicket             = "no_ticket"             // チケット行が無い（データ不整合）
)

// 状態値（DATABASE.md 状態値一覧）。
const (
	reservationCancelled = 2

	ticketNotIssued = 0
	ticketIssued    = 1
	ticketEntered   = 2
	ticketInvalid   = 3

	stockEmpty    = 0
	stockReserved = 1
	stockUnusable = 2
	stockHeld     = 3
)

var jst = loadJST()

// loadJST は Asia/Tokyo を返す。読めない場合は UTC+9 固定にする（日本は夏時間なし）。
func loadJST() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tokyo"); err == nil {
		return loc
	}
	return time.FixedZone("JST", 9*60*60)
}

// JudgeInput は判定に使う値。時刻はすべて JST。
type JudgeInput struct {
	ReservationStatus int        // t_RESERVATION.f_reservation_status
	HasTicket         bool       // t_TICKET の行があるか
	TicketStatus      int        // t_TICKET.f_ticket_status
	UsedAt            *time.Time // t_TICKET.f_used_at
	Start             time.Time  // 上映開始（f_show_date + f_start_time）
	End               time.Time  // 上映終了（開始 + 上映時間）
}

// Judgement は照会結果の判定。
type Judgement struct {
	Result  string `json:"result"`
	Reason  string `json:"reason,omitempty"`
	OpenAt  string `json:"open_at"`  // 入場開始（HH:MM）
	CloseAt string `json:"close_at"` // 途中入場の締切（HH:MM）
}

// OK は入場を記録できるかどうか。
func (j Judgement) OK() bool { return j.Result == ResultOK }

// Judge は 05_gate.md 4-1 の判定を行う（DB を使わない純粋な関数）。
// 優先順位は admin/gate.js の judge() と同じ：キャンセル → 入場済み → 日付・時間外 → 入場可。
//   - 入場できる時間は [開始-15分, 開始+30分]（両端を含む）。分単位で比べる（14:20:59 は「14:20 まで」に含む）。
//   - 上映終了（終了時刻 <= 今）は ended。
//   - 日付をまたぐ深夜の回のため、入場できる時間内なら日付が違っても ok にする。
func Judge(in JudgeInput, now time.Time) Judgement {
	start := in.Start.In(jst)
	end := in.End.In(jst)
	now = now.In(jst).Truncate(time.Minute)
	open := start.Add(-OpenBefore)
	closeAt := start.Add(LateLimit)
	j := Judgement{OpenAt: open.Format("15:04"), CloseAt: closeAt.Format("15:04")}

	switch {
	case in.ReservationStatus == reservationCancelled:
		j.Result, j.Reason = ResultCancelled, ReasonReservationCancelled
		return j
	case !in.HasTicket:
		j.Result, j.Reason = ResultCancelled, ReasonNoTicket
		return j
	case in.TicketStatus == ticketInvalid:
		j.Result, j.Reason = ResultCancelled, ReasonTicketInvalid
		return j
	case in.TicketStatus == ticketEntered || in.UsedAt != nil:
		j.Result = ResultAlreadyEntered
		return j
	}

	inWindow := !now.Before(open) && !now.After(closeAt) && now.Before(end)
	switch {
	case inWindow:
		j.Result = ResultOK
	case !sameDay(start, now):
		j.Result, j.Reason = ResultOutOfTime, ReasonNotToday
	case !now.Before(end):
		j.Result, j.Reason = ResultOutOfTime, ReasonEnded
	case now.Before(open):
		j.Result, j.Reason = ResultOutOfTime, ReasonTooEarly
	default:
		j.Result, j.Reason = ResultOutOfTime, ReasonTooLate
	}
	return j
}

// SeatChangeBlocker は座席変更できない理由を返す（変更できるなら ""）。05_gate.md 4-3・M27。
// gate.js の seatChangeBlocker() と同じ：キャンセル済み／入場済み／上映終了後。
func SeatChangeBlocker(in JudgeInput, now time.Time) string {
	switch {
	case in.ReservationStatus == reservationCancelled:
		return ReasonReservationCancelled
	case !in.HasTicket:
		return ReasonNoTicket
	case in.TicketStatus == ticketInvalid:
		return ReasonTicketInvalid
	case in.TicketStatus == ticketEntered || in.UsedAt != nil:
		return ResultAlreadyEntered
	case !now.In(jst).Before(in.End.In(jst)):
		return ReasonEnded
	}
	return ""
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.In(jst).Date()
	by, bm, bd := b.In(jst).Date()
	return ay == by && am == bm && ad == bd
}

// ShowTimes は f_show_date（YYYY-MM-DD）と f_start_time（HH:MM[:SS]）から JST の開始・終了時刻を作る。
// durationMin が nil または 0 以下なら DefaultDuration を使う。
func ShowTimes(showDate, startTime string, durationMin *int) (time.Time, time.Time, error) {
	st := startTime
	if len(st) == 5 {
		st += ":00"
	}
	if len(st) > 8 { // "14:30:00.000000" のような小数秒を落とす
		st = st[:8]
	}
	start, err := time.ParseInLocation("2006-01-02 15:04:05", showDate+" "+st, jst)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	d := DefaultDuration
	if durationMin != nil && *durationMin > 0 {
		d = time.Duration(*durationMin) * time.Minute
	}
	return start, start.Add(d), nil
}

var (
	sixDigits      = regexp.MustCompile(`^[0-9]{6}$`)
	fourteenDigits = regexp.MustCompile(`^[0-9]{14}$`)
)

// LookupCandidates は照会キー（QR または予約番号）から、予約番号として探す候補と QR として探す値を返す。
//   - 数字6桁は "HAL-" を付ける（gate.js と同じ。483920 → HAL-483920）
//   - 数字14桁は "HAL" を付ける（Web 予約の予約番号 HAL20261215143000 の形式）
//   - 予約番号は大文字小文字を区別せず探せるよう、大文字にしたものも候補に入れる
//   - QR は入力そのまま（UUID は小文字のため大文字化しない）
func LookupCandidates(key string) (codes []string, qr string, ok bool) {
	k := strings.TrimSpace(key)
	if !validKey(k) {
		return nil, "", false
	}
	add := func(s string) {
		for _, c := range codes {
			if c == s {
				return
			}
		}
		codes = append(codes, s)
	}
	switch {
	case sixDigits.MatchString(k):
		add("HAL-" + k)
	case fourteenDigits.MatchString(k):
		add("HAL" + k)
	default:
		add(k)
		add(strings.ToUpper(k))
	}
	return codes, k, true
}

// validKey は照会キーとして受け付ける文字列か（1〜500文字、制御文字なし。f_qr_code は VARCHAR(500)）。
func validKey(s string) bool {
	if len(s) < 1 || len(s) > 500 {
		return false
	}
	for _, c := range s {
		if c < 32 || c == 127 {
			return false
		}
	}
	return true
}
