# 映画情報管理システム — 管理者バックエンド統合（HALCinema-plus 取り込み）

作成日：2026-12-15 ／ ブランチ：`feat/backend-integration`（`feat/admin-gate-screen` から作成） ／ 前工程：[02](02_design-distribution-sales-auth.md) → [03](03_screen-design.md) → [05](05_gate.md)

別作業コピー **HALCinema-plus** で作られた管理者向け Go バックエンド（Agent 1〜4）を、本システムに取り込む前に仕様書と突き合わせた結果と、直す作業の分担をまとめる。

---

## 1. HALCinema-plus の中身

| パッケージ | API | 内容 |
|-----------|-----|------|
| `adminauth`（Agent 1） | `POST /api/admin/auth/login`、`GET /api/admin/me` | bcrypt ログイン、管理者 JWT（2時間）、`AdminOnly`／`RequireRoles` |
| `adminoperations`（Agent 2） | `GET /api/admin/reservations`、`GET /api/admin/slots` | 予約一覧・上映枠一覧（取消・枠変更は 501／常にロールバック） |
| `adminticket`（Agent 3） | `POST /api/admin/tickets/lookup` | QR 照合のみ（判定なし・入場記録なし）、レート制限 |
| `admincommerce`（Agent 4） | `GET /api/admin/commerce/orders`、`/notifications` | 注文・通知一覧（更新・送信は 501） |
| `admin/admin-login.js`・`admin-common.js` | — | モック API → Go API（JWT）への切り替え |

- 既存パッケージ（auth・movies・reservations など）は本システムと同一。
- **chi のバージョン違い**：本システムは `go-chi/chi v1.5.5`、Plus は `chi/v5`。import を `github.com/go-chi/chi` に直せば `go build`・`go test` とも通る（確認済み）。
- Plus の資料は API 登録先を `backend/api.go` と書いているが、本システムでは `backend/cmd/api/api.go`。

## 2. 仕様書との突き合わせ

### 合っている
- ログイン API のパス、ロール 3 種（manager／accounting／staff）、会員 JWT を管理 API で拒否、bcrypt、`JWT_SECRET`、フロントの `hal_admin_token`＋`/api/admin/me`、窓口のロール（manager・staff）。

### ずれている

| 項目 | 仕様書 | Plus |
|------|-------|------|
| JWT の有効期限・claims | 8時間、`typ:"admin"`、`role` を含む（02-A） | 2時間、`token_type:"admin"` |
| 無効アカウント | 設定画面で無効化できる（02・03 G06） | 無効化の判定なし |
| 窓口 API | `/api/admin/gate/...` で照会（QR または予約番号）・判定・入場記録・一覧・座席マップ・座席変更（05 4-5） | QR 照合のみ、判定は常に `manual_review_required`、入場は 501 |
| 予約一覧・取消 | 02 で対象外 | 作成済み |
| 注文・通知一覧 | API 一覧に無い（物販 G08 は次工程） | 作成済み |
| 状態値 | **DATABASE.md と 05 4-6（2026-12-15 決定）で確定済み** | 「未確定」として更新系をすべて停止 |

### 仕様にあって未実装（三次開発の本体）
G02 ダッシュボード、G03 作品・配給・契約、G05 売上・日次締め・配給精算、G06 管理者アカウント、操作ログ。→ 今回は着手しない（DB を先に用意する）。

## 3. データベース設計の問題

02 の「実装順 1：DDL 追加」が **schema.sql・DATABASE.md とも未反映**だった。

- 未作成：`t_DISTRIBUTOR`、`t_SCREENING_CONTRACT`、`t_DAILY_CLOSING`、`t_SETTLEMENT`、`t_ADMIN_LOG`
- `t_ADMIN`：ロールの CHECK、`f_is_active`、`f_last_login_at` が無い。初期管理者の INSERT も無い（API ではログインできない）
- `t_GOODS_ORDER_DETAIL.f_category`（food／goods）が無い
- DATABASE.md：`t_ADMIN.f_role` の説明が「将来の権限分けに備えた予備項目」のまま、状態値一覧の `f_order_type` に 3 が無い

