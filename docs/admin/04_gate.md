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
- **ログインチェック（未ログインなら `html/login.html` へ）はそのまま残している。**

#### ロールの切り替え方（モック）

まだ管理者 API（`GET /api/admin/me`）が無いため、URL でロールを切り替える。

```
admin/index.html?role=staff        … スタッフ
admin/index.html?role=accounting   … 経理
admin/index.html?role=manager      … 支配人（未指定時もこれ）
```

- 一度指定すると `sessionStorage.hal_admin_role` に保存され、画面を移っても引き継ぐ。ログアウトで消える。
- API 接続時は `admin-common.js` のロール決定部分を `/api/admin/me` の `role` に置き換えるだけでよい。

#### 補足

- `wip/admin-mock-backup` にあった同じ仕組みを参考に移植した（バックアップ側はログインチェックがコメントアウトされていたが、こちらでは有効のまま）。
- サイドバーに載っていない画面（今は `ticket.html`）はロール制限がかからず、ログインしていれば誰でも開ける。

### 1-3. 動作確認（2026-12-08）

`node tools/admin-dev-server.js` で起動し、ヘッドレス Chrome で確認。JS エラーなし。

| ロール | 開いた画面 | 結果 |
|--------|-----------|------|
| manager | gate.html | 全7項目表示、「窓口」がハイライト |
| manager | goods.html | 「物販」がハイライト |
| staff | gate.html / food.html | ダッシュボード・窓口・物販のみ表示 |
| staff | sales.html | ダッシュボードへ戻され M03 トースト |
| accounting | sales.html | ダッシュボード・売上・精算のみ表示 |
| accounting | gate.html | ダッシュボードへ戻され M03 トースト |

---

## 2. 残タスク（このブランチ）

- [ ] G07 `gate.html` の作り込み：QR 読取 → 予約確認 → 入場済みにする（二重入場防止）
- [ ] 座席マップから座席変更（`t_SEAT_STOCK` 更新を想定したモック）
- [ ] テストデータを `data/admin/seed.json`（`AdminData` 経由）から読む形にそろえる
- [ ] 画面名・パンくずを「入場ゲート」→「窓口」に合わせる

## 3. 次工程（別ブランチ）

- G08 物販 `admin/shop.html` 新規作成（フード／グッズ切替＋受付・受理中・在庫・POS・履歴）→ サイドバーのリンク先差し替え、`food.html`・`goods.html` 削除
- （できれば）発券
