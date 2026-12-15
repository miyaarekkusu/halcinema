package adminmovies

import (
	"gorm.io/gorm"
)

// DB の読み書き（テーブル名・列名は schema.sql の t_MOVIE / t_DISTRIBUTOR / t_SCREENING_CONTRACT / t_SCHEDULE / t_SETTLEMENT）。
// 日付は to_char で "YYYY-MM-DD" の文字列にして読む（ドライバの日付・タイムゾーン解釈に左右されないため）。

// ── 作品 ─────────────────────────────

type movieRow struct {
	ID           int64   `gorm:"column:f_movie_id"`
	Title        string  `gorm:"column:f_title"`
	TitleEn      *string `gorm:"column:f_title_en"`
	Genre        string  `gorm:"column:f_genre"`
	Duration     *int    `gorm:"column:f_duration"`
	Rating       string  `gorm:"column:f_rating"`
	ReleaseDate  string  `gorm:"column:release_date"`
	Director     *string `gorm:"column:f_director"`
	CastInfo     *string `gorm:"column:f_cast_info"`
	Synopsis     *string `gorm:"column:f_synopsis"`
	Formats      *string `gorm:"column:f_formats"`
	PosterSlug   *string `gorm:"column:f_poster_slug"`
	IsShowing    int     `gorm:"column:f_is_showing"`
	TrailerID    *string `gorm:"column:f_trailer_id"`
	ImageURL     *string `gorm:"column:image_url"`
	HasSchedules bool    `gorm:"column:has_schedules"`
}

const movieSelectSQL = `
	SELECT m.f_movie_id, m.f_title, m.f_title_en, m.f_genre, m.f_duration, m.f_rating,
	       to_char(m.f_release_date, 'YYYY-MM-DD') AS release_date,
	       m.f_director, m.f_cast_info, m.f_synopsis, m.f_formats, m.f_poster_slug,
	       m.f_is_showing, m.f_trailer_id, mi.f_image_url AS image_url,
	       EXISTS (SELECT 1 FROM t_schedule s WHERE s.f_movie_id = m.f_movie_id) AS has_schedules
	FROM t_movie m
	LEFT JOIN t_movie_image mi ON mi.f_image_id = m.f_image_id`

func loadMovies(db *gorm.DB) ([]movieRow, error) {
	var rows []movieRow
	err := db.Raw(movieSelectSQL + ` ORDER BY m.f_movie_id`).Scan(&rows).Error
	return rows, err
}

