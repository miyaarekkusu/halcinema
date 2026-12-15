/* ============================================================
   HAL CINEMA — admin-data.js
   管理画面のデータの読み書き（画面はこのファイルの関数だけを使う）

   読み書き先（admin-api.js が自動で決める）
     ・tools/admin-dev-server.js（http://localhost:5600）で開いたとき
         → ローカルのDBファイル（data/admin/db.json）に保存（モック）
     ・それ以外（Vercel・Live Server など）
         → Go API につながる画面（ダッシュボード概要・作品配給・売上精算・窓口・設定）は
           各画面の JS が AdminAPI で直接読み書きし、AdminData.useApi() で印を付ける
         → API がまだ無い画面・タブ（在庫・シフト・清掃・設備、物販、枠割り当て）は
           data/admin/seed.json を表示するだけ（保存されない）

   使い方（各画面の JS）：
     AdminData.onReady(function (db) { ... db.goods ... });   // 読み込み後に呼ばれる
     AdminData.save('goods');                                   // db.goods を保存（Promise）
     AdminData.reset();                                         // テストデータに戻す
     AdminData.useApi(note);                                    // この画面はサーバー（DB）のデータ（表示の切り替え）
   ============================================================ */
(function () {
  var API = '/mock-api/admin';
  var SEED_URL = '../data/admin/seed.json';
  var USE_MOCK = !window.AdminAPI || window.AdminAPI.mock;

  var state = { db: null, mode: null, apiNote: null };   // mode: 'file'（DBファイルに保存）| 'readonly' | 'api'

  function getJson(url, opts) {
    return fetch(url, Object.assign({ cache: 'no-store' }, opts || {})).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (body) {
        if (!res.ok) throw new Error(body.error || ('HTTP ' + res.status));
        return body;
      });
    });
  }

  var first = USE_MOCK ? getJson(API + '/db') : Promise.reject(new Error('api mode'));
  var ready = first
    .then(function (db) { state.mode = 'file'; return db; })
    .catch(function () {
      state.mode = 'readonly';
      return getJson(SEED_URL);
    })
    .then(function (db) {
      state.db = db;
      // モックの「今日」はデータファイルの meta で決める
      if (window.Office && db.meta && db.meta.today) window.Office.today = db.meta.today;
      return db;
    });

  function domReady() {
    return new Promise(function (resolve) {
      if (document.readyState !== 'loading') resolve();
      else document.addEventListener('DOMContentLoaded', resolve);
    });
  }

  function onReady(fn) {
    Promise.all([ready, domReady()]).then(function (r) {
      showModeBadge();
      fn(r[0]);
    }).catch(function (e) {
      console.error(e);
      var main = document.querySelector('.page-section');
      if (main) main.insertAdjacentHTML('afterbegin', '<div class="form-alert">データを読み込めませんでした（' + e.message + '）。data/admin/seed.json があるか確認してください。</div>');
    });
  }

  function save(key) {
    // 開発サーバーなしで開いたときは保存しない（トーストに「保存されません」と出る）
    if (state.mode !== 'file') {
      if (!USE_MOCK) showReadonlyWarning();   // API 未対応の画面で保存しようとした
      return Promise.resolve(false);
    }
    return getJson(API + '/db/' + key, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(state.db[key]),
    }).then(function () { return true; }).catch(function (e) {
      if (window.Office) window.Office.toast('保存に失敗しました：' + e.message, 'error');
      throw e;
    });
  }

  function reset() {
    if (state.mode !== 'file') { showReadonlyWarning(); return Promise.resolve(false); }
    return getJson(API + '/reset', { method: 'POST' }).then(function () { location.reload(); return true; });
  }

  // この画面のデータはサーバー（Go API → DB）から読む（各画面の JS が読み込み時に呼ぶ）
  function useApi(note) {
    if (USE_MOCK) return;
    state.apiNote = note || '';
  }

  /* ── 保存先の表示（ページ右上） ── */
  function showModeBadge() {
    var head = document.querySelector('.page-head');
    if (!head || document.getElementById('data-mode')) return;
    var mode = state.apiNote !== null ? 'api' : state.mode;
    var el = document.createElement('div');
    el.id = 'data-mode';
    el.className = 'data-mode data-mode--' + (mode === 'api' ? 'file' : mode);
    if (mode === 'api') {
      el.innerHTML = '<span class="data-mode__dot"></span>データ：サーバー（DB）' + (state.apiNote ? '<span class="sub">' + state.apiNote + '</span>' : '');
      el.title = 'Go API（' + window.AdminAPI.base + '）経由でデータベースに読み書きします';
    } else if (mode === 'file') {
      el.innerHTML = '<span class="data-mode__dot"></span>データ：DBファイル（db.json）に保存';
      el.title = '書き換えた内容は data/admin/db.json に保存されます';
    } else {
      el.innerHTML = '<span class="data-mode__dot"></span>データ：テストデータを表示中（保存されません）';
      el.title = USE_MOCK ? 'node tools/admin-dev-server.js で開くと保存できます' : 'この画面はまだサーバー（API）につながっていません';
    }
    head.appendChild(el);
  }

  var warned = false;
  function showReadonlyWarning() {
    if (warned || !window.Office) return;
    warned = true;
    window.Office.toast(USE_MOCK
      ? 'いまは保存されません。node tools/admin-dev-server.js で起動して http://localhost:5600 から開いてください'
      : 'この画面はまだサーバー（API）につながっていないため保存されません', 'error');
  }

  window.AdminData = {
    ready: ready,
    onReady: onReady,
    save: save,
    reset: reset,
    useApi: useApi,
    get db() { return state.db; },
    get mode() { return state.mode; },
  };
})();
