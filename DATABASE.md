# HAL映画館 予約管理システム — データベース設計書

## 目次

1. [概要・技術スタック](#1-概要技術スタック)
2. [アーキテクチャ全体像](#2-アーキテクチャ全体像)
3. [JWT 認証の仕組み](#3-jwt-認証の仕組み)
4. [テーブル一覧・ER図](#4-テーブル一覧er図)
5. [各テーブル定義](#5-各テーブル定義)
6. [重要な設計ルール](#6-重要な設計ルール)
7. [ステータスコード一覧](#7-ステータスコード一覧)
8. [セキュリティ注意事項](#8-セキュリティ注意事項)
9. [セットアップ手順](#9-セットアップ手順)

---

## 1. 概要・技術スタック

映画館の座席予約・チケット発券を管理するシステムのバックエンド。

| レイヤー | 技術 |
|----------|------|
| API サーバー | Go (net/http or Gin) |
| ORM | GORM |
| データベース | PostgreSQL |
| 認証 | JWT (JSON Web Token) |
| パスワード | bcrypt |
| QRコード | UUID v4 |

---

## 2. アーキテクチャ全体像

```
ブラウザ (HTML/CSS/JS)
    │  HTTP リクエスト
    ▼
┌─────────────────────────────┐
│      Go API サーバー         │
│                              │
│  ルーティング                │
│  ├── /api/auth/*  → 認証    │
│  ├── /api/movies/*→ 映画    │
│  ├── /api/seats/* → 座席    │
│  └── /api/reservations/*    │
│                              │
│  ミドルウェア                │
│  └── JWT検証（要認証ルート） │
│                              │
│  サービス層（ビジネスロジック）│
│  └── 二重予約防止トランザクション │
│                              │
│  リポジトリ層（GORM）        │
└─────────────┬───────────────┘
              │
              ▼
       PostgreSQL (hal_cinema)
```

### リクエストの流れ（例：座席予約）

```
1. ブラウザ → POST /api/reservations
   ヘッダー: Authorization: Bearer <JWTトークン>
   ボディ:   { schedule_id, seat_ids[], payment_method }

2. JWT ミドルウェア → トークン検証 → member_id を取得

3. サービス層 → トランザクション開始
   └── t_SEAT_STOCK を SELECT FOR UPDATE（排他ロック）
   └── 空席確認 → t_RESERVATION INSERT
   └── t_RESERVATION_DETAIL INSERT
   └── t_SEAT_STOCK を 0→1 に UPDATE
   └── COMMIT

4. レスポンス → 201 Created + { reservation_code }
```

---

## 3. JWT 認証の仕組み

### JWT とは

JSON Web Token。ログイン成功時にサーバーが発行する「署名付き証明書」。
次回以降のリクエストでこのトークンを送ることで「誰がリクエストしているか」を証明する。
**サーバー側にセッション情報を保存しない**のが特徴（ステートレス）。

### トークンの構造

```
eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9   ← ヘッダー（アルゴリズム情報）
.
eyJtZW1iZXJfaWQiOjEsImV4cCI6MTcwMDAwMH0  ← ペイロード（中身）
.
SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c  ← 署名
```

ペイロードの中身（例）:
```json
{
  "member_id": 42,
  "exp": 1700000000
}
```

### ログインから予約までの流れ

```
① ログイン
   POST /api/auth/login
   { email, password }
        │
        ▼
   サーバー: bcryptでパスワード検証
        │ OK
        ▼
   JWTトークン生成（秘密鍵で署名）
        │
        ▼
   レスポンス: { token: "eyJ..." }
   ブラウザ: localStorageに保存

② 予約リクエスト
   POST /api/reservations
   Authorization: Bearer eyJ...
        │
        ▼
   サーバー: トークンを署名検証
        │ OK → member_id = 42 を取得
        ▼
   予約処理（member_id を使ってDB操作）
```

### Go での実装イメージ

```go
// トークン生成（ログイン成功時）
claims := jwt.MapClaims{
    "member_id": member.ID,
    "exp":       time.Now().Add(24 * time.Hour).Unix(),
}
token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
tokenString, _ := token.SignedString([]byte(os.Getenv("JWT_SECRET")))

// トークン検証（ミドルウェア）
token, _ := jwt.Parse(tokenString, func(t *jwt.Token) (interface{}, error) {
    return []byte(os.Getenv("JWT_SECRET")), nil
})
```

### JWT の注意点

| 項目 | 内容 |
|------|------|
| 有効期限 | 短め推奨（例：24時間）。漏れたトークンが永続しないよう |
| 秘密鍵 | 環境変数 `JWT_SECRET` で管理。コードに書かない |
| 保存場所 | `localStorage`（XSSリスクあり）か `httpOnly Cookie`（推奨）|
| ゲスト | JWTなしで予約可。`f_member_id = NULL` で保存 |

---

## 4. テーブル一覧・ER図

### テーブル一覧

| # | 論理名 | 物理名 | 概要 |
|---|--------|--------|------|
| 1 | 会員 | t_MEMBER | 登録会員。ゲスト予約時は参照されない |
| 2 | 映画 | t_MOVIE | 上映作品マスタ。f_image_id でメイン画像を参照 |
| 3 | スクリーン | t_SCREEN | シアター・上映室マスタ |
| 4 | 座席 | t_SEAT | スクリーンごとの座席マスタ |
| 5 | 上映スケジュール | t_SCHEDULE | 映画×スクリーン×日時の組み合わせ |
| 6 | 料金区分 | t_PRICE_CATEGORY | 一般・学生・シニア等の客属性区分 |
| 7 | 上映料金 | t_SCREEN_PRICE | 上映回×料金区分→金額 |
| 8 | 予約 | t_RESERVATION | 予約ヘッダ。ゲスト予約は f_member_id=NULL、f_guest_nameに氏名を保持 |
| 9 | 予約明細 | t_RESERVATION_DETAIL | 座席1つ分の明細 |
| 10 | チケット | t_TICKET | 発券されたQRチケット（1予約=1枚） |
| 11 | 座席在庫 | t_SEAT_STOCK | 上映回ごとの座席空き状態（二重予約防止の要） |
| 12 | 上映ステータスマスタ | t_SCHEDULE_STATUS | 0=上映予定 / 1=上映中 / 2=上映終了 |
| 13 | 映画画像 | t_MOVIE_IMAGE | poster/banner/still/thumbnail。movie_id で映画に紐付け |
| 14 | グッズ・商品 | t_GOODS | フード・ドリンク・グッズ商品マスタ |
| 15 | グッズ画像 | t_GOODS_IMAGE | main/thumbnail/detail。goods_id で商品に紐付け |
| 16 | 上映枠 | t_SLOT | スクリーン×日付の固定枠。ここに映画を割り当てる（枠方式の中核） |
| 17 | 振替履歴 | t_SCHEDULE_CHANGE_LOG | 枠・時刻・スクリーン変更／中止の履歴 |
| 18 | 通知 | t_NOTIFICATION | 振替・時刻/スクリーン変更を予約者へ通知 |
| 19 | 管理者 | t_ADMIN | 管理者画面のログインアカウント（manager／accounting／staff）。操作担当者の記録にも使用 |
| 20 | フード・グッズ注文 | t_GOODS_ORDER | 事前注文（予約とセット決済）・POS店頭販売・オンライン単体注文を管理 |
| 21 | フード・グッズ注文明細 | t_GOODS_ORDER_DETAIL | 注文1件ごとの商品×数量×金額明細 |
| 22 | スクリーン障害 | t_SCREEN_INCIDENT | 雨漏り・嘔吐・機械トラブル・停電等によるスクリーン使用不可の記録 |
| 23 | 配給会社 | t_DISTRIBUTOR | 作品の配給会社マスタ |
| 24 | 上映契約 | t_SCREENING_CONTRACT | 作品×配給会社の上映期間・歩合率・最低保証 |
| 25 | 日次締め | t_DAILY_CLOSING | 1日の売上・枚数・入場者数の確定値（1日1行） |
| 26 | 配給精算 | t_SETTLEMENT | 契約×対象月の興収と配給会社への支払額 |
| 27 | 操作ログ | t_ADMIN_LOG | 管理者の操作記録（ログイン・契約登録・締め解除・入場記録 等） |

### ER図（簡略）

```
t_MEMBER ──────────────────────────────────┐
                                            │ (NULL許可)
t_MOVIE ──┐                                 │
          ├── t_SCHEDULE ──┬── t_SCREEN_PRICE ── t_PRICE_CATEGORY ──┐
t_SCREEN ─┘               │                                          │
          │               ├── t_RESERVATION ◄── (member_id) ────────┘
          │               │       │
t_SEAT ───┼── t_SEAT_STOCK│       └── t_RESERVATION_DETAIL ──┐
          │               │               │                   │
          └───────────────┘               └── t_TICKET        │
                                                              t_PRICE_CATEGORY
```

#### ER図（管理者・配給・売上の追加分）

```
t_DISTRIBUTOR ──┐
                ├── t_SCREENING_CONTRACT ── t_SETTLEMENT（月次精算）
t_MOVIE ────────┘          ▲                     ▲
                           │ f_created_by        │ f_approved_by
t_ADMIN ───────────────────┴─────────────────────┤
   │                                             │
   ├── t_DAILY_CLOSING（f_closed_by）            │
   └── t_ADMIN_LOG（f_admin_id）                 │
                                                 │
興収の元 = t_SCHEDULE → t_RESERVATION → t_RESERVATION_DETAIL
```

---

## 5. 各テーブル定義

### t_MEMBER（会員）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_member_id | SERIAL | PK | 会員ID（自動連番） |
| f_last_name | VARCHAR(50) | NOT NULL | 姓 |
| f_first_name | VARCHAR(50) | NOT NULL | 名 |
| f_email | VARCHAR(255) | NOT NULL, UNIQUE | メールアドレス（ログインID） |
| f_password | VARCHAR(255) | NOT NULL | bcryptハッシュ済みパスワード |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 登録日時 |
| f_updated_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 更新日時（自動更新トリガーあり） |

---

### t_MOVIE（映画）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_movie_id | SERIAL | PK | 映画ID |
| f_title | VARCHAR(200) | NOT NULL | タイトル |
| f_genre | VARCHAR(50) | NOT NULL | ジャンル |
| f_duration | SMALLINT | NOT NULL | 上映時間（分） |
| f_rating | VARCHAR(10) | NOT NULL | 年齢区分（G / PG12 / R15+ / R18+） |
| f_release_date | DATE | NOT NULL | 公開日 |
| f_is_showing | SMALLINT | NOT NULL, DEFAULT 1, CHECK(0,1) | 0:終映 / 1:上映中 |
| f_trailer_id | VARCHAR(20) | | YouTube動画ID。予告編埋め込みに使用（NULLなら「予告編 準備中」表示） |

---

### t_SCREEN（スクリーン）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_screen_id | SERIAL | PK | スクリーンID |
| f_screen_name | VARCHAR(50) | NOT NULL | スクリーン名（例：スクリーン1） |
| f_screen_type | VARCHAR(20) | NOT NULL | 種別（通常 / IMAX / 4DX 等） |
| f_seat_count | SMALLINT | NOT NULL | 座席数（t_SEATのレコード数と一致させること） |

---

### t_SEAT（座席）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_seat_id | SERIAL | PK | 座席ID |
| f_screen_id | INTEGER | NOT NULL, FK→t_SCREEN | 所属スクリーン |
| f_row_label | VARCHAR(5) | NOT NULL | 列ラベル（A, B, C…） |
| f_seat_number | SMALLINT | NOT NULL | 席番号（1, 2, 3…） |
| f_seat_type | VARCHAR(20) | NOT NULL, DEFAULT '一般' | 一般 / 車椅子 |

UNIQUE制約: `(f_screen_id, f_row_label, f_seat_number)`

---

### t_SCHEDULE（上映スケジュール）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_schedule_id | SERIAL | PK | スケジュールID |
| f_movie_id | INTEGER | NOT NULL, FK→t_MOVIE | 上映映画 |
| f_screen_id | INTEGER | NOT NULL, FK→t_SCREEN | 使用スクリーン |
| f_slot_id | INTEGER | NULL可, FK→t_SLOT | 割り当て先の上映枠。枠方式で運用（NULLは旧・時刻直指定の互換用） |
| f_show_date | DATE | NOT NULL | 上映日 |
| f_start_time | TIME | NOT NULL | 開始時刻（枠運用時は t_SLOT.f_start_time から導出してコピー） |
| f_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2) | 0:販売中 / 1:満席 / 2:中止 |

UNIQUE制約: `(f_screen_id, f_show_date, f_start_time)`（同スクリーンで同時刻の重複防止）

> **枠方式（推奨運用）**: 開始時刻を手入力せず、あらかじめ用意した `t_SLOT`（例：3時間枠×3・4時間枠×1）に映画を割り当てる。1枠=1上映回。掃除時間込みで枠に収まる映画のみ割り当て可能。詳細は「6. 重要な設計ルール」の枠方式を参照。

---

### t_PRICE_CATEGORY（料金区分）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_price_category_id | SERIAL | PK | 料金区分ID |
| f_category_name | VARCHAR(50) | NOT NULL | 区分名（一般 / 学生 / シニア 等） |

初期データ: 一般・学生・シニア

---

### t_SCREEN_PRICE（上映料金）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_price_id | SERIAL | PK | 料金ID |
| f_schedule_id | INTEGER | NOT NULL, FK→t_SCHEDULE | 対象上映回 |
| f_price_category_id | INTEGER | NOT NULL, FK→t_PRICE_CATEGORY | 料金区分 |
| f_price | INTEGER | NOT NULL | 税込金額（円） |

UNIQUE制約: `(f_schedule_id, f_price_category_id)`

---

### t_RESERVATION（予約）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_reservation_id | SERIAL | PK | 予約ID |
| f_member_id | INTEGER | NULL可, FK→t_MEMBER | NULL=ゲスト予約 |
| f_guest_name | VARCHAR(100) | NULL可 | ゲスト予約時の氏名（会員予約はt_MEMBERの氏名を使うためNULL） |
| f_schedule_id | INTEGER | NOT NULL, FK→t_SCHEDULE | 予約した上映回 |
| f_reserved_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 予約日時 |
| f_reservation_code | VARCHAR(20) | NOT NULL, UNIQUE | 顧客提示番号 |
| f_total_amount | INTEGER | NOT NULL | 税込合計（円） |
| f_payment_method | SMALLINT | NOT NULL, CHECK(1,2,3) | 1:クレカ / 2:QR決済 / 3:窓口 |
| f_payment_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2) | 0:未払 / 1:支払済 / 2:返金済 |
| f_reservation_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2) | 0:予約中 / 1:発券済 / 2:キャンセル |

---

### t_RESERVATION_DETAIL（予約明細）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_detail_id | SERIAL | PK | 明細ID |
| f_reservation_id | INTEGER | NOT NULL, FK→t_RESERVATION | 予約ヘッダ |
| f_seat_id | INTEGER | NOT NULL, FK→t_SEAT | 予約座席 |
| f_price_category_id | INTEGER | NOT NULL, FK→t_PRICE_CATEGORY | 料金区分 |
| f_ticket_price | INTEGER | NOT NULL | 予約確定時の金額スナップショット（税込・円） |

UNIQUE制約: `(f_reservation_id, f_seat_id)`（同予約での同一座席の重複防止）

---

### t_TICKET（チケット）

1予約 = 1チケット = 1QRコード。座席数（同伴者数）に関わらず分割せず、入場時はまとめて1枚のQRを提示する。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_ticket_id | SERIAL | PK | チケットID |
| f_reservation_id | INTEGER | NOT NULL, UNIQUE, FK→t_RESERVATION | 対応予約（1予約=1チケット） |
| f_qr_code | VARCHAR(500) | NOT NULL, UNIQUE | 入場用QRコード（UUID v4等） |
| f_ticket_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2,3) | 0:未発券 / 1:発券済 / 2:入場済 / 3:無効 |
| f_issued_at | TIMESTAMP | NULL可 | 発券日時 |
| f_used_at | TIMESTAMP | NULL可 | 入場スキャン日時 |

**入場記録（窓口 G04）**：入場を記録すると `t_TICKET.f_ticket_status = 2`（入場済）・`f_used_at = 入場日時` に更新する。`t_RESERVATION.f_reservation_status` は入場時に**変更しない**（予約の「1:発券済」とチケットの「1:発券済」が重複しているため、どちらで管理するかはチーム確認待ち。docs/admin/06 の 6 を参照）。入場記録は `t_ADMIN_LOG` にも1行残す。

---

### t_SEAT_STOCK（座席在庫）※二重予約防止の要

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_stock_id | SERIAL | PK | 在庫ID |
| f_schedule_id | INTEGER | NOT NULL, FK→t_SCHEDULE | 上映回 |
| f_seat_id | INTEGER | NOT NULL, FK→t_SEAT | 座席 |
| f_stock_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2,3) | 0:空席 / 1:予約済 / 2:使用不可 / 3:仮押さえ中 |
| f_hold_token | VARCHAR(64) | NULL可 | 仮押さえ発行時のトークン（座席選択画面が生成、クライアント側でsessionStorageに保持） |
| f_hold_expires_at | TIMESTAMP | NULL可 | 仮押さえの有効期限（発行から10分）。これを過ぎた status=3 は参照・取得のたびに空席扱いにする（バッチ処理なし） |

UNIQUE制約: `(f_schedule_id, f_seat_id)`（← これがDB層での二重予約防止）

#### 仮押さえ（一時ロック）の流れ

座席選択画面（zaseki.html）で座席を選び「次へ」を押した時点で `POST /api/schedules/{id}/hold` を呼び、対象座席を `f_stock_status=3` にして10分間ロックする。この間、他のユーザーの画面（GET /api/schedules/{id}/seats）には「予約中」（空席として選べない状態）として見える。

- **決済完了**：`POST /api/reservations` が仮押さえ済みの座席（同じ `f_hold_token`）を本予約として確定し、`f_stock_status=1`・`f_hold_token`/`f_hold_expires_at`をNULLに更新する。
- **やめる（座席選択に戻る）**：座席選択画面を再度開くと、そのブラウザが保持していた仮押さえを `POST /api/schedules/{id}/release-hold` で明示的に解放し、`f_stock_status=0` に戻す。
- **放置**：10分間操作がなければ `f_hold_expires_at` 超過として自動的に空席扱いに戻る（他のユーザーが取得できるようになる。行自体はそのまま残り、次に誰かが取得を試みた時点で上書きされる）。

---

### t_SLOT（上映枠）※枠方式の中核

スクリーン×日付ごとに固定の「入れ物（枠）」を先に用意し、そこへ映画を割り当てる。
1枠 = 1上映回。掃除時間込みで枠に収まる映画のみ割り当て可能。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_slot_id | SERIAL | PK | 枠ID |
| f_screen_id | INTEGER | NOT NULL, FK→t_SCREEN | 対象スクリーン |
| f_show_date | DATE | NOT NULL | 対象日 |
| f_slot_order | SMALLINT | NOT NULL | 同一スクリーン・同一日での枠の並び順（1,2,3…） |
| f_start_time | TIME | NOT NULL | 枠の開始時刻 |
| f_duration_min | SMALLINT | NOT NULL | 枠の長さ（分）例：180=3時間 / 240=4時間 |
| f_slot_type | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1) | 0:通常枠 / 1:予備枠（振替専用・通常予約を入れない） |

UNIQUE制約: `(f_screen_id, f_show_date, f_slot_order)`

**割り当て可否の判定式**
```
映画の上映時間(f_duration) + 掃除時間  ≤  枠の長さ(f_duration_min)   → 割り当て可
上記を超える（オーバー）                                            → その枠には入れられない
```
- 枠の長さ − (上映時間+掃除時間) = **飽き枠（空き時間）**。従業員の分担・休憩に活用できる。
- 掃除時間の持ち方は運用で選択（下記「掃除時間の扱い」参照）。

---

### t_SCHEDULE_CHANGE_LOG（振替履歴）

機材故障・人的ミス・劇場都合などで上映回の枠／時刻／スクリーンを変えた履歴を残す。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_change_id | SERIAL | PK | 履歴ID |
| f_schedule_id | INTEGER | NOT NULL, FK→t_SCHEDULE | 対象上映回 |
| f_change_type | SMALLINT | NOT NULL, CHECK(1,2,3,4) | 1:枠振替 / 2:時刻変更 / 3:スクリーン変更 / 4:中止 |
| f_from_slot_id | INTEGER | NULL可, FK→t_SLOT | 変更前の枠 |
| f_to_slot_id | INTEGER | NULL可, FK→t_SLOT | 変更後の枠（中止時はNULL） |
| f_from_start_time | TIME | NULL可 | 変更前の開始時刻 |
| f_to_start_time | TIME | NULL可 | 変更後の開始時刻 |
| f_reason | VARCHAR(255) | NULL可 | 変更理由（機材故障 等） |
| f_changed_by | INTEGER | NULL可, FK→t_ADMIN | 操作した管理者 |
| f_changed_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 変更日時 |

---

### t_NOTIFICATION（通知）

振替・時刻/スクリーン変更・中止が発生したとき、その上映回の予約者へ通知する。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_notification_id | SERIAL | PK | 通知ID |
| f_member_id | INTEGER | NULL可, FK→t_MEMBER | 宛先会員（ゲストはNULL、連絡先は予約側で保持する想定） |
| f_reservation_id | INTEGER | NOT NULL, FK→t_RESERVATION | 対象予約 |
| f_type | SMALLINT | NOT NULL, CHECK(1,2,3,4) | 1:枠振替 / 2:時刻変更 / 3:スクリーン変更 / 4:中止 |
| f_message | VARCHAR(500) | NOT NULL | 通知本文 |
| f_is_read | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1) | 0:未読 / 1:既読 |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 生成日時 |

---

## 6. 重要な設計ルール

### 二重予約防止（最重要）

`t_SEAT_STOCK` の `(f_schedule_id, f_seat_id)` UNIQUE制約 ＋ `SELECT FOR UPDATE` で防止。データの整合性はこれだけで担保されるが、UX上は「決済の最後の最後になって初めて『すでに予約されています』と分かる」だけでは不親切なため、座席選択画面の「次へ」の時点で仮押さえ（`f_stock_status=3`、詳細は上記t_SEAT_STOCKの項を参照）を行い、他のユーザーには選択中の座席をその場で「予約中」として見せる。決済時の`SELECT ... FOR UPDATE`は空席（0）に加えて「自分自身の仮押さえ（同じf_hold_token）」と「期限切れの仮押さえ」も対象にする。

```sql
-- 予約処理（必ずトランザクション内で実行）
BEGIN;

-- 1. 排他ロックを取得（他のトランザクションが同時に取得しようとするとここで待機）
SELECT * FROM t_SEAT_STOCK
    WHERE f_schedule_id = $1
      AND f_seat_id = $2
      AND f_stock_status = 0
    FOR UPDATE;

-- 2. レコードが取得できた場合のみ続行（取得できなければ満席→ロールバック）
UPDATE t_SEAT_STOCK
    SET f_stock_status = 1
    WHERE f_schedule_id = $1 AND f_seat_id = $2;

COMMIT;
```

### 残席数の取得

`t_SCHEDULE.f_status` は手動更新用のフラグ。リアルタイム残席数は必ず集計すること。

```sql
SELECT COUNT(*) AS available
FROM t_SEAT_STOCK
WHERE f_schedule_id = $1 AND f_stock_status = 0;
```

### スケジュール登録時の在庫初期化

スケジュール1件を INSERT したら、即座に全座席分の在庫レコードを作る。

```sql
INSERT INTO t_SEAT_STOCK (f_schedule_id, f_seat_id, f_stock_status)
SELECT $1, f_seat_id, 0
FROM t_SEAT
WHERE f_screen_id = (
    SELECT f_screen_id FROM t_SCHEDULE WHERE f_schedule_id = $1
);
```

### 金額のスナップショット保存

`t_RESERVATION_DETAIL.f_ticket_price` は予約確定時点の金額を保存する。
後から `t_SCREEN_PRICE` が変更されても過去の予約履歴に影響しない。

### ゲスト予約

`t_RESERVATION.f_member_id` は NULL 許可。会員・ゲストを同一テーブルで管理する。
ゲストはJWTなしで予約可能（API側で `member_id = NULL` で INSERT する）。
氏名は会員なら`t_MEMBER`から取得し、ゲストは`t_RESERVATION.f_guest_name`に予約時点で保存する
（管理者画面の発券・入場ゲートでの「氏名検索」に会員・ゲスト共通で対応するため）。

### 枠方式（スケジュール管理の基本方針）

従来の「開始時刻を1本ずつ手入力して並べる」方式をやめ、**固定枠に映画を割り当てる**方式に変更する。

**狙い**
- 掃除時間を枠の中に必ず収める → **掃除時間のブッキングが起きない**
- 入力は「どの枠にどの映画か」だけ → **DB入力・手入力ミスの削減**
- 枠 −(上映+掃除) の余りが**飽き枠（空き時間）**となり、従業員の分担に活用できる

**運用**
1. 管理者が `t_SLOT` にスクリーン×日付の枠を用意（例：3時間枠×3・4時間枠×1）。
2. 各枠へ映画を割り当てて `t_SCHEDULE` を作成（`f_slot_id` を設定、`f_start_time` は枠からコピー）。
3. 割り当て時に判定式 `f_duration + 掃除時間 ≤ f_duration_min` を必ずチェックし、超える映画は弾く。

#### 掃除時間の扱い（運用で選択）
- **A案（一律定数）**: 全映画で掃除◯分固定とし、判定は `f_duration + 定数 ≤ f_duration_min`。実装が最も簡単。
- **B案（枠に内包）**: 枠の長さ自体を「映画+掃除が収まる前提」で設定し、掃除時間は明示的に持たない。
- 展示・初期実装では **A案（例：20分固定）** を推奨。

#### 予備枠（振替・障害対策）
`t_SLOT.f_slot_type = 1` を**予備枠**として確保しておくと、機材故障・人的ミス等で上映不能になった際に
**空き枠へ映画をスライドさせて上映継続（振替）**できる。予約者ごと別枠へ移せるのが利点。

- スクリーン数が少ないため「全時間帯で常時1枠空け」は機会損失が大きい。現実解は次のいずれか：
  - 振替可能性の高い（飽き枠の多い）映画だけ予備枠に入れる
  - 特定時間帯のみ予備枠にする
- 予備枠には**通常の予約を入れない**（API側で `f_slot_type = 1` を予約対象から除外）。

#### 振替と通知の流れ
```
1. 管理者が振替操作（枠・時刻・スクリーンの変更、または中止）
   └ t_SCHEDULE.f_slot_id / f_start_time / f_screen_id を更新
2. t_SCHEDULE_CHANGE_LOG に変更前後を記録（監査・トラブル対応用）
3. 対象 t_SCHEDULE に紐づく t_RESERVATION を抽出
4. 各予約者へ t_NOTIFICATION を生成（枠振替/時刻変更/スクリーン変更/中止）
5. 通知手段：メール／PWAプッシュ／スマホ予約画面の通知表示
```
- 展示デモ想定：**管理者が振替 → 予約者スマホに「上映時刻/スクリーンが変わりました」が届く**様子を見せる。
- 座席は枠単位で移せるため、振替時は移動先枠の `t_SEAT_STOCK` を初期化して座席を割り当て直す。

---

### t_GOODS（グッズ・商品）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_goods_id | SERIAL | PK | 商品ID |
| f_goods_name | VARCHAR(200) | NOT NULL | 商品名 |
| f_goods_type | VARCHAR(50) | NOT NULL, DEFAULT '一般', CHECK | フード / ドリンク / グッズ / 一般 |
| f_price | INTEGER | NOT NULL | 単価（税込・円） |
| f_stock | INTEGER | NOT NULL, DEFAULT 0 | 在庫数量（`f_stock_unit`の単位で数える） |
| f_stock_unit | VARCHAR(10) | NOT NULL, DEFAULT '個' | 在庫の単位（例：個 / kg / 本）。商品ごとに固定 |
| f_stock_alert_threshold | INTEGER | NOT NULL, DEFAULT 10 | この数値以下で管理画面上「残りわずか」表示。0で「欠品」 |
| f_is_active | SMALLINT | NOT NULL, DEFAULT 1, CHECK(0,1) | 0:非表示 / 1:販売中 |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 登録日時 |

在庫バッジの判定式（アプリ側）：
```
f_stock = 0                        → 欠品
0 < f_stock <= f_stock_alert_threshold → 残りわずか
f_stock > f_stock_alert_threshold  → 十分
```

---

### t_ADMIN（管理者）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_admin_id | SERIAL | PK | 管理者ID |
| f_admin_code | VARCHAR(50) | NOT NULL, UNIQUE | ログインID |
| f_admin_name | VARCHAR(50) | NOT NULL | 表示名 |
| f_password | VARCHAR(255) | NOT NULL | bcryptハッシュ済みパスワード |
| f_role | VARCHAR(20) | NOT NULL, DEFAULT 'staff', CHECK | 権限区分。`manager`:支配人 / `accounting`:経理 / `staff`:スタッフ（制約名 `ck_admin_role`） |
| f_is_active | SMALLINT | NOT NULL, DEFAULT 1, CHECK(0,1) | 0:無効（ログイン不可） / 1:有効。設定画面（G06）で切り替える |
| f_last_login_at | TIMESTAMP | NULL可 | 最終ログイン日時（ログイン成功時に更新） |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 登録日時 |

`t_SCHEDULE_CHANGE_LOG.f_changed_by`、`t_GOODS_ORDER.f_staff_id`、`t_SCREENING_CONTRACT.f_created_by`、`t_DAILY_CLOSING.f_closed_by`、`t_SETTLEMENT.f_approved_by`、`t_ADMIN_LOG.f_admin_id` の参照先。

初期データ（schema.sql で投入。パスワードは bcrypt ハッシュ、3アカウント共通の開発用パスワード）：

| f_admin_code | f_admin_name | f_role |
|--------------|--------------|--------|
| admin | 支配人 | manager |
| acct01 | 経理 | accounting |
| staff01 | スタッフ | staff |

> 開発用パスワードの平文はリポジトリ（README・この資料を含む）には書かず、口頭／チーム内で共有する（docs/admin/02 方針5）。本番では必ず変更すること。

---

### t_GOODS_ORDER（フード・グッズ注文）

事前注文（座席予約とセットで1回の決済）・POS店頭販売（管理者画面での直接会計）・オンライン単体注文（goods.htmlの単体訪問モードから会員が予約なしで直接注文）の3種類を`f_order_type`で区別して同じテーブルで管理する。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_order_id | SERIAL | PK | 注文ID |
| f_reservation_id | INTEGER | NULL可, FK→t_RESERVATION | 事前注文の場合のみ紐付く予約。POS店頭販売・オンライン単体注文はNULL |
| f_member_id | INTEGER | NULL可, FK→t_MEMBER | オンライン単体注文（f_order_type=3）の注文者。他のtypeでは未設定 |
| f_order_type | SMALLINT | NOT NULL, CHECK(1,2,3) | 1:事前注文（予約紐付） / 2:POS店頭販売 / 3:オンライン単体注文 |
| f_order_code | VARCHAR(20) | NOT NULL, UNIQUE | 注文番号（画面表示：F-xxxxxx / G-xxxxxx） |
| f_total_amount | INTEGER | NOT NULL | 合計金額（税込・円） |
| f_payment_method | SMALLINT | NOT NULL, DEFAULT 1, CHECK(1,2,3) | 支払方法（t_RESERVATION.f_payment_methodと同じ区分：1クレジットカード/2電子マネー系/3現金） |
| f_order_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2,3) | 0:受付・調理/準備中 / 1:準備完了 / 2:受け渡し済み / 3:キャンセル |
| f_qr_code | VARCHAR(500) | NULL可, UNIQUE | 受け取り用QRコード（t_TICKET.f_qr_codeと同じ考え方、UUID） |
| f_ordered_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 注文受付日時 |
| f_delivered_at | TIMESTAMP | NULL可 | 受け渡し日時 |
| f_accepted_at | TIMESTAMP | NULL可 | 受理日時（物販画面で受理した時刻）。`f_order_status=0` かつ NULL ＝ **受付待ち** |
| f_staff_id | INTEGER | NULL可, FK→t_ADMIN | 対応した担当者（受理した管理者。POS は会計した管理者） |

POS店頭販売は会計と同時に受け渡しが完了するため、登録時点で`f_order_status=2`・`f_delivered_at=NOW()`・`f_accepted_at=f_ordered_at`とする想定。

事前注文（1）・オンライン単体注文（3）は `f_accepted_at=NULL` で登録され、G08 物販の「受付」で受理すると `f_accepted_at`・`f_staff_id` が入る（2026-12-15 追加。docs/admin/07_shop.md 4-8）。

---

### t_GOODS_ORDER_DETAIL（フード・グッズ注文明細）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_detail_id | SERIAL | PK | 明細ID |
| f_order_id | INTEGER | NOT NULL, FK→t_GOODS_ORDER | 注文ヘッダ |
| f_goods_id | INTEGER | NULL可, FK→t_GOODS | 固定カタログ商品に紐づく場合のみ設定。現状t_GOODSは未使用のため常にNULL |
| f_item_name | VARCHAR(200) | NOT NULL | 注文時点の商品名スナップショット |
| f_quantity | INTEGER | NOT NULL | 数量 |
| f_unit_price | INTEGER | NOT NULL | 注文確定時の単価スナップショット（税込・円） |
| f_category | VARCHAR(10) | NOT NULL, DEFAULT 'food', CHECK('food','goods') | 売上集計の区分。`food`:フード・ドリンク / `goods`:グッズ |

`f_category` はフード売上とグッズ売上を分けて集計するための列（日次締めの `f_food_sales`／`f_goods_sales`）。会員側の注文API（`POST /api/goods-orders`）は商品ごとに `category`（`food`／`goods`）を受け取って保存する（goods.html でカートに入れた商品の種類から決める。省略時は `food`）。本来は `t_GOODS.f_goods_type` で区別したいが、`f_goods_id` が現状 NULL のため当面は明細に区分を持たせる。

`t_RESERVATION_DETAIL.f_ticket_price`と同じ考え方で、後から`t_GOODS.f_price`が変わっても過去の注文履歴に影響しない。

goods.html（グッズ・売店ページ）の商品ウィザードはフレーバー・サイズ等を組み合わせた商品名（例：「ポップコーン M キャラメル」）を動的生成するハードコードカタログで、固定商品マスタのt_GOODSにSKU単位で対応していない。そのため`f_goods_id`は任意化し、`f_item_name`に注文時点の表示名をスナップショットとして保持する方式にしている（backend/internal/goodsorder参照）。

---

### t_SCREEN_INCIDENT（スクリーン障害）

雨漏り・嘔吐・機械トラブル・停電等でスクリーンが使用不可になった状態を記録する。`f_resolved_at`がNULLの行が存在する＝そのスクリーンは現在使用不可、という判定にする。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_incident_id | SERIAL | PK | 障害ID |
| f_screen_id | INTEGER | NOT NULL, FK→t_SCREEN | 対象スクリーン |
| f_incident_type | VARCHAR(50) | NOT NULL | 障害種別（雨漏り／嘔吐／機械トラブル／停電 等） |
| f_occurred_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 発生日時 |
| f_resolved_at | TIMESTAMP | NULL可 | 解除日時（NULL=対応中） |
| f_reported_by | INTEGER | NULL可, FK→t_ADMIN | 発生登録した管理者 |
| f_resolved_by | INTEGER | NULL可, FK→t_ADMIN | 解除操作をした管理者 |

障害発生中のスクリーンに割り当てられている`t_SCHEDULE`は、他スクリーン・予備枠への振替対象として扱う（`t_SCHEDULE_CHANGE_LOG`に記録）。

---

### t_DISTRIBUTOR（配給会社）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_distributor_id | SERIAL | PK | 配給会社ID |
| f_name | VARCHAR(100) | NOT NULL | 会社名 |
| f_contact_name | VARCHAR(50) | NULL可 | 担当者名 |
| f_email | VARCHAR(255) | NULL可 | 連絡先メールアドレス |
| f_phone | VARCHAR(20) | NULL可 | 連絡先電話番号 |
| f_is_active | SMALLINT | NOT NULL, DEFAULT 1, CHECK(0,1) | 0:取引停止 / 1:取引中 |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 登録日時 |

---

### t_SCREENING_CONTRACT（上映契約）

作品ごとに配給会社と結ぶ上映契約。配給精算（t_SETTLEMENT）の計算元。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_contract_id | SERIAL | PK | 契約ID |
| f_movie_id | INTEGER | NOT NULL, FK→t_MOVIE | 対象作品 |
| f_distributor_id | INTEGER | NOT NULL, FK→t_DISTRIBUTOR | 配給会社 |
| f_start_date | DATE | NOT NULL | 契約開始日（上映開始日） |
| f_end_date | DATE | NOT NULL | 契約終了日 |
| f_revenue_share | NUMERIC(5,2) | NOT NULL, CHECK(0〜100) | 歩合率（%）。例：50.00 |
| f_minimum_guarantee | INTEGER | NOT NULL, DEFAULT 0 | 最低保証額（円） |
| f_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2) | 0:有効 / 1:終了 / 2:打ち切り |
| f_note | VARCHAR(255) | NULL可 | 備考 |
| f_created_by | INTEGER | NULL可, FK→t_ADMIN | 登録した管理者 |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 登録日時 |

