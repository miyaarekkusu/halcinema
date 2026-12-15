package adminsales

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// unclosedLookbackDays は未締めアラートを出す範囲（03 G02：過去7日）。
const unclosedLookbackDays = 7

// contractAlertDays は契約終了アラートを出す日数（03 G02：7日以内）。
const contractAlertDays = 7

// defaultDurationMin は作品の上映時間が未登録のときに使う分数（admingate と同じ）。
const defaultDurationMin = 120

// DashboardShow は「本日の上映」の1行。
type DashboardShow struct {
	ScheduleID int64  `json:"schedule_id"`
	Start      string `json:"start"` // HH:MM
	End        string `json:"end"`   // HH:MM（開始＋上映時間。日をまたぐ場合も HH:MM のまま）
	ScreenID   int64  `json:"screen_id"`
	Screen     string `json:"screen"`
	MovieID    int64  `json:"movie_id"`
	Title      string `json:"title"`
	Seats      int64  `json:"seats"`
	Sold       int64  `json:"sold"`     // 予約済みの席数（t_SEAT_STOCK 1:予約済）
	Paid       int64  `json:"paid"`     // 支払済の枚数
	Admitted   int64  `json:"admitted"` // 入場者数
	State      string `json:"state"`    // done:上映済 / playing:上映中 / onsale:販売中 / cancelled:中止
}

// ShowingMovie はその日に上映がある作品。
type ShowingMovie struct {
	MovieID int64  `json:"movie_id"`
	Title   string `json:"title"`
	Shows   int64  `json:"shows"`
}

// ContractAlert は契約終了が近い作品。
type ContractAlert struct {
	ContractID int64  `json:"contract_id"`
	MovieID    int64  `json:"movie_id"`
	Title      string `json:"title"`
	End        string `json:"end"`
	DaysLeft   int    `json:"days_left"`
}

