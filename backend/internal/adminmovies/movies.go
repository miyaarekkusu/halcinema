package adminmovies

import (
	"context"
	"net/http"
	"strings"

	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// ContractView は契約の応答（キー名はモック data/admin/seed.json の contracts に合わせる）。
type ContractView struct {
	ID              int64   `json:"id"`
	MovieID         int64   `json:"movie_id"`
	MovieTitle      string  `json:"movie_title"`
	DistID          int64   `json:"dist_id"`
	DistName        string  `json:"dist_name"`
	Start           string  `json:"start"`
	End             string  `json:"end"`
	Share           float64 `json:"share"`            // 歩合率（%）
	MG              int64   `json:"mg"`               // 最低保証額（円）
	Status          int     `json:"status"`           // DB の f_status（0:有効 / 1:終了 / 2:打ち切り）
	EffectiveStatus int     `json:"effective_status"` // 表示用（有効でも終了日を過ぎていれば 1）
	DaysLeft        *int    `json:"days_left"`        // 期間中：今日から終了日までの日数
	DaysUntilStart  *int    `json:"days_until_start"` // 開始前：今日から開始日までの日数
	Note            string  `json:"note"`
	CreatedAt       string  `json:"created_at"`
}

func contractView(c contractRow, today string) ContractView {
	v := ContractView{
		ID: c.ID, MovieID: c.MovieID, MovieTitle: c.MovieTitle,
		DistID: c.DistID, DistName: c.DistName,
		Start: c.Start, End: c.End, Share: c.Share, MG: c.MG,
		Status: c.Status, EffectiveStatus: EffectiveStatus(c.period(), today),
		CreatedAt: c.CreatedAt,
	}
	if c.Note != nil {
		v.Note = *c.Note
	}
	if v.EffectiveStatus == contractActive {
		if c.Start <= today {
			n := daysBetween(today, c.End)
			v.DaysLeft = &n
		} else {
			n := daysBetween(today, c.Start)
			v.DaysUntilStart = &n
		}
	}
	return v
}

// MovieView は作品の応答（キー名はモックの movies に合わせ、公開状態・代表の契約を足したもの）。
type MovieView struct {
	ID           int64         `json:"id"`
	Title        string        `json:"title"`
	TitleEn      string        `json:"title_en"`
	Genre        string        `json:"genre"`
	Duration     *int          `json:"duration"`
	Rating       string        `json:"rating"`
	ReleaseDate  string        `json:"release_date"`
	Director     string        `json:"director"`
	CastInfo     string        `json:"cast_info"`
	Synopsis     string        `json:"synopsis"`
	Formats      []string      `json:"formats"`
	Poster       *string       `json:"poster"`    // f_poster_slug
	ImageURL     *string       `json:"image_url"` // t_MOVIE_IMAGE のメイン画像
	TrailerID    string        `json:"trailer_id"`
	IsShowing    int           `json:"is_showing"`   // t_MOVIE.f_is_showing（利用者側が使う値）
	Status       string        `json:"status"`       // showing / upcoming / ended（契約から自動判定）
	StatusLabel  string        `json:"status_label"` // 上映中 / 公開予定 / 終映
	HasContract  bool          `json:"has_contract"`
	HasSchedules bool          `json:"has_schedules"` // 上映枠がある（削除できない）
	Contract     *ContractView `json:"contract"`      // 代表の契約（?showable_on= のときはその日を含む契約）
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// movieView は作品と、その作品の契約から応答を作る。showableOn が空でなければ、その日を含む契約を contract に入れる。
func movieView(m movieRow, contracts []contractRow, today, showableOn string) MovieView {
	periods := make([]period, len(contracts))
	byID := map[int64]contractRow{}
	for i, c := range contracts {
		periods[i] = c.period()
		byID[c.ID] = c
	}
	state := PublicState(periods, today)
	v := MovieView{
		ID: m.ID, Title: m.Title, TitleEn: str(m.TitleEn), Genre: m.Genre, Duration: m.Duration,
		Rating: m.Rating, ReleaseDate: m.ReleaseDate, Director: str(m.Director),
		CastInfo: str(m.CastInfo), Synopsis: str(m.Synopsis), Formats: splitFormats(m.Formats),
		Poster: m.PosterSlug, ImageURL: m.ImageURL, TrailerID: str(m.TrailerID),
		IsShowing: m.IsShowing, Status: state, StatusLabel: stateLabels[state],
		HasContract: len(contracts) > 0, HasSchedules: m.HasSchedules,
	}
	var pick period
	var ok bool
	if showableOn != "" {
		pick, ok = ShowableContract(periods, showableOn)
	} else {
		pick, ok = PrimaryContract(periods, today)
	}
	if ok {
		cv := contractView(byID[pick.ID], today)
		if showableOn != "" {
			// 枠割り当て（G04）の「契約残り日数」は表示日から数える
			n := daysBetween(showableOn, pick.End)
			cv.DaysLeft = &n
		}
		v.Contract = &cv
	}
	return v
}

// buildMovieList は作品一覧を作る。showableOn があれば、その日を含む有効な契約がある作品だけにする（G04）。
// status（showing / upcoming / ended）があれば公開状態で絞る。
func buildMovieList(movies []movieRow, contracts []contractRow, today, showableOn, status string) []MovieView {
	byMovie := map[int64][]contractRow{}
	for _, c := range contracts {
		byMovie[c.MovieID] = append(byMovie[c.MovieID], c)
	}
	out := []MovieView{}
	for _, m := range movies {
		v := movieView(m, byMovie[m.ID], today, showableOn)
		if showableOn != "" && v.Contract == nil {
			continue
		}
		if status != "" && v.Status != status {
			continue
		}
		out = append(out, v)
	}
	return out
}

// ListMovies は GET /api/admin/movies。
//
//	?showable_on=YYYY-MM-DD ：その日が有効な契約（f_status=0）の期間内の作品だけ（G04 枠割り当ての候補）
//	?status=showing|upcoming|ended ：公開状態で絞る
//
// 参照のたびに契約から f_is_showing を更新する（02 B「日付が変わったとき（API 参照時に判定）」）。
func (h *Handler) ListMovies(w http.ResponseWriter, r *http.Request) {
	showableOn := strings.TrimSpace(r.URL.Query().Get("showable_on"))
	if showableOn != "" && !validDate(showableOn) {
		replyError(w, http.StatusBadRequest, "invalid showable_on")
		return
	}
	status := r.URL.Query().Get("status")
	if status != "" && stateLabels[status] == "" {
		replyError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	db := h.db.WithContext(ctx)
	today := h.today()

	if err := syncAllShowing(db, today); err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	movies, err := loadMovies(db)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	contracts, err := loadContracts(db, contractFilter{})
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	body := map[string]any{
		"today":  today,
		"movies": buildMovieList(movies, contracts, today, showableOn, status),
	}
	if showableOn != "" {
		body["showable_on"] = showableOn
	}
	reply(w, http.StatusOK, body)
}

// loadMovieView は1作品の応答を作る（登録・更新の後）。
func loadMovieView(db *gorm.DB, id int64, today string) (*MovieView, error) {
	m, err := loadMovie(db, id)
	if err != nil || m == nil {
		return nil, err
	}
	contracts, err := loadContracts(db, contractFilter{MovieID: id})
	if err != nil {
		return nil, err
	}
	v := movieView(*m, contracts, today, "")
	return &v, nil
}

// CreateMovie は POST /api/admin/movies。上映時間（duration）は必須（01 4-1：枠割り当てに使う）。
// 契約が無いうちは利用者側に出さないため f_is_showing = 0 で登録する（契約の登録で自動更新される）。
func (h *Handler) CreateMovie(w http.ResponseWriter, r *http.Request) {
	var in movieInput
	if err := decodeJSON(w, r, maxMovieBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	cols, fe := movieColumns(in, true)
	if fe != nil {
		replyFieldError(w, fe)
		return
	}
	adminID, ok := principalID(r)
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
	today := h.today()

	cols["f_is_showing"] = 0
	var view *MovieView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var ids []int64
		if err := tx.Raw(`INSERT INTO t_movie
				(f_title, f_title_en, f_genre, f_duration, f_rating, f_release_date,
				 f_director, f_cast_info, f_synopsis, f_formats, f_poster_slug, f_is_showing, f_trailer_id)
			VALUES (?, ?, ?, ?, ?, CAST(? AS DATE), ?, ?, ?, ?, ?, ?, ?)
			RETURNING f_movie_id`,
			cols["f_title"], cols["f_title_en"], cols["f_genre"], cols["f_duration"], cols["f_rating"], cols["f_release_date"],
			cols["f_director"], cols["f_cast_info"], cols["f_synopsis"], cols["f_formats"], cols["f_poster_slug"],
			cols["f_is_showing"], cols["f_trailer_id"]).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return gorm.ErrRecordNotFound
		}
		id := ids[0]
		if err := adminauth.WriteLog(tx, adminID, "movie.create", "movie:"+itoa64(id), logColumns(cols)); err != nil {
			return err
		}
		var err error
		view, err = loadMovieView(tx, id, today)
		return err
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]any{"movie": view, "message": "保存しました"})
}

// UpdateMovie は PATCH /api/admin/movies/{id}。送られた項目だけ変える。公開状態は契約から決まるので変えられない。
func (h *Handler) UpdateMovie(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in movieInput
	if err := decodeJSON(w, r, maxMovieBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	cols, fe := movieColumns(in, false)
	if fe != nil {
		replyFieldError(w, fe)
		return
	}
	adminID, ok := principalID(r)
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
	today := h.today()

	var view *MovieView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		found, err := lockMovie(tx, id)
		if err != nil {
			return err
		}
		if !found {
			return newAPIError(http.StatusNotFound, "movie not found", nil)
		}
		before, err := loadMovie(tx, id)
		if err != nil {
			return err
		}
		set := map[string]any{}
		for k, v := range cols {
			set[k] = v
		}
		// 日付は文字列のまま渡すと型推論に任せることになるので CAST する
		if d, ok := set["f_release_date"]; ok {
			set["f_release_date"] = gorm.Expr("CAST(? AS DATE)", d)
		}
		if err := tx.Table("t_movie").Where("f_movie_id = ?", id).Updates(set).Error; err != nil {
			return err
		}
		if err := adminauth.WriteLog(tx, adminID, "movie.update", "movie:"+itoa64(id), map[string]any{
			"before": movieLogBefore(before, cols),
			"after":  logColumns(cols),
		}); err != nil {
			return err
		}
		view, err = loadMovieView(tx, id, today)
		return err
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"movie": view, "message": "保存しました"})
}

