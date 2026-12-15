package adminsales

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// SettlementView は配給精算の1行（モックの settlements[month][] に合わせた項目名）。
type SettlementView struct {
	ID            int64   `json:"id"`
	ContractID    int64   `json:"contract_id"`
	Month         string  `json:"month"` // YYYY-MM
	MovieID       int64   `json:"movie_id"`
	Movie         string  `json:"movie"`
	DistributorID int64   `json:"distributor_id"`
	Dist          string  `json:"dist"`
	Box           int64   `json:"box"`        // 興収
	Adm           int64   `json:"adm"`        // 動員（入場者数）
	Share         float64 `json:"share"`      // 歩合率（%、計算時点のスナップショット）
	ByShare       int64   `json:"by_share"`   // 興収 × 歩合（四捨五入）
	MG            int64   `json:"mg"`         // 最低保証（契約の現在値。精算テーブルにスナップショットが無い）
	Pay           int64   `json:"pay"`        // 支払額（保存値）
	MGApplied     bool    `json:"mg_applied"` // 支払額が最低保証で決まった（pay > by_share）
	Status        int     `json:"status"`     // 0:下書き / 1:確定 / 2:支払済
	StatusLabel   string  `json:"status_label"`
	ApprovedBy    *int64  `json:"approved_by"`
	ApprovedName  string  `json:"approved_by_name,omitempty"`
	ApprovedAt    *string `json:"approved_at"`   // YYYY-MM-DDTHH:MM:SS（JST）
	PaidAt        *string `json:"paid_at"`       // YYYY-MM-DD
	CalculatedAt  string  `json:"calculated_at"` // 最後に計算した日時（f_created_at）
}

type settlementRow struct {
	ID            int64   `gorm:"column:id"`
	ContractID    int64   `gorm:"column:contract_id"`
	Month         string  `gorm:"column:month"`
	MovieID       int64   `gorm:"column:movie_id"`
	Movie         string  `gorm:"column:movie"`
	DistributorID int64   `gorm:"column:distributor_id"`
	Dist          string  `gorm:"column:dist"`
	Box           int64   `gorm:"column:box"`
	Adm           int64   `gorm:"column:adm"`
	Share         string  `gorm:"column:share"`
	MG            int64   `gorm:"column:mg"`
	Pay           int64   `gorm:"column:pay"`
	Status        int     `gorm:"column:status"`
	ApprovedBy    *int64  `gorm:"column:approved_by"`
	ApprovedName  string  `gorm:"column:approved_by_name"`
	ApprovedAt    *string `gorm:"column:approved_at"`
	PaidAt        *string `gorm:"column:paid_at"`
	CalculatedAt  string  `gorm:"column:calculated_at"`
}

const settlementSelectSQL = `
SELECT st.f_settlement_id                           AS id,
       st.f_contract_id                             AS contract_id,
       to_char(st.f_target_month, 'YYYY-MM')        AS month,
       c.f_movie_id                                 AS movie_id,
       m.f_title                                    AS movie,
       c.f_distributor_id                           AS distributor_id,
       d.f_name                                     AS dist,
       st.f_box_office                              AS box,
       st.f_admission_count                         AS adm,
       CAST(st.f_revenue_share AS TEXT)             AS share,
       c.f_minimum_guarantee                        AS mg,
       st.f_payment_amount                          AS pay,
       st.f_status                                  AS status,
       st.f_approved_by                             AS approved_by,
       COALESCE(a.f_admin_name, '')                 AS approved_by_name,
       to_char(st.f_approved_at, 'YYYY-MM-DD"T"HH24:MI:SS') AS approved_at,
       to_char(st.f_paid_at, 'YYYY-MM-DD')          AS paid_at,
       to_char(st.f_created_at, 'YYYY-MM-DD"T"HH24:MI:SS')  AS calculated_at
FROM t_settlement st
JOIN t_screening_contract c ON c.f_contract_id    = st.f_contract_id
JOIN t_movie              m ON m.f_movie_id       = c.f_movie_id
JOIN t_distributor        d ON d.f_distributor_id = c.f_distributor_id
LEFT JOIN t_admin         a ON a.f_admin_id       = st.f_approved_by`