// StockAlert は在庫が発注点以下の商品（現在の在庫。表示日に関係なく今の値）。
type StockAlert struct {
	GoodsID   int64  `json:"goods_id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Stock     int64  `json:"stock"`
	Threshold int64  `json:"threshold"`
	Unit      string `json:"unit"`
	Level     string `json:"level"` // danger:発注点の半分以下 / warn
}

// ClosingView は締めの状態（ダッシュボードの「本日の締め」・日次締めタブの1行）。
type ClosingView struct {
	Date   string     `json:"date"`
	Closed bool       `json:"closed"`
	Future bool       `json:"future"`
	Values *DayTotals `json:"values"`          // 締め済み＝確定値、未締め＝その時点の集計値、未来日＝null
	By     string     `json:"by,omitempty"`    // 締めた管理者の名前
	ByID   int64      `json:"by_id,omitempty"` // 締めた管理者の ID
	At     string     `json:"at,omitempty"`    // 締めた日時（JST、YYYY-MM-DDTHH:MM:SS）
}

func closingValues(c closingRow) *DayTotals {
	v := DayTotals{
		Ticket:   c.TicketSales,
		Food:     c.FoodSales,
		Goods:    c.GoodsSales,
		Sold:     c.TicketCount,
		Admitted: c.AdmissionCount,
	}
	v.finish()
	return &v
}

func closedView(c closingRow) ClosingView {
	return ClosingView{Date: c.Date, Closed: true, Values: closingValues(c), By: c.ClosedByName, ByID: c.ClosedBy, At: c.ClosedAt}
}

// showState は上映回の状態。表示日が今日のときだけ時刻で判定する。
func showState(date, today string, startMin, endMin, nowMin int, cancelled bool) string {
	switch {
	case cancelled:
		return "cancelled"
	case date < today:
		return "done"
	case date > today:
		return "onsale"
	case endMin <= nowMin:
		return "done"
	case startMin <= nowMin:
		return "playing"
	default:
		return "onsale"
	}
}

// hhmmToMin は "HH:MM" を分にする。読めなければ -1。
func hhmmToMin(s string) int {
	hs, ms, ok := strings.Cut(s, ":")
	if !ok {
		return -1
	}
	h, err1 := strconv.Atoi(hs)
	m, err2 := strconv.Atoi(ms)
	if err1 != nil || err2 != nil || h < 0 || h > 47 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}

func minToHHMM(min int) string {
	min %= 24 * 60
	return leftPad2(int64(min/60)) + ":" + leftPad2(int64(min%60))
}

// Dashboard は GET /api/admin/dashboard?date=YYYY-MM-DD（省略時は今日 JST）。
//
// 応答：date／today／now／is_future／sales（未来日は null）／prev_week（前週同曜日）／screenings／shows／
// showing_movies／closing／unclosed_dates（表示日の前7日・今日より前・売上あり・未締め）／contract_alerts／stock_alerts／unsupported
func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	now := h.nowJST()
	today := now.Format(dateLayout)
	date := r.URL.Query().Get("date")
	if date == "" {
		date = today
	} else if _, err := parseDate(date); err != nil {
		replyError(w, http.StatusBadRequest, "invalid date")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)

	// 前週同曜日〜表示日をまとめて読む（未締めの判定にも使う）
	from := addDays(date, -unclosedLookbackDays)
	totals, shows, err := loadDailyTotals(db, from, date)
	if err != nil {
		replyTxError(w, err)
		return
	}
	closings, err := loadClosings(db, from, date)
	if err != nil {
		replyTxError(w, err)
		return
	}

	future := date > today
	resp := map[string]any{
		"date":      date,
		"today":     today,
		"now":       now.Format("15:04"),
		"is_future": future,
	}

	// 売上カード（未来日は「—」表示のため null）
	if future {
		resp["sales"] = nil
		resp["prev_week"] = nil
	} else {
		cur := totals[date]
		resp["sales"] = cur
		prevDate := addDays(date, -7)
		prev := totals[prevDate]
		resp["prev_week"] = map[string]any{"date": prevDate, "values": prev}
	}

	// 本日の上映・上映中の作品
	nowMin := now.Hour()*60 + now.Minute()
	list := []DashboardShow{}
	movies := map[int64]*ShowingMovie{}
	var screenings int64
	for _, s := range shows {
		if s.ShowDate != date {
			continue
		}
		start := hhmmToMin(s.StartTime)
		dur := defaultDurationMin
		if s.Duration != nil && *s.Duration > 0 {
			dur = *s.Duration
		}
		end := start + dur
		list = append(list, DashboardShow{
			ScheduleID: s.ScheduleID, Start: s.StartTime, End: minToHHMM(end),
			ScreenID: s.ScreenID, Screen: s.ScreenName, MovieID: s.MovieID, Title: s.Title,
			Seats: s.Seats, Sold: s.Reserved, Paid: s.Sold, Admitted: s.Admitted,
			State: showState(date, today, start, end, nowMin, s.cancelled()),
		})
		if s.cancelled() {
			continue
		}
		screenings++
		m := movies[s.MovieID]
		if m == nil {
			m = &ShowingMovie{MovieID: s.MovieID, Title: s.Title}
			movies[s.MovieID] = m
		}
		m.Shows++
	}
	showing := make([]ShowingMovie, 0, len(movies))
	for _, m := range movies {
		showing = append(showing, *m)
	}
	sort.Slice(showing, func(i, j int) bool {
		if showing[i].Shows != showing[j].Shows {
			return showing[i].Shows > showing[j].Shows
		}
		return showing[i].MovieID < showing[j].MovieID
	})
	resp["screenings"] = screenings
	resp["shows"] = list
	resp["showing_movies"] = showing

	// 本日の締め
	if c, ok := closings[date]; ok {
		resp["closing"] = closedView(c)
	} else {
		cv := ClosingView{Date: date, Future: future}
		if !future {
			v := totals[date]
			cv.Values = &v
		}
		resp["closing"] = cv
	}

	// 未締め（表示日の前7日のうち、今日より前で売上があるのに締めていない日）
	unTo := addDays(date, -1)
	if yesterday := addDays(today, -1); unTo > yesterday {
		unTo = yesterday
	}
	resp["unclosed_dates"] = unclosedDates(totals, closings, from, unTo)

	// 契約終了が近い（表示日から7日以内に終わる、有効な契約）
	var contracts []struct {
		ContractID int64  `gorm:"column:contract_id"`
		MovieID    int64  `gorm:"column:movie_id"`
		Title      string `gorm:"column:title"`
		End        string `gorm:"column:end_date"`
	}
	if err := db.Raw(`
		SELECT c.f_contract_id AS contract_id, c.f_movie_id AS movie_id, m.f_title AS title,
		       to_char(c.f_end_date, 'YYYY-MM-DD') AS end_date
		FROM t_screening_contract c
		JOIN t_movie m ON m.f_movie_id = c.f_movie_id
		WHERE c.f_status = 0
		  AND c.f_start_date <= CAST(? AS DATE)
		  AND c.f_end_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
		ORDER BY c.f_end_date, c.f_contract_id`,
		date, date, addDays(date, contractAlertDays)).Scan(&contracts).Error; err != nil {
		replyTxError(w, err)
		return
	}
	calerts := make([]ContractAlert, 0, len(contracts))
	base, _ := parseDate(date)
	for _, c := range contracts {
		end, err := parseDate(c.End)
		if err != nil {
			continue
		}
		calerts = append(calerts, ContractAlert{
			ContractID: c.ContractID, MovieID: c.MovieID, Title: c.Title, End: c.End,
			DaysLeft: int(end.Sub(base).Round(24*time.Hour) / (24 * time.Hour)),
		})
	}
	resp["contract_alerts"] = calerts

	// 在庫アラート（販売中の商品で在庫が発注点以下）
	var goods []struct {
		GoodsID   int64  `gorm:"column:f_goods_id"`
		Name      string `gorm:"column:f_goods_name"`
		Type      string `gorm:"column:f_goods_type"`
		Stock     int64  `gorm:"column:f_stock"`
		Threshold int64  `gorm:"column:f_stock_alert_threshold"`
		Unit      string `gorm:"column:f_stock_unit"`
	}
	if err := db.Raw(`
		SELECT f_goods_id, f_goods_name, f_goods_type, f_stock, f_stock_alert_threshold, f_stock_unit
		FROM t_goods
		WHERE f_is_active = 1 AND f_stock <= f_stock_alert_threshold
		ORDER BY f_stock, f_goods_id`).Scan(&goods).Error; err != nil {
		replyTxError(w, err)
		return
	}
	salerts := make([]StockAlert, 0, len(goods))
	for _, g := range goods {
		level := "warn"
		if g.Stock*2 <= g.Threshold {
			level = "danger"
		}
		salerts = append(salerts, StockAlert{
			GoodsID: g.GoodsID, Name: g.Name, Type: g.Type, Stock: g.Stock,
			Threshold: g.Threshold, Unit: g.Unit, Level: level,
		})
	}
	resp["stock_alerts"] = salerts

	// DB に元データが無いため API では返さない項目（03 G02-4・G02-5、清掃アラート）
	resp["unsupported"] = []string{"cleaning", "shifts", "facility_issues"}

	reply(w, http.StatusOK, resp)
}