## 4. 取り込み方針

| 対象 | 方針 |
|------|------|
| `adminauth` | 取り込む。仕様（02-A）に合わせて直す |
| `adminticket` | 取り込まない。05 4-5 の窓口 API を新パッケージ `admingate` として作り直す |
| `adminoperations`・`admincommerce` | 今回は取り込まない（02 の対象外・次工程）。Plus 側に保管 |
| `admin/*.js` の API 切り替え | **今回は見送り**。全員が Go API＋DB＋初期管理者を用意できてから切り替える（今切り替えるとモック開発サーバーで管理画面に入れなくなる） |

## 5. 作業分担（並行作業。触るファイルを分ける）

| 担当 | 作業 | 触ってよいファイル |
|------|------|------------------|
| **Agent DB** | 02 の DDL を schema.sql に追加、t_ADMIN 変更、`f_category`、初期管理者（bcrypt）、既存 DB 用マイグレーション、DATABASE.md 更新 | `schema.sql`、`DATABASE.md`、`note/migration_20261215_admin.sql`（新規） |
| **Agent AUTH** | `adminauth` を 02-A に合わせる（8時間、`typ`／`role`、`f_is_active`、`f_last_login_at`、ログイン時の操作ログ、`WriteLog` 共通関数）。会員 `jwtMiddleware` の panic 修正、CORS に PATCH 追加 | `backend/internal/adminauth/`、`backend/cmd/api/middleware.go` |
| **Agent GATE** | `backend/internal/admingate/` 新規（05 4-1〜4-6 の判定・入場記録・一覧・座席マップ・座席変更）、`adminticket` 削除 | `backend/internal/admingate/`、`backend/internal/adminticket/`（削除） |
| **取りまとめ** | `cmd/api/api.go` へのルート登録、全体ビルド・テスト、この資料・AGENTS.md の記録 | `backend/cmd/api/api.go`、`AGENTS.md`、本資料 |

### 担当間の約束（インターフェース）
- `adminauth.AdminOnly(db)`、`adminauth.RequireRoles(roles...)`、`adminauth.PrincipalFromContext(ctx)`（`Principal{ID, Role, Code}`）のシグネチャは変えない。
- `adminauth.WriteLog(db *gorm.DB, adminID int64, action, target string, detail any) error` を AUTH が追加し、GATE が使う（`t_ADMIN_LOG` に1行）。
- `t_ADMIN_LOG` の列は 02 の DDL どおり（`f_admin_id`、`f_action`、`f_target`、`f_detail`、`f_created_at`）。

## 6. チームに確認したいこと

1. 入場時に `t_RESERVATION.f_reservation_status` も変えるか（予約の「1:発券済」とチケットの「1:発券済」が重複している）。→ 今回は **チケットだけ 2:入場済** にし、予約の状態は変えない。
2. 管理画面 JS を Go API に切り替える時期（モック開発サーバーとの併用方法）。
3. CORS が全オリジン許可（`*`）のまま。本番の配置（同一オリジンか別オリジンか）。
4. JWT を sessionStorage に置く方式（XSS 対策として HttpOnly Cookie にするか）。
5. Plus の `adminoperations`（予約一覧・枠変更）・`admincommerce`（注文・通知一覧）を次工程で使うか。

## 7. 実施結果（2026-12-15）

### 7-1. Agent DB
| ファイル | 内容 |
|---------|------|
| `schema.sql` | t_ADMIN に `f_is_active`・`f_last_login_at`・`ck_admin_role`。t_GOODS_ORDER_DETAIL に `f_category`。新規 23〜27：`t_DISTRIBUTOR`／`t_SCREENING_CONTRACT`／`t_DAILY_CLOSING`／`t_SETTLEMENT`／`t_ADMIN_LOG`。初期管理者 `admin`（manager）・`acct01`（accounting）・`staff01`（staff）を bcrypt で INSERT |
| `note/migration_20261215_admin.sql` | **既存 DB 用**（データを残したまま適用）。何度流しても同じ結果。実行手順はファイル先頭のコメント |
| `DATABASE.md` | 上記テーブル定義・ER・ステータス一覧（`f_order_type=3` の追記を含む）・t_ADMIN の説明更新・入場ルールの注記・変更記録 |