CHECK制約: `ck_contract_period`（`f_start_date <= f_end_date`）
インデックス: `idx_contract_movie (f_movie_id)`、`idx_contract_period (f_start_date, f_end_date)`

同じ作品で期間が重なる有効な契約はアプリ側で弾く（延長は「終了日の変更」か「前の契約を終了して新契約」）。1作品に契約が複数ある場合は、契約ごとに上映日で振り分けて集計する。

**`t_MOVIE.f_is_showing` は契約から自動判定する**（管理API `adminmovies`。有効な契約の期間内なら 1、契約なし・期間外なら 0。一覧表示時と契約の登録・更新時に更新）。既存の11作品が利用者側から消えないよう、schema.sql・マイグレーションに **配給会社4社と上映契約のシード** を入れている（上映中の6作品＝公開日〜DB作成日+90日、未公開の5作品＝DB作成日+30日〜+120日。いずれも `CURRENT_DATE` 基準）。期限が来たら管理画面（G03）で契約を延長すること。

---

### t_DAILY_CLOSING（日次締め）

その日の売上を種別ごとに集計し、**確定値として保存**する（後から予約が変わっても締めた数字は変わらない）。1日1行。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_closing_date | DATE | PK | 締めた営業日 |
| f_ticket_sales | INTEGER | NOT NULL | チケット売上（円） |
| f_food_sales | INTEGER | NOT NULL | フード売上（円。`t_GOODS_ORDER_DETAIL.f_category='food'`） |
| f_goods_sales | INTEGER | NOT NULL | グッズ売上（円。`f_category='goods'`） |
| f_ticket_count | INTEGER | NOT NULL | 販売枚数 |
| f_admission_count | INTEGER | NOT NULL | 入場者数 |
| f_closed_by | INTEGER | NOT NULL, FK→t_ADMIN | 締めた管理者 |
| f_closed_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 締め日時 |