func (r settlementRow) view() SettlementView {
	v := SettlementView{
		ID: r.ID, ContractID: r.ContractID, Month: r.Month, MovieID: r.MovieID, Movie: r.Movie,
		DistributorID: r.DistributorID, Dist: r.Dist, Box: r.Box, Adm: r.Adm, MG: r.MG, Pay: r.Pay,
		Status: r.Status, StatusLabel: settlementStatusLabel[r.Status],
		ApprovedBy: r.ApprovedBy, ApprovedName: r.ApprovedName, ApprovedAt: r.ApprovedAt,
		PaidAt: r.PaidAt, CalculatedAt: r.CalculatedAt,
	}
	if bp, err := parseShare(r.Share); err == nil {
		v.Share = shareFloat(bp)
		if p, err := calcPayment(r.Box, bp, 0); err == nil {
			v.ByShare = p.ByShare
		}
	}
	v.MGApplied = r.Pay > v.ByShare
	return v
}

func loadSettlements(db *gorm.DB, monthFirst string) ([]SettlementView, error) {
	var rows []settlementRow
	if err := db.Raw(settlementSelectSQL+`
WHERE st.f_target_month = CAST(? AS DATE)
ORDER BY st.f_contract_id`, monthFirst).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]SettlementView, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.view())
	}
	return out, nil
}

