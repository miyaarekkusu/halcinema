package adminusers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/miyaarekkusu/halcinema/backend/internal/adminauth"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// bcryptCost はパスワードハッシュのコスト。
// schema.sql の初期管理者と adminauth のダミーハッシュ（ID 不明時の照合）が 10 のため、
// ログイン応答時間をそろえる目的で同じ 10（bcrypt.DefaultCost）にする。
const bcryptCost = bcrypt.DefaultCost

// createLockKey は管理者追加を直列にするアドバイザリロックのキー（任意の固定値）。
// uq_admin_code は大文字小文字を区別するため、「Admin」と「admin」の同時追加をこれで防ぐ。
const createLockKey int64 = 0x48414c41444d // "HALADM"

// AdminView は一覧・追加・変更の応答の1件。パスワード（ハッシュ）は含めない。
// 日時は DB の TIMESTAMP（タイムゾーンなし）をそのままの壁時計で返す（"YYYY-MM-DDTHH:MM:SS"）。
type AdminView struct {
	ID          int64   `json:"id"`
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	Role        string  `json:"role"`
	IsActive    bool    `json:"is_active"`
	Active      bool    `json:"active"` // モック（admin/settings.js・seed.json）の項目名。is_active と同じ値
	LastLoginAt *string `json:"last_login_at"`
	CreatedAt   string  `json:"created_at"`
}

// adminRow は t_admin を読むときの行（f_password は SELECT しない）。
type adminRow struct {
	ID          int64   `gorm:"column:f_admin_id"`
	Code        string  `gorm:"column:f_admin_code"`
	Name        string  `gorm:"column:f_admin_name"`
	Role        string  `gorm:"column:f_role"`
	IsActive    int16   `gorm:"column:f_is_active"`
	LastLoginAt *string `gorm:"column:last_login_at"`
	CreatedAt   string  `gorm:"column:created_at"`
}

func (r adminRow) view() AdminView {
	active := r.IsActive == 1
	return AdminView{
		ID: r.ID, Code: r.Code, Name: r.Name, Role: r.Role,
		IsActive: active, Active: active,
		LastLoginAt: r.LastLoginAt, CreatedAt: r.CreatedAt,
	}
}

func (r adminRow) state() adminState { return adminState{Role: r.Role, Active: r.IsActive == 1} }

// selectViewSQL は一覧・1件取得の SELECT（ドライバのタイムゾーン解釈に左右されないよう日時は文字列で読む）。
const selectViewSQL = `
SELECT f_admin_id, f_admin_code, f_admin_name, f_role, f_is_active,
       to_char(f_last_login_at, 'YYYY-MM-DD"T"HH24:MI:SS') AS last_login_at,
       to_char(f_created_at,    'YYYY-MM-DD"T"HH24:MI:SS') AS created_at
  FROM t_admin`

func loadView(tx *gorm.DB, id int64) (AdminView, error) {
	var rows []adminRow
	if err := tx.Raw(selectViewSQL+` WHERE f_admin_id = ?`, id).Scan(&rows).Error; err != nil {
		return AdminView{}, err
	}
	if len(rows) == 0 {
		return AdminView{}, errors.New("admin not found after write")
	}
	return rows[0].view(), nil
}

func activeInt(b bool) int16 {
	if b {
		return 1
	}
	return 0
}

func target(id int64) string { return "admin:" + strconv.FormatInt(id, 10) }

// isUniqueViolation は一意制約違反（uq_admin_code）かどうか。
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// List は GET /api/admin/admins。応答 {"admins": [AdminView...]}（ID 順）。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	if h.db == nil {
		replyError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()
	var rows []adminRow
	if err := h.db.WithContext(ctx).Raw(selectViewSQL + ` ORDER BY f_admin_id`).Scan(&rows).Error; err != nil {
		replyError(w, http.StatusInternalServerError, "database error")
		return
	}
	out := make([]AdminView, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.view())
	}
	reply(w, http.StatusOK, map[string]any{"admins": out})
}