- 初期管理者のパスワード（3人共通）は **ファイルに書いていない**。チーム内で口頭共有（02 方針5）。

### 7-2. Agent AUTH（`backend/internal/adminauth/`、`backend/cmd/api/middleware.go`）
- 管理者 JWT：HS256、`{admin_id, role, typ:"admin", iat, nbf, exp:+8h}`。`typ` が無い・違うトークンは拒否。
- ログイン：無効アカウント（`f_is_active=0`）も ID 不明・パスワード違いと同じ 401（M01）。ID 不明でも bcrypt 照合をして応答時間をそろえる。成功時に `f_last_login_at` 更新＋操作ログ `login`。
- `AdminOnly`・`/api/admin/me`：毎回 DB から管理者を読む（ロールは DB の値が正）。無効なら 401。
- `WriteLog(db, adminID, action, target, detail)` を追加（`t_ADMIN_LOG` に記録）。
- 会員 `jwtMiddleware`：管理者トークンで panic（500）していたのを 401 に修正。HS256 のみ許可。`optionalJWTMiddleware` は管理者トークンをゲスト扱い。CORS に PATCH を追加（オリジン `*` は未決のまま）。

### 7-3. Agent GATE（`backend/internal/admingate/` 新規、`adminticket` 削除）
05 の 4-1〜4-6 に合わせた窓口 API。すべて管理者 JWT＋ manager／staff。

| メソッド | パス | 内容 |
|---------|------|------|
| GET | `/api/admin/gate/schedules?date=` | その日の上映回（初期選択＝これから始まる一番近い回） |
| GET | `/api/admin/gate/tickets/{key}` | 照会。key は QR／予約番号（`HAL`＋14桁、モックの `HAL-`＋6桁も可）。判定 `ok`／`already_entered`／`cancelled`／`out_of_time`（`not_today`／`ended`／`too_early`／`too_late`）、見つからなければ 404 |
| POST | `/api/admin/gate/tickets/lookup` | 照会（本文 `{"key":...}`）。**QR が URL＝アクセスログに残らないので、スキャナはこちらを使う** |
| POST | `/api/admin/gate/tickets/{id}/enter` | 入場記録。チケット 0／1 → 2・`f_used_at`。二重入場は 409。予約の状態は変えない。ログ `gate.enter` |
| GET | `/api/admin/gate/schedules/{id}/reservations?status=&q=` | 上映回の予約一覧・入場人数 |
| GET | `/api/admin/gate/schedules/{id}/seats?reservation_id=` | 座席マップ（期限切れの仮押さえは空席） |
| PATCH | `/api/admin/gate/reservations/{id}/seats` | 座席変更（`{"seat_ids":[...]}`）。取られていたら 409。ログ `gate.seat_change` |

- 入場できる時間：開始15分前〜開始30分後（両端含む、Asia/Tokyo）。終了時刻＝開始＋`t_MOVIE.f_duration`（NULL なら120分）。

### 7-4. 取りまとめ
- `backend/cmd/api/api.go` に `/api/admin/auth/login`・`/api/admin/me`・`admingate.RegisterRoutes` を登録。
- `go build ./...`・`go vet ./...`・`go test -count=1 ./...` すべて成功（adminauth 12件・cmd/api 3件・admingate 49件）。

### 7-5. まだ確認できていないこと（NOT RUN）
Docker が起動していない環境で作業したため、**SQL は一度も実行していない**（目視レビューのみ）。マージ前に次を行うこと。

1. `docker compose down -v && docker compose up -d --build`（新規 DB）と、既存 DB へのマイグレーション適用の両方で SQL が通ること
2. 初期管理者でログイン → `/api/admin/me` 200、トークン無し 401、accounting で窓口 API 403
3. 窓口：照会の判定、入場記録 → 再照会で入場済み、二重入場 409、座席変更・取られた席 409
4. 会員側の回帰：ログイン・予約・マイページ・グッズ注文

