# 管理者画面をクラウドで動かす（Vercel ＋ fly.io ＋ Supabase）

作成日：2026-12-15 ／ ブランチ：`feat/backend-integration` ／ 前工程：[06](06_backend-integration.md)

本サイト（利用者画面）と同じサーバー構成で、管理者画面（`admin/`）も動かせるようにした。
この資料は「何を変えたか」と「本番に出すときの手順（代表者向け）」をまとめる。

---

## 1. 構成

```
ブラウザ
  │  https://halcinema.vercel.app/admin/login.html   ← 画面（HTML/CSS/JS）は Vercel
  ▼
Go API  https://halcinema-api.fly.dev/api/admin/*      ← fly.io（backend/）
  ▼
PostgreSQL                                             ← Supabase
```

- 利用者画面と同じく、API の URL は `js/config.js` が決める（`localhost` なら `http://localhost:8080`、それ以外は fly.io）。
- 管理者のログイン状態は **管理者 JWT**（`POST /api/admin/auth/login` で発行、8時間）。ブラウザの `sessionStorage` の `hal_admin_token` に置く（タブを閉じると消える）。

## 2. 接続先の自動切り替え（`admin/admin-api.js`）

| 開き方 | つながる先 | 使う場面 |
|-------|-----------|---------|
| `node tools/admin-dev-server.js` → `http://localhost:5600/admin/` | **モック**（`data/admin/db.json`、今までどおり） | サーバー無しで画面だけ作るとき |
| Live Server など → `http://localhost:5500/admin/login.html` | **ローカルの Go API**（Docker の `localhost:8080`） | develop で本物の DB と動作確認するとき |
| `https://halcinema.vercel.app/admin/login.html` | **本番の Go API**（fly.io → Supabase） | 本番・展示 |

判定は「ポートが 5600 かどうか」だけ。画面ごとの JS が `AdminAPI.mock` を見て、モック用と API 用の処理を切り替える。

## 3. 画面ごとの対応

| 画面 | API でつながるもの | API がまだ無いもの（テストデータ表示・保存されない） |
|------|------------------|------------------------------------------|
| ログイン（login.html） | ログイン・ログイン済み判定 | — |
| ダッシュボード（index.html） | 概要タブ（売上カード・アラート・本日の上映・締め） | 在庫・商品・シフト・清掃のタブ、清掃アラート |
| 作品・配給（movies.html） | 作品・配給会社・契約の一覧／登録／編集、延長・打ち切り（M06 警告は `?dry_run=1`） | ポスター画像のアップロード |
| 売上・精算（sales.html） | 日次締め（締め・解除）、売上集計、配給精算（計算・承認・支払済）、CSV | — |
| 窓口（gate.html） | 照会・入場記録・予約一覧・座席変更 | — |
| 設定（settings.html） | 管理者アカウントの一覧／追加／編集 | — |
| 枠割り当て（schedule.html） | — | 全部（書き込み API なし） |
| 物販（shop.html） | — | 全部（API 未作成。07_shop.md） |

- 右上の表示で区別できる：「データ：サーバー（DB）」＝ API、「テストデータを表示中（保存されません）」＝ API なし。
- ロールの制限は API 側でもかかる（例：経理は締め解除できない → 403「この操作を行う権限がありません」）。画面でも出せないボタンは隠している（スタッフには締めボタンを出さない、承認・支払済・締め解除は支配人だけ）。

## 4. 本番に出す手順（代表者）

BRANCH.md の「4. develop → main」の流れで行う。サーバーの設定値はリポジトリに入れない。

### 4-1. Supabase（DB）

1. Supabase の管理画面 → **SQL Editor** を開く。
2. `note/migration_20261215_admin.sql` の中身を貼り付けて実行する（ファイル先頭の事前確認も読むこと）。
   - 管理者・配給・契約・日次締め・精算・操作ログのテーブル、初期管理者 3 名、配給会社と既存作品の契約のシード、`t_GOODS_ORDER.f_accepted_at` などが入る。
   - 何度流しても同じ結果になる。
3. 確認：`SELECT f_admin_code, f_role, f_is_active FROM t_admin;` で `admin`／`acct01`／`staff01` が出ること。

> **これを流さないと本番で管理者ログインできない**（`t_admin` の列が足りず 500／503 になる）。

### 4-2. fly.io（API）

```bash
fly auth login                       # 初回だけ。代表者の fly.io アカウントで
cd backend
fly secrets list -a halcinema-api    # JWT_SECRET・DB_HOST・DB_PORT・DB_NAME・DB_USER・DB_PASSWORD・DB_SSLMODE があるか
fly deploy                           # backend/fly.toml の halcinema-api にデプロイ
```