締め解除（manager のみ）= 行を削除し、`t_ADMIN_LOG` に記録する。

---

### t_SETTLEMENT（配給精算）

契約×対象月ごとの配給会社への支払額。支払額 = max(興収 × 歩合率, 最低保証額)。

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_settlement_id | SERIAL | PK | 精算ID |
| f_contract_id | INTEGER | NOT NULL, FK→t_SCREENING_CONTRACT | 対象契約 |
| f_target_month | DATE | NOT NULL | 対象月の1日（例：2026-12-01） |
| f_box_office | INTEGER | NOT NULL | 興収（その契約・その月、円） |
| f_admission_count | INTEGER | NOT NULL | 入場者数 |
| f_revenue_share | NUMERIC(5,2) | NOT NULL | 計算時点の歩合率（スナップショット） |
| f_payment_amount | INTEGER | NOT NULL | 支払額（円） |
| f_status | SMALLINT | NOT NULL, DEFAULT 0, CHECK(0,1,2) | 0:下書き / 1:確定 / 2:支払済 |
| f_approved_by | INTEGER | NULL可, FK→t_ADMIN | 承認した管理者（支配人） |
| f_approved_at | TIMESTAMP | NULL可 | 承認日時 |
| f_paid_at | TIMESTAMP | NULL可 | 支払日時 |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 作成日時 |

