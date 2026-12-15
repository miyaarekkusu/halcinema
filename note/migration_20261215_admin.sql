-- ============================================================
--  マイグレーション 2026-12-15  管理者バックエンド統合（配給・売上・認証）
--  対象：すでにデータが入っている既存DB（チーム各自のDocker DB）
--  内容：docs/admin/02「DB 設計（追加・変更）」の反映
--        - t_ADMIN：ロールのCHECK（ck_admin_role）、f_is_active、f_last_login_at
--        - t_GOODS_ORDER_DETAIL：f_category（'food' / 'goods'）
--        - 新規：t_DISTRIBUTOR / t_SCREENING_CONTRACT / t_DAILY_CLOSING /
--                t_SETTLEMENT / t_ADMIN_LOG
--        - 初期管理者：admin（支配人）/ acct01（経理）/ staff01（スタッフ）
--        - t_GOODS_ORDER：f_accepted_at（物販の受理日時。受付待ちの判定用）
--        - 配給会社4社・既存11作品の上映契約のシード（今の上映状態を保つ）
--
--  ※ 新しくDBを作る（ボリュームを作り直す）場合は schema.sql に同じ内容が
--     入っているので、このファイルを流す必要はない。
--  ※ 何度流しても同じ結果になる（IF NOT EXISTS / ON CONFLICT DO NOTHING）。
--
--  【実行方法】（プロジェクトのルートで。DB名・ユーザーは .env の DB_NAME / DB_USER）
--
--    1. Docker を起動し、DBコンテナを立ち上げる
--         docker compose up -d db
--
--    2. 事前確認：t_ADMIN に manager / accounting / staff 以外のロールが無いか
--         docker compose exec db psql -U alex123 -d alex -c "SELECT f_admin_id, f_admin_code, f_role FROM t_ADMIN WHERE f_role NOT IN ('manager', 'accounting', 'staff');"
--       → 1行でも出たら、その行の f_role を手で直してから 3 へ進む
--         （このファイルは自動で書き換えない。残っていると ck_admin_role の追加で
--          エラーになり、全体がロールバックされる）
--
--    3. このファイルをコンテナにコピーして流す（Git Bash / PowerShell 共通）
--         docker compose cp note/migration_20261215_admin.sql db:/tmp/migration_20261215_admin.sql
--         docker compose exec db psql -U alex123 -d alex -v ON_ERROR_STOP=1 -f /tmp/migration_20261215_admin.sql
--       ※ PowerShell の「<」リダイレクトは使えない。パイプで渡すと日本語（管理者名）が
--          文字化けすることがあるので、上の cp → -f の方法を使う。
--
--    4. 確認
--         docker compose exec db psql -U alex123 -d alex -c "\d t_admin"
--         docker compose exec db psql -U alex123 -d alex -c "SELECT f_admin_code, f_role, f_is_active FROM t_ADMIN;"
--
--  ※ -U / -d は note/database.txt の例（alex123 / alex）。自分の .env に合わせて変える。
--  ※ 初期管理者のパスワード（平文）はリポジトリに書かない。チーム内で口頭共有する
--     （docs/admin/02 方針5）。
-- ============================================================

BEGIN;

-- ------------------------------------------------------------
--  1. t_ADMIN の変更
-- ------------------------------------------------------------
ALTER TABLE t_ADMIN
    ADD COLUMN IF NOT EXISTS f_is_active SMALLINT NOT NULL DEFAULT 1
        CHECK (f_is_active IN (0, 1));

ALTER TABLE t_ADMIN
    ADD COLUMN IF NOT EXISTS f_last_login_at TIMESTAMP;

-- 事前確認用（上の【実行方法】2 と同じ）。結果が0行であること。
-- SELECT f_admin_id, f_admin_code, f_role
--   FROM t_ADMIN
--  WHERE f_role NOT IN ('manager', 'accounting', 'staff');

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'ck_admin_role'
          AND conrelid = 't_admin'::regclass
    ) THEN
        ALTER TABLE t_ADMIN
            ADD CONSTRAINT ck_admin_role CHECK (f_role IN ('manager', 'accounting', 'staff'));
    END IF;
END$$;

-- ------------------------------------------------------------
--  2. t_GOODS_ORDER_DETAIL の変更
--  ※ 既存の明細はすべて 'food' になる。グッズの明細があれば手で 'goods' に直す。
-- ------------------------------------------------------------
ALTER TABLE t_GOODS_ORDER_DETAIL
    ADD COLUMN IF NOT EXISTS f_category VARCHAR(10) NOT NULL DEFAULT 'food'
        CHECK (f_category IN ('food', 'goods'));

