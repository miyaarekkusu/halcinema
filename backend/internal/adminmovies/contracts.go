package adminmovies

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// MovieStateView は契約の登録・更新後の作品の公開状態（f_is_showing は更新済みの値）。
type MovieStateView struct {
	ID          int64  `json:"id"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	IsShowing   int    `json:"is_showing"`
}

// movieState は作品の契約から公開状態を判定し、f_is_showing を更新して返す（作品の行はロック済み）。
func movieState(tx *gorm.DB, movieID int64, today string) (MovieStateView, error) {
	if err := syncMovieShowing(tx, movieID, today); err != nil {
		return MovieStateView{}, err
	}
	periods, err := moviePeriods(tx, movieID)
	if err != nil {
		return MovieStateView{}, err
	}
	var flag []int
	if err := tx.Raw(`SELECT f_is_showing FROM t_movie WHERE f_movie_id = ?`, movieID).Scan(&flag).Error; err != nil {
		return MovieStateView{}, err
	}
	state := PublicState(periods, today)
	v := MovieStateView{ID: movieID, Status: state, StatusLabel: stateLabels[state]}
	if len(flag) > 0 {
		v.IsShowing = flag[0]
	}
	return v, nil
}

// overlapError は M05（409）。重なった契約の期間を conflict で返す。
func overlapError(c period) error {
	return newAPIError(http.StatusConflict, "contract period overlaps", map[string]any{
		"code":     "M05",
		"message":  overlapMessage(c),
		"conflict": map[string]any{"id": c.ID, "start": c.Start, "end": c.End},
	})
}

// checkDistributor は配給会社が存在し有効か確かめる（無効な会社は契約登録の候補に出さない：03 G03-2）。
func checkDistributor(tx *gorm.DB, id int64) error {
	var active []int
	if err := tx.Raw(`SELECT f_is_active FROM t_distributor WHERE f_distributor_id = ?`, id).Scan(&active).Error; err != nil {
		return err
	}
	if len(active) == 0 {
		return badField("dist_id", "distributor not found")
	}
	if active[0] != 1 {
		return newAPIError(http.StatusConflict, "distributor is inactive", map[string]any{"field": "dist_id"})
	}
	return nil
}

// ListContracts は GET /api/admin/contracts。
//
//	?movie_id= ?dist_id= ：作品・配給会社で絞る
//	?active_on=YYYY-MM-DD：その日に有効（f_status=0 かつ期間内）な契約だけ
//	?status=0|1|2        ：表示上の状態（有効でも終了日を過ぎたものは 1:終了）
func (h *Handler) ListContracts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := contractFilter{Today: h.today()}
	if v := q.Get("movie_id"); v != "" {
		id, ok := parseID(v)
		if !ok {
			replyError(w, http.StatusBadRequest, "invalid movie_id")
			return
		}
		f.MovieID = id
	}
	if v := q.Get("dist_id"); v != "" {
		id, ok := parseID(v)
		if !ok {
			replyError(w, http.StatusBadRequest, "invalid dist_id")
			return
		}
		f.DistID = id
	}
	if v := strings.TrimSpace(q.Get("active_on")); v != "" {
		if !validDate(v) {
			replyError(w, http.StatusBadRequest, "invalid active_on")
			return
		}
		f.ActiveOn = v
	}
	if v := q.Get("status"); v != "" {
		s, err := strconv.Atoi(v)
		if err != nil || s < contractActive || s > contractCancelled {
			replyError(w, http.StatusBadRequest, "invalid status")
			return
		}
		f.Status = &s
	}
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	rows, err := loadContracts(h.db.WithContext(ctx), f)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	out := make([]ContractView, len(rows))
	for i, c := range rows {
		out[i] = contractView(c, f.Today)
	}
	reply(w, http.StatusOK, map[string]any{"today": f.Today, "contracts": out})
}

// CreateContract は POST /api/admin/contracts。
// 同じ作品で期間が重なる有効な契約があれば 409（M05）。登録後に作品の f_is_showing を更新する。
func (h *Handler) CreateContract(w http.ResponseWriter, r *http.Request) {
	var in contractCreateInput
	if err := decodeJSON(w, r, maxSmallBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	vals, fe := validateContractCreate(in)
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

	var view ContractView
	var state MovieStateView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 作品をロックして、同じ作品の契約の登録・変更を直列にする（重なりチェックの競合防止）
		found, err := lockMovie(tx, vals.MovieID)
		if err != nil {
			return err
		}
		if !found {
			return badField("movie_id", "movie not found")
		}
		if err := checkDistributor(tx, vals.DistID); err != nil {
			return err
		}
		existing, err := moviePeriods(tx, vals.MovieID)
		if err != nil {
			return err
		}
		if dup, ok := FindOverlap(existing, vals.Start, vals.End, 0); ok {
			return overlapError(dup)
		}
		var ids []int64
		if err := tx.Raw(`INSERT INTO t_screening_contract
				(f_movie_id, f_distributor_id, f_start_date, f_end_date, f_revenue_share,
				 f_minimum_guarantee, f_status, f_note, f_created_by)
			VALUES (?, ?, CAST(? AS DATE), CAST(? AS DATE), CAST(? AS NUMERIC(5,2)), ?, 0, ?, ?)
			RETURNING f_contract_id`,
			vals.MovieID, vals.DistID, vals.Start, vals.End, vals.Share, vals.MG, vals.Note, adminID).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return gorm.ErrRecordNotFound
		}
		id := ids[0]
		if err := adminauth.WriteLog(tx, adminID, "contract.create", "contract:"+itoa64(id), map[string]any{
			"movie_id": vals.MovieID, "dist_id": vals.DistID, "start": vals.Start, "end": vals.End,
			"share": vals.Share, "mg": vals.MG, "note": vals.Note,
		}); err != nil {
			return err
		}
		if state, err = movieState(tx, vals.MovieID, today); err != nil {
			return err
		}
		c, err := loadContract(tx, id)
		if err != nil {
			return err
		}
		if c == nil {
			return gorm.ErrRecordNotFound
		}
		view = contractView(*c, today)
		return nil
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]any{"contract": view, "movie": state, "message": "保存しました"})
}

// UpdateContract は PATCH /api/admin/contracts/{id}（延長・短縮・打ち切り・開始前の契約の編集）。
//
//   - 期間を変えたときは同じ作品の他の有効契約との重なりを再チェック（409・M05）
//   - 精算済み（t_SETTLEMENT.f_status ≧ 1）の月にかかる変更は 409（03 G03-3）
//   - 短縮・打ち切りで今日以降の上映枠が契約期間外になる場合は warning（M06）を返す。上映枠は消さない
//   - ?dry_run=1 なら保存せず、結果と warning だけ返す（延長モーダルで入力中に警告を出す用）
func (h *Handler) UpdateContract(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	dryRun := boolQuery(r, "dry_run")
	var in contractPatchInput
	if err := decodeJSON(w, r, maxSmallBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	patch, fe := validateContractPatch(in)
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

	var view ContractView
	var state MovieStateView
	var warning *lostWarning
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// ロックの順番は 作品 → 契約（作品の削除とデッドロックしないため）。f_movie_id は変わらない。
		var movieIDs []int64
		if err := tx.Raw(`SELECT f_movie_id FROM t_screening_contract WHERE f_contract_id = ?`, id).Scan(&movieIDs).Error; err != nil {
			return err
		}
		if len(movieIDs) == 0 {
			return newAPIError(http.StatusNotFound, "contract not found", nil)
		}
		movieID := movieIDs[0]
		if _, err := lockMovie(tx, movieID); err != nil {
			return err
		}
		var locked []int64
		if err := tx.Raw(`SELECT f_contract_id FROM t_screening_contract WHERE f_contract_id = ? FOR UPDATE`, id).Scan(&locked).Error; err != nil {
			return err
		}
		cur, err := loadContract(tx, id)
		if err != nil {
			return err
		}
		if len(locked) == 0 || cur == nil {
			return newAPIError(http.StatusNotFound, "contract not found", nil)
		}
		before := cur.period()

		after, conflict, fe := applyContractPatch(before, patch, today)
		if fe != nil {
			return fe
		}
		if conflict != "" {
			return newAPIError(http.StatusConflict, conflict, map[string]any{"status": before.Status})
		}

		// 期間が変わるなら他の有効契約との重なり（M05）
		if after.Status == contractActive && (after.Start != before.Start || after.End != before.End) {
			existing, err := moviePeriods(tx, movieID)
			if err != nil {
				return err
			}
			if dup, ok := FindOverlap(existing, after.Start, after.End, id); ok {
				return overlapError(dup)
			}
		}

		// 精算済みの月にかかる変更は不可
		if patch.Schedule || patch.financial() {
			months, err := settledMonths(tx, id)
			if err != nil {
				return err
			}
			if m, ok := SettledConflict(months, ChangedRanges(before, after, today, patch.financial())); ok {
				return newAPIError(http.StatusConflict, "settled month", map[string]any{
					"month":   m,
					"message": "精算済みの月（" + m + "）にかかる変更はできません",
				})
			}
		}

		if patch.DistID != nil && *patch.DistID != cur.DistID {
			if err := checkDistributor(tx, *patch.DistID); err != nil {
				return err
			}
		}

		// M06：今日以降で契約期間外になる上映枠
		if patch.Schedule {
			dates, err := lostShowDates(tx, movieID, LostRanges(before, after, today))
			if err != nil {
				return err
			}
			warning = buildLostWarning(dates)
		}

		set := map[string]any{}
		logBefore := map[string]any{}
		logAfter := map[string]any{}
		if after.Start != before.Start {
			set["f_start_date"] = gorm.Expr("CAST(? AS DATE)", after.Start)
			logBefore["start"], logAfter["start"] = before.Start, after.Start
		}
		if after.End != before.End {
			set["f_end_date"] = gorm.Expr("CAST(? AS DATE)", after.End)
			logBefore["end"], logAfter["end"] = before.End, after.End
		}
		if after.Status != before.Status {
			set["f_status"] = after.Status
			logBefore["status"], logAfter["status"] = before.Status, after.Status
		}
		if patch.Share != nil && *patch.Share != cur.Share {
			set["f_revenue_share"] = gorm.Expr("CAST(? AS NUMERIC(5,2))", *patch.Share)
			logBefore["share"], logAfter["share"] = cur.Share, *patch.Share
		}
		if patch.MG != nil && *patch.MG != cur.MG {
			set["f_minimum_guarantee"] = *patch.MG
			logBefore["mg"], logAfter["mg"] = cur.MG, *patch.MG
		}
		if patch.DistID != nil && *patch.DistID != cur.DistID {
			set["f_distributor_id"] = *patch.DistID
			logBefore["dist_id"], logAfter["dist_id"] = cur.DistID, *patch.DistID
		}
		if patch.NoteSet && str(patch.Note) != str(cur.Note) {
			set["f_note"] = patch.Note
			logBefore["note"], logAfter["note"] = cur.Note, patch.Note
		}

		if len(set) > 0 {
			if err := tx.Table("t_screening_contract").Where("f_contract_id = ?", id).Updates(set).Error; err != nil {
				return err
			}
			action := "contract.update"
			if after.Status == contractCancelled && before.Status != contractCancelled {
				action = "contract.cancel"
			}
			detail := map[string]any{"movie_id": movieID, "before": logBefore, "after": logAfter}
			if warning != nil {
				detail["warning"] = warning
			}
			if err := adminauth.WriteLog(tx, adminID, action, "contract:"+itoa64(id), detail); err != nil {
				return err
			}
		}
		if state, err = movieState(tx, movieID, today); err != nil {
			return err
		}
		c, err := loadContract(tx, id)
		if err != nil {
			return err
		}
		if c == nil {
			return gorm.ErrRecordNotFound
		}
		view = contractView(*c, today)
		if dryRun {
			return errDryRun
		}
		return nil
	})
	if err != nil && !(dryRun && errors.Is(err, errDryRun)) {
		replyTxError(w, err)
		return
	}
	body := map[string]any{"contract": view, "movie": state, "warning": warning, "dry_run": dryRun}
	if !dryRun {
		body["message"] = "保存しました"
	}
	reply(w, http.StatusOK, body)
}