UNIQUE制約: `(f_contract_id, f_target_month)`（同じ契約・同じ月の精算は1件）

---

### t_ADMIN_LOG（操作ログ）

| カラム | 型 | 制約 | 説明 |
|--------|----|------|------|
| f_log_id | SERIAL | PK | ログID |
| f_admin_id | INTEGER | NOT NULL, FK→t_ADMIN | 操作した管理者 |
| f_action | VARCHAR(50) | NOT NULL | 操作種別（`login` / `contract.create` / `closing.undo` 等） |
| f_target | VARCHAR(100) | NULL可 | 操作対象（`contract:12` 等） |
| f_detail | TEXT | NULL可 | 変更前後のJSONなど |
| f_created_at | TIMESTAMP | NOT NULL, DEFAULT NOW | 操作日時 |

インデックス: `idx_admin_log_created (f_created_at)`

Go からは `adminauth.WriteLog(db, adminID, action, target, detail)` で1行追加する（docs/admin/06 の 5）。

---

## 7. ステータスコード一覧

| テーブル | カラム | 値 |
|----------|--------|----|
| t_MOVIE | f_is_showing | `0`:終映 / `1`:上映中 |
| t_SCHEDULE | f_status | `0`:販売中 / `1`:満席 / `2`:中止 |
| t_RESERVATION | f_payment_method | `1`:クレジットカード / `2`:QR決済 / `3`:窓口 |
| t_RESERVATION | f_payment_status | `0`:未払 / `1`:支払済 / `2`:返金済 |
| t_RESERVATION | f_reservation_status | `0`:予約中 / `1`:発券済 / `2`:キャンセル |
| t_TICKET | f_ticket_status | `0`:未発券 / `1`:発券済 / `2`:入場済 / `3`:無効 |
| t_SEAT_STOCK | f_stock_status | `0`:空席 / `1`:予約済 / `2`:使用不可 / `3`:仮押さえ中 |
| t_SLOT | f_slot_type | `0`:通常枠 / `1`:予備枠（振替専用） |
| t_SCHEDULE_CHANGE_LOG | f_change_type | `1`:枠振替 / `2`:時刻変更 / `3`:スクリーン変更 / `4`:中止 |
| t_NOTIFICATION | f_type | `1`:枠振替 / `2`:時刻変更 / `3`:スクリーン変更 / `4`:中止 |
| t_NOTIFICATION | f_is_read | `0`:未読 / `1`:既読 |
| t_GOODS_ORDER | f_order_type | `1`:事前注文（予約紐付） / `2`:POS店頭販売 / `3`:オンライン単体注文 |
| t_GOODS_ORDER | f_order_status | `0`:受付・調理/準備中 / `1`:準備完了 / `2`:受け渡し済み / `3`:キャンセル |
| t_GOODS_ORDER_DETAIL | f_category | `food`:フード・ドリンク / `goods`:グッズ |
| t_ADMIN | f_role | `manager`:支配人 / `accounting`:経理 / `staff`:スタッフ |
| t_ADMIN | f_is_active | `0`:無効 / `1`:有効 |
| t_DISTRIBUTOR | f_is_active | `0`:取引停止 / `1`:取引中 |
| t_SCREENING_CONTRACT | f_status | `0`:有効 / `1`:終了 / `2`:打ち切り |
| t_SETTLEMENT | f_status | `0`:下書き / `1`:確定 / `2`:支払済 |

