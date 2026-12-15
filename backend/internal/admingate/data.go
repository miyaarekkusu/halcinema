package admingate

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// activeReservationSQL は「キャンセルされていない予約」の条件（r = t_reservation、t = t_ticket の LEFT JOIN）。
// gate.js の isActive()：予約 2:キャンセル でなく、チケット 3:無効 でもない。
const activeReservationSQL = `r.f_reservation_status <> 2 AND COALESCE(t.f_ticket_status, 0) <> 3`

// enteredSQL は「入場済み」の条件。
const enteredSQL = `(t.f_ticket_status = 2 OR t.f_used_at IS NOT NULL)`

// usedAtTextSQL は f_used_at を JST の壁時計として文字列で読む（ドライバのタイムゾーン解釈に左右されないため）。
const usedAtTextSQL = `to_char(t.f_used_at, 'YYYY-MM-DD"T"HH24:MI:SS')`

// scheduleRow は上映回1件（作品・スクリーンつき）。
type scheduleRow struct {
	ScheduleID int64  `gorm:"column:f_schedule_id"`
	MovieTitle string `gorm:"column:movie_title"`
	Duration   *int   `gorm:"column:f_duration"`
	ScreenID   int64  `gorm:"column:f_screen_id"`
	ScreenName string `gorm:"column:screen_name"`
	SeatCount  int    `gorm:"column:seat_count"`
	ShowDate   string `gorm:"column:show_date"`
	StartTime  string `gorm:"column:start_time"`
}

const scheduleSelectSQL = `
	SELECT s.f_schedule_id, m.f_title AS movie_title, m.f_duration,
	       s.f_screen_id, sc.f_screen_name AS screen_name, sc.f_seat_count AS seat_count,
	       CAST(s.f_show_date AS TEXT) AS show_date, CAST(s.f_start_time AS TEXT) AS start_time
	FROM t_schedule s
	JOIN t_movie  m  ON m.f_movie_id   = s.f_movie_id
	JOIN t_screen sc ON sc.f_screen_id = s.f_screen_id`

