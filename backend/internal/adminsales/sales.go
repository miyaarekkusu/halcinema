package adminsales

import (
	"context"
	"net/http"
	"sort"
	"strconv"
)

// maxSalesDays は売上集計の最大期間（03 G05-2：最大1年）。
const maxSalesDays = 366

// SalesDayRow は日別の1行。
type SalesDayRow struct {
	Date string `json:"date"`
	DayTotals
}

// SalesGroupRow は作品別・スクリーン別の1行（モックの byMovie／byScreen と同じ key を持つ）。
type SalesGroupRow struct {
	Key       int64   `json:"key"` // movie_id または screen_id
	Name      string  `json:"name"`
	Shows     int64   `json:"shows"`     // 上映回数（中止を除く）
	Capacity  int64   `json:"capacity"`  // 座席数の合計
	Sold      int64   `json:"sold"`      // 販売枚数
	Admitted  int64   `json:"admitted"`  // 入場者数
	Ticket    int64   `json:"ticket"`    // 興収
	AvgPrice  int64   `json:"avg_price"` // 平均単価（円未満四捨五入）
	Occupancy float64 `json:"occupancy"` // 座席稼働率（販売枚数 ÷ 座席数、%・小数1桁）
}

// groupShows は上映回の実績を作品別・スクリーン別にまとめ、興収の多い順に並べる。
func groupShows(shows []showRow, byMovie bool) []SalesGroupRow {
	m := map[int64]*SalesGroupRow{}
	for _, s := range shows {
		key, name := s.ScreenID, s.ScreenName
		if byMovie {
			key, name = s.MovieID, s.Title
		}
		g := m[key]
		if g == nil {
			g = &SalesGroupRow{Key: key, Name: name}
			m[key] = g
		}
		g.Ticket += s.Ticket
		g.Sold += s.Sold
		g.Admitted += s.Admitted
		if !s.cancelled() {
			g.Shows++
			g.Capacity += s.Seats
		}
	}
	out := make([]SalesGroupRow, 0, len(m))
	for _, g := range m {
		g.AvgPrice = avgPrice(g.Ticket, g.Sold)
		g.Occupancy = rate1(g.Sold, g.Capacity)
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ticket != out[j].Ticket {
			return out[i].Ticket > out[j].Ticket
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Sales は GET /api/admin/sales?from=&to=&group=day|movie|screen。
// from 省略時は今月1日、to 省略時は今日（JST）。期間は最大366日。
//
// 応答：{from, to, group, total: DayTotals, rows: [...]}
//   - group=day：rows は SalesDayRow（期間の全日。売上が無い日も 0）
//   - group=movie|screen：rows は SalesGroupRow（チケットのみ。フード・グッズは total にだけ入る）
func (h *Handler) Sales(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	today := h.todayJST()
	from, to := q.Get("from"), q.Get("to")
	if from == "" {
		from = today[:8] + "01"
	}
	if to == "" {
		to = today
	}
	fromT, err1 := parseDate(from)
	toT, err2 := parseDate(to)
	if err1 != nil || err2 != nil {
		replyError(w, http.StatusBadRequest, "invalid date")
		return
	}
	if from > to {
		replyError(w, http.StatusBadRequest, "from must be on or before to")
		return
	}
	if days := int(toT.Sub(fromT).Hours()/24) + 1; days > maxSalesDays {
		replyError(w, http.StatusBadRequest, "period too long (max "+strconv.Itoa(maxSalesDays)+" days)")
		return
	}
	group := q.Get("group")
	if group == "" {
		group = "day"
	}
	if group != "day" && group != "movie" && group != "screen" {
		replyError(w, http.StatusBadRequest, "invalid group")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	totals, shows, err := loadDailyTotals(h.db.WithContext(ctx), from, to)
	if err != nil {
		replyTxError(w, err)
		return
	}
	var total DayTotals
	days := daysBetween(from, to)
	for _, d := range days {
		total.add(totals[d])
	}
	total.finish()

	resp := map[string]any{"from": from, "to": to, "group": group, "total": total}
	if group == "day" {
		rows := make([]SalesDayRow, 0, len(days))
		for _, d := range days {
			rows = append(rows, SalesDayRow{Date: d, DayTotals: totals[d]})
		}
		resp["rows"] = rows
	} else {
		resp["rows"] = groupShows(shows, group == "movie")
	}
	reply(w, http.StatusOK, resp)
}