### 7-6. 作業中に新しく分かった確認事項（6 章の続き）
6. `reservations.CreateReservation` はチケットを `f_ticket_status=1`（発券済）で作っており、05 4-6-1 の決定（予約時は 0）と違う。窓口は 0・1 どちらでも入場できるので動作に支障はない。直すか決める。
7. 予約番号の実際の形式は `HAL`＋14桁（例 `HAL20261215143000`）で、モックの `HAL-`＋6桁と違う。API はどちらでも照会できる。gate.js を API に切り替えるときに表示を合わせる。
8. 操作ログの書き込みは入場・座席変更と同じトランザクションのため、マイグレーション前の DB では窓口 API が 500 になる。
9. 窓口の照会にレート制限は無い（旧 adminticket にはあった）。ログイン失敗の回数制限も無い。次工程で検討。
10. 初期管理者は 3人のみ。04・05 に出てくる `manager02`・`staff02` は必要なら追加する。

---

## 8. 第2弾：三次開発の残り機能（2026-12-15）

7 章のあと、仕様書にあって手つかずだった機能を 4 エージェントで並行実装した。

### 8-1. 方針
- G02〜G06 は **モック画面はすでにある**（`admin/index.html`・`movies.html`・`schedule.html`・`sales.html`・`settings.html`）。今回は **バックエンド API を実装**し、応答の項目名はモック（`seed.json`・各画面の JS）に合わせた。画面の API 切り替えは管理画面 JS の切り替え（6 章の 2）と一緒に行う。
- G08 物販は G07 と同じく **モック画面**として作る。
- 発券は 05 の決定（G07・G08 のあとで検討）により今回は対象外。
- schema.sql は変更しない。必要な変更は提案として 8-4 に記録する。

| 担当 | 作ったもの | ファイル |
|------|-----------|---------|
| Agent MOVIES | G03 作品・配給・契約 API、G04 の作品候補（`?showable_on=`） | `backend/internal/adminmovies/` |
| Agent SALES | G02 ダッシュボード、G05 売上・日次締め・配給精算・CSV | `backend/internal/adminsales/` |
| Agent ADMINS | G06 管理者アカウント API | `backend/internal/adminusers/` |
| Agent SHOP | G08 物販モック画面、サイドバー差し替え、`food.html`・`goods.html` 削除 | `admin/shop.html`・`shop.js`、`data/admin/shop-sample.json`、[07_shop.md](07_shop.md) |
| 取りまとめ | `api.go` へのルート登録、全体ビルド・テスト、記録 | `backend/cmd/api/api.go`、本資料、AGENTS.md |

### 8-2. 追加した API（すべて管理者 JWT 必須・書き込みは `t_ADMIN_LOG` に記録）

| メソッド | パス | ロール | 内容 |
|---------|------|-------|------|
| GET | `/api/admin/dashboard?date=` | 全員 | 売上速報（チケット／フード／グッズ）、前週同曜日、上映一覧、上映中作品、未締め日、契約アラート、在庫アラート |
| GET | `/api/admin/sales?from=&to=&group=day\|movie\|screen` | manager, accounting | 売上集計（最大366日） |
| GET | `/api/admin/closings?month=` | manager, accounting | 日次締めタブ用の月一覧（画面のため追加） |
| POST／DELETE | `/api/admin/closings/{date}` | 締め：manager, accounting／解除：manager | 日次締め（二重締めは 409）・締め解除 |
| POST | `/api/admin/settlements/calculate?month=` | manager, accounting | 精算の下書き作成（確定・支払済は上書きしない）、未締め日があれば M09 警告 |
| GET | `/api/admin/settlements?month=`、`/export?month=` | manager, accounting | 一覧／CSV（UTF-8 BOM、数式インジェクション対策） |
| PATCH | `/api/admin/settlements/{id}` | manager | 承認（0→1）・支払済（1→2） |
| GET／POST | `/api/admin/movies`（`?showable_on=` `?status=`） | manager | 作品一覧（公開状態を自動判定し `f_is_showing` 更新）・登録 |
| PATCH／DELETE | `/api/admin/movies/{id}` | manager | 更新・削除（上映枠や精算があれば 409） |
| GET／POST／PATCH | `/api/admin/distributors`、`/{id}` | manager | 配給会社 |
| GET／POST／PATCH | `/api/admin/contracts`、`/{id}` | manager | 契約。期間重複は 409（M05）、短縮・打ち切りで M06 警告、`?dry_run=1` で保存せず確認 |
| GET／POST／PATCH | `/api/admin/admins`、`/{id}` | manager | 管理者アカウント。自分のロール変更・無効化は 409（M11）、最後の有効な manager は外せない |