func loadSettlement(db *gorm.DB, id int64) (*SettlementView, error) {
	var rows []settlementRow
	if err := db.Raw(settlementSelectSQL+` WHERE st.f_settlement_id = ?`, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	v := rows[0].view()
	return &v, nil
}

// settlementTotals は一覧の合計行。
func settlementTotals(rows []SettlementView) map[string]int64 {
	var box, adm, pay int64
	for _, r := range rows {
		box += r.Box
		adm += r.Adm
		pay += r.Pay
	}
	return map[string]int64{"box": box, "adm": adm, "pay": pay}
}

// monthUnclosed は対象月（今日まで）の売上があるのに締めていない日。
func monthUnclosed(db *gorm.DB, totals map[string]DayTotals, first, last, today string) ([]string, error) {
	to := last
	if to > today {
		to = today
	}
	if first > to {
		return []string{}, nil
	}
	closings, err := loadClosings(db, first, to)
	if err != nil {
		return nil, err
	}
	return unclosedDates(totals, closings, first, to), nil
}

// M09 の警告（未締めの日があっても計算は続ける）。
func unclosedWarning(dates []string) map[string]any {
	if len(dates) == 0 {
		return nil
	}
	return map[string]any{
		"code":           "M09",
		"message":        "未締めの日が " + strconv.Itoa(len(dates)) + "日 あります。",
		"unclosed_days":  len(dates),
		"unclosed_dates": dates,
	}
}

// ListSettlements は GET /api/admin/settlements?month=YYYY-MM（省略時は今月）。
// 応答：{month, rows: [SettlementView...], totals: {box, adm, pay}, unclosed_dates, warning}
func (h *Handler) ListSettlements(w http.ResponseWriter, r *http.Request) {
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

	rows, err := loadSettlements(db, first)
	if err != nil {
		replyTxError(w, err)
		return
	}
	today := h.todayJST()
	unclosed := []string{}
	if first <= today {
		to := last
		if to > today {
			to = today
		}
		totals, _, err := loadDailyTotals(db, first, to)
		if err != nil {
			replyTxError(w, err)
			return
		}
		if unclosed, err = monthUnclosed(db, totals, first, last, today); err != nil {
			replyTxError(w, err)
			return
		}
	}
	reply(w, http.StatusOK, map[string]any{
		"month":          month,
		"rows":           rows,
		"totals":         settlementTotals(rows),
		"unclosed_dates": unclosed,
		"warning":        unclosedWarning(unclosed),
	})
}

// CalculateSettlements は POST /api/admin/settlements/calculate?month=YYYY-MM。
//
// 契約ごとに、対象月の上映日の興収（支払済の f_ticket_price）と入場者数を集計し、
// 支払額 = max(四捨五入(興収 × 歩合率 / 100), 最低保証額) で下書き（status 0）を作る／上書きする。
//   - 確定（1）・支払済（2）の行は絶対に変えない（UPSERT の WHERE f_status = 0）
//   - 1作品に契約が複数ある場合は上映日で振り分ける（pickContract）
//   - 興収 0 の契約は行を作らず、以前の下書きがあれば消す（モックと同じ）
//   - 未締めの日があれば warning（M09）を付ける。計算は行う
//
// 操作ログ settlement.calculate を同じトランザクションで記録する。
func (h *Handler) CalculateSettlements(w http.ResponseWriter, r *http.Request) {
	month, first, last, err := h.monthParam(r)
	if err != nil {
		replyError(w, http.StatusBadRequest, "invalid month")
		return
	}
	now := h.nowJST()
	today := now.Format(dateLayout)
	if first > today {
		replyError(w, http.StatusBadRequest, "cannot calculate a future month")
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
		rows       []SettlementView
		unclosed   []string
		written    int64
		kept       int64
		removed    int64
		unassigned bucketTotal
	)
	err = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 対象月に期間が重なる契約（状態は問わない。打ち切り後の上映があってもその日まで期間内なら計上）
		var contracts []struct {
			ID      int64  `gorm:"column:id"`
			MovieID int64  `gorm:"column:movie_id"`
			Start   string `gorm:"column:start_date"`
			End     string `gorm:"column:end_date"`
			Share   string `gorm:"column:share"`
			MG      int64  `gorm:"column:mg"`
		}
		if err := tx.Raw(`
			SELECT f_contract_id AS id, f_movie_id AS movie_id,
			       to_char(f_start_date, 'YYYY-MM-DD') AS start_date,
			       to_char(f_end_date, 'YYYY-MM-DD')   AS end_date,
			       CAST(f_revenue_share AS TEXT)        AS share,
			       f_minimum_guarantee                  AS mg
			FROM t_screening_contract
			WHERE f_start_date <= CAST(? AS DATE) AND f_end_date >= CAST(? AS DATE)
			ORDER BY f_contract_id`, last, first).Scan(&contracts).Error; err != nil {
			return err
		}

		totals, shows, err := loadDailyTotals(tx, first, last)
		if err != nil {
			return err
		}
		// 上映日×作品にまとめる
		agg := map[string]*dayMovieSales{}
		for _, s := range shows {
			key := s.ShowDate + "|" + strconv.FormatInt(s.MovieID, 10)
			a := agg[key]
			if a == nil {
				a = &dayMovieSales{Date: s.ShowDate, MovieID: s.MovieID}
				agg[key] = a
			}
			a.Ticket += s.Ticket
			a.Admitted += s.Admitted
		}
		dms := make([]dayMovieSales, 0, len(agg))
		for _, k := range sortedKeys(agg) {
			dms = append(dms, *agg[k])
		}
		periods := make([]contractPeriod, 0, len(contracts))
		for _, c := range contracts {
			periods = append(periods, contractPeriod{ID: c.ID, MovieID: c.MovieID, Start: c.Start, End: c.End})
		}
		buckets, un := bucketByContract(periods, dms, first, last)
		unassigned = un

		calcAt := now.Format("2006-01-02 15:04:05")
		var withSales []int64
		for _, c := range contracts {
			b := buckets[c.ID]
			if b.BoxOffice <= 0 {
				continue
			}
			bp, err := parseShare(c.Share)
			if err != nil {
				return err
			}
			p, err := calcPayment(b.BoxOffice, bp, c.MG)
			if err != nil {
				return err
			}
			if b.BoxOffice > math.MaxInt32 || p.Amount > math.MaxInt32 || b.Admitted > math.MaxInt32 {
				return newAPIError(http.StatusUnprocessableEntity, "amount out of range", map[string]any{"contract_id": c.ID})
			}
			withSales = append(withSales, c.ID)
			res := tx.Exec(`
				INSERT INTO t_settlement
				    (f_contract_id, f_target_month, f_box_office, f_admission_count,
				     f_revenue_share, f_payment_amount, f_status, f_created_at)
				VALUES (?, CAST(? AS DATE), ?, ?, CAST(? AS NUMERIC(5,2)), ?, 0, CAST(? AS TIMESTAMP))
				ON CONFLICT (f_contract_id, f_target_month) DO UPDATE
				SET f_box_office      = EXCLUDED.f_box_office,
				    f_admission_count = EXCLUDED.f_admission_count,
				    f_revenue_share   = EXCLUDED.f_revenue_share,
				    f_payment_amount  = EXCLUDED.f_payment_amount,
				    f_created_at      = EXCLUDED.f_created_at
				WHERE t_settlement.f_status = 0`,
				c.ID, first, b.BoxOffice, b.Admitted, formatShare(bp), p.Amount, calcAt)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				kept++ // 確定・支払済のため変更しない
			} else {
				written++
			}
		}

		// 今回興収が無かった契約の古い下書きを消す（確定・支払済は残す）
		// （NOT IN に空の一覧を渡すと NOT IN (NULL) になり1行も消えないため、2通りに分ける）
		var res *gorm.DB
		if len(withSales) > 0 {
			res = tx.Exec(`DELETE FROM t_settlement
				WHERE f_target_month = CAST(? AS DATE) AND f_status = 0 AND f_contract_id NOT IN ?`, first, withSales)
		} else {
			res = tx.Exec(`DELETE FROM t_settlement
				WHERE f_target_month = CAST(? AS DATE) AND f_status = 0`, first)
		}
		if res.Error != nil {
			return res.Error
		}
		removed = res.RowsAffected

		if unclosed, err = monthUnclosed(tx, totals, first, last, today); err != nil {
			return err
		}
		if rows, err = loadSettlements(tx, first); err != nil {
			return err
		}
		return adminauth.WriteLog(tx, principal.ID, "settlement.calculate", "settlements:"+month, map[string]any{
			"month": month, "drafts": written, "kept": kept, "removed_drafts": removed,
			"unclosed_days": len(unclosed), "unassigned_box": unassigned.BoxOffice,
		})
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{
		"month":          month,
		"rows":           rows,
		"totals":         settlementTotals(rows),
		"drafts":         written,
		"kept":           kept,
		"removed_drafts": removed,
		"unassigned":     map[string]int64{"box": unassigned.BoxOffice, "adm": unassigned.Admitted},
		"unclosed_dates": unclosed,
		"warning":        unclosedWarning(unclosed),
	})
}