// Create は POST /api/admin/admins。成功は 201 {"admin": AdminView, "message": "保存しました"}。
// 入力エラーは 400 {"error", "code":"invalid_input", "fields":{項目: 文言}}、ID 重複は 409。
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var body createBody
	if err := decodeJSON(w, r, &body); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	in, verr := validateCreate(body)
	if verr != nil {
		replyErr(w, verr)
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
	// bcrypt は遅いのでトランザクションの外で計算する
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcryptCost)
	if err != nil {
		replyError(w, http.StatusInternalServerError, "hash error")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	var created AdminView
	err = h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(?)`, createLockKey).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Raw(`SELECT COUNT(*) FROM t_admin WHERE LOWER(f_admin_code) = LOWER(?)`, in.Code).
			Scan(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return newAPIError(http.StatusConflict, codeDuplicate, msgDuplicate, map[string]any{"fields": map[string]string{"code": msgDuplicate}})
		}
		var id int64
		if err := tx.Raw(`
			INSERT INTO t_admin (f_admin_code, f_admin_name, f_password, f_role, f_is_active)
			VALUES (?, ?, ?, ?, ?)
			RETURNING f_admin_id`,
			in.Code, in.Name, string(hash), in.Role, activeInt(in.Active)).Scan(&id).Error; err != nil {
			if isUniqueViolation(err) {
				return newAPIError(http.StatusConflict, codeDuplicate, msgDuplicate, map[string]any{"fields": map[string]string{"code": msgDuplicate}})
			}
			return err
		}
		if id <= 0 {
			return errors.New("insert returned no id")
		}
		if err := adminauth.WriteLog(tx, principal.ID, "admin.create", target(id), createLogDetail(in)); err != nil {
			return err
		}
		v, err := loadView(tx, id)
		created = v
		return err
	})
	if err != nil {
		replyErr(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]any{"admin": created, "message": msgSaved})
}

// Update は PATCH /api/admin/admins/{id}。成功は 200 {"admin": AdminView, "message": "保存しました"}。
// 自分自身のロール変更・無効化は 409 M11、最後の有効な manager の降格・無効化は 409 last_manager。
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		replyError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var body patchBody
	if err := decodeJSON(w, r, &body); err != nil {
		replyError(w, http.StatusBadRequest, "invalid request")
		return
	}
	// 管理者IDとの一致チェックは対象を読んでから行う（ここでは code なし）
	patch, verr := validatePatch(body, "")
	if verr != nil {
		replyErr(w, verr)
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
	var hash string
	if patch.Password != nil {
		b, err := bcrypt.GenerateFromPassword([]byte(*patch.Password), bcryptCost)
		if err != nil {
			replyError(w, http.StatusInternalServerError, "hash error")
			return
		}
		hash = string(b)
	}
	ctx, cancel := context.WithTimeout(r.Context(), queryTimeout)
	defer cancel()

	var updated AdminView
	err := h.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1) 有効な manager の行を ID 順にロック（ロック順を常に「manager 群 → 対象」にしてデッドロックを防ぐ）。
		//    同時に別の manager を降格・無効化する要求はここで直列になり、後の要求は
		//    先の結果（READ COMMITTED の再評価）を見て人数を数える。
		var managerIDs []int64
		if err := tx.Raw(`
			SELECT f_admin_id FROM t_admin
			 WHERE f_role = 'manager' AND f_is_active = 1
			 ORDER BY f_admin_id
			   FOR UPDATE`).Scan(&managerIDs).Error; err != nil {
			return err
		}
		// 2) 対象の行をロックして現在値を読む
		var rows []adminRow
		if err := tx.Raw(`
			SELECT f_admin_id, f_admin_code, f_admin_name, f_role, f_is_active
			  FROM t_admin WHERE f_admin_id = ?
			   FOR UPDATE`, id).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return newAPIError(http.StatusNotFound, codeNotFound, msgNotFound, nil)
		}
		cur := rows[0]
		if patch.Password != nil && strings.EqualFold(*patch.Password, cur.Code) {
			return invalid(map[string]string{"password": "管理者IDと同じパスワードは使えません"})
		}
		// 3) 自分自身・最後の manager のチェック
		before := cur.state()
		if gerr := checkUpdateGuard(principal.ID, cur.ID, before, patch.apply(before), len(managerIDs)); gerr != nil {
			return gerr
		}
		// 4) 更新
		cols := map[string]any{}
		if patch.Name != nil {
			cols["f_admin_name"] = *patch.Name
		}
		if patch.Role != nil {
			cols["f_role"] = *patch.Role
		}
		if patch.Active != nil {
			cols["f_is_active"] = activeInt(*patch.Active)
		}
		if patch.Password != nil {
			cols["f_password"] = hash
		}
		if err := tx.Table("t_admin").Where("f_admin_id = ?", id).Updates(cols).Error; err != nil {
			return err
		}
		// 5) 操作ログ（パスワードは「再設定したか」だけ。値・ハッシュは入れない）
		if err := adminauth.WriteLog(tx, principal.ID, "admin.update", target(id),
			updateLogDetail(cur.Code, cur.Name, before, patch)); err != nil {
			return err
		}
		v, err := loadView(tx, id)
		updated = v
		return err
	})
	if err != nil {
		replyErr(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]any{"admin": updated, "message": msgSaved})
}
