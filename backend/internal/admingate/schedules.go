package admingate

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ScheduleView は上映回1件（予約一覧タブのプルダウン）。
type ScheduleView struct {
	ScheduleID  int64  `json:"schedule_id"`
	MovieTitle  string `json:"movie_title"`
	ScreenID    int64  `json:"screen_id"`
	ScreenName  string `json:"screen_name"`
	ShowDate    string `json:"show_date"`
	StartTime   string `json:"start_time"`
	EndTime     string `json:"end_time"`
	Entered     int    `json:"entered"`      // 入場済みの人数
	Reserved    int    `json:"reserved"`     // 予約席数（キャンセルを除く）
	ScreenSeats int    `json:"screen_seats"` // スクリーンの座席数
}

// ListSchedules は GET /api/admin/gate/schedules?date=YYYY-MM-DD（省略時は本日 JST）。
// 開始時刻順。default_schedule_id は「これから始まる一番近い回（なければ上映中、それもなければ最初の回）」。
func (h *Handler) ListSchedules(w http.ResponseWriter, r *http.Request) {
	now := h.nowJST()
	date := r.URL.Query().Get("date")
	if date == "" {
		date = now.Format("2006-01-02")
	} else if _, err := time.ParseInLocation("2006-01-02", date, jst); err != nil {
		replyError(w, http.StatusBadRequest, "invalid date")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	// scheduleRow を埋め込むと、型名が小文字（非公開）のため GORM が中の列を読まない（ShowDate が空になり 500）。
	// 同じ列を平たく並べる。
	type row struct {
		ScheduleID int64  `gorm:"column:f_schedule_id"`
		MovieTitle string `gorm:"column:movie_title"`
		Duration   *int   `gorm:"column:f_duration"`
		ScreenID   int64  `gorm:"column:f_screen_id"`
		ScreenName string `gorm:"column:screen_name"`
		SeatCount  int    `gorm:"column:seat_count"`
		ShowDate   string `gorm:"column:show_date"`
		StartTime  string `gorm:"column:start_time"`
		Entered    int    `gorm:"column:entered"`
		Reserved   int    `gorm:"column:reserved"`
	}
	var rows []row
	err := h.db.WithContext(ctx).Raw(`
		SELECT s.f_schedule_id, m.f_title AS movie_title, m.f_duration,
		       s.f_screen_id, sc.f_screen_name AS screen_name, sc.f_seat_count AS seat_count,
		       CAST(s.f_show_date AS TEXT) AS show_date, CAST(s.f_start_time AS TEXT) AS start_time,
		       COALESCE(agg.entered, 0) AS entered, COALESCE(agg.reserved, 0) AS reserved
		FROM t_schedule s
		JOIN t_movie  m  ON m.f_movie_id   = s.f_movie_id
		JOIN t_screen sc ON sc.f_screen_id = s.f_screen_id
		LEFT JOIN (
		    SELECT r.f_schedule_id,
		           COUNT(*) AS reserved,
		           COUNT(*) FILTER (WHERE `+enteredSQL+`) AS entered
		    FROM t_reservation_detail d
		    JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
		    LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
		    WHERE `+activeReservationSQL+`
		    GROUP BY r.f_schedule_id
		) agg ON agg.f_schedule_id = s.f_schedule_id
		WHERE s.f_show_date = CAST(? AS DATE)
		ORDER BY s.f_start_time, sc.f_screen_name`, date).Scan(&rows).Error
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}

	list := make([]ScheduleView, 0, len(rows))
	var next, running, first int64
	for _, rw := range rows {
		start, end, err := ShowTimes(rw.ShowDate, rw.StartTime, rw.Duration)
		if err != nil {
			replyError(w, http.StatusInternalServerError, "invalid schedule time")
			return
		}
		if first == 0 {
			first = rw.ScheduleID
		}
		if next == 0 && !start.Before(now.Truncate(time.Minute)) {
			next = rw.ScheduleID
		}
		if running == 0 && end.After(now) {
			running = rw.ScheduleID
		}
		list = append(list, ScheduleView{
			ScheduleID:  rw.ScheduleID,
			MovieTitle:  rw.MovieTitle,
			ScreenID:    rw.ScreenID,
			ScreenName:  rw.ScreenName,
			ShowDate:    start.Format("2006-01-02"),
			StartTime:   start.Format("15:04"),
			EndTime:     end.Format("15:04"),
			Entered:     rw.Entered,
			Reserved:    rw.Reserved,
			ScreenSeats: rw.SeatCount,
		})
	}
	def := first
	if running != 0 {
		def = running
	}
	if next != 0 {
		def = next
	}
	reply(w, http.StatusOK, map[string]any{
		"date":                date,
		"now":                 now.Format(time.RFC3339),
		"default_schedule_id": nullableID(def),
		"schedules":           list,
	})
}

