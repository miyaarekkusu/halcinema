/* ============================================================
   HAL CINEMA — admin-common.js
   管理者画面 各ページ共通スクリプト
   ・ログイン状態を確認し、未ログイン（ログアウト後）なら警告付きで admin/login.html へ移動
   ・ロール別のサイドバー出し分け／ロール外の画面はダッシュボードへ戻す（window.HalAdmin）
   ・サイドバーの現在地ハイライト／ログアウト／サブタブ切り替え
   ・QRコード読み取り（フルスクリーンモーダル）
   ・POSカート／座席変更マップの共通ロジック（window.AdminUI として公開）

   ログイン状態（接続先は admin-api.js が自動で決める）
     【API】  トークン（sessionStorage の hal_admin_token）＋ GET /api/admin/me
     【モック】ローカルファイル data/admin/session.json（tools/admin-dev-server.js の /mock-api/admin/session）
   ============================================================ */
(function () {
  var ID_KEY   = 'hal_admin_id';
  var ROLE_KEY = 'hal_admin_role';
  var NAME_KEY = 'hal_admin_name';
  var API = window.AdminAPI;
  var MOCK = !API || API.mock;

  /* ── ログイン状態の確認（各ページの JS より先に終わらせるため同期で読む） ── */
  function readSession() {
    if (!MOCK) {
      var me = API.meSync();
      if (me.status === 200 && me.body.logged_in) return me.body;
      if (me.status === 0 || me.status >= 500) return null;   // サーバーに届かない
      API.clearToken();
      return { logged_in: false };
    }
    try {
      var xhr = new XMLHttpRequest();
      xhr.open('GET', '/mock-api/admin/session', false);
      xhr.setRequestHeader('Cache-Control', 'no-store');
      xhr.send();
      if (xhr.status !== 200) return null;
      return JSON.parse(xhr.responseText);
    } catch (e) {
      return null;   // 開発サーバー以外（Live Server など）で開いた
    }
  }

  var session = readSession();
  if (!session || !session.logged_in) {
    sessionStorage.removeItem(ID_KEY);
    sessionStorage.removeItem(ROLE_KEY);
    sessionStorage.removeItem(NAME_KEY);
    document.documentElement.style.visibility = 'hidden';   // 管理画面の中身を見せない
    location.replace('login.html?reason=' + (session ? 'not_logged_in' : 'no_server'));
    return;
  }
  // 各ページの JS は sessionStorage の管理者IDを見ているので、ファイルの内容に合わせておく
  sessionStorage.setItem(ID_KEY, session.code);
  sessionStorage.setItem(ROLE_KEY, session.role);
  sessionStorage.setItem(NAME_KEY, session.name || '');

  /* ── ロール（02_design-distribution-sales-auth.md / 03_screen-design.md のロール別メニュー） ──
     ログイン中アカウントの role（上の session.role）を使う。
     本実装では GET /api/admin/me の role に置き換わる。 */
  var ROLE_LABEL = { manager: '支配人', accounting: '経理', staff: 'スタッフ' };
  var role = session.role;
  if (!ROLE_LABEL[role]) role = 'staff';   // 不明なロールは一番権限の狭い staff 扱い

  window.HalAdmin = {
    role: role,
    roleLabel: ROLE_LABEL[role],
    can: function (roles) { return roles.indexOf(role) !== -1; },
  };

  // サイドバー項目がこのページを指しているか（物販は food / goods の両方で点灯させる）
  function matchesPage(item, page) {
    if (item.dataset.page === page) return true;
    return !!item.dataset.also && item.dataset.also.split(',').indexOf(page) !== -1;
  }

  function allowedRoles(li) {
    return li && li.dataset.roles ? li.dataset.roles.split(',') : null;
  }

  // ロール外の画面を開いた場合 → ダッシュボードへ戻して「権限がありません」（M03）
  // ※ defer で読み込むため、この時点で DOM は組み上がっている
  var currentPage = document.body.dataset.page;
  var pageItem = Array.prototype.filter.call(document.querySelectorAll('.sidebar__item'), function (item) {
    return matchesPage(item, currentPage);
  })[0];
  var pageRoles = allowedRoles(pageItem && pageItem.closest('li'));
  if (pageRoles && pageRoles.indexOf(role) === -1) {
    document.documentElement.style.visibility = 'hidden';
    try { sessionStorage.setItem('hal_admin_flash', 'この画面を開く権限がありません'); } catch (e) {}
    location.replace('index.html');
    return;
  }

  document.addEventListener('DOMContentLoaded', function () {
    var userEl = document.getElementById('topbar-user');
    if (userEl) userEl.textContent = session.code + '（' + ROLE_LABEL[role] + '）';

    // ロールで見えるメニューを出し分け（項目が1つも残らない見出しも隠す）
    document.querySelectorAll('.sidebar__list').forEach(function (ul) {
      var visible = 0;
      ul.querySelectorAll('li').forEach(function (li) {
        var roles = allowedRoles(li);
        var show = !roles || roles.indexOf(role) !== -1;
        li.hidden = !show;
        if (show) visible++;
      });
      ul.hidden = visible === 0;
      var label = ul.previousElementSibling;
      if (label && label.classList.contains('sidebar__section-label')) label.hidden = visible === 0;
    });

    document.querySelectorAll('.sidebar__item').forEach(function (item) {
      item.classList.toggle('sidebar__item--active', matchesPage(item, currentPage));
    });

    var logoutBtn = document.getElementById('logout-btn');
    if (logoutBtn) {
      logoutBtn.addEventListener('click', function () {
        logoutBtn.disabled = true;
        sessionStorage.removeItem(ID_KEY);
        sessionStorage.removeItem(ROLE_KEY);
        sessionStorage.removeItem(NAME_KEY);
        // API：トークンを捨てるだけ（JWT はサーバーに状態を持たない）
        if (!MOCK) {
          API.clearToken();
          location.href = 'login.html?reason=logged_out';
          return;
        }
        // モック：ログイン状態ファイルをログアウトにしてからログイン画面へ（失敗してもログイン画面へは移る）
        fetch('/mock-api/admin/auth/logout', { method: 'POST' })
          .catch(function () {})
          .then(function () { location.href = 'login.html?reason=logged_out'; });
      });
    }

    var sidebarToggle = document.getElementById('sidebar-toggle');
    var sidebar = document.getElementById('sidebar');
    if (sidebarToggle && sidebar) {
      sidebarToggle.addEventListener('click', function () {
        sidebar.classList.toggle('sidebar--open');
      });
    }

    /* ── サブタブ（ページ内の詳細機能切り替え） ── */
    var subtabButtons = document.querySelectorAll('.subtab-item');
    if (subtabButtons.length) {
      subtabButtons.forEach(function (btn) {
        btn.addEventListener('click', function () {
          subtabButtons.forEach(function (b) {
            b.classList.toggle('subtab-item--active', b === btn);
          });
          var tab = btn.dataset.tab;
          document.querySelectorAll('.subtab-pane').forEach(function (pane) {
            pane.hidden = pane.dataset.tabPane !== tab;
          });
        });
      });
    }

    /* ── QRコード読み取り（テスト） ── */
    var qrBtn = document.getElementById('qr-test-btn');
    if (qrBtn) {
      qrBtn.addEventListener('click', function () {
        var buildDemo = QR_DEMO_BY_PAGE[currentPage] || QR_DEMO_BY_PAGE.ticket;
        showQrModal(buildDemo(), currentPage);
      });
    }

    var qrCloseBtn = document.getElementById('qr-modal-close');
    if (qrCloseBtn) qrCloseBtn.addEventListener('click', hideQrModal);

    var qrCancelBtn = document.getElementById('qr-modal-cancel');
    if (qrCancelBtn) qrCancelBtn.addEventListener('click', hideQrModal);

    var qrBackdrop = document.getElementById('qr-modal-backdrop');
    if (qrBackdrop) {
      qrBackdrop.addEventListener('click', function (e) {
        if (e.target === qrBackdrop) hideQrModal();
      });
    }

    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') hideQrModal();
    });
  });

  /* ──────────────────────────────────────────────
     QRコード読み取り時に画面ごとに表示する内容（テスト用ダミーデータ）
     実機ではスキャナから受け取った予約番号等をもとに
     サーバーへ問い合わせ、同じ形の値を showQrModal(data, page) に渡せばよい
  ────────────────────────────────────────────── */
  function randCode(prefix) {
    return prefix + '-' + String(Math.floor(Math.random() * 900000) + 100000);
  }

  function nowTime() {
    return new Date().toLocaleTimeString('ja-JP');
  }

  var QR_DEMO_BY_PAGE = {
    // 発券：この予約を実際に発券してよいかどうか
    ticket: function () {
      var issuable = Math.random() < 0.85;
      return {
        予約番号: randCode('HAL'),
        作品:     'サンプルムービー',
        上映:     '12:30～14:45 / スクリーン 2',
        座席:     'G-' + (Math.floor(Math.random() * 12) + 1),
        発券可否: issuable ? '発券可' : '発券不可（時間外／発券済み）',
        読取時刻: nowTime(),
      };
    },
    // フード：注文番号と注文内容（スタッフが受け渡し操作を行う）
    food: function () {
      return {
        注文番号: randCode('F'),
        注文内容: 'ポップコーン(L) ×1 / コーラ(M) ×2',
        合計金額: '¥1,450',
        受渡状況: '未受渡',
        読取時刻: nowTime(),
      };
    },
    // グッズ：注文番号と商品内容（スタッフが受け渡し操作を行う）
    goods: function () {
      return {
        注文番号: randCode('G'),
        商品内容: 'アクリルスタンド ×1 / パンフレット ×1',
        合計金額: '¥1,800',
        受渡状況: '未受渡',
        読取時刻: nowTime(),
      };
    },
    // 入場ゲート：このチケットが使用済みかどうか
    gate: function () {
      var used = Math.random() < 0.3;
      return {
        予約番号: randCode('HAL'),
        座席:     'G-' + (Math.floor(Math.random() * 12) + 1),
        上映:     '12:30～14:45 / スクリーン 2',
        入場状況: used ? '使用済み（再入場不可）' : '未使用（入場可）',
        読取時刻: nowTime(),
      };
    },
  };

  var QR_ACTION_LABEL = {
    ticket: '発券する',
    food:   '受け渡し完了にする',
    goods:  '受け渡し完了にする',
    gate:   '通過を記録する',
  };

  /* ──────────────────────────────────────────────
     QRコード読み取りモーダル（画面全体に被せて表示）
     フード・グッズ売り場等では他の操作画面の上に
     優先して割り込む必要があるため、トーストではなく
     全画面オーバーレイで表示する
  ────────────────────────────────────────────── */
  function showQrModal(data, pageKey) {
    var backdrop = document.getElementById('qr-modal-backdrop');
    var body = document.getElementById('qr-modal-body');
    if (!backdrop || !body) return;

    body.innerHTML = Object.keys(data).map(function (key) {
      return '<div class="qr-modal__row">' +
               '<span class="qr-modal__key">' + key + '</span>' +
               '<span class="qr-modal__val">' + data[key] + '</span>' +
             '</div>';
    }).join('');

    var actionBtn = document.getElementById('qr-modal-action');
    if (actionBtn) {
      actionBtn.disabled = false;
      actionBtn.textContent = QR_ACTION_LABEL[pageKey] || '確認しました';
      actionBtn.onclick = function () {
        actionBtn.disabled = true;
        actionBtn.textContent = '処理しました';
        setTimeout(hideQrModal, 700);
      };
    }

    backdrop.hidden = false;
  }

  function hideQrModal() {
    var backdrop = document.getElementById('qr-modal-backdrop');
    if (!backdrop || backdrop.hidden) return;
    backdrop.hidden = true;
  }

  /* ──────────────────────────────────────────────
     POSカート（フード／グッズの店頭販売タブで使用）
     root 内の .pos-product（data-name / data-price）をクリックでカートに追加、
     .pos-cart__list / .pos-cart__empty / .pos-cart__total-value / .pos-checkout-btn を自動更新する
  ────────────────────────────────────────────── */
  function initPosCart(root) {
    if (!root) return;
    var cart = [];
    var listEl     = root.querySelector('.pos-cart__list');
    var emptyEl    = root.querySelector('.pos-cart__empty');
    var totalEl    = root.querySelector('.pos-cart__total-value');
    var checkoutBtn = root.querySelector('.pos-checkout-btn');

    function render() {
      if (!listEl) return;
      listEl.innerHTML = '';
      if (cart.length === 0) {
        if (emptyEl) emptyEl.hidden = false;
      } else {
        if (emptyEl) emptyEl.hidden = true;
        cart.forEach(function (item, i) {
          var row = document.createElement('div');
          row.className = 'pos-cart__row';
          row.innerHTML =
            '<span class="pos-cart__row-name">' + item.name + ' ×' + item.qty + '</span>' +
            '<span>¥' + (item.price * item.qty).toLocaleString() + '</span>';
          var removeBtn = document.createElement('button');
          removeBtn.type = 'button';
          removeBtn.className = 'pos-cart__row-remove';
          removeBtn.setAttribute('aria-label', '削除');
          removeBtn.textContent = '×';
          removeBtn.addEventListener('click', function () {
            cart.splice(i, 1);
            render();
          });
          row.appendChild(removeBtn);
          listEl.appendChild(row);
        });
      }
      var total = cart.reduce(function (sum, item) { return sum + item.price * item.qty; }, 0);
      if (totalEl) totalEl.textContent = '¥' + total.toLocaleString();
      if (checkoutBtn) checkoutBtn.disabled = cart.length === 0;
    }

    root.querySelectorAll('.pos-product').forEach(function (btn) {
      btn.addEventListener('click', function () {
        var name = btn.dataset.name;
        var price = Number(btn.dataset.price);
        var existing = null;
        for (var i = 0; i < cart.length; i++) {
          if (cart[i].name === name) { existing = cart[i]; break; }
        }
        if (existing) existing.qty += 1;
        else cart.push({ name: name, price: price, qty: 1 });
        render();
      });
    });

    if (checkoutBtn) {
      checkoutBtn.addEventListener('click', function () {
        if (cart.length === 0) return;
        cart = [];
        render();
        checkoutBtn.textContent = '会計しました';
        setTimeout(function () { checkoutBtn.textContent = '会計する'; }, 1500);
      });
    }

    render();
  }

  /* ──────────────────────────────────────────────
     座席変更マップ（ゲートの座席変更タブで使用）
     config: { root, rows, cols, currentSeat, takenRate, confirmBtn, onConfirm }
  ────────────────────────────────────────────── */
  function initSeatMap(config) {
    var root = config.root;
    if (!root) return;

    var ROWS = 'ABCDEFGHIJKLMN'.slice(0, config.rows || 8);
    var cols = config.cols || 12;
    var current = config.currentSeat;
    var takenRate = config.takenRate != null ? config.takenRate : 0.25;
    var selected = null;
    var confirmBtn = config.confirmBtn;

    function updateConfirmState() {
      if (confirmBtn) confirmBtn.disabled = !selected;
    }

    var takenSet = {};
    for (var ri = 0; ri < ROWS.length; ri++) {
      for (var ci = 1; ci <= cols; ci++) {
        var label = ROWS[ri] + '-' + ci;
        if (label !== current && Math.random() < takenRate) takenSet[label] = true;
      }
    }

    var wrap = document.createElement('div');
    wrap.className = 'seatmap-wrap';

    var screenEl = document.createElement('div');
    screenEl.className = 'seatmap-screen';
    wrap.appendChild(screenEl);

    var grid = document.createElement('div');
    grid.className = 'seatmap-grid';

    ROWS.split('').forEach(function (rowLetter) {
      var rowEl = document.createElement('div');
      rowEl.className = 'seatmap-row';

      var labelEl = document.createElement('span');
      labelEl.className = 'seatmap-row__label';
      labelEl.textContent = rowLetter;
      rowEl.appendChild(labelEl);

      for (var c = 1; c <= cols; c++) {
        var seatLabel = rowLetter + '-' + c;
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'seat-btn';
        btn.textContent = String(c);
        btn.dataset.seat = seatLabel;

        if (seatLabel === current) {
          btn.classList.add('seat-btn--current');
          btn.disabled = true;
        } else if (takenSet[seatLabel]) {
          btn.disabled = true;
        } else {
          btn.addEventListener('click', function () {
            if (selected && selected !== this) {
              selected.classList.remove('seat-btn--selected');
            }
            if (selected === this) {
              selected.classList.remove('seat-btn--selected');
              selected = null;
            } else {
              selected = this;
              selected.classList.add('seat-btn--selected');
            }
            updateConfirmState();
          });
        }
        rowEl.appendChild(btn);
      }
      grid.appendChild(rowEl);
    });

    wrap.appendChild(grid);

    var legend = document.createElement('div');
    legend.className = 'seatmap-legend';
    legend.innerHTML =
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-surface3)"></span>空席</span>' +
      '<span><span class="seatmap-legend__dot" style="background:#2A2D38"></span>使用不可（他の予約）</span>' +
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-red)"></span>現在の座席</span>' +
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-green)"></span>変更先（選択中）</span>';
    wrap.appendChild(legend);

    root.innerHTML = '';
    root.appendChild(wrap);
    updateConfirmState();

    if (confirmBtn) {
      confirmBtn.onclick = function () {
        if (!selected) return;
        if (config.onConfirm) config.onConfirm(selected.dataset.seat);
      };
    }
  }

  window.AdminUI = {
    initPosCart: initPosCart,
    initSeatMap: initSeatMap,
  };
})();