---

## 8. セキュリティ注意事項

### パスワード
- `f_password` は必ずアプリ層で **bcrypt**（コスト係数 10 以上推奨）でハッシュ化してから INSERT する
- 生パスワードは絶対に保存しない・ログに出力しない

### JWT
- 秘密鍵は環境変数 `JWT_SECRET` で管理する（コードにハードコード禁止）
- 有効期限（`exp`）は24時間程度に設定する
- トークンはクライアント側で `httpOnly Cookie` に保存するのが推奨（XSS対策）

### QRコード
- `f_qr_code` は **UUID v4**（`github.com/google/uuid`）等の推測困難な値を使用する
- 連番や予約IDをそのまま使わない

### DB接続情報
- ホスト・ユーザー・パスワードは環境変数で管理する
- コード・リポジトリにハードコードしない

```bash
# .env（gitignoreに追加すること）
DB_HOST=localhost
DB_PORT=5432
DB_NAME=hal_cinema
DB_USER=hal_user
DB_PASSWORD=xxxxxx
JWT_SECRET=xxxxxx
```

---

## 9. セットアップ手順

```bash
# 1. PostgreSQLにデータベースを作成
createdb hal_cinema

# 2. スキーマ（DDL）を流す
psql hal_cinema < schema.sql

# 3. 接続確認
psql -d hal_cinema -c "\dt"
```