func nullableID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// ReservationItem は予約一覧の1行。
type ReservationItem struct {
	ReservationID   int64      `json:"reservation_id"`
	ReservationCode string     `json:"reservation_code"`
	Name            string     `json:"name"`
	IsGuest         bool       `json:"is_guest"`
	Seats           []SeatView `json:"seats"`
	SeatLabels      []string   `json:"seat_labels"`
	UnusableSeats   []string   `json:"unusable_seats"`
	Count           int        `json:"count"`
	State           string     `json:"state"` // not_entered／entered／cancelled
	TicketID        *int64     `json:"ticket_id"`
	UsedAt          *string    `json:"used_at"`
	Judgement       Judgement  `json:"judgement"`        // result が ok のときだけ「入場を記録」
	CanChangeSeats  bool       `json:"can_change_seats"` // 「座席変更」ボタンを出すか
}

// ListReservations は GET /api/admin/gate/schedules/{id}/reservations?status=all|not_entered|entered|cancelled&q=。
// 合計（totals）は絞り込み前の上映回全体で数える。並びは先頭の座席順（gate.js と同じ）。
func (h *Handler) ListReservations(w http.ResponseWriter, r *http.Request) {
	scheduleID, ok := pathID(r, "id")
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	status := r.URL.Query().Get("status")
	switch status {
	case "", "all", "not_entered", "entered", "cancelled":
	case "ready": // gate.js の値も受け付ける
		status = "not_entered"
	default:
		replyError(w, http.StatusBadRequest, "invalid status")
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > 100 {
		replyError(w, http.StatusBadRequest, "q too long")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)

	sc, err := loadSchedule(db, scheduleID)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	if sc == nil {
		replyError(w, http.StatusNotFound, "schedule not found")
		return
	}
	start, end, err := ShowTimes(sc.ShowDate, sc.StartTime, sc.Duration)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "invalid schedule time")
		return
	}
	var rows []reservationRow
	if err := db.Raw(reservationSelectSQL+` WHERE r.f_schedule_id = ?`, scheduleID).Scan(&rows).Error; err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	seatsBy, err := loadSeatsBySchedule(db, scheduleID, 0)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}

	now := h.nowJST()
	upperQ := strings.ToUpper(q)
	totals := struct {
		Entered     int `json:"entered"`   // 入場済みの人数
		Reserved    int `json:"reserved"`  // 予約席数
		Cancelled   int `json:"cancelled"` // キャンセル件数
		ScreenSeats int `json:"screen_seats"`
	}{ScreenSeats: sc.SeatCount}
	items := []ReservationItem{}
	for _, rw := range rows {
		seats := seatsBy[rw.ReservationID]
		if seats == nil {
			seats = []SeatView{}
		}
		state := rw.state()
		switch state {
		case "cancelled":
			totals.Cancelled++
		case "entered":
			totals.Entered += len(seats)
			totals.Reserved += len(seats)
		default:
			totals.Reserved += len(seats)
		}
		if status != "" && status != "all" && status != state {
			continue
		}
		name, guest := rw.name()
		if upperQ != "" && !strings.Contains(strings.ToUpper(rw.ReservationCode), upperQ) &&
			!strings.Contains(strings.ToUpper(name), upperQ) {
			continue
		}
		in := rw.judgeInput(start, end)
		items = append(items, ReservationItem{
			ReservationID:   rw.ReservationID,
			ReservationCode: rw.ReservationCode,
			Name:            name,
			IsGuest:         guest,
			Seats:           seats,
			SeatLabels:      seatLabels(seats),
			UnusableSeats:   unusableLabels(seats),
			Count:           len(seats),
			State:           state,
			TicketID:        rw.TicketID,
			UsedAt:          formatTime(in.UsedAt),
			Judgement:       Judge(in, now),
			CanChangeSeats:  SeatChangeBlocker(in, now) == "",
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return seatSortKey(items[i].Seats) < seatSortKey(items[j].Seats)
	})

	reply(w, http.StatusOK, map[string]any{
		"schedule": ScheduleView{
			ScheduleID:  sc.ScheduleID,
			MovieTitle:  sc.MovieTitle,
			ScreenID:    sc.ScreenID,
			ScreenName:  sc.ScreenName,
			ShowDate:    start.Format("2006-01-02"),
			StartTime:   start.Format("15:04"),
			EndTime:     end.Format("15:04"),
			Entered:     totals.Entered,
			Reserved:    totals.Reserved,
			ScreenSeats: sc.SeatCount,
		},
		"totals":       totals,
		"reservations": items,
	})
}

