/* ============================================================
   HAL CINEMA — admin-login.js（No.25 管理者ログイン admin/login.html）
   画面設計書（B_IH31_08_画面設計書.xlsx「画面設計書(管理者ログイン)」「管理者ログイン_項目チェック」）に合わせている

   【モック】ログイン状態はローカルファイル data/admin/session.json で持つ
     GET  /mock-api/admin/session      … ログイン中ならダッシュボードへ
     POST /mock-api/admin/auth/login   … 認証してログイン状態にする（tools/admin-dev-server.js）
   本実装では POST /api/admin/auth/login に置き換え、トークンを hal_admin_token に保存する
   ============================================================ */
(function () {
  var MSG = {
    M01: 'IDまたはパスワードが違います',
    M04: 'サーバーに接続できません。時間をおいて再度お試しください',
  };
  // 管理画面から戻されたときなどの表示（?reason=…）
  var NOTICE = {
    not_logged_in: { type: 'warn', text: 'ログインしていないため、管理者画面は開けません。ログインしてください。' },
    logged_out: { type: 'info', text: 'ログアウトしました。' },
    no_server: { type: 'warn', text: 'ログイン状態を確認できません。開発サーバー（node tools/admin-dev-server.js）を起動し、http://localhost:5600 から開いてください。' },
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

    // 1. ログイン済み（ファイルがログイン状態）ならダッシュボードへ
    fetch('/mock-api/admin/session', { cache: 'no-store' })
      .then(function (res) { return res.ok ? res.json() : null; })
      .then(function (s) { if (s && s.logged_in) location.replace('index.html'); })
      .catch(function () {});

    form.addEventListener('submit', login);
    document.getElementById('pw-toggle').addEventListener('click', togglePassword);

    // 【テスト用】ログインID・パスワードの入力ボタン（本実装では削除すること）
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
