/* ============================================================
   HAL CINEMA — admin-api.js
   管理画面から Go の管理 API（/api/admin/*）を呼ぶ共通処理

   どこにつなぐか（自動で切り替わる）
     ・node tools/admin-dev-server.js（http://localhost:5600）で開いたとき
         → これまでどおりモック（/mock-api/admin、data/admin/db.json）
     ・それ以外（Vercel の本番、Live Server など）
         → Go API。URL は ../js/config.js の window.HAL_API_BASE
           （localhost なら http://localhost:8080、本番なら fly.io）

   ログイン状態：管理者 JWT を sessionStorage の hal_admin_token に置く（タブを閉じると消える）
   ※ ../js/config.js（defer なし）→ admin-api.js → admin-common.js の順に読み込むこと
   ============================================================ */
(function () {
  var TOKEN_KEY = 'hal_admin_token';
  var MOCK_PORT = '5600';   // tools/admin-dev-server.js の既定ポート

  var mock = location.port === MOCK_PORT;
  var base = (window.HAL_API_BASE || 'http://localhost:8080').replace(/\/+$/, '');

  function token() {
    try { return sessionStorage.getItem(TOKEN_KEY); } catch (e) { return null; }
  }
  function setToken(t) {
    try { sessionStorage.setItem(TOKEN_KEY, t); } catch (e) {}
  }
  function clearToken() {
    try { sessionStorage.removeItem(TOKEN_KEY); } catch (e) {}
  }

  function authHeaders(extra) {
    var h = extra || {};
    var t = token();
    if (t) h.Authorization = 'Bearer ' + t;
    return h;
  }

  function goLogin(reason) {
    clearToken();
    document.documentElement.style.visibility = 'hidden';
    location.replace('login.html?reason=' + (reason || 'not_logged_in'));
  }

  /* fetch の共通処理。成功なら本文（JSON）、失敗なら Error（.status・.body つき）を返す
     ・401（トークン切れ・無効化）はログイン画面へ戻す。ただし opts.noRedirect のときは戻さない */
  function request(method, path, body, opts) {
    opts = opts || {};
    var init = { method: method, cache: 'no-store', headers: authHeaders() };
    if (body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(body);
    }
    return fetch(base + path, init).then(function (res) {
      return res.text().then(function (text) {
        var data = {};
        if (text) { try { data = JSON.parse(text); } catch (e) { data = { error: text }; } }
        if (res.ok) return data;
        if (res.status === 401 && !opts.noRedirect) goLogin('not_logged_in');
        var err = new Error('HTTP ' + res.status);
        err.status = res.status;
        err.body = data;
        throw err;
      });
    }, function () {
      var err = new Error('サーバーに接続できません');
      err.status = 0;
      err.body = {};
      throw err;
    });
  }

  /* ログイン中の管理者を同期で確認する（admin-common.js が各ページの JS より先に判定するため）
     戻り値：{ status, body }（status 0 = 通信できない） */
  function meSync() {
    if (!token()) return { status: 401, body: {} };
    try {
      var xhr = new XMLHttpRequest();
      xhr.open('GET', base + '/api/admin/me', false);
      xhr.setRequestHeader('Authorization', 'Bearer ' + token());
      xhr.send();
      var data = {};
      try { data = JSON.parse(xhr.responseText || '{}'); } catch (e) {}
      return { status: xhr.status, body: data };
    } catch (e) {
      return { status: 0, body: {} };
    }
  }

  /* 画面に出すエラー文（403 は権限、0 は通信） */
  function message(err, fallback) {
    if (!err) return fallback || 'エラーが発生しました';
    if (err.status === 0) return 'サーバーに接続できません。時間をおいて再度お試しください';
    if (err.status === 403) return 'この操作を行う権限がありません';
    var b = err.body || {};
    if (b.message) return b.message;
    if (b.fields) {
      var k = Object.keys(b.fields);
      if (k.length) return b.fields[k[0]];
    }
    // error が日本語の文言（M11 など）ならそのまま出す。英語のコード（"forbidden" など）は出さない
    if (typeof b.error === 'string' && /[^\x00-\x7F]/.test(b.error)) return b.error;
    return fallback || err.message || 'エラーが発生しました';
  }

  window.AdminAPI = {
    mock: mock,
    base: base,
    token: token,
    setToken: setToken,
    clearToken: clearToken,
    meSync: meSync,
    goLogin: goLogin,
    message: message,
    get: function (path, opts) { return request('GET', path, undefined, opts); },
    post: function (path, body, opts) { return request('POST', path, body === undefined ? {} : body, opts); },
    patch: function (path, body, opts) { return request('PATCH', path, body, opts); },
    del: function (path, opts) { return request('DELETE', path, undefined, opts); },
  };
})();