// updateSettlementBody は PATCH の本文。status は 1（承認）か 2（支払済）。paid_at は支払済のときだけ（省略時は今日）。
type updateSettlementBody struct {
	Status *int    `json:"status"`
	PaidAt *string `json:"paid_at"`
}

// UpdateSettlement は PATCH /api/admin/settlements/{id}（manager のみ）。
// 0→1：承認（f_approved_by・f_approved_at）。1→2：支払済（f_paid_at）。それ以外の遷移は 409。
// 操作ログ settlement.approve／settlement.paid を同じトランザクションで記録する。
func (h *Handler) UpdateSettlement(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body updateSettlementBody
	if err := decodeJSON(w, r, &body); err != nil {
		replyError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if body.Status == nil || (*body.Status != settlementApproved && *body.Status != settlementPaid) {
		replyError(w, http.StatusBadRequest, "status must be 1 or 2")
		return
	}
	to := *body.Status
	now := h.nowJST()
	today := now.Format(dateLayout)
	paidAt := now.Format("2006-01-02 15:04:05")
	if body.PaidAt != nil {
		if to != settlementPaid {
			replyError(w, http.StatusBadRequest, "paid_at is only for status 2")
			return
		}
		if _, err := parseDate(*body.PaidAt); err != nil {
			replyError(w, http.StatusBadRequest, "invalid paid_at")
			return
		}
		if *body.PaidAt > today {
			replyError(w, http.StatusBadRequest, "paid_at is in the future")
			return
		}
		paidAt = *body.PaidAt + " 00:00:00"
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

	var updated *SettlementView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur []struct {
			Status int `gorm:"column:f_status"`
		}
		if err := tx.Raw(`SELECT f_status FROM t_settlement WHERE f_settlement_id = ? FOR UPDATE`, id).
			Scan(&cur).Error; err != nil {
			return err
		}
		if len(cur) == 0 {
			return newAPIError(http.StatusNotFound, "settlement not found", nil)
		}
		from := cur[0].Status
		if !canTransition(from, to) {
			return newAPIError(http.StatusConflict, "invalid status transition", map[string]any{"status": from})
		}
		var action string
		var res *gorm.DB
		detail := map[string]any{"from": from, "to": to}
		if to == settlementApproved {
			action = "settlement.approve"
			res = tx.Exec(`UPDATE t_settlement SET f_status = 1, f_approved_by = ?, f_approved_at = CAST(? AS TIMESTAMP)
				WHERE f_settlement_id = ? AND f_status = 0`, principal.ID, now.Format("2006-01-02 15:04:05"), id)
		} else {
			action = "settlement.paid"
			detail["paid_at"] = paidAt
			res = tx.Exec(`UPDATE t_settlement SET f_status = 2, f_paid_at = CAST(? AS TIMESTAMP)
				WHERE f_settlement_id = ? AND f_status = 1`, paidAt, id)
		}
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return newAPIError(http.StatusConflict, "invalid status transition", nil)
		}
		v, err := loadSettlement(tx, id)
		if err != nil {
			return err
		}
		if v == nil {
			return errSettlementVanished
		}
		detail["contract_id"] = v.ContractID
		detail["month"] = v.Month
		detail["pay"] = v.Pay
		if err := adminauth.WriteLog(tx, principal.ID, action, "settlement:"+strconv.FormatInt(id, 10), detail); err != nil {
			return err
		}
		updated = v
		return nil
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, updated)
}