// DeleteMovie は DELETE /api/admin/movies/{id}。
//
// t_MOVIE に論理削除（非表示）用の列が無いため、上映枠（＝予約・上映実績につながる）がある作品は削除せず 409 を返す。
// 上映枠が無ければ、精算の無い契約と画像（ON DELETE CASCADE）ごと物理削除する。精算がある契約があれば 409。
func (h *Handler) DeleteMovie(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	adminID, ok := principalID(r)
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

	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		found, err := lockMovie(tx, id)
		if err != nil {
			return err
		}
		if !found {
			return newAPIError(http.StatusNotFound, "movie not found", nil)
		}
		m, err := loadMovie(tx, id)
		if err != nil {
			return err
		}
		var schedules int64
		if err := tx.Table("t_schedule").Where("f_movie_id = ?", id).Count(&schedules).Error; err != nil {
			return err
		}
		if schedules > 0 {
			return newAPIError(http.StatusConflict, "movie has schedules", map[string]any{
				"reason":         "has_schedules",
				"schedule_count": schedules,
				"message":        "上映枠がある作品は削除できません",
			})
		}
		var contractIDs []int64
		if err := tx.Raw(`SELECT f_contract_id FROM t_screening_contract WHERE f_movie_id = ?
			ORDER BY f_contract_id FOR UPDATE`, id).Scan(&contractIDs).Error; err != nil {
			return err
		}
		if len(contractIDs) > 0 {
			var settlements int64
			if err := tx.Table("t_settlement").Where("f_contract_id IN ?", contractIDs).Count(&settlements).Error; err != nil {
				return err
			}
			if settlements > 0 {
				return newAPIError(http.StatusConflict, "movie has settlements", map[string]any{
					"reason":  "has_settlements",
					"message": "精算データがある作品は削除できません",
				})
			}
			if err := tx.Exec(`DELETE FROM t_screening_contract WHERE f_contract_id IN ?`, contractIDs).Error; err != nil {
				return err
			}
		}
		// t_MOVIE.f_image_id → t_MOVIE_IMAGE の参照を外してから削除（画像は ON DELETE CASCADE で消える）
		if err := tx.Exec(`UPDATE t_movie SET f_image_id = NULL WHERE f_movie_id = ?`, id).Error; err != nil {
			return err
		}
		if err := tx.Exec(`DELETE FROM t_movie WHERE f_movie_id = ?`, id).Error; err != nil {
			return err
		}
		return adminauth.WriteLog(tx, adminID, "movie.delete", "movie:"+itoa64(id), map[string]any{
			"title":                m.Title,
			"deleted_contract_ids": contractIDs,
		})
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// logColumns は操作ログ用に列名 → 値 を JSON にしやすい形にする（あらすじは長いので文字数だけ）。
func logColumns(cols map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cols {
		if k == "f_synopsis" {
			if s, ok := v.(string); ok {
				out[k] = map[string]int{"length": len([]rune(s))}
				continue
			}
		}
		out[k] = v
	}
	return out
}

// movieLogBefore は変更する列の変更前の値（操作ログ用）。
func movieLogBefore(m *movieRow, cols map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	all := map[string]any{
		"f_title": m.Title, "f_title_en": m.TitleEn, "f_genre": m.Genre, "f_duration": m.Duration,
		"f_rating": m.Rating, "f_release_date": m.ReleaseDate, "f_director": m.Director,
		"f_cast_info": m.CastInfo, "f_formats": m.Formats, "f_poster_slug": m.PosterSlug,
		"f_trailer_id": m.TrailerID,
	}
	if m.Synopsis != nil {
		all["f_synopsis"] = *m.Synopsis
	} else {
		all["f_synopsis"] = nil
	}
	out := map[string]any{}
	for k := range cols {
		out[k] = all[k]
	}
	return logColumns(out)
}