// seatSortKey は先頭の座席で並べるためのキー（座席が無い予約は最後）。
func seatSortKey(seats []SeatView) string {
	if len(seats) == 0 {
		return "￿"
	}
	return seats[0].RowLabel + "\x00" + strconv.Itoa(10000+seats[0].SeatNumber)
}

// MapSeat は座席マップの1席。
type MapSeat struct {
	SeatID        int64  `json:"seat_id"`
	RowLabel      string `json:"row_label"`
	SeatNumber    int    `json:"seat_number"`
	Label         string `json:"label"`
	SeatType      string `json:"seat_type"`
	Status        string `json:"status"` // empty／reserved／unusable／held
	ReservationID *int64 `json:"reservation_id"`
	Current       bool   `json:"current"` // ?reservation_id= の予約の座席
}

// SeatMap は GET /api/admin/gate/schedules/{id}/seats[?reservation_id=]。
// 期限切れの仮押さえ（3）は schedules.GetSeats と同じく空席として返す。
func (h *Handler) SeatMap(w http.ResponseWriter, r *http.Request) {
	scheduleID, ok := pathID(r, "id")
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var currentID int64
	if v := r.URL.Query().Get("reservation_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id <= 0 {
			replyError(w, http.StatusBadRequest, "invalid reservation_id")
			return
		}
		currentID = id
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)

	sc, err := loadSchedule(db, scheduleID)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	if sc == nil {
		replyError(w, http.StatusNotFound, "schedule not found")
		return
	}

	type row struct {
		SeatID        int64  `gorm:"column:f_seat_id"`
		RowLabel      string `gorm:"column:f_row_label"`
		SeatNumber    int    `gorm:"column:f_seat_number"`
		SeatType      string `gorm:"column:f_seat_type"`
		StockStatus   int    `gorm:"column:stock_status"`
		ReservationID *int64 `gorm:"column:reservation_id"`
	}
	var rows []row
	// キャンセルされていない予約の座席だけを予約IDに結びつける（DISTINCT ON で1席1予約に絞る）
	if err := db.Raw(`
		SELECT st.f_seat_id, st.f_row_label, st.f_seat_number, st.f_seat_type,
		       CASE
		         WHEN ss.f_stock_status = 3 AND ss.f_hold_expires_at < CURRENT_TIMESTAMP THEN 0
		         ELSE COALESCE(ss.f_stock_status, 0)
		       END AS stock_status,
		       rv.f_reservation_id AS reservation_id
		FROM t_seat st
		LEFT JOIN t_seat_stock ss
		       ON ss.f_seat_id = st.f_seat_id AND ss.f_schedule_id = ?
		LEFT JOIN (
		    SELECT DISTINCT ON (d.f_seat_id) d.f_seat_id, r.f_reservation_id
		    FROM t_reservation_detail d
		    JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
		    LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
		    WHERE r.f_schedule_id = ? AND `+activeReservationSQL+`
		    ORDER BY d.f_seat_id, r.f_reservation_id
		) rv ON rv.f_seat_id = st.f_seat_id
		WHERE st.f_screen_id = ?
		ORDER BY st.f_row_label, st.f_seat_number`, scheduleID, scheduleID, sc.ScreenID).Scan(&rows).Error; err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}

	seats := make([]MapSeat, 0, len(rows))
	rowLabels := []string{}
	seen := map[string]bool{}
	for _, s := range rows {
		if !seen[s.RowLabel] {
			seen[s.RowLabel] = true
			rowLabels = append(rowLabels, s.RowLabel)
		}
		seats = append(seats, MapSeat{
			SeatID:        s.SeatID,
			RowLabel:      s.RowLabel,
			SeatNumber:    s.SeatNumber,
			Label:         seatLabel(s.RowLabel, s.SeatNumber),
			SeatType:      s.SeatType,
			Status:        mapStatus(s.StockStatus, s.ReservationID != nil),
			ReservationID: s.ReservationID,
			Current:       currentID != 0 && s.ReservationID != nil && *s.ReservationID == currentID,
		})
	}
	reply(w, http.StatusOK, map[string]any{
		"schedule_id": sc.ScheduleID,
		"screen_id":   sc.ScreenID,
		"screen_name": sc.ScreenName,
		"rows":        rowLabels,
		"seats":       seats,
	})
}

// mapStatus は座席マップの状態。使用不可を最優先にし、予約が結びついていれば reserved。
// stock は期限切れの仮押さえを 0 に直した値。
func mapStatus(stock int, hasReservation bool) string {
	switch {
	case stock == stockUnusable:
		return "unusable"
	case hasReservation || stock == stockReserved:
		return "reserved"
	case stock == stockHeld:
		return "held"
	}
	return "empty"
}
