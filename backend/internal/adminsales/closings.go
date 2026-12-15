package adminsales

import (
	"context"
	"net/http"

	"github.com/go-chi/chi"
	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// ListClosings は GET /api/admin/closings?month=YYYY-MM（日次締めタブ）。
// 締め済みの日は保存された確定値、未締めの日はその時点の集計値、未来の日は values=null。
//
// 応答：{month, today, days: [ClosingView...], total: DayTotals（未来日を除く）, unclosed_dates: [...]（今日より前）}
func (h *Handler) ListClosings(w http.ResponseWriter, r *http.Request) {
	month, first, last, err := h.monthParam(r)
	if err != nil {
		replyError(w, http.StatusBadRequest, "invalid month")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)

	totals, _, err := loadDailyTotals(db, first, last)
	if err != nil {
		replyTxError(w, err)
		return
	}
	closings, err := loadClosings(db, first, last)
	if err != nil {
		replyTxError(w, err)
		return
	}
	today := h.todayJST()
	days := make([]ClosingView, 0, 31)
	var total DayTotals
	for _, d := range daysBetween(first, last) {
		if c, ok := closings[d]; ok {
			v := closedView(c)
			total.add(*v.Values)
			days = append(days, v)
			continue
		}
		if d > today {
			days = append(days, ClosingView{Date: d, Future: true})
			continue
		}
		v := totals[d]
		total.add(v)
		days = append(days, ClosingView{Date: d, Values: &v})
	}
	total.finish()
	unTo := last
	if yesterday := addDays(today, -1); unTo > yesterday {
		unTo = yesterday
	}
	reply(w, http.StatusOK, map[string]any{
		"month":          month,
		"today":          today,
		"days":           days,
		"total":          total,
		"unclosed_dates": unclosedDates(totals, closings, first, unTo),
	})
}

// closingDateParam は {date} を読み、未来日を拒否する。
func (h *Handler) closingDateParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	date := chi.URLParam(r, "date")
	if _, err := parseDate(date); err != nil {
		replyError(w, http.StatusBadRequest, "invalid date")
		return "", false
	}
	return date, true
}

// CreateClosing は POST /api/admin/closings/{date}。その日の売上を集計して t_DAILY_CLOSING に確定値として保存する。
// 未来日は 400、締め済みは 409（既存の締めを返す）。今日は締められる（画面側で「営業中」の注意を出す）。
// 操作ログ closing.create を同じトランザクションで記録する。
func (h *Handler) CreateClosing(w http.ResponseWriter, r *http.Request) {
	date, ok := h.closingDateParam(w, r)
	if !ok {
		return
	}
	now := h.nowJST()
	if date > now.Format(dateLayout) {
		replyError(w, http.StatusBadRequest, "cannot close a future date")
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

	var view ClosingView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		existing, err := loadClosings(tx, date, date)
		if err != nil {
			return err
		}
		if c, ok := existing[date]; ok {
			return newAPIError(http.StatusConflict, "already closed", map[string]any{"closing": closedView(c)})
		}
		totals, _, err := loadDailyTotals(tx, date, date)
		if err != nil {
			return err
		}
		v := totals[date]
		// f_closed_at は JST の壁時計で入れる（TIMESTAMP WITHOUT TIME ZONE。DB セッションのタイムゾーンに依存させない）
		// 同時に締めた場合は主キーで片方だけ入る（0行なら 409）
		res := tx.Exec(`
			INSERT INTO t_daily_closing
			    (f_closing_date, f_ticket_sales, f_food_sales, f_goods_sales,
			     f_ticket_count, f_admission_count, f_closed_by, f_closed_at)
			VALUES (CAST(? AS DATE), ?, ?, ?, ?, ?, ?, CAST(? AS TIMESTAMP))
			ON CONFLICT (f_closing_date) DO NOTHING`,
			date, v.Ticket, v.Food, v.Goods, v.Sold, v.Admitted, principal.ID,
			now.Format("2006-01-02 15:04:05"))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return newAPIError(http.StatusConflict, "already closed", nil)
		}
		if err := adminauth.WriteLog(tx, principal.ID, "closing.create", "closing:"+date, map[string]any{
			"date": date, "ticket": v.Ticket, "food": v.Food, "goods": v.Goods,
			"total": v.Total, "sold": v.Sold, "admitted": v.Admitted,
		}); err != nil {
			return err
		}
		saved, err := loadClosings(tx, date, date)
		if err != nil {
			return err
		}
		c, ok := saved[date]
		if !ok {
			return errClosingVanished
		}
		view = closedView(c)
		return nil
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusCreated, view)
}

// DeleteClosing は DELETE /api/admin/closings/{date}（締め解除。manager のみ）。
// 行を削除し、削除した確定値を操作ログ closing.undo に残す。締めていない日は 404。
func (h *Handler) DeleteClosing(w http.ResponseWriter, r *http.Request) {
	date, ok := h.closingDateParam(w, r)
	if !ok {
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

	var removed ClosingView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 行をロックしてから読み、消す（同時の解除・締めと直列にする）
		var locked []string
		if err := tx.Raw(`SELECT to_char(f_closing_date, 'YYYY-MM-DD') FROM t_daily_closing
			WHERE f_closing_date = CAST(? AS DATE) FOR UPDATE`, date).Scan(&locked).Error; err != nil {
			return err
		}
		if len(locked) == 0 {
			return newAPIError(http.StatusNotFound, "not closed", nil)
		}
		existing, err := loadClosings(tx, date, date)
		if err != nil {
			return err
		}
		c, ok := existing[date]
		if !ok {
			return newAPIError(http.StatusNotFound, "not closed", nil)
		}
		removed = closedView(c)
		if err := tx.Exec(`DELETE FROM t_daily_closing WHERE f_closing_date = CAST(? AS DATE)`, date).Error; err != nil {
			return err
		}
		return adminauth.WriteLog(tx, principal.ID, "closing.undo", "closing:"+date, map[string]any{
			"date":      date,
			"closed_by": c.ClosedBy,
			"closed_at": c.ClosedAt,
			"before":    removed.Values,
		})
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"date": date, "closed": false, "removed": removed})
}
