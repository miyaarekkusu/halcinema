package adminsales

// 集計の元データを DB から読む関数（SQL は schema.sql のテーブル・列名に合わせている）。

import (
	"gorm.io/gorm"
)

// showRow は上映回1件の実績（期間内の t_SCHEDULE ごと）。
type showRow struct {
	ShowDate   string `gorm:"column:show_date"`
	ScheduleID int64  `gorm:"column:schedule_id"`
	MovieID    int64  `gorm:"column:movie_id"`
	Title      string `gorm:"column:title"`
	ScreenID   int64  `gorm:"column:screen_id"`
	ScreenName string `gorm:"column:screen_name"`
	Seats      int64  `gorm:"column:seats"`
	Status     int    `gorm:"column:status"` // t_SCHEDULE.f_status 0:販売中 / 1:満席 / 2:中止
	StartTime  string `gorm:"column:start_time"`
	Duration   *int   `gorm:"column:duration"`
	Ticket     int64  `gorm:"column:ticket"`   // 興収（支払済の明細の f_ticket_price 合計）
	Sold       int64  `gorm:"column:sold"`     // 販売枚数（支払済の明細行数）
	Admitted   int64  `gorm:"column:admitted"` // 入場者数（チケット 2:入場済 の予約の明細行数）
	Reserved   int64  `gorm:"column:reserved"` // 予約済みの席数（t_SEAT_STOCK 1:予約済）
}

// cancelled は中止の上映回か（上映回数・座席数に数えない）。
func (s showRow) cancelled() bool { return s.Status == 2 }

// showRowsSQL は期間内の上映回と、その回の興収・販売枚数・入場者数・予約席数。
// 引数：from, to（明細の絞り込み）, from, to（座席在庫の絞り込み）, from, to（上映回）。
// t_TICKET は1予約1行（uq_ticket_reservation）なので LEFT JOIN しても明細行は増えない。
const showRowsSQL = `
SELECT to_char(s.f_show_date, 'YYYY-MM-DD') AS show_date,
       s.f_schedule_id                     AS schedule_id,
       s.f_movie_id                        AS movie_id,
       m.f_title                           AS title,
       s.f_screen_id                       AS screen_id,
       sc.f_screen_name                    AS screen_name,
       sc.f_seat_count                     AS seats,
       s.f_status                          AS status,
       substr(CAST(s.f_start_time AS TEXT), 1, 5) AS start_time,
       m.f_duration                        AS duration,
       COALESCE(a.ticket, 0)               AS ticket,
       COALESCE(a.sold, 0)                 AS sold,
       COALESCE(a.admitted, 0)             AS admitted,
       COALESCE(st.reserved, 0)            AS reserved
FROM t_schedule s
JOIN t_movie  m  ON m.f_movie_id   = s.f_movie_id
JOIN t_screen sc ON sc.f_screen_id = s.f_screen_id
LEFT JOIN (
    SELECT r.f_schedule_id,
           SUM(d.f_ticket_price) FILTER (WHERE r.f_payment_status = 1) AS ticket,
           COUNT(*)              FILTER (WHERE r.f_payment_status = 1) AS sold,
           COUNT(*)              FILTER (WHERE t.f_ticket_status = 2)  AS admitted
    FROM t_reservation_detail d
    JOIN t_reservation r  ON r.f_reservation_id = d.f_reservation_id
    JOIN t_schedule    s2 ON s2.f_schedule_id   = r.f_schedule_id
    LEFT JOIN t_ticket t  ON t.f_reservation_id = r.f_reservation_id
    WHERE s2.f_show_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
    GROUP BY r.f_schedule_id
) a ON a.f_schedule_id = s.f_schedule_id
LEFT JOIN (
    SELECT ss.f_schedule_id, COUNT(*) AS reserved
    FROM t_seat_stock ss
    JOIN t_schedule s3 ON s3.f_schedule_id = ss.f_schedule_id
    WHERE ss.f_stock_status = 1
      AND s3.f_show_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
    GROUP BY ss.f_schedule_id
) st ON st.f_schedule_id = s.f_schedule_id
WHERE s.f_show_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)
ORDER BY s.f_show_date, s.f_start_time, s.f_screen_id`

func loadShowRows(db *gorm.DB, from, to string) ([]showRow, error) {
	var rows []showRow
	err := db.Raw(showRowsSQL, from, to, from, to, from, to).Scan(&rows).Error
	return rows, err
}

// goodsDay は1日分のフード・グッズ売上。
type goodsDay struct {
	Day   string `gorm:"column:day"`
	Food  int64  `gorm:"column:food"`
	Goods int64  `gorm:"column:goods"`
}

// goodsDaysSQL はキャンセル（3）以外の注文の明細を、注文日・区分別に合計する。
// f_ordered_at は TIMESTAMP（タイムゾーンなし）＝ JST の壁時計として扱う。
// 範囲は [from 00:00, to の翌日 00:00) で、f_ordered_at のインデックスが無くても結果は同じ。
const goodsDaysSQL = `
SELECT to_char(o.f_ordered_at, 'YYYY-MM-DD') AS day,
       COALESCE(SUM(od.f_quantity * od.f_unit_price) FILTER (WHERE od.f_category = 'food'),  0) AS food,
       COALESCE(SUM(od.f_quantity * od.f_unit_price) FILTER (WHERE od.f_category = 'goods'), 0) AS goods
FROM t_goods_order o
JOIN t_goods_order_detail od ON od.f_order_id = o.f_order_id
WHERE o.f_order_status <> 3
  AND o.f_ordered_at >= CAST(? AS TIMESTAMP)
  AND o.f_ordered_at <  CAST(? AS TIMESTAMP)
GROUP BY to_char(o.f_ordered_at, 'YYYY-MM-DD')`

