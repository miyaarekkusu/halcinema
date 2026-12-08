# 映画情報管理システム — G07 窓口（入場ゲート）作業記録

作成日：2026-12-08 ／ ブランチ：`feat/admin-gate` ／ 前工程：[02_design-distribution-sales-auth.md](02_design-distribution-sales-auth.md) → [03_screen-design.md](03_screen-design.md)

現場端末（G07 窓口・G08 物販）の担当分のうち、**G07 窓口** の作業と変更内容をまとめる。
G08 物販（`shop.html`）は G07 のマージ後に別ブランチで行う。

---

## 0. 方針（決定事項）

| 項目 | 決定 | 根拠 |
|------|------|------|
| 現場の画面構成 | **G07 窓口**（`admin/gate.html`）と **G08 物販**（`admin/shop.html`、food＋goods を統合）の2画面にまとめる | [02 画面一覧](02_design-distribution-sales-auth.md#画面一覧) |
| サイドバーの「現場」 | **窓口・物販** の2項目。旧メニュー（発券・フード・グッズ）は出さない | [03 サイドバー](03_screen-design.md#サイドバーロールで出し分け) |
| 発券（`ticket.html`） | 課題範囲外（発券機は4次開発）。**できれば作る** 扱い。G07・G08 が終わってから検討する | 02「廃止」欄／チーム確認（2026-12-01） |
| ブランチの分け方 | このブランチは G07 専用。ただし先に作るので、全画面のサイドバー変更とロール別メニューもここに含める | — |

---

## 1. 変更内容

### 1-1. サイドバーを「窓口・物販」に変更（全画面）

対象：`admin/` の全 HTML（index / movies / schedule / sales / settings / gate / food / goods / ticket）

| 変更前 | 変更後 |
|--------|--------|
| 現場：入場ゲート／フード／グッズ | 現場：**窓口**（`gate.html`）／**物販**（`food.html`） |

- **物販のリンク先は暫定で `food.html`**。G08 で `shop.html` を作ったときに差し替え、`food.html`・`goods.html` を削除する。
- 物販は `data-page="shop" data-also="food,goods"` とし、`food.html`・`goods.html` のどちらを開いても「物販」がハイライトされるようにした。
- `ticket.html` はサイドバーから外れたが、ファイルは残している（発券を作るかどうかが決まるまで）。

### 1-2. ロール別メニュー（`admin/admin-common.js`、各 HTML の `data-roles`）

[03 のサイドバー表](03_screen-design.md#サイドバーロールで出し分け) どおりに出し分ける。

| セクション | 項目 | manager | accounting | staff |
|-----------|------|:------:|:----------:|:-----:|
| 概要 | ダッシュボード | ○ | ○ | ○ |
| 編成 | 作品・配給／枠割り当て | ○ | | |
| 経理 | 売上・精算 | ○ | ○ | |
| 現場 | 窓口／物販 | ○ | | ○ |
| システム | 設定 | ○ | | |

- 各 `<li>` に `data-roles="manager,staff"` のように表示してよいロールを書く。項目が1つも残らない見出し（例：経理には「現場」）も隠す。
- ロール外の画面を URL 直打ちで開いた場合は、ダッシュボードへ戻して **M03「この画面を開く権限がありません」** をトースト表示（`admin/admin-office.js`）。
- トップバーのユーザー名の横にロールを表示する（例：`admin（スタッフ）`）。
- ほかの画面から使えるよう `window.HalAdmin`（`role`／`roleLabel`／`can(roles)`）を公開した。
- ロールは **ログイン中アカウントの `role`** を使う（PR #28 `feat/admin-login` で入ったログイン状態 `session.role`）。不明な値は一番権限の狭い staff 扱い。
- ログインチェック（未ログインなら `admin/login.html` へ）は PR #28 の仕組みをそのまま使っている。

#### ロールの切り替え方（モック）

`node tools/admin-dev-server.js` で起動し、`http://localhost:5600/admin/login.html` から、確かめたいロールのアカウントでログインし直す（パスワードは共通のテスト用 `TEST_PASSWORD`）。

| ログインID | ロール |
|-----------|--------|
| `admin` / `manager02` | 支配人 |
| `acct01` | 経理 |
| `staff01` / `staff02` | スタッフ |

（`data/admin/seed.json` の `admins`。`staff03` は無効アカウントなのでログインできない）

- API 接続時は、ログイン状態の取得を `GET /api/admin/me` に置き換えれば、メニューの出し分けはそのまま動く。
- **メニューを隠すのは画面上だけ。** バックエンドの各 API でもロールを確認し、権限が無ければ 403 を返す必要がある（[02 の API 一覧](02_design-distribution-sales-auth.md) のロール列）。

#### 補足

- `wip/admin-mock-backup` にあった同じ仕組みを参考に移植した（バックアップ側はログインチェックがコメントアウトされていたが、こちらでは有効のまま）。
- 当初は `?role=staff` のように URL でロールを切り替えるモックにしていたが、PR #28 で実アカウントでのログインができたため削除した（2026-12-08）。
- サイドバーに載っていない画面（今は `ticket.html`）はロール制限がかからず、ログインしていれば誰でも開ける。

### 1-3. 動作確認（2026-12-08）

`node tools/admin-dev-server.js` で起動し、ヘッドレス Chrome で各アカウントにログインして確認（PR #28 取り込み後）。JS エラーなし。

| ログイン | 開いた画面 | 結果 |
|---------|-----------|------|
| admin（支配人） | gate.html | 全7項目表示、「窓口」がハイライト |
| admin（支配人） | goods.html | 「物販」がハイライト |
| staff01（スタッフ） | gate.html / food.html | ダッシュボード・窓口・物販のみ表示 |
| staff01（スタッフ） | sales.html | ダッシュボードへ戻され M03 トースト |
| staff01（スタッフ） | settings.html?role=manager | URL でロールを変えられない（ダッシュボードへ戻される） |
| acct01（経理） | sales.html | ダッシュボード・売上・精算のみ表示 |
| acct01（経理） | gate.html | ダッシュボードへ戻され M03 トースト |
| ログアウト後 | gate.html | `admin/login.html?reason=not_logged_in` へ |

---

## 2. 残タスク（このブランチ）

- [ ] G07 `gate.html` の作り込み：QR 読取 → 予約確認 → 入場済みにする（二重入場防止）
- [ ] 座席マップから座席変更（`t_SEAT_STOCK` 更新を想定したモック）
- [ ] テストデータを `data/admin/seed.json`（`AdminData` 経由）から読む形にそろえる
- [ ] 画面名・パンくずを「入場ゲート」→「窓口」に合わせる

## 3. 次工程（別ブランチ）

- G08 物販 `admin/shop.html` 新規作成（フード／グッズ切替＋受付・受理中・在庫・POS・履歴）→ サイドバーのリンク先差し替え、`food.html`・`goods.html` 削除
- （できれば）発券