func loadSchedule(db *gorm.DB, scheduleID int64) (*scheduleRow, error) {
	var rows []scheduleRow
	if err := db.Raw(scheduleSelectSQL+` WHERE s.f_schedule_id = ?`, scheduleID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// reservationRow は予約1件（チケット・氏名・上映回つき）。
type reservationRow struct {
	ReservationID     int64   `gorm:"column:f_reservation_id"`
	ReservationCode   string  `gorm:"column:f_reservation_code"`
	ReservationStatus int     `gorm:"column:f_reservation_status"`
	MemberID          *int64  `gorm:"column:f_member_id"`
	GuestName         *string `gorm:"column:f_guest_name"`
	LastName          *string `gorm:"column:f_last_name"`
	FirstName         *string `gorm:"column:f_first_name"`
	TicketID          *int64  `gorm:"column:f_ticket_id"`
	TicketStatus      *int    `gorm:"column:f_ticket_status"`
	UsedAt            *string `gorm:"column:used_at"`
	ScheduleID        int64   `gorm:"column:f_schedule_id"`
}

const reservationSelectSQL = `
	SELECT r.f_reservation_id, r.f_reservation_code, r.f_reservation_status,
	       r.f_member_id, r.f_guest_name, mb.f_last_name, mb.f_first_name,
	       t.f_ticket_id, t.f_ticket_status, ` + usedAtTextSQL + ` AS used_at,
	       r.f_schedule_id
	FROM t_reservation r
	LEFT JOIN t_ticket t  ON t.f_reservation_id = r.f_reservation_id
	LEFT JOIN t_member mb ON mb.f_member_id     = r.f_member_id`

// name は表示用の氏名（会員は「姓 名」、ゲストは f_guest_name）。
func (r reservationRow) name() (string, bool) {
	if r.MemberID != nil {
		parts := []string{}
		if r.LastName != nil && *r.LastName != "" {
			parts = append(parts, *r.LastName)
		}
		if r.FirstName != nil && *r.FirstName != "" {
			parts = append(parts, *r.FirstName)
		}
		return strings.Join(parts, " "), false
	}
	if r.GuestName != nil {
		return *r.GuestName, true
	}
	return "", true
}

func (r reservationRow) usedAt() *time.Time {
	if r.UsedAt == nil || *r.UsedAt == "" {
		return nil
	}
	t, err := time.ParseInLocation("2006-01-02T15:04:05", *r.UsedAt, jst)
	if err != nil {
		return nil
	}
	return &t
}

func (r reservationRow) judgeInput(start, end time.Time) JudgeInput {
	in := JudgeInput{
		ReservationStatus: r.ReservationStatus,
		HasTicket:         r.TicketID != nil,
		UsedAt:            r.usedAt(),
		Start:             start,
		End:               end,
	}
	if r.TicketStatus != nil {
		in.TicketStatus = *r.TicketStatus
	}
	return in
}

// state は一覧の状態（gate.js の statusBadge()）：cancelled／entered／not_entered。
func (r reservationRow) state() string {
	in := r.judgeInput(time.Time{}, time.Time{})
	switch {
	case in.ReservationStatus == reservationCancelled || !in.HasTicket || in.TicketStatus == ticketInvalid:
		return "cancelled"
	case in.TicketStatus == ticketEntered || in.UsedAt != nil:
		return "entered"
	}
	return "not_entered"
}

// seatRow は予約の座席1つ。
type seatRow struct {
	ReservationID int64  `gorm:"column:f_reservation_id"`
	SeatID        int64  `gorm:"column:f_seat_id"`
	RowLabel      string `gorm:"column:f_row_label"`
	SeatNumber    int    `gorm:"column:f_seat_number"`
	StockStatus   int    `gorm:"column:stock_status"`
}

// SeatView は応答の座席1つ。
type SeatView struct {
	SeatID     int64  `json:"seat_id"`
	RowLabel   string `json:"row_label"`
	SeatNumber int    `json:"seat_number"`
	Label      string `json:"label"`    // 例 "G-5"
	Unusable   bool   `json:"unusable"` // t_SEAT_STOCK 2:使用不可 → 「座席変更してください」
}

func seatLabel(row string, num int) string { return row + "-" + strconv.Itoa(num) }

// loadSeatsBySchedule は上映回の全予約の座席を予約IDごとに返す（行・番号順）。
func loadSeatsBySchedule(db *gorm.DB, scheduleID int64, reservationID int64) (map[int64][]SeatView, error) {
	sql := `
		SELECT d.f_reservation_id, st.f_seat_id, st.f_row_label, st.f_seat_number,
		       COALESCE(ss.f_stock_status, 0) AS stock_status
		FROM t_reservation_detail d
		JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
		JOIN t_seat st       ON st.f_seat_id       = d.f_seat_id
		LEFT JOIN t_seat_stock ss ON ss.f_schedule_id = r.f_schedule_id AND ss.f_seat_id = d.f_seat_id
		WHERE r.f_schedule_id = ?`
	args := []any{scheduleID}
	if reservationID > 0 {
		sql += ` AND d.f_reservation_id = ?`
		args = append(args, reservationID)
	}
	sql += ` ORDER BY st.f_row_label, st.f_seat_number`
	var rows []seatRow
	if err := db.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := map[int64][]SeatView{}
	for _, s := range rows {
		out[s.ReservationID] = append(out[s.ReservationID], SeatView{
			SeatID:     s.SeatID,
			RowLabel:   s.RowLabel,
			SeatNumber: s.SeatNumber,
			Label:      seatLabel(s.RowLabel, s.SeatNumber),
			Unusable:   s.StockStatus == stockUnusable,
		})
	}
	return out, nil
}

func seatLabels(seats []SeatView) []string {
	out := make([]string, len(seats))
	for i, s := range seats {
		out[i] = s.Label
	}
	return out
}

func unusableLabels(seats []SeatView) []string {
	out := []string{}
	for _, s := range seats {
		if s.Unusable {
			out = append(out, s.Label)
		}
	}
	return out
}

// scheduleStats は上映回の入場人数・予約席数（gate.js の showStats()）。
type scheduleStats struct {
	Entered   int `gorm:"column:entered" json:"entered"`
	Reserved  int `gorm:"column:reserved" json:"reserved"`
	Cancelled int `gorm:"column:cancelled" json:"cancelled"`
}

func loadScheduleStats(db *gorm.DB, scheduleID int64) (scheduleStats, error) {
	var st scheduleStats
	err := db.Raw(`
		SELECT
		  COALESCE((SELECT COUNT(*) FROM t_reservation_detail d
		            JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
		            LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
		            WHERE r.f_schedule_id = ? AND `+activeReservationSQL+` AND `+enteredSQL+`), 0) AS entered,
		  COALESCE((SELECT COUNT(*) FROM t_reservation_detail d
		            JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
		            LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
		            WHERE r.f_schedule_id = ? AND `+activeReservationSQL+`), 0) AS reserved,
		  COALESCE((SELECT COUNT(*) FROM t_reservation r
		            LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
		            WHERE r.f_schedule_id = ? AND NOT (`+activeReservationSQL+`)), 0) AS cancelled
	`, scheduleID, scheduleID, scheduleID).Scan(&st).Error
	return st, err
}

func sortedUnique(ids []int64) []int64 {
	m := map[int64]bool{}
	out := []int64{}
	for _, id := range ids {
		if !m[id] {
			m[id] = true
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