func loadGoodsDays(db *gorm.DB, from, to string) (map[string]goodsDay, error) {
	var rows []goodsDay
	if err := db.Raw(goodsDaysSQL, from, addDays(to, 1)).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]goodsDay, len(rows))
	for _, r := range rows {
		out[r.Day] = r
	}
	return out, nil
}

// closingRow は t_DAILY_CLOSING の1行（締めた管理者の名前つき）。
type closingRow struct {
	Date           string `gorm:"column:closing_date"`
	TicketSales    int64  `gorm:"column:f_ticket_sales"`
	FoodSales      int64  `gorm:"column:f_food_sales"`
	GoodsSales     int64  `gorm:"column:f_goods_sales"`
	TicketCount    int64  `gorm:"column:f_ticket_count"`
	AdmissionCount int64  `gorm:"column:f_admission_count"`
	ClosedBy       int64  `gorm:"column:f_closed_by"`
	ClosedByName   string `gorm:"column:closed_by_name"`
	ClosedAt       string `gorm:"column:closed_at"`
}

const closingSelectSQL = `
SELECT to_char(c.f_closing_date, 'YYYY-MM-DD') AS closing_date,
       c.f_ticket_sales, c.f_food_sales, c.f_goods_sales,
       c.f_ticket_count, c.f_admission_count, c.f_closed_by,
       COALESCE(a.f_admin_name, '') AS closed_by_name,
       to_char(c.f_closed_at, 'YYYY-MM-DD"T"HH24:MI:SS') AS closed_at
FROM t_daily_closing c
LEFT JOIN t_admin a ON a.f_admin_id = c.f_closed_by`

func loadClosings(db *gorm.DB, from, to string) (map[string]closingRow, error) {
	var rows []closingRow
	err := db.Raw(closingSelectSQL+`
WHERE c.f_closing_date BETWEEN CAST(? AS DATE) AND CAST(? AS DATE)`, from, to).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]closingRow, len(rows))
	for _, r := range rows {
		out[r.Date] = r
	}
	return out, nil
}

// ── 日別の合計 ─────────────────────────────

// DayTotals は1日分（または期間）の売上（モック AdminModel.dayTotals と同じ項目）。
type DayTotals struct {
	Ticket   int64 `json:"ticket"`
	Food     int64 `json:"food"`
	Goods    int64 `json:"goods"`
	Total    int64 `json:"total"`
	Sold     int64 `json:"sold"`     // 販売枚数
	Admitted int64 `json:"admitted"` // 入場者数
	Capacity int64 `json:"capacity"` // 座席数の合計（中止の回を除く）
	Shows    int64 `json:"shows"`    // 上映回数（中止の回を除く）
}

func (t *DayTotals) addShow(s showRow) {
	t.Ticket += s.Ticket
	t.Sold += s.Sold
	t.Admitted += s.Admitted
	if !s.cancelled() {
		t.Capacity += s.Seats
		t.Shows++
	}
}

func (t *DayTotals) add(o DayTotals) {
	t.Ticket += o.Ticket
	t.Food += o.Food
	t.Goods += o.Goods
	t.Sold += o.Sold
	t.Admitted += o.Admitted
	t.Capacity += o.Capacity
	t.Shows += o.Shows
}

func (t *DayTotals) finish() { t.Total = t.Ticket + t.Food + t.Goods }

// hasSales は締めの対象になる売上があるか（チケット販売・フード・グッズのどれか）。
func (t DayTotals) hasSales() bool { return t.Sold > 0 || t.Ticket > 0 || t.Food > 0 || t.Goods > 0 }

// dailyTotals は from〜to の各日の合計（売上がない日も 0 で入れる）。
func dailyTotals(shows []showRow, goods map[string]goodsDay, from, to string) map[string]DayTotals {
	out := map[string]DayTotals{}
	for _, d := range daysBetween(from, to) {
		g := goods[d]
		out[d] = DayTotals{Food: g.Food, Goods: g.Goods}
	}
	for _, s := range shows {
		t, ok := out[s.ShowDate]
		if !ok {
			continue
		}
		t.addShow(s)
		out[s.ShowDate] = t
	}
	for d, t := range out {
		t.finish()
		out[d] = t
	}
	return out
}

// loadDailyTotals は from〜to の日別合計を DB から作る。
func loadDailyTotals(db *gorm.DB, from, to string) (map[string]DayTotals, []showRow, error) {
	shows, err := loadShowRows(db, from, to)
	if err != nil {
		return nil, nil, err
	}
	goods, err := loadGoodsDays(db, from, to)
	if err != nil {
		return nil, nil, err
	}
	return dailyTotals(shows, goods, from, to), shows, nil
}

// unclosedDates は from〜to（両端含む）のうち、売上があるのに締めていない日。
func unclosedDates(totals map[string]DayTotals, closings map[string]closingRow, from, to string) []string {
	out := []string{}
	for _, d := range daysBetween(from, to) {
		if _, closed := closings[d]; closed {
			continue
		}
		if totals[d].hasSales() {
			out = append(out, d)
		}
	}
	return out
}
