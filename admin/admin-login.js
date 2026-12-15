/* ============================================================
   HAL CINEMA — admin-login.js（No.25 管理者ログイン admin/login.html）
   画面設計書（B_IH31_08_画面設計書.xlsx「画面設計書(管理者ログイン)」「管理者ログイン_項目チェック」）に合わせている

   接続先は admin-api.js が自動で決める
   【API】（Vercel・Live Server など）
     POST /api/admin/auth/login … 管理者 JWT を受け取り sessionStorage の hal_admin_token に保存
     GET  /api/admin/me         … ログイン済みならダッシュボードへ
   【モック】（tools/admin-dev-server.js、http://localhost:5600）
     GET  /mock-api/admin/session      … ログイン中ならダッシュボードへ
     POST /mock-api/admin/auth/login   … 認証してログイン状態にする（data/admin/session.json）
   ============================================================ */
(function () {
  var API = window.AdminAPI;
  var MOCK = !API || API.mock;

  var MSG = {
    M01: 'IDまたはパスワードが違います',
    M04: 'サーバーに接続できません。時間をおいて再度お試しください',
  };
  // 管理画面から戻されたときなどの表示（?reason=…）
  var NOTICE = {
    not_logged_in: { type: 'warn', text: 'ログインしていないため、管理者画面は開けません。ログインしてください。' },
    logged_out: { type: 'info', text: 'ログアウトしました。' },
    no_server: MOCK
      ? { type: 'warn', text: 'ログイン状態を確認できません。開発サーバー（node tools/admin-dev-server.js）を起動し、http://localhost:5600 から開いてください。' }
      : { type: 'warn', text: 'サーバー（API）に接続できません。時間をおいて再度お試しください。' },
  };

  // 【テスト用】入力ボタンで入れる値（本実装では削除すること）
  var TEST_ACCOUNT = { code: 'admin', password: 'halcinema2025' };

  var form, codeEl, pwEl, alertEl, btn;

  function showAlert(text) {
    alertEl.textContent = text;
    alertEl.hidden = !text;
  }

  function showNotice(reason) {
    var n = NOTICE[reason];
    if (!n) return;
    var el = document.getElementById('login-notice');
    el.textContent = n.text;
    el.className = 'login-card__notice login-card__notice--' + n.type;
    el.hidden = false;
  }

  function setFieldError(input, message) {
    var field = input.closest('.form-field');
    field.classList.toggle('form-field--error', !!message);
    var err = field.querySelector('.form-field__error');
    if (!err) {
      err = document.createElement('span');
      err.className = 'form-field__error';
      field.appendChild(err);
    }
    err.textContent = message || '';
  }

  function login(e) {
    e.preventDefault();
    showAlert('');
    setFieldError(codeEl, '');
    setFieldError(pwEl, '');

    // 2. 必須チェック
    var code = codeEl.value.trim();
    var pw = pwEl.value;
    var ok = true;
    if (!code) { setFieldError(codeEl, '管理者IDを入力してください'); ok = false; }
    if (!pw) { setFieldError(pwEl, 'パスワードを入力してください'); ok = false; }
    if (!ok) { (code ? pwEl : codeEl).focus(); return; }

    btn.disabled = true;   // 二重送信を防ぐ
    if (!MOCK) { loginApi(code, pw); return; }
    fetch('/mock-api/admin/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: code, password: pw }),
    }).then(function (res) {
      return res.json().catch(function () { return {}; }).then(function (body) { return { status: res.status, body: body }; });
    }).then(function (r) {
      if (r.status === 200 && r.body.logged_in) {
        sessionStorage.setItem('hal_admin_id', r.body.code);
        sessionStorage.setItem('hal_admin_role', r.body.role);
        sessionStorage.setItem('hal_admin_name', r.body.name || '');
        location.href = 'index.html';
        return;
      }
      // 3. 認証チェック（ID違い・パスワード違い・無効アカウントは同じメッセージ）
      showAlert(r.status === 401 ? MSG.M01 : MSG.M04);
      pwEl.value = '';
      pwEl.focus();
      btn.disabled = false;
    }).catch(function () {
      // 4. 通信チェック
      showAlert(MSG.M04);
      btn.disabled = false;
    });
  }

  // Go API でログイン（POST /api/admin/auth/login → {token, code, name, role}）
  function loginApi(code, pw) {
    API.post('/api/admin/auth/login', { code: code, password: pw }, { noRedirect: true }).then(function (r) {
      API.setToken(r.token);
      sessionStorage.setItem('hal_admin_id', r.code);
      sessionStorage.setItem('hal_admin_role', r.role);
      sessionStorage.setItem('hal_admin_name', r.name || '');
      location.href = 'index.html';
    }).catch(function (err) {
      // 3. 認証チェック（ID違い・パスワード違い・無効アカウントは同じ 401）／4. 通信チェック
      showAlert(err.status === 401 ? MSG.M01 : MSG.M04);
      if (err.status === 401) { pwEl.value = ''; pwEl.focus(); }
      btn.disabled = false;
    });
  }

  function togglePassword() {
    var show = pwEl.type === 'password';
    pwEl.type = show ? 'text' : 'password';
    this.textContent = show ? '隠す' : '表示';
    this.setAttribute('aria-pressed', String(show));
  }

  document.addEventListener('DOMContentLoaded', function () {
    form = document.getElementById('admin-login-form');
    codeEl = document.getElementById('login-code');
    pwEl = document.getElementById('login-password');
    alertEl = document.getElementById('login-alert');
    btn = document.getElementById('login-btn');

    showNotice(new URLSearchParams(location.search).get('reason'));

    // 1. ログイン済みならダッシュボードへ（API：トークンが有効か／モック：ファイルがログイン状態か）
    if (!MOCK) {
      if (API.token()) {
        API.get('/api/admin/me', { noRedirect: true })
          .then(function (s) { if (s && s.logged_in) location.replace('index.html'); })
          .catch(function () { API.clearToken(); });
      }
    } else {
      fetch('/mock-api/admin/session', { cache: 'no-store' })
        .then(function (res) { return res.ok ? res.json() : null; })
        .then(function (s) { if (s && s.logged_in) location.replace('index.html'); })
        .catch(function () {});
    }

    form.addEventListener('submit', login);
    document.getElementById('pw-toggle').addEventListener('click', togglePassword);

    // 【テスト用】ログインID・パスワードの入力ボタン（本実装では削除すること）
    // モックのパスワードは DB の管理者とは別物なので、API につなぐときは出さない
    if (!MOCK) {
      var testBox = document.querySelector('.login-card__test');
      if (testBox) testBox.style.display = 'none';
    }
    document.getElementById('test-fill-btn').addEventListener('click', function () {
      codeEl.value = TEST_ACCOUNT.code;
      pwEl.value = TEST_ACCOUNT.password;
      setFieldError(codeEl, '');
      setFieldError(pwEl, '');
      btn.focus();
    });

    codeEl.focus();
  });
})();
