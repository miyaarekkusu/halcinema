package admingate

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// maxSeatChange は1回の座席変更で指定できる座席数の上限（予約は最大6席。余裕を持たせる）。
const maxSeatChange = 20

type changeSeatsBody struct {
	SeatIDs []int64 `json:"seat_ids"`
}

// ChangeSeats は PATCH /api/admin/gate/reservations/{id}/seats（本文 {"seat_ids":[...]}）。05_gate.md 4-3。
//
//   - 座席数は予約の明細数と同じ、重複なし、その上映回のスクリーンの座席であること（違えば 400）
//   - キャンセル済み・チケット無効・入場済み・上映終了後は 409（reason つき。M27）
//   - 関係する t_SEAT_STOCK を座席ID順に FOR UPDATE（デッドロック防止）
//   - 変更先は 空席(0)・期限切れの仮押さえ(3)・自分の今の座席 のみ。それ以外は 409（unavailable に座席ID。M24 ではなく「取られていた」）
//   - 外した座席は 1:予約済 のものだけ 0 に戻す（2:使用不可 は使用不可のまま）。新しい座席は 1 にする（仮押さえ情報は消す）
//   - t_RESERVATION_DETAIL は残す座席の行はそのまま、外す座席の行の f_seat_id を新しい座席に書き換える
//     （料金区分・金額は行ごとにそのまま。残す座席と入れ替えないので uq_detail_seat に当たらない）
func (h *Handler) ChangeSeats(w http.ResponseWriter, r *http.Request) {
	reservationID, ok := pathID(r, "id")
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body changeSeatsBody
	if err := decodeJSON(w, r, &body); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if len(body.SeatIDs) == 0 || len(body.SeatIDs) > maxSeatChange {
		replyError(w, http.StatusBadRequest, "seat_ids is required")
		return
	}
	for _, id := range body.SeatIDs {
		if id <= 0 || id > 1<<31-1 {
			replyError(w, http.StatusBadRequest, "invalid seat id")
			return
		}
	}
	newSeats := sortedUnique(body.SeatIDs)
	if len(newSeats) != len(body.SeatIDs) {
		replyError(w, http.StatusBadRequest, "duplicate seat ids")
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

	var before, after []SeatView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1) 予約とチケットをロック（入場記録・ほかの座席変更と直列にする）
		var lockedRes []int64
		if err := tx.Raw(`SELECT f_reservation_id FROM t_reservation WHERE f_reservation_id = ? FOR UPDATE`,
			reservationID).Scan(&lockedRes).Error; err != nil {
			return err
		}
		if len(lockedRes) == 0 {
			return newAPIError(http.StatusNotFound, "reservation not found", nil)
		}
		var lockedTicket []int64
		if err := tx.Raw(`SELECT f_ticket_id FROM t_ticket WHERE f_reservation_id = ? FOR UPDATE`,
			reservationID).Scan(&lockedTicket).Error; err != nil {
			return err
		}
		var rows []reservationRow
		if err := tx.Raw(reservationSelectSQL+` WHERE r.f_reservation_id = ?`, reservationID).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return newAPIError(http.StatusNotFound, "reservation not found", nil)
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

		// 2) 変更できない予約（M27）
		if why := SeatChangeBlocker(row.judgeInput(start, end), h.nowJST()); why != "" {
			return newAPIError(http.StatusConflict, "seat change not allowed", map[string]any{"reason": why})
		}

		// 3) 今の座席（明細）
		type detail struct {
			DetailID int64 `gorm:"column:f_detail_id"`
			SeatID   int64 `gorm:"column:f_seat_id"`
		}
		var details []detail
		if err := tx.Raw(`SELECT f_detail_id, f_seat_id FROM t_reservation_detail
			WHERE f_reservation_id = ? ORDER BY f_detail_id FOR UPDATE`, reservationID).Scan(&details).Error; err != nil {
			return err
		}
		if len(details) != len(newSeats) {
			return newAPIError(http.StatusBadRequest, "seat count mismatch", map[string]any{"expected": len(details)})
		}

		// 4) 変更先がこの上映回のスクリーンの座席か
		var onScreen int64
		if err := tx.Table("t_seat").Where("f_screen_id = ? AND f_seat_id IN ?", sc.ScreenID, newSeats).
			Count(&onScreen).Error; err != nil {
			return err
		}
		if int(onScreen) != len(newSeats) {
			return newAPIError(http.StatusBadRequest, "seat not in screen", nil)
		}

		oldSet := map[int64]bool{}
		oldIDs := make([]int64, 0, len(details))
		for _, d := range details {
			oldSet[d.SeatID] = true
			oldIDs = append(oldIDs, d.SeatID)
		}
		newSet := map[int64]bool{}
		for _, id := range newSeats {
			newSet[id] = true
		}
		var added, removed []int64
		for _, id := range newSeats {
			if !oldSet[id] {
				added = append(added, id)
			}
		}
		for _, id := range sortedUnique(oldIDs) {
			if !newSet[id] {
				removed = append(removed, id)
			}
		}
		if len(added) == 0 {
			return newAPIError(http.StatusBadRequest, "seats unchanged", nil)
		}

		bySeat, err := loadSeatsBySchedule(tx, sc.ScheduleID, reservationID)
		if err != nil {
			return err
		}
		before = bySeat[reservationID]

		// 5) 在庫行が無い変更先は空席として作っておく（schedules.Hold と同じ扱い）。座席ID順。
		for _, id := range added {
			if err := tx.Exec(`INSERT INTO t_seat_stock (f_schedule_id, f_seat_id, f_stock_status)
				VALUES (?, ?, 0) ON CONFLICT (f_schedule_id, f_seat_id) DO NOTHING`, sc.ScheduleID, id).Error; err != nil {
				return err
			}
		}

		// 6) 関係する在庫行を座席ID順にロック
		involved := sortedUnique(append(append([]int64{}, oldIDs...), added...))
		type stock struct {
			SeatID      int64 `gorm:"column:f_seat_id"`
			StockStatus int   `gorm:"column:f_stock_status"`
			HoldExpired bool  `gorm:"column:hold_expired"`
		}
		var stocks []stock
		if err := tx.Raw(`SELECT f_seat_id, f_stock_status,
				COALESCE(f_hold_expires_at < CURRENT_TIMESTAMP, false) AS hold_expired
			FROM t_seat_stock
			WHERE f_schedule_id = ? AND f_seat_id IN ?
			ORDER BY f_seat_id
			FOR UPDATE`, sc.ScheduleID, involved).Scan(&stocks).Error; err != nil {
			return err
		}
		stockBy := map[int64]stock{}
		for _, s := range stocks {
			stockBy[s.SeatID] = s
		}

		// 7) 変更先が空いているか（在庫）＋ほかの有効な予約の明細に無いか（念のため二重に確認）
		unavailable := []int64{}
		for _, id := range added {
			s, ok := stockBy[id]
			free := ok && (s.StockStatus == stockEmpty || (s.StockStatus == stockHeld && s.HoldExpired))
			if !free {
				unavailable = append(unavailable, id)
			}
		}
		var takenByOthers []int64
		if err := tx.Raw(`SELECT DISTINCT d.f_seat_id
			FROM t_reservation_detail d
			JOIN t_reservation r ON r.f_reservation_id = d.f_reservation_id
			LEFT JOIN t_ticket t ON t.f_reservation_id = r.f_reservation_id
			WHERE r.f_schedule_id = ? AND r.f_reservation_id <> ? AND d.f_seat_id IN ?
			  AND `+activeReservationSQL, sc.ScheduleID, reservationID, added).Scan(&takenByOthers).Error; err != nil {
			return err
		}
		unavailable = sortedUnique(append(unavailable, takenByOthers...))
		if len(unavailable) > 0 {
			return newAPIError(http.StatusConflict, "seat not available", map[string]any{"unavailable": unavailable})
		}

		// 8) 明細の付け替え：外す座席の行に新しい座席を順に入れる
		ai := 0
		for _, d := range details {
			if newSet[d.SeatID] {
				continue
			}
			if err := tx.Exec(`UPDATE t_reservation_detail SET f_seat_id = ? WHERE f_detail_id = ?`,
				added[ai], d.DetailID).Error; err != nil {
				return err
			}
			ai++
		}

		// 9) 在庫：外した座席は 1:予約済 のものだけ空席へ、新しい座席は予約済へ
		if len(removed) > 0 {
			if err := tx.Exec(`UPDATE t_seat_stock
				SET f_stock_status = 0, f_hold_token = NULL, f_hold_expires_at = NULL
				WHERE f_schedule_id = ? AND f_seat_id IN ? AND f_stock_status = 1`,
				sc.ScheduleID, removed).Error; err != nil {
				return err
			}
		}
		res := tx.Exec(`UPDATE t_seat_stock
			SET f_stock_status = 1, f_hold_token = NULL, f_hold_expires_at = NULL
			WHERE f_schedule_id = ? AND f_seat_id IN ?`, sc.ScheduleID, added)
		if res.Error != nil {
			return res.Error
		}
		if int(res.RowsAffected) != len(added) {
			return newAPIError(http.StatusConflict, "seat not available", map[string]any{"unavailable": added})
		}

		bySeat, err = loadSeatsBySchedule(tx, sc.ScheduleID, reservationID)
		if err != nil {
			return err
		}
		after = bySeat[reservationID]

		return adminauth.WriteLog(tx, principal.ID, "gate.seat_change", "reservation:"+itoa64(reservationID), map[string]any{
			"schedule_id": sc.ScheduleID,
			"before":      seatLabels(before),
			"after":       seatLabels(after),
			"before_ids":  sortedUnique(oldIDs),
			"after_ids":   newSeats,
			"removed_ids": removed,
			"added_ids":   added,
		})
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	if after == nil {
		after = []SeatView{}
	}
	sort.SliceStable(after, func(i, j int) bool { return seatSortKey(after[i:i+1]) < seatSortKey(after[j:j+1]) })
	reply(w, http.StatusOK, map[string]any{
		"reservation_id": reservationID,
		"before":         strings.Join(seatLabels(before), ", "), // M25・M26 用
		"after":          strings.Join(seatLabels(after), ", "),
		"seats":          after,
		"seat_labels":    seatLabels(after),
		"unusable_seats": unusableLabels(after),
	})
}