- 精算：支払額 = max(興収 × 歩合率（円未満四捨五入）, 最低保証)。作品×上映日ごとに期間内の契約へ振り分け。
- 管理者のパスワード：8文字以上・英字と数字を含む・72バイト以下・管理者IDと同じ文字列は不可、bcrypt コスト 10。

### 8-3. 結果
- `go build ./...`・`go vet ./...`・`go test -count=1 ./...` すべて成功（adminmovies 26件・adminsales 21件・adminusers 15件を追加）。
- 全パッケージを同じルーターに登録して **管理者ルート 31 本**が競合なく登録されることを確認。
- **SQL は今回も未実行**（Docker 未起動）。7-5 の確認に加えて、作品・契約の CRUD、締め・精算・CSV、管理者アカウントの追加・無効化を実 DB で確認すること。

### 8-4. 確認事項・スキーマ変更の提案

| # | 内容 | 提案 |
|---|------|------|
| 11 | `goodsorder` が `f_category` を入れていないため、**グッズ売上が 0（全部フード扱い）**になる | goodsorder で商品の種別から `f_category` を入れる（要修正） |
| 12 | `goodsorder` の `f_ordered_at` がサーバー時刻のまま。サーバーが UTC だと注文日が 9時間ずれる | JST で保存するか DB の `CURRENT_TIMESTAMP` に統一 |
| 13 | 最低保証を「契約×月」ごとに適用している。2か月にまたがる契約は最低保証が 2回かかる | 契約全体で 1回にするか決める |
| 14 | `t_SETTLEMENT` に最低保証額の控えが無く、確定後に契約を変えると一覧の `mg` が変わる | `t_SETTLEMENT.f_minimum_guarantee` を追加 |
| 15 | `t_DAILY_CLOSING` に座席数が無く、締めた日の稼働率が出ない | 座席数の列を追加するか検討 |
| 16 | 精算を承認した月の締め解除を止めていない | 止めるなら 409 にする |
| 17 | staff にもダッシュボードの売上を返している（03 の要相談 1 が未決） | 決定に合わせて隠す |
| 18 | ダッシュボードの清掃・シフト・設備不具合・入荷履歴は DB に元データが無い（`unsupported` で返す） | テーブルを作るか決める |
| 19 | 作品の論理削除用の列が無く、上映枠がある作品は削除できない（409） | `t_MOVIE.f_is_hidden` を追加し、利用者側 API でも除外 |
| 20 | 契約が無い作品は `f_is_showing` を変えない（既存の作品には契約データが無く、0 にすると利用者側から全作品が消えるため） | シードに配給会社・契約を入れるか決める |
| 21 | `t_MOVIE.f_duration`：DATABASE.md は NOT NULL、schema.sql は NULL 可 | どちらかに揃える（API は登録時必須） |
| 22 | ポスター画像のアップロードは未対応（`f_poster_slug` の文字列のみ） | 次工程 |
| 23 | 管理者のパスワード変更後も発行済みトークンは最長 8時間有効 | 必要ならトークン世代の列を追加 |
| 24 | 管理者IDの重複判定は大文字小文字を区別しない（API）が、DB の一意制約は区別する | `UNIQUE INDEX ON t_ADMIN (LOWER(f_admin_code))` |
| 25 | `last_login_at` などの日時は DB の値そのまま（タイムゾーンが DB 設定に依存） | 日時の保存方法を揃える |
| 26 | `settings.js` は自分の判定を sessionStorage の ID で行っている | API 切り替え時に `/api/admin/me` の `code` と比べる |
| 27 | `f_ordered_at` にインデックスが無い | データが増えたら追加 |

