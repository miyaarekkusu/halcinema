package admingate

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi"
	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// TicketView は照会結果（GET /tickets/{key}）。QR コードの値は返さない。
type TicketView struct {
	ReservationID     int64      `json:"reservation_id"`
	ReservationCode   string     `json:"reservation_code"`
	ReservationStatus int        `json:"reservation_status"`
	ScheduleID        int64      `json:"schedule_id"`
	MovieTitle        string     `json:"movie_title"`
	ShowDate          string     `json:"show_date"`  // YYYY-MM-DD
	StartTime         string     `json:"start_time"` // HH:MM
	EndTime           string     `json:"end_time"`   // HH:MM
	ScreenID          int64      `json:"screen_id"`
	ScreenName        string     `json:"screen_name"`
	ScreenSeats       int        `json:"screen_seats"`
	Seats             []SeatView `json:"seats"`
	SeatLabels        []string   `json:"seat_labels"`
	UnusableSeats     []string   `json:"unusable_seats"` // 空でなければ「座席変更してください」
	Count             int        `json:"count"`          // 人数（座席数）
	Name              string     `json:"name"`
	IsGuest           bool       `json:"is_guest"`
	TicketID          *int64     `json:"ticket_id"`
	TicketStatus      *int       `json:"ticket_status"`
	UsedAt            *string    `json:"used_at"` // RFC3339（JST）
	State             string     `json:"state"`   // not_entered／entered／cancelled
	Judgement         Judgement  `json:"judgement"`
	SeatChangeBlocker string     `json:"seat_change_blocker,omitempty"` // 座席変更できない理由（M27）
	IsToday           bool       `json:"is_today"`
	Stats             *struct {
		Entered     int `json:"entered"`  // 入場済みの人数
		Reserved    int `json:"reserved"` // 予約席数
		ScreenSeats int `json:"screen_seats"`
	} `json:"stats,omitempty"` // 本日の上映のときだけ（「この回の入場 32 / 80 名」）
}

type lookupBody struct {
	Key string `json:"key"`
}

// Lookup は GET /api/admin/gate/tickets/{key}。key は QR（f_qr_code）または予約番号。
func (h *Handler) Lookup(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if strings.Contains(key, "%") {
		if k, err := url.PathUnescape(key); err == nil {
			key = k
		}
	}
	h.lookup(w, r, key)
}

// LookupByBody は POST /api/admin/gate/tickets/lookup（本文 {"key": "..."}）。
// URL に QR を載せるとアクセスログ（chi の middleware.Logger）に残るため、スキャナからはこちらを推奨。
func (h *Handler) LookupByBody(w http.ResponseWriter, r *http.Request) {
	var body lookupBody
	if err := decodeJSON(w, r, &body); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	h.lookup(w, r, body.Key)
}

func (h *Handler) lookup(w http.ResponseWriter, r *http.Request, key string) {
	codes, qr, ok := LookupCandidates(key)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid key")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)

	// 予約番号の一致を QR の一致より優先する（どちらも UNIQUE）。
	var rows []reservationRow
	if err := db.Raw(reservationSelectSQL+`
		WHERE r.f_reservation_code IN ? OR t.f_qr_code = ?
		ORDER BY CASE WHEN r.f_reservation_code IN ? THEN 0 ELSE 1 END
		LIMIT 1`, codes, qr, codes).Scan(&rows).Error; err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	if len(rows) == 0 {
		replyError(w, http.StatusNotFound, "reservation not found") // M24
		return
	}
	view, err := h.buildTicketView(db, rows[0])
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	reply(w, http.StatusOK, view)
}

func (h *Handler) buildTicketView(db *gorm.DB, row reservationRow) (*TicketView, error) {
	sc, err := loadSchedule(db, row.ScheduleID)
	if err != nil {
		return nil, err
	}
	if sc == nil {
		return nil, errNoSchedule
	}
	start, end, err := ShowTimes(sc.ShowDate, sc.StartTime, sc.Duration)
	if err != nil {
		return nil, err
	}
	seatsBy, err := loadSeatsBySchedule(db, sc.ScheduleID, row.ReservationID)
	if err != nil {
		return nil, err
	}
	seats := seatsBy[row.ReservationID]
	if seats == nil {
		seats = []SeatView{}
	}
	now := h.nowJST()
	in := row.judgeInput(start, end)
	name, guest := row.name()
	v := &TicketView{
		ReservationID:     row.ReservationID,
		ReservationCode:   row.ReservationCode,
		ReservationStatus: row.ReservationStatus,
		ScheduleID:        sc.ScheduleID,
		MovieTitle:        sc.MovieTitle,
		ShowDate:          start.Format("2006-01-02"),
		StartTime:         start.Format("15:04"),
		EndTime:           end.Format("15:04"),
		ScreenID:          sc.ScreenID,
		ScreenName:        sc.ScreenName,
		ScreenSeats:       sc.SeatCount,
		Seats:             seats,
		SeatLabels:        seatLabels(seats),
		UnusableSeats:     unusableLabels(seats),
		Count:             len(seats),
		Name:              name,
		IsGuest:           guest,
		TicketID:          row.TicketID,
		TicketStatus:      row.TicketStatus,
		UsedAt:            formatTime(in.UsedAt),
		State:             row.state(),
		Judgement:         Judge(in, now),
		SeatChangeBlocker: SeatChangeBlocker(in, now),
		IsToday:           sameDay(start, now),
	}
	if v.IsToday {
		st, err := loadScheduleStats(db, sc.ScheduleID)
		if err != nil {
			return nil, err
		}
		v.Stats = &struct {
			Entered     int `json:"entered"`
			Reserved    int `json:"reserved"`
			ScreenSeats int `json:"screen_seats"`
		}{st.Entered, st.Reserved, sc.SeatCount}
	}
	return v, nil
}

func formatTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.In(jst).Format(time.RFC3339)
	return &s
}

// Enter は POST /api/admin/gate/tickets/{id}/enter。入場を記録する（05_gate.md 4-1）。
// トランザクション内でチケット行をロックして判定し直し、入場可のときだけ 2:入場済 にする。
// 予約の f_reservation_status は変えない（06 6-1：チーム確認待ち）。
func (h *Handler) Enter(w http.ResponseWriter, r *http.Request) {
	ticketID, ok := pathID(r, "id")
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	principal, ok := adminauth.PrincipalFromContext(r.Context())
	if !ok {
		replyError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	var (
		count   int
		usedAt  time.Time
		resCode string
		stats   scheduleStats
		seatsN  int
	)
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// チケット行をロック（同じチケットの同時入場・座席変更と直列にする）。
		// reservationSelectSQL は t_ticket を LEFT JOIN しているため FOR UPDATE は別に取る。
		var locked []int64
		if err := tx.Raw(`SELECT f_ticket_id FROM t_ticket WHERE f_ticket_id = ? FOR UPDATE`, ticketID).
			Scan(&locked).Error; err != nil {
			return err
		}
		if len(locked) == 0 {
			return newAPIError(http.StatusNotFound, "ticket not found", nil)
		}
		var rows []reservationRow
		if err := tx.Raw(reservationSelectSQL+` WHERE t.f_ticket_id = ?`, ticketID).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return newAPIError(http.StatusNotFound, "ticket not found", nil)
		}
		row := rows[0]
		sc, err := loadSchedule(tx, row.ScheduleID)
		if err != nil {
			return err
		}
		if sc == nil {
			return errNoSchedule
		}
		start, end, err := ShowTimes(sc.ShowDate, sc.StartTime, sc.Duration)
		if err != nil {
			return err
		}
		now := h.nowJST()
		j := Judge(row.judgeInput(start, end), now)
		if !j.OK() {
			extra := map[string]any{"judgement": j}
			if u := formatTime(row.usedAt()); u != nil {
				extra["used_at"] = *u
			}
			return newAPIError(http.StatusConflict, "not enterable", extra)
		}

		// 0:未発券・1:発券済 のどちらからでも 2:入場済 にできる（4-6-1）。0行なら二重入場。
		// f_used_at は JST の壁時計で入れる（TIMESTAMP WITHOUT TIME ZONE。DB セッションのタイムゾーンに依存させない）
		usedAt = now.Truncate(time.Second)
		res := tx.Exec(`UPDATE t_ticket SET f_ticket_status = 2, f_used_at = ?
			WHERE f_ticket_id = ? AND f_ticket_status IN (0, 1) AND f_used_at IS NULL`,
			usedAt.Format("2006-01-02 15:04:05"), ticketID)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return newAPIError(http.StatusConflict, "already entered", map[string]any{
				"judgement": Judgement{Result: ResultAlreadyEntered, OpenAt: j.OpenAt, CloseAt: j.CloseAt},
			})
		}

		var n int64
		if err := tx.Table("t_reservation_detail").Where("f_reservation_id = ?", row.ReservationID).Count(&n).Error; err != nil {
			return err
		}
		count = int(n)
		resCode = row.ReservationCode
		seatsN = sc.SeatCount
		if stats, err = loadScheduleStats(tx, sc.ScheduleID); err != nil {
			return err
		}
		return adminauth.WriteLog(tx, principal.ID, "gate.enter", "ticket:"+itoa64(ticketID), nil)
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"ticket_id":        ticketID,
		"reservation_code": resCode,
		"entered_count":    count, // M20「入場を記録しました（{人数}名）」
		"used_at":          usedAt.Format(time.RFC3339),
		"stats": map[string]int{
			"entered":      stats.Entered,
			"reserved":     stats.Reserved,
			"screen_seats": seatsN,
		},
	})
}
