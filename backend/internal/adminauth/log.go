package adminauth

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"gorm.io/gorm"
)

// AdminLog は t_ADMIN_LOG（管理操作ログ）の1行。
// f_created_at は DB の DEFAULT CURRENT_TIMESTAMP に任せるため、ここでは持たない。
type AdminLog struct {
	ID      int64   `gorm:"column:f_log_id;primaryKey;autoIncrement"`
	AdminID int64   `gorm:"column:f_admin_id"`
	Action  string  `gorm:"column:f_action"`
	Target  *string `gorm:"column:f_target"`
	Detail  *string `gorm:"column:f_detail"`
}

func (AdminLog) TableName() string { return "t_admin_log" }

// 列の長さ（02 の DDL：f_action VARCHAR(50)、f_target VARCHAR(100)）
const (
	maxLogActionLen = 50
	maxLogTargetLen = 100
)

// buildLog は WriteLog が INSERT する行を組み立てる（DB なしでテストできるよう分離）。
func buildLog(adminID int64, action, target string, detail any) (AdminLog, error) {
	if adminID < 1 {
		return AdminLog{}, errors.New("adminauth: invalid admin id")
	}
	if action == "" || utf8.RuneCountInString(action) > maxLogActionLen {
		return AdminLog{}, errors.New("adminauth: invalid log action")
	}
	if utf8.RuneCountInString(target) > maxLogTargetLen {
		return AdminLog{}, errors.New("adminauth: log target too long")
	}
	row := AdminLog{AdminID: adminID, Action: action}
	if target != "" {
		t := target
		row.Target = &t
	}
	d, err := encodeDetail(detail)
	if err != nil {
		return AdminLog{}, err
	}
	row.Detail = d
	return row, nil
}

// encodeDetail は detail を f_detail 用の文字列にする。
// nil → NULL、string → そのまま、それ以外 → JSON。
func encodeDetail(detail any) (*string, error) {
	switch v := detail.(type) {
	case nil:
		return nil, nil
	case string:
		return &v, nil
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	s := string(b)
	if s == "null" {
		return nil, nil
	}
	return &s, nil
}

// WriteLog は管理操作を t_ADMIN_LOG に1行記録する。
// action は 'login' / 'gate.enter' のような操作名、target は 'ticket:12' のような対象。
// detail は nil 以外なら JSON にして f_detail に入れる（string はそのまま）。
// パスワード・トークン・QR の値などの秘密情報は detail に入れないこと。
func WriteLog(db *gorm.DB, adminID int64, action, target string, detail any) error {
	if db == nil {
		return errors.New("adminauth: db is nil")
	}
	row, err := buildLog(adminID, action, target, detail)
	if err != nil {
		return err
	}
	return db.Create(&row).Error
}