// csvHeader は精算書 CSV の列（モックの exportSettlement に「最低保証適用」「承認日」を足したもの）。
var csvHeader = []string{"対象月", "作品", "配給会社", "興収", "動員", "歩合率(%)", "興収×歩合", "最低保証", "支払額", "最低保証適用", "状態", "承認日", "支払日"}

// buildSettlementCSV は確定・支払済の行だけを CSV にする（UTF-8 BOM 付き・CRLF。Excel でそのまま開ける）。
// 文字列のセルは csvSafe で数式インジェクションを防ぐ。
func buildSettlementCSV(month string, rows []SettlementView) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM（Excel が文字コードを判別できるように）
	cw := csv.NewWriter(&buf)
	cw.UseCRLF = true
	if err := cw.Write(csvHeader); err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Status < settlementApproved {
			continue
		}
		mg := ""
		if r.MGApplied {
			mg = "※"
		}
		approved, paid := "", ""
		if r.ApprovedAt != nil && len(*r.ApprovedAt) >= 10 {
			approved = (*r.ApprovedAt)[:10]
		}
		if r.PaidAt != nil {
			paid = *r.PaidAt
		}
		rec := []string{
			month,
			csvSafe(r.Movie),
			csvSafe(r.Dist),
			strconv.FormatInt(r.Box, 10),
			strconv.FormatInt(r.Adm, 10),
			strconv.FormatFloat(r.Share, 'f', 2, 64),
			strconv.FormatInt(r.ByShare, 10),
			strconv.FormatInt(r.MG, 10),
			strconv.FormatInt(r.Pay, 10),
			mg,
			settlementStatusLabel[r.Status],
			approved,
			paid,
		}
		if err := cw.Write(rec); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportSettlements は GET /api/admin/settlements/export?month=YYYY-MM（精算書 CSV）。
// 確定・支払済の行のみ。無ければ見出し行だけの CSV を返す。
func (h *Handler) ExportSettlements(w http.ResponseWriter, r *http.Request) {
	month, first, _, err := h.monthParam(r)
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
	rows, err := loadSettlements(h.db.WithContext(ctx), first)
	if err != nil {
		replyTxError(w, err)
		return
	}
	body, err := buildSettlementCSV(month, rows)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "csv error")
		return
	}
	// month は parseMonth で YYYY-MM に検証済みなのでファイル名にそのまま使える
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="settlement_`+month+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// decodeJSON は本文を1つの JSON として読む（サイズ上限・未知のフィールド拒否・余分な値の拒否）。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		return errors.New("unsupported content type")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("extra json")
	}
	return nil
}