### 8-5. G08 物販（Agent SHOP）
詳細は [07_shop.md](07_shop.md)。

- `admin/shop.html`・`shop.js` を新規作成（フード／グッズ切替、受付・受理中・在庫・POS・履歴、受け取り照会、メッセージ M30〜M39）。テストデータは `data/admin/shop-sample.json`（注文31件、seed.json は未変更）、変更はブラウザの localStorage に保存。
- 全画面のサイドバー「物販」のリンク先を `shop.html` に変更し、`admin/food.html`・`admin/goods.html` を削除。
- 開発サーバー＋ヘッドレス Chrome で約40項目を確認、JS エラーなし、390px 幅で横スクロールなし。

| # | 内容 |
|---|------|
| 28 | 「受付待ち」を表す列が DB に無い。モックでは「状態0で担当者（`f_staff_id`）が空」を受付待ちとした。`f_accepted_at` を追加する案あり（07 の 4-8） |
| 29 | 物販 API（`/api/admin/shop/*`）は 02 の API 一覧に未記載。バックエンドとすり合わせが必要 |
| 30 | 古い記述が残っている：`docs/admin/00_admin-screens-current.txt`、`04_管理者画面レビューガイド.md` の 4-8、`admin-common.js` の `QR_DEMO_BY_PAGE.food／goods`（未使用） |

### 8-6. 確認事項の対応（2026-12-15）

| # | 対応 |
|---|------|
| 11 グッズ売上が 0 | **解決**。`js/goods.js` でカートに入れるときに商品の種類から `category`（`food`／`goods`）を決め、`html/payment.html` から `POST /api/goods-orders` に送る。`goodsorder` は `f_category` に保存（省略時 `food`、それ以外の値は 400）。`GET /api/me/goods-orders/{id}` も `category` を返す |
| 20 契約の無い作品 | **解決**。配給会社4社と既存11作品の上映契約をシードに追加（上映中の6作品＝公開日〜DB作成日+90日、未公開の5作品＝+30日〜+120日、`CURRENT_DATE` 基準）。`adminmovies` は 02 B のとおり **契約なし＝0** に変更。**シード期限（+90日）が来たら G03 で契約を延長すること** |
| 28 受付待ちの列 | **解決**。`t_GOODS_ORDER.f_accepted_at`（受理日時）を追加。受付待ち＝`f_order_status=0` かつ `f_accepted_at IS NULL`。受理で日時と `f_staff_id` を入れる。POS は注文時刻を入れる。既存行は準備完了・受け渡し済み・POS のみ注文時刻で補完 |

- schema.sql・`note/migration_20261215_admin.sql`（9・10 を追記）・DATABASE.md を更新。
- 新たに分かったこと（31）：**AI チャットボットで予約したあとに goods.html で注文する経路は、もともと `POST /api/goods-orders` を呼んでおらず、グッズ注文が DB に保存されていない**（`html/payment.html` の最後の分岐が予約データを更新して ticket.html に進むだけ）。売上にも出ない。別途修正が必要。
- （別セッション halcinema-plus-30 の報告）使い捨ての Postgres で実際に API を動かしたところ、`GET /api/admin/gate/schedules` が常に 500（invalid schedule time）になる不具合が見つかり修正された（`admingate/schedules.go`：小文字の構造体を埋め込んでいたため GORM が列を読まなかった）。ほかの admin パッケージには同じ書き方が無いことを確認済み。クラウド（Vercel＋fly.io＋Supabase）での管理画面の切り替えは [08_cloud-deploy.md](08_cloud-deploy.md) を参照。
