package adminmovies

import (
	"context"
	"net/http"

	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"gorm.io/gorm"
)

// DistributorView は配給会社の応答（キー名はモックの distributors に合わせる）。
type DistributorView struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Contact         string `json:"contact"`
	Phone           string `json:"phone"`
	Email           string `json:"email"`
	Active          bool   `json:"active"`
	ActiveContracts int    `json:"active_contracts"` // 契約中の作品数（有効かつ終了日が今日以降の契約の作品数）
	CreatedAt       string `json:"created_at"`
}

type distributorRow struct {
	ID              int64   `gorm:"column:f_distributor_id"`
	Name            string  `gorm:"column:f_name"`
	Contact         *string `gorm:"column:f_contact_name"`
	Email           *string `gorm:"column:f_email"`
	Phone           *string `gorm:"column:f_phone"`
	IsActive        int     `gorm:"column:f_is_active"`
	ActiveContracts int     `gorm:"column:active_contracts"`
	CreatedAt       string  `gorm:"column:created_at"`
}

func (d distributorRow) view() DistributorView {
	return DistributorView{
		ID: d.ID, Name: d.Name, Contact: str(d.Contact), Phone: str(d.Phone), Email: str(d.Email),
		Active: d.IsActive == 1, ActiveContracts: d.ActiveContracts, CreatedAt: d.CreatedAt,
	}
}

const distributorSelectSQL = `
	SELECT d.f_distributor_id, d.f_name, d.f_contact_name, d.f_email, d.f_phone, d.f_is_active,
	       (SELECT COUNT(DISTINCT c.f_movie_id) FROM t_screening_contract c
	         WHERE c.f_distributor_id = d.f_distributor_id
	           AND c.f_status = 0 AND c.f_end_date >= CAST(? AS DATE)) AS active_contracts,
	       to_char(d.f_created_at, 'YYYY-MM-DD"T"HH24:MI:SS') AS created_at
	FROM t_distributor d`

func loadDistributor(db *gorm.DB, id int64, today string) (*distributorRow, error) {
	var rows []distributorRow
	if err := db.Raw(distributorSelectSQL+` WHERE d.f_distributor_id = ?`, today, id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &rows[0], nil
}

// ListDistributors は GET /api/admin/distributors（?active=1 で有効な会社だけ＝契約登録の候補）。
func (h *Handler) ListDistributors(w http.ResponseWriter, r *http.Request) {
	activeOnly := boolQuery(r, "active")
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	q := distributorSelectSQL
	if activeOnly {
		q += ` WHERE d.f_is_active = 1`
	}
	var rows []distributorRow
	if err := h.db.WithContext(ctx).Raw(q+` ORDER BY d.f_distributor_id`, h.today()).Scan(&rows).Error; err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	out := make([]DistributorView, len(rows))
	for i, d := range rows {
		out[i] = d.view()
	}
	reply(w, http.StatusOK, map[string]any{"distributors": out})
}

// lockDistributors は社名の重複チェックと登録・更新を直列にする（t_DISTRIBUTOR に UNIQUE 制約が無いため）。
// SHARE ROW EXCLUSIVE は同じモード同士・書き込みと衝突し、読み取り（SELECT）とは衝突しない。
func lockDistributors(tx *gorm.DB) error {
	return tx.Exec(`LOCK TABLE t_distributor IN SHARE ROW EXCLUSIVE MODE`).Error
}

// nameTaken は同じ社名（前後の空白を除いて完全一致）の別の会社があるか。
func nameTaken(tx *gorm.DB, name string, exceptID int64) (bool, error) {
	var n int64
	err := tx.Table("t_distributor").Where("f_name = ? AND f_distributor_id <> ?", name, exceptID).Count(&n).Error
	return n > 0, err
}

var errNameTaken = newAPIError(http.StatusConflict, "distributor name already exists",
	map[string]any{"field": "name", "message": "同じ社名がすでに登録されています"})

// CreateDistributor は POST /api/admin/distributors。社名は必須・重複不可（03 G03-2）。
func (h *Handler) CreateDistributor(w http.ResponseWriter, r *http.Request) {
	var in distributorInput
	if err := decodeJSON(w, r, maxSmallBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	cols, fe := distributorColumns(in, true)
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

	var view DistributorView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDistributors(tx); err != nil {
			return err
		}
		taken, err := nameTaken(tx, cols["f_name"].(string), 0)
		if err != nil {
			return err
		}
		if taken {
			return errNameTaken
		}
		var ids []int64
		if err := tx.Raw(`INSERT INTO t_distributor (f_name, f_contact_name, f_email, f_phone, f_is_active)
			VALUES (?, ?, ?, ?, ?) RETURNING f_distributor_id`,
			cols["f_name"], cols["f_contact_name"], cols["f_email"], cols["f_phone"], cols["f_is_active"]).Scan(&ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return gorm.ErrRecordNotFound
		}
		if err := adminauth.WriteLog(tx, adminID, "distributor.create", "distributor:"+itoa64(ids[0]), cols); err != nil {
			return err
		}
		d, err := loadDistributor(tx, ids[0], today)
		if err != nil {
			return err
		}
		if d == nil {
			return gorm.ErrRecordNotFound
		}
		view = d.view()
		return nil
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]any{"distributor": view, "message": "保存しました"})
}

// UpdateDistributor は PATCH /api/admin/distributors/{id}。無効にすると契約登録の候補に出なくなる（既存の契約はそのまま）。
func (h *Handler) UpdateDistributor(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in distributorInput
	if err := decodeJSON(w, r, maxSmallBodyBytes, &in); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	cols, fe := distributorColumns(in, false)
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

	var view DistributorView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockDistributors(tx); err != nil {
			return err
		}
		before, err := loadDistributor(tx, id, today)
		if err != nil {
			return err
		}
		if before == nil {
			return newAPIError(http.StatusNotFound, "distributor not found", nil)
		}
		if name, ok := cols["f_name"].(string); ok {
			taken, err := nameTaken(tx, name, id)
			if err != nil {
				return err
			}
			if taken {
				return errNameTaken
			}
		}
		if err := tx.Table("t_distributor").Where("f_distributor_id = ?", id).Updates(cols).Error; err != nil {
			return err
		}
		if err := adminauth.WriteLog(tx, adminID, "distributor.update", "distributor:"+itoa64(id), map[string]any{
			"before": before.view(),
			"after":  cols,
		}); err != nil {
			return err
		}
		after, err := loadDistributor(tx, id, today)
		if err != nil {
			return err
		}
		if after == nil {
			return gorm.ErrRecordNotFound
		}
		view = after.view()
		return nil
	})
	if err != nil {
		replyTxError(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"distributor": view, "message": "保存しました"})
}