-- ------------------------------------------------------------
--  3. 配給会社  t_DISTRIBUTOR
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS t_DISTRIBUTOR (
    f_distributor_id  SERIAL        PRIMARY KEY,
    f_name            VARCHAR(100)  NOT NULL,
    f_contact_name    VARCHAR(50),
    f_email           VARCHAR(255),
    f_phone           VARCHAR(20),
    f_is_active       SMALLINT      NOT NULL DEFAULT 1
        CHECK (f_is_active IN (0, 1)),
    f_created_at      TIMESTAMP     NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- ------------------------------------------------------------
--  4. 上映契約  t_SCREENING_CONTRACT
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS t_SCREENING_CONTRACT (
    f_contract_id        SERIAL        PRIMARY KEY,
    f_movie_id           INTEGER       NOT NULL REFERENCES t_MOVIE       (f_movie_id),
    f_distributor_id     INTEGER       NOT NULL REFERENCES t_DISTRIBUTOR (f_distributor_id),
    f_start_date         DATE          NOT NULL,
    f_end_date           DATE          NOT NULL,
    f_revenue_share      NUMERIC(5,2)  NOT NULL                 -- 歩合率(%) 例: 50.00
        CHECK (f_revenue_share BETWEEN 0 AND 100),
    f_minimum_guarantee  INTEGER       NOT NULL DEFAULT 0,      -- 最低保証額(円)
    f_status             SMALLINT      NOT NULL DEFAULT 0       -- 0:有効 / 1:終了 / 2:打ち切り
        CHECK (f_status IN (0, 1, 2)),
    f_note               VARCHAR(255),
    f_created_by         INTEGER                REFERENCES t_ADMIN (f_admin_id),
    f_created_at         TIMESTAMP     NOT NULL DEFAULT CURRENT_TIMESTAMP,

    CONSTRAINT ck_contract_period CHECK (f_start_date <= f_end_date)
);

CREATE INDEX IF NOT EXISTS idx_contract_movie  ON t_SCREENING_CONTRACT (f_movie_id);
CREATE INDEX IF NOT EXISTS idx_contract_period ON t_SCREENING_CONTRACT (f_start_date, f_end_date);

-- ------------------------------------------------------------
--  5. 日次締め  t_DAILY_CLOSING
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS t_DAILY_CLOSING (
    f_closing_date     DATE       PRIMARY KEY,
    f_ticket_sales     INTEGER    NOT NULL,
    f_food_sales       INTEGER    NOT NULL,
    f_goods_sales      INTEGER    NOT NULL,
    f_ticket_count     INTEGER    NOT NULL,     -- 販売枚数
    f_admission_count  INTEGER    NOT NULL,     -- 入場者数
    f_closed_by        INTEGER    NOT NULL REFERENCES t_ADMIN (f_admin_id),
    f_closed_at        TIMESTAMP  NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- ------------------------------------------------------------
--  6. 配給精算  t_SETTLEMENT
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS t_SETTLEMENT (
    f_settlement_id    SERIAL        PRIMARY KEY,
    f_contract_id      INTEGER       NOT NULL REFERENCES t_SCREENING_CONTRACT (f_contract_id),
    f_target_month     DATE          NOT NULL,          -- 対象月の1日（2026-12-01）
    f_box_office       INTEGER       NOT NULL,          -- 興収（その契約・その月）
    f_admission_count  INTEGER       NOT NULL,
    f_revenue_share    NUMERIC(5,2)  NOT NULL,          -- 計算時点の歩合率（スナップショット）
    f_payment_amount   INTEGER       NOT NULL,          -- 支払額
    f_status           SMALLINT      NOT NULL DEFAULT 0 -- 0:下書き / 1:確定 / 2:支払済
        CHECK (f_status IN (0, 1, 2)),
    f_approved_by      INTEGER                REFERENCES t_ADMIN (f_admin_id),
    f_approved_at      TIMESTAMP,
    f_paid_at          TIMESTAMP,
    f_created_at       TIMESTAMP     NOT NULL DEFAULT CURRENT_TIMESTAMP,

    CONSTRAINT uq_settlement UNIQUE (f_contract_id, f_target_month)
);

-- ------------------------------------------------------------
--  7. 操作ログ  t_ADMIN_LOG
-- ------------------------------------------------------------
CREATE TABLE IF NOT EXISTS t_ADMIN_LOG (
    f_log_id      SERIAL        PRIMARY KEY,
    f_admin_id    INTEGER       NOT NULL REFERENCES t_ADMIN (f_admin_id),
    f_action      VARCHAR(50)   NOT NULL,   -- 'login' / 'contract.create' / 'closing.undo' 等
    f_target      VARCHAR(100),             -- 'contract:12' 等
    f_detail      TEXT,                     -- 変更前後のJSONなど
    f_created_at  TIMESTAMP     NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_admin_log_created ON t_ADMIN_LOG (f_created_at);

-- ------------------------------------------------------------
--  8. 初期管理者（schema.sql と同じハッシュ。既に同じログインIDがあれば何もしない）
--  ※ f_password は bcrypt ハッシュ（コスト10）。平文は口頭／チーム内で共有。
-- ------------------------------------------------------------
INSERT INTO t_ADMIN (f_admin_code, f_admin_name, f_password, f_role) VALUES
    ('admin',   '支配人',   '$2a$10$46wWaBNUZvpD8UKcvU78auo1gY5ZQdNNwjdIt1nZnhxJo.VHLInnO', 'manager'),
    ('acct01',  '経理',     '$2a$10$hkx0Ekmcb.oH8KzY7uOSEe1jpbbfM/7C15/2u2hfSOy0RbyoccEve', 'accounting'),
    ('staff01', 'スタッフ', '$2a$10$gG8rwckSClsw405JfXv8E.KA8dYnkvJr.CvrX58a0mzBcGXQkT7mm', 'staff')
ON CONFLICT (f_admin_code) DO NOTHING;

-- ------------------------------------------------------------
--  9. 物販の受理日時  t_GOODS_ORDER.f_accepted_at（2026-12-15 追加）
--  ※ 受付待ち = f_order_status=0 かつ f_accepted_at IS NULL。受理で日時を入れる。
--  ※ 既存の行：準備完了・受け渡し済み（1,2）と POS 店頭販売（type 2）は受理済みとして
--     注文時刻を入れる。調理/準備中（0）とキャンセル（3）は NULL のまま（推定できないため）。
-- ------------------------------------------------------------
ALTER TABLE t_GOODS_ORDER ADD COLUMN IF NOT EXISTS f_accepted_at TIMESTAMP;

UPDATE t_GOODS_ORDER
SET f_accepted_at = f_ordered_at
WHERE f_accepted_at IS NULL
  AND (f_order_status IN (1, 2) OR f_order_type = 2);

-- ------------------------------------------------------------
--  10. 配給会社・上映契約のシード
--  ※ 管理API は契約から f_is_showing を自動判定する（契約なし = 0）。
--     既存の作品が利用者側から消えないよう、今の f_is_showing に合わせて契約を入れる。
--     （上映中 = 公開日〜今日+90日／未公開 = 今日+30日〜+120日。契約のある作品はスキップ）
-- ------------------------------------------------------------
INSERT INTO t_DISTRIBUTOR (f_name, f_contact_name, f_email, f_phone, f_is_active)
SELECT v.name, v.contact, v.email, v.phone, v.active
FROM (VALUES
    ('東邦映画配給',         '佐藤 健一', 'sato@example.jp',   '03-1234-5678', 1),
    ('ワールドピクチャーズ', '鈴木 花子', 'suzuki@example.jp', '06-2345-6789', 1),
    ('スタジオ北斗',         '高田 誠',   NULL,                '052-345-6789', 1),
    ('旧ミナト映画',         NULL,        NULL,                NULL,           0)
) AS v (name, contact, email, phone, active)
WHERE NOT EXISTS (SELECT 1 FROM t_DISTRIBUTOR d WHERE d.f_name = v.name);

INSERT INTO t_SCREENING_CONTRACT
    (f_movie_id, f_distributor_id, f_start_date, f_end_date,
     f_revenue_share, f_minimum_guarantee, f_status, f_note)
SELECT m.f_movie_id, d.f_distributor_id,
       CASE WHEN m.f_is_showing = 1 THEN LEAST(m.f_release_date, CURRENT_DATE)
            ELSE CURRENT_DATE + 30 END,
       CASE WHEN m.f_is_showing = 1 THEN CURRENT_DATE + 90
            ELSE CURRENT_DATE + 120 END,
       v.share, v.mg, 0, 'シードデータ（2026-12-15）'
FROM (VALUES
    ('ゴジラ-1.0',                         '東邦映画配給',         50.00,  300000),
    ('名探偵コナン 黒鉄の魚影',            '東邦映画配給',         50.00,       0),
    ('THE FIRST SLAM DUNK',                'ワールドピクチャーズ', 45.00,  200000),
    ('君たちはどう生きるか',               'スタジオ北斗',         50.00,       0),
    ('プラダを着た悪魔２',                 'ワールドピクチャーズ', 45.00,  300000),
    ('マイケル',                           'スタジオ北斗',         47.50, 1500000),
    ('口に関するアンケート',               'スタジオ北斗',         40.00,       0),
    ('トイ・ストーリー５',                 'ワールドピクチャーズ', 55.00,  500000),
    ('映画ちいかわ 人魚の島のひみつ',      '東邦映画配給',         50.00,       0),
    ('魔女の宅急便 4Kリマスタリング版',    '東邦映画配給',         50.00,       0),
    ('大統領のケーキ',                     'ワールドピクチャーズ', 45.00,       0)
) AS v (title, dist, share, mg)
JOIN t_MOVIE       m ON m.f_title = v.title
JOIN t_DISTRIBUTOR d ON d.f_name  = v.dist
WHERE NOT EXISTS (SELECT 1 FROM t_SCREENING_CONTRACT c WHERE c.f_movie_id = m.f_movie_id);

COMMIT;