- 本サイトと同じ設定値をそのまま使う（新しい secret は不要）。管理者 JWT も `JWT_SECRET` で署名する。
- 確認：`https://halcinema-api.fly.dev/api/health` が `{"status":"ok"}`。

### 4-3. Vercel（画面）

- `main` にマージすると自動で更新される（されないときは Vercel の画面から Redeploy）。
- `admin/` と `data/admin/*.json`（テストデータ表示用）はそのまま配信される。`tools/`（モック用の開発サーバー）は `.vercelignore` で配信しない。

### 4-4. 本番での確認

1. `https://halcinema.vercel.app/admin/login.html` を開く（ログインしていなければダッシュボードを開いてもここに戻される）。
2. 初期管理者でログイン（パスワードはチーム内で口頭共有。リポジトリには書かない）。
3. **最初に「設定」で各管理者のパスワードを変更する**（初期パスワードのまま展示しない）。
4. ダッシュボード → 作品・配給 → 売上・精算 → 窓口（予約番号で照会）を一通り開いて、右上が「データ：サーバー（DB）」になっていること。
5. `acct01` でログインし、売上・精算は開けて窓口は開けないこと／`staff01` で窓口は開けて売上・精算は開けないこと。

## 5. 注意・未決事項

- **fly.io の初回応答**：`auto_stop_machines = 'stop'` のため、しばらく使っていないと最初のアクセスで数秒待つ（ログイン判定が遅く感じる）。展示中は気にならない。止めたくないときは `min_machines_running = 1`（料金に注意）。
- **CORS**：API は全オリジン許可（`*`）のまま（06 の 6-3）。トークンは Cookie ではなくヘッダーで送るので動作上の問題はない。
- **トークンの置き場所**：sessionStorage（06 の 6-4）。XSS 対策を強めるなら HttpOnly Cookie 化を検討。
- **API が無い画面**（在庫・シフト・清掃・設備、物販、枠割り当て）は、クラウドでもテストデータの表示だけ。保存しようとすると「この画面はまだサーバー（API）につながっていないため保存されません」と出る。
- 予約番号の形式は `HAL`＋14桁（例 `HAL20261215143000`）。窓口の入力欄の例もこれに合わせた。

## 6. 変更したファイル

| ファイル | 内容 |
|---------|------|
| `admin/admin-api.js`（新規） | 接続先の判定、JWT の保存、fetch・同期 `/me` 確認、エラー文の共通処理 |
| `admin/*.html` | `../js/config.js` と `admin-api.js` を `admin-common.js` の前に読み込む |
| `admin/admin-login.js` | API：`POST /api/admin/auth/login`。モック用のテストボタンは API のとき隠す |
| `admin/admin-common.js` | API：`GET /api/admin/me` でログイン確認、ログアウトはトークン削除 |
| `admin/admin-data.js` | API のときは `/mock-api` を呼ばない。`useApi()` で右上の表示を切り替え |
| `admin/dashboard.js`・`movies.js`・`sales.js`・`gate.js`・`settings.js` | API 用の処理を追加（モック用の処理はそのまま） |
| `backend/internal/admingate/schedules.go` | 上映回一覧（`GET /api/admin/gate/schedules`）が常に 500 になる不具合を修正（非公開の埋め込み構造体を GORM が読まないため、開始時刻が空になっていた） |
| `.vercelignore` | `tools/` を追加 |

## 7. 確認したこと（2026-12-15）

- 使い捨ての PostgreSQL（`schema.sql` をそのまま流したもの）＋ ローカルの Go API で、画面が呼ぶ全 API を実際の本文で実行：ログイン・`/me`・ダッシュボード・作品／配給会社／契約の登録・更新・重なり 409・延長 dry_run・打ち切り・管理者の追加・重複 409・自分自身の変更 409（M11）・締め／解除（経理は 403）・精算の計算・窓口の照会／入場記録／二重入場 409／座席マップ／座席変更、CORS のプリフライト。
- headless Chrome で `http://localhost:5500/admin/` を開き、ログイン → 各画面の表示・作品登録・延長警告・締め・窓口の照会・ログアウト・ロール制限まで確認（JS エラーなし）。
- モック（`http://localhost:5600`）も今までどおり動くことを確認。
- **未確認**：本番（Vercel・fly.io・Supabase）への反映はしていない。4 章の手順で代表者が行う。