### 既存DBへのマイグレーション（2026-12-15 追加分）

`schema.sql` は DB ボリュームを新しく作ったときにしか流れない。すでにデータが入っている DB には `note/migration_20261215_admin.sql` を流して、t_ADMIN の変更・`f_category`・新規5テーブル・初期管理者を追加する（何度流しても同じ結果になる）。実行方法と事前確認（manager／accounting／staff 以外のロールが残っていないか）はファイル先頭のコメントを参照。

### 接続情報

| 項目 | 値 |
|------|----|
| host | localhost |
| port | 5432 |
| database | hal_cinema |
| user | 環境変数 `DB_USER` |
| password | 環境変数 `DB_PASSWORD` |

---

## 変更記録

| 日付 | 内容 | 担当 |
|------|------|------|
| 2026-06-23 | DATABASE.md 初版作成（テーブル定義・JWT説明・アーキテクチャ） | Claude Code |
| 2026-07-10 | 枠方式へ移行する設計を追加（t_SLOT / t_SCHEDULE_CHANGE_LOG / t_NOTIFICATION、予備枠・振替・通知の運用ルール、t_SCHEDULE に f_slot_id 追加） | Claude Code |
| 2026-09-01 | t_GOODS に f_stock_unit（在庫単位）・f_stock_alert_threshold（残りわずかしきい値、商品ごと）を追加。t_GOODS のテーブル定義をDATABASE.mdに追記 | Claude Code |
| 2026-09-01 | 管理者画面（admin/）のDB設計を追加：t_ADMIN（管理者アカウント）、t_GOODS_ORDER・t_GOODS_ORDER_DETAIL（フード・グッズの事前注文＋POS店頭販売）、t_SCREEN_INCIDENT（スクリーン障害管理）を新設。t_RESERVATION に f_guest_name（ゲスト予約の氏名）を追加 | Claude Code |
| 2026-09-01 | 設計のみでschema.sqlに未実装だったt_SLOT／t_SCHEDULE_CHANGE_LOG／t_NOTIFICATIONを実装。t_SCHEDULE に f_slot_id 列を追加（f_changed_by は t_ADMIN へのFKとして実装） | Claude Code |
| 2026-12-15 | 管理者バックエンド統合（docs/admin/02・06）：t_DISTRIBUTOR／t_SCREENING_CONTRACT／t_DAILY_CLOSING／t_SETTLEMENT／t_ADMIN_LOG を新設。t_ADMIN にロールのCHECK（manager／accounting／staff）・f_is_active・f_last_login_at を追加し、初期管理者（admin／acct01／staff01）を投入。t_GOODS_ORDER_DETAIL に f_category を追加。ステータス一覧の f_order_type に 3 を追記。入場記録時の状態更新ルールを追記。既存DB用に note/migration_20261215_admin.sql を追加 | Claude Code |
| 2026-12-15 | t_GOODS_ORDER に f_accepted_at（受理日時）を追加し、物販の「受付待ち」＝ f_order_status=0 かつ f_accepted_at IS NULL と定義。配給会社4社・既存11作品の上映契約のシードを追加し、t_MOVIE.f_is_showing を契約から自動判定（契約なし＝0）に統一。会員側の注文APIで t_GOODS_ORDER_DETAIL.f_category を保存するよう変更。既存DBは note/migration_20261215_admin.sql（9・10 を追記）で反映 | Claude Code |