func loadMovie(db *gorm.DB, id int64) (*movieRow, error) {
	var rows []movieRow
	if err := db.Raw(movieSelectSQL+` WHERE m.f_movie_id = ?`, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// lockMovie は作品の行を FOR UPDATE でロックする（契約の重なりチェック・削除を作品ごとに直列にする）。
// ロックの順番は常に 作品 → 契約 にする（デッドロック防止）。
func lockMovie(tx *gorm.DB, id int64) (bool, error) {
	var ids []int64
	if err := tx.Raw(`SELECT f_movie_id FROM t_movie WHERE f_movie_id = ? FOR UPDATE`, id).Scan(&ids).Error; err != nil {
		return false, err
	}
	return len(ids) > 0, nil
}

// ── 契約 ─────────────────────────────

type contractRow struct {
	ID         int64   `gorm:"column:f_contract_id"`
	MovieID    int64   `gorm:"column:f_movie_id"`
	MovieTitle string  `gorm:"column:movie_title"`
	DistID     int64   `gorm:"column:f_distributor_id"`
	DistName   string  `gorm:"column:dist_name"`
	Start      string  `gorm:"column:start_date"`
	End        string  `gorm:"column:end_date"`
	Share      float64 `gorm:"column:share"`
	MG         int64   `gorm:"column:f_minimum_guarantee"`
	Status     int     `gorm:"column:f_status"`
	Note       *string `gorm:"column:f_note"`
	CreatedBy  *int64  `gorm:"column:f_created_by"`
	CreatedAt  string  `gorm:"column:created_at"`
}

func (c contractRow) period() period {
	return period{ID: c.ID, Start: c.Start, End: c.End, Status: c.Status}
}

const contractSelectSQL = `
	SELECT c.f_contract_id, c.f_movie_id, m.f_title AS movie_title,
	       c.f_distributor_id, d.f_name AS dist_name,
	       to_char(c.f_start_date, 'YYYY-MM-DD') AS start_date,
	       to_char(c.f_end_date,   'YYYY-MM-DD') AS end_date,
	       CAST(c.f_revenue_share AS DOUBLE PRECISION) AS share,
	       c.f_minimum_guarantee, c.f_status, c.f_note, c.f_created_by,
	       to_char(c.f_created_at, 'YYYY-MM-DD"T"HH24:MI:SS') AS created_at
	FROM t_screening_contract c
	JOIN t_movie       m ON m.f_movie_id       = c.f_movie_id
	JOIN t_distributor d ON d.f_distributor_id = c.f_distributor_id`

// contractFilter は契約一覧の絞り込み（0 / "" / nil は条件なし）。
type contractFilter struct {
	MovieID  int64
	DistID   int64
	ActiveOn string // その日に有効（f_status=0 かつ期間内）
	Status   *int   // 表示上の状態（EffectiveStatus）
	Today    string
}

func loadContracts(db *gorm.DB, f contractFilter) ([]contractRow, error) {
	q := contractSelectSQL + ` WHERE 1 = 1`
	var args []any
	if f.MovieID > 0 {
		q += ` AND c.f_movie_id = ?`
		args = append(args, f.MovieID)
	}
	if f.DistID > 0 {
		q += ` AND c.f_distributor_id = ?`
		args = append(args, f.DistID)
	}
	if f.ActiveOn != "" {
		q += ` AND c.f_status = 0 AND c.f_start_date <= CAST(? AS DATE) AND c.f_end_date >= CAST(? AS DATE)`
		args = append(args, f.ActiveOn, f.ActiveOn)
	}
	if f.Status != nil {
		switch *f.Status {
		case contractActive:
			q += ` AND c.f_status = 0 AND c.f_end_date >= CAST(? AS DATE)`
			args = append(args, f.Today)
		case contractEnded:
			q += ` AND (c.f_status = 1 OR (c.f_status = 0 AND c.f_end_date < CAST(? AS DATE)))`
			args = append(args, f.Today)
		case contractCancelled:
			q += ` AND c.f_status = 2`
		}
	}
	q += ` ORDER BY c.f_start_date, c.f_contract_id`
	var rows []contractRow
	err := db.Raw(q, args...).Scan(&rows).Error
	return rows, err
}

func loadContract(db *gorm.DB, id int64) (*contractRow, error) {
	var rows []contractRow
	if err := db.Raw(contractSelectSQL+` WHERE c.f_contract_id = ?`, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// moviePeriods は作品の契約すべて（重なり判定・公開状態の判定用）。
func moviePeriods(db *gorm.DB, movieID int64) ([]period, error) {
	type row struct {
		ID     int64  `gorm:"column:f_contract_id"`
		Start  string `gorm:"column:start_date"`
		End    string `gorm:"column:end_date"`
		Status int    `gorm:"column:f_status"`
	}
	var rows []row
	if err := db.Raw(`SELECT f_contract_id,
			to_char(f_start_date, 'YYYY-MM-DD') AS start_date,
			to_char(f_end_date,   'YYYY-MM-DD') AS end_date,
			f_status
		FROM t_screening_contract WHERE f_movie_id = ? ORDER BY f_start_date, f_contract_id`, movieID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]period, len(rows))
	for i, r := range rows {
		out[i] = period{ID: r.ID, Start: r.Start, End: r.End, Status: r.Status}
	}
	return out, nil
}

// settledMonths は契約の精算済み（f_status ≧ 1：確定・支払済）の対象月（"YYYY-MM-DD"）。
func settledMonths(db *gorm.DB, contractID int64) ([]string, error) {
	var months []string
	err := db.Raw(`SELECT to_char(f_target_month, 'YYYY-MM-DD') FROM t_settlement
		WHERE f_contract_id = ? AND f_status >= 1 ORDER BY f_target_month`, contractID).Scan(&months).Error
	return months, err
}

// lostShowDates は作品の上映枠のうち、範囲内の上映日（中止 f_status=2 を除く）を1回1件で返す（M06 用）。
func lostShowDates(db *gorm.DB, movieID int64, ranges []dateRange) ([]string, error) {
	var out []string
	for _, r := range ranges {
		if r.empty() {
			continue
		}
		var dates []string
		if err := db.Raw(`SELECT to_char(f_show_date, 'YYYY-MM-DD') FROM t_schedule
			WHERE f_movie_id = ? AND f_status <> 2
			  AND f_show_date >= CAST(? AS DATE) AND f_show_date <= CAST(? AS DATE)
			ORDER BY f_show_date, f_start_time`, movieID, r.From, r.To).Scan(&dates).Error; err != nil {
			return nil, err
		}
		out = append(out, dates...)
	}
	return out, nil
}

// ── 公開状態（f_is_showing）の更新 ─────────────────────────────

// syncShowingSQL は契約から f_is_showing を判定し、変わる行だけ更新する（02 B）。
// 契約が1件も無い作品は 02 B のとおり「終映」= 0 にする。
// 既存の作品は schema.sql／note/migration_20261215_admin.sql のシード契約で現在の上映状態を保っている（2026-12-15）。
const syncShowingSQL = `
	UPDATE t_movie m
	SET f_is_showing = s.v
	FROM (
		SELECT mv.f_movie_id,
		       COALESCE(MAX(CASE WHEN c.f_status = 0
		                          AND c.f_start_date <= CAST(? AS DATE)
		                          AND c.f_end_date   >= CAST(? AS DATE) THEN 1 ELSE 0 END), 0) AS v
		FROM t_movie mv
		LEFT JOIN t_screening_contract c ON c.f_movie_id = mv.f_movie_id
		GROUP BY mv.f_movie_id
	) s
	WHERE s.f_movie_id = m.f_movie_id
	  AND m.f_is_showing <> s.v`

// syncAllShowing は全作品の f_is_showing を今日の日付で更新する（一覧の参照時）。
// 同時に複数の一覧表示が来たときに行ロックの取り合いにならないよう、advisory lock が取れたときだけ行う。
func syncAllShowing(db *gorm.DB, today string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var got bool
		if err := tx.Raw(`SELECT pg_try_advisory_xact_lock(?)`, syncLockKey).Scan(&got).Error; err != nil {
			return err
		}
		if !got {
			return nil
		}
		return tx.Exec(syncShowingSQL, today, today).Error
	})
}

// syncLockKey は f_is_showing 一括更新用の advisory lock のキー（他の機能と被らない任意の値）。
const syncLockKey int64 = 0x48414c4d4f56 // "HALMOV"

// syncMovieShowing は1作品の f_is_showing を更新する（契約の登録・更新時。作品の行はロック済み）。
func syncMovieShowing(tx *gorm.DB, movieID int64, today string) error {
	return tx.Exec(syncShowingSQL+` AND m.f_movie_id = ?`, today, today, movieID).Error
}
