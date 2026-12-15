/* ============================================================
   HAL CINEMA — gate.js（G07 窓口 admin/gate.html）
   仕様：docs/admin/05_gate.md 4章
   ・入場受付：予約番号／QR で照会 → 判定 → 入場を記録（二重入場を防ぐ）
   ・予約一覧：上映回ごとの予約と入場状況
   ・座席変更：実際の予約状況の座席マップから人数分を選んで変更

   【モック】
   ・作品・スクリーン・使用不可の席・「今日／今」は seed.json（AdminData 経由）
   ・予約・チケットは窓口専用の data/admin/gate-sample.json（seed.json とは分けておく）
   ・入場記録・座席変更はこのブラウザの localStorage に保存する
   API 接続時は load / persist を 05_gate.md 4-5 の API に置き換える
   ============================================================ */
(function () {
  var SAMPLE_URL = '../data/admin/gate-sample.json';
  var STORE_KEY = 'hal_gate_reservations_v2';   // テストデータを作り直したら番号を上げる
  var OPEN_BEFORE = 15;   // 入場は上映開始の15分前から
  var LATE_LIMIT = 30;    // 途中入場は上映開始の30分後まで

  var MSG = {
    M20: function (n) { return '入場を記録しました（' + n + '名）'; },
    M21: function (t) { return 'このチケットはすでに入場済みです（' + t + ' 入場）'; },
    M22: 'この予約はキャンセルされています',
    M23: function (why, when) { return 'この上映回には入場できません（' + why + '：' + when + '）'; },
    M24: '予約が見つかりません。予約番号を確認してください',
    M25: function (from, to) { return '座席を ' + from + ' から ' + to + ' に変更します。よろしいですか？'; },
    M26: '座席を変更しました',
    M27: function (why) { return 'この予約は座席を変更できません（' + why + '）'; },
  };

  var O, db, sample;
  var reservations = [];
  var today = '2026-12-02';
  var now = '14:30';
  var blockedByScreen = {};   // screen_id -> { 'F-5': true }

  // 【API】Go API（/api/admin/gate/*）につなぐときは initApi だけを使う（判定・入場記録・座席変更はサーバーで行う）
  if (window.AdminAPI && !window.AdminAPI.mock) {
    AdminData.useApi();
    initApi();
    return;
  }

  /* ── 読み込み ─────────────────────────── */
  AdminData.onReady(function (adminDb) {
    O = window.Office;
    db = adminDb;
    if (db.meta) {
      today = db.meta.today || today;
      now = db.meta.now || now;
    }
    fetch(SAMPLE_URL, { cache: 'no-store' })
      .then(function (res) { if (!res.ok) throw new Error('HTTP ' + res.status); return res.json(); })
      .then(function (data) {
        sample = data;
        buildBlocked();
        reservations = loadReservations();
        init();
      })
      .catch(function (e) {
        document.querySelector('.page-section').insertAdjacentHTML('afterbegin',
          '<div class="form-alert">窓口のテストデータを読み込めませんでした（' + O.esc(e.message) + '）。data/admin/gate-sample.json があるか確認してください。</div>');
      });
  });

  function copy(v) { return JSON.parse(JSON.stringify(v)); }

  function loadReservations() {
    try {
      var saved = JSON.parse(localStorage.getItem(STORE_KEY));
      if (Array.isArray(saved) && saved.length) return saved;
    } catch (e) {}
    return copy(sample.reservations);
  }

  function persist() {
    try { localStorage.setItem(STORE_KEY, JSON.stringify(reservations)); } catch (e) {}
  }

  // ダッシュボード「清掃・設備」の不具合のうち、未解決で使用不可の席
  function buildBlocked() {
    (db.issues || []).forEach(function (i) {
      if (!i.blocked || i.status !== 0 || !i.seat) return;
      var screen = (db.screens || []).filter(function (s) { return s.name === i.place; })[0];
      if (!screen) return;
      blockedByScreen[screen.id] = blockedByScreen[screen.id] || {};
      blockedByScreen[screen.id][i.seat] = true;
    });
  }

  /* ── 参照・表示用 ─────────────────────── */
  function byId(list, id) { return (list || []).filter(function (x) { return x.id === id; })[0]; }
  function showOf(r) { return byId(sample.shows, r.show_id); }
  function movieTitle(id) { var m = byId(db.movies, id); return m ? m.title : '（作品不明）'; }
  function screenOf(id) { return byId(db.screens, id) || { id: id, name: 'SCREEN ' + id, seats: 0 }; }
  function toMin(t) { var p = t.split(':'); return Number(p[0]) * 60 + Number(p[1]); }
  function toHM(m) { return ('0' + Math.floor(m / 60)).slice(-2) + ':' + ('0' + (m % 60)).slice(-2); }

  function showLabel(s) {
    return O.md(s.date, true) + ' ' + s.start + '〜' + s.end + ' ／ ' + screenOf(s.screen_id).name;
  }

  function seatKey(s) {
    var p = s.split('-');
    return p[0].charCodeAt(0) * 100 + Number(p[1]);
  }
  function sortSeats(list) { return list.slice().sort(function (a, b) { return seatKey(a) - seatKey(b); }); }
  function seatText(list) { return sortSeats(list).join(', '); }

  function isActive(r) { return r.status !== 2 && r.ticket.status !== 3; }
  function blockedSeatsOf(r) {
    var b = blockedByScreen[showOf(r).screen_id] || {};
    return r.seats.filter(function (s) { return b[s]; });
  }

  function find(query) {
    var q = String(query || '').trim().toUpperCase();
    if (!q) return null;
    if (/^\d{6}$/.test(q)) q = 'HAL-' + q;
    return reservations.filter(function (r) { return r.no === q || r.ticket.qr === q; })[0] || null;
  }

  // 照会結果の判定（05_gate.md 4-1）。入場を記録できるのは ok のときだけ
  function judge(r) {
    var s = showOf(r);
    if (!isActive(r)) return { kind: 'cancelled', tone: 'error', msg: MSG.M22 };
    if (r.ticket.used_at) return { kind: 'entered', tone: 'error', msg: MSG.M21(r.ticket.used_at) };
    if (s.date !== today) return { kind: 'outside', tone: 'warn', msg: MSG.M23('本日の上映ではありません', showLabel(s)) };
    if (toMin(s.end) <= toMin(now)) return { kind: 'outside', tone: 'warn', msg: MSG.M23('上映が終了しています', showLabel(s)) };
    var open = toMin(s.start) - OPEN_BEFORE;
    var last = toMin(s.start) + LATE_LIMIT;
    if (toMin(now) < open) return { kind: 'outside', tone: 'warn', msg: MSG.M23('入場は ' + toHM(open) + ' からです', showLabel(s)) };
    if (toMin(now) > last) return { kind: 'outside', tone: 'warn', msg: MSG.M23('途中入場は ' + toHM(last) + ' までです', showLabel(s)) };
    return { kind: 'ok', tone: 'ok', msg: 'このチケットで入場できます' };
  }

  function statusBadge(r) {
    if (!isActive(r)) return '<span class="badge badge--red">キャンセル</span>';
    if (r.ticket.used_at) return '<span class="badge badge--green">入場済み</span>';
    return '<span class="badge badge--gray">未入場</span>';
  }

  function showStats(showId) {
    var active = reservations.filter(function (r) { return r.show_id === showId && isActive(r); });
    var sum = function (list) { return list.reduce(function (n, r) { return n + r.seats.length; }, 0); };
    return {
      entered: sum(active.filter(function (r) { return r.ticket.used_at; })),
      reserved: sum(active),
      cancelled: reservations.filter(function (r) { return r.show_id === showId && !isActive(r); }).length,
    };
  }

  function resultRows(r) {
    var s = showOf(r);
    var blocked = blockedSeatsOf(r);
    return '<div class="gate-result__rows">' +
      '<span class="gate-result__key">予約番号</span><span><b>' + O.esc(r.no) + '</b>　' + statusBadge(r) + '</span>' +
      '<span class="gate-result__key">作品</span><span>' + O.esc(movieTitle(s.movie_id)) + '</span>' +
      '<span class="gate-result__key">上映</span><span>' + O.esc(showLabel(s)) + '</span>' +
      '<span class="gate-result__key">座席</span><span>' + O.esc(seatText(r.seats)) + '（' + r.seats.length + '名）' +
        (blocked.length ? '<br><span class="badge badge--orange">' + O.esc(blocked.join(', ')) + ' は使用不可（設備の不具合）。座席変更してください</span>' : '') + '</span>' +
      '<span class="gate-result__key">氏名</span><span>' + O.esc(r.name) + (r.guest ? '（ゲスト）' : '（会員）') + '</span>' +
      (r.ticket.used_at ? '<span class="gate-result__key">入場時刻</span><span>' + O.esc(r.ticket.used_at) + '</span>' : '') +
    '</div>';
  }

  function openTab(tab) {
    var btn = document.querySelector('.subtab-item[data-tab="' + tab + '"]');
    if (btn) btn.click();
  }

  /* ── 入場を記録 ───────────────────────── */
  function enter(r) {
    if (judge(r).kind !== 'ok') return false;   // 二重入場などはここでも止める
    r.ticket.status = 2;                        // t_TICKET.f_ticket_status 2:入場済
    r.ticket.used_at = now;                     // f_used_at（モックの「今」）
    persist();
    O.toast(MSG.M20(r.seats.length));
    renderList();
    return true;
  }

  /* ════════ ① 入場受付 ════════ */
  var entryForm, entryInput, entryResult, entryHint;

  function lookupEntry(query) {
    var r = find(query);
    entryHint.hidden = true;
    entryResult.hidden = false;
    if (!r) {
      entryResult.className = 'gate-result gate-result--error';
      entryResult.innerHTML = '<div class="gate-result__msg">' + O.esc(MSG.M24) + '</div>';
      return;
    }
    renderEntryResult(r, null);
  }

  function renderEntryResult(r, doneMsg) {
    var j = judge(r);
    var tone = doneMsg ? 'ok' : j.tone;
    var s = showOf(r);
    var st = showStats(s.id);
    entryResult.className = 'gate-result gate-result--' + tone;
    entryResult.innerHTML =
      '<div class="gate-result__msg">' + O.esc(doneMsg || j.msg) + '</div>' +
      resultRows(r) +
      (!doneMsg && j.kind === 'ok'
        ? '<div class="gate-result__actions"><button class="toolbar__btn toolbar__btn--primary" type="button" id="entry-enter">入場を記録する</button></div>'
        : '') +
      (s.date === today
        ? '<p class="gate-count">この回の入場　<b>' + st.entered + '</b> / ' + screenOf(s.screen_id).seats + ' 名（予約 ' + st.reserved + ' 席）</p>'
        : '');
    var btn = document.getElementById('entry-enter');
    if (btn) {
      btn.addEventListener('click', function () {
        if (!enter(r)) return;
        renderEntryResult(r, MSG.M20(r.seats.length));
        entryInput.value = '';
        entryInput.focus();
      });
      btn.focus();
    }
  }

  // QR 読み取りのテスト：テストデータの予約から1件選んで、読み取ったものとして照会する
  function simulateScan() {
    var todays = reservations.filter(function (r) { return showOf(r).date === today; });
    var ready = todays.filter(function (r) { return judge(r).kind === 'ok'; });
    var pool = ready.length && Math.random() < 0.65 ? ready : reservations;
    var r = pool[Math.floor(Math.random() * pool.length)];
    openTab('entry');
    entryInput.value = r.ticket.qr;
    lookupEntry(r.ticket.qr);
  }

  /* ════════ ② 予約一覧 ════════ */
  var listShow, listStatus, listSearch, listSummary, listBody;

  function sortedShows() {
    return sample.shows.slice().sort(function (a, b) {
      return a.date < b.date ? -1 : a.date > b.date ? 1 : toMin(a.start) - toMin(b.start);
    });
  }

  // 初期値：これから始まる一番近い本日の回（なければ上映中、それもなければ最初の回）
  function defaultShowId(shows) {
    var t = toMin(now);
    var todays = shows.filter(function (s) { return s.date === today; });
    var next = todays.filter(function (s) { return toMin(s.start) >= t; })[0];
    var running = todays.filter(function (s) { return toMin(s.end) > t; })[0];
    return (next || running || shows[0]).id;
  }

  function fillShowOptions() {
    var shows = sortedShows();
    listShow.innerHTML = shows.map(function (s) {
      return '<option value="' + s.id + '">' + O.esc(showLabel(s) + ' ／ ' + movieTitle(s.movie_id)) + '</option>';
    }).join('');
    listShow.value = String(defaultShowId(shows));
  }

  function renderList() {
    if (!listBody) return;
    var showId = Number(listShow.value);
    var show = byId(sample.shows, showId);
    var st = showStats(showId);
    listSummary.innerHTML = '入場 <b>' + st.entered + '</b> / ' + screenOf(show.screen_id).seats + ' 名　' +
      '（予約 ' + st.reserved + ' 席 ／ キャンセル ' + st.cancelled + ' 件）';

    var status = listStatus.value;
    var q = listSearch.value.trim().toUpperCase();
    var rows = reservations.filter(function (r) {
      if (r.show_id !== showId) return false;
      if (status === 'ready' && !(isActive(r) && !r.ticket.used_at)) return false;
      if (status === 'entered' && !(isActive(r) && r.ticket.used_at)) return false;
      if (status === 'cancelled' && isActive(r)) return false;
      if (q && r.no.toUpperCase().indexOf(q) === -1 && r.name.toUpperCase().indexOf(q) === -1) return false;
      return true;
    }).sort(function (a, b) { return seatKey(sortSeats(a.seats)[0]) - seatKey(sortSeats(b.seats)[0]); });

    if (!rows.length) {
      listBody.innerHTML = '<tr><td colspan="7" class="empty-state">該当する予約がありません</td></tr>';
      return;
    }
    listBody.innerHTML = rows.map(function (r) {
      var j = judge(r);
      var canChange = isActive(r) && !r.ticket.used_at && !(show.date === today && toMin(show.end) <= toMin(now));
      var blocked = blockedSeatsOf(r);
      return '<tr class="' + (isActive(r) ? '' : 'row--muted') + '">' +
        '<td><b>' + O.esc(r.no) + '</b></td>' +
        '<td>' + O.esc(r.name) + (r.guest ? '<span class="sub">ゲスト</span>' : '') + '</td>' +
        '<td>' + O.esc(seatText(r.seats)) + (blocked.length ? '<span class="sub sub--warn">' + O.esc(blocked.join(', ')) + ' 使用不可</span>' : '') + '</td>' +
        '<td class="numeric">' + r.seats.length + '</td>' +
        '<td>' + statusBadge(r) + '</td>' +
        '<td>' + (r.ticket.used_at ? O.esc(r.ticket.used_at) : '—') + '</td>' +
        '<td class="actions">' +
          (j.kind === 'ok' ? '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" type="button" data-enter="' + r.id + '">入場を記録</button>' : '') +
          (canChange ? '<button class="toolbar__btn toolbar__btn--sm" type="button" data-seat="' + r.id + '">座席変更</button>' : '') +
        '</td>' +
      '</tr>';
    }).join('');
  }

  /* ════════ ③ 座席変更 ════════ */
  var seatForm, seatInput, seatResult, seatMap, seatFoot, seatFootText, seatConfirm;
  var seatTarget = null;
  var selected = [];

  function seatChangeBlocker(r) {
    var s = showOf(r);
    if (!isActive(r)) return 'キャンセル済み';
    if (r.ticket.used_at) return '入場済み';
    if (s.date < today || (s.date === today && toMin(s.end) <= toMin(now))) return '上映終了後';
    return null;
  }

  function lookupSeat(query) {
    var r = find(query);
    seatTarget = null;
    selected = [];
    seatMap.innerHTML = '';
    seatFoot.hidden = true;
    seatResult.hidden = false;
    if (!r) {
      seatResult.className = 'gate-result gate-result--error';
      seatResult.innerHTML = '<div class="gate-result__msg">' + O.esc(MSG.M24) + '</div>';
      return;
    }
    var why = seatChangeBlocker(r);
    if (why) {
      seatResult.className = 'gate-result gate-result--error';
      seatResult.innerHTML = '<div class="gate-result__msg">' + O.esc(MSG.M27(why)) + '</div>' + resultRows(r);
      return;
    }
    seatTarget = r;
    renderSeatInfo();
    renderSeatMap();
  }

  function renderSeatInfo() {
    var r = seatTarget;
    var blocked = blockedSeatsOf(r);
    seatResult.className = 'gate-result gate-result--' + (blocked.length ? 'warn' : 'ok');
    seatResult.innerHTML =
      '<div class="gate-result__msg">' +
        (blocked.length
          ? '現在の座席に使用不可の席（' + O.esc(blocked.join(', ')) + '）が含まれています。変更先を ' + r.seats.length + ' 席選んでください'
          : '変更先の座席を ' + r.seats.length + ' 席選んでください') +
      '</div>' + resultRows(r);
  }

  function renderSeatMap() {
    var r = seatTarget;
    var show = showOf(r);
    var layout = sample.layouts[show.screen_id];
    var blocked = blockedByScreen[show.screen_id] || {};
    var taken = {};
    reservations.forEach(function (o) {
      if (o.id !== r.id && o.show_id === show.id && isActive(o)) o.seats.forEach(function (s) { taken[s] = true; });
    });
    var current = {};
    r.seats.forEach(function (s) { current[s] = true; });

    var html = '<div class="seatmap-wrap"><div class="seatmap-screen"></div><div class="seatmap-grid">';
    layout.rows.split('').forEach(function (row) {
      html += '<div class="seatmap-row"><span class="seatmap-row__label">' + row + '</span>';
      for (var c = 1; c <= layout.cols; c++) {
        var s = row + '-' + c;
        var cls = 'seat-btn';
        var attr = '';
        var title = s;
        if (blocked[s]) { cls += ' seat-btn--blocked'; attr = ' disabled'; title += '：使用不可（設備の不具合）'; }
        else if (taken[s]) { cls += ' seat-btn--taken'; attr = ' disabled'; title += '：他の予約'; }
        if (current[s]) { cls += ' seat-btn--current'; title += '（現在の座席）'; }
        if (selected.indexOf(s) !== -1) cls += ' seat-btn--selected';
        html += '<button type="button" class="' + cls + '" data-seat-id="' + s + '" title="' + title + '" aria-label="' + title + '"' + attr + '>' + c + '</button>';
      }
      html += '</div>';
    });
    html += '</div><div class="seatmap-legend">' +
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-surface3)"></span>空席</span>' +
      '<span><span class="seatmap-legend__dot" style="background:#2A2D38"></span>他の予約</span>' +
      '<span><span class="seatmap-legend__dot" style="background:repeating-linear-gradient(135deg,#7f1d1d 0 3px,#2A2D38 3px 6px)"></span>使用不可（設備の不具合）</span>' +
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-red)"></span>現在の座席</span>' +
      '<span><span class="seatmap-legend__dot" style="background:var(--ad-green)"></span>変更先（選択中）</span>' +
    '</div></div>';
    seatMap.innerHTML = html;
    updateSeatFoot();
  }

  function sameSeats(a, b) { return seatText(a) === seatText(b); }

  function updateSeatFoot() {
    var n = seatTarget.seats.length;
    seatFoot.hidden = false;
    var text = '変更先：' + (selected.length ? seatText(selected) : '—') + '（' + selected.length + ' / ' + n + ' 席）';
    if (selected.length === n && sameSeats(selected, seatTarget.seats)) text += '　※ 今と同じ座席です';
    seatFootText.textContent = text;
    seatConfirm.disabled = !(selected.length === n && !sameSeats(selected, seatTarget.seats));
  }

  function toggleSeat(s) {
    var i = selected.indexOf(s);
    if (i !== -1) selected.splice(i, 1);
    else if (selected.length < seatTarget.seats.length) selected.push(s);
    else { O.toast('選べるのは ' + seatTarget.seats.length + ' 席までです。選んだ席をもう一度押すと外せます', 'error'); return; }
    renderSeatMap();
  }

  function confirmSeatChange() {
    var r = seatTarget;
    var from = seatText(r.seats);
    var to = seatText(selected);
    O.confirm({
      title: '座席の変更',
      message: MSG.M25(from, to),
      okLabel: '変更する',
      onOk: function () {
        r.seats = sortSeats(selected);   // t_RESERVATION_DETAIL 更新、t_SEAT_STOCK は旧席0・新席1
        selected = [];
        persist();
        O.toast(MSG.M26);
        renderSeatInfo();
        renderSeatMap();
        renderList();
      },
    });
  }

  /* ── 初期化 ───────────────────────────── */
  function init() {
    entryForm = document.getElementById('entry-form');
    entryInput = document.getElementById('entry-input');
    entryResult = document.getElementById('entry-result');
    entryHint = document.getElementById('entry-hint');
    entryForm.addEventListener('submit', function (e) { e.preventDefault(); lookupEntry(entryInput.value); });
    document.getElementById('gate-qr-btn').addEventListener('click', simulateScan);

    listShow = document.getElementById('list-show');
    listStatus = document.getElementById('list-status');
    listSearch = document.getElementById('list-search');
    listSummary = document.getElementById('list-summary');
    listBody = document.getElementById('list-tbody');
    fillShowOptions();
    [listShow, listStatus].forEach(function (el) { el.addEventListener('change', renderList); });
    listSearch.addEventListener('input', renderList);
    listBody.addEventListener('click', function (e) {
      var t = e.target.closest('button');
      if (!t) return;
      if (t.dataset.enter) {
        var r = byId(reservations, Number(t.dataset.enter));
        if (r) enter(r);
      } else if (t.dataset.seat) {
        var r2 = byId(reservations, Number(t.dataset.seat));
        if (!r2) return;
        openTab('seat');
        seatInput.value = r2.no;
        lookupSeat(r2.no);
      }
    });
    renderList();

    seatForm = document.getElementById('seat-form');
    seatInput = document.getElementById('seat-input');
    seatResult = document.getElementById('seat-result');
    seatMap = document.getElementById('seat-map');
    seatFoot = document.getElementById('seat-foot');
    seatFootText = document.getElementById('seat-foot-text');
    seatConfirm = document.getElementById('seat-confirm');
    seatForm.addEventListener('submit', function (e) { e.preventDefault(); lookupSeat(seatInput.value); });
    seatMap.addEventListener('click', function (e) {
      var b = e.target.closest('.seat-btn');
      if (b && !b.disabled && seatTarget) toggleSeat(b.dataset.seatId);
    });
    document.getElementById('seat-clear').addEventListener('click', function () { selected = []; renderSeatMap(); });
    seatConfirm.addEventListener('click', confirmSeatChange);

    document.getElementById('gate-reset').addEventListener('click', function () {
      O.confirm({
        title: '窓口のテストデータに戻す',
        message: 'このブラウザに保存した入場記録・座席変更を消して、テストデータの状態に戻します。よろしいですか？',
        okLabel: '戻す',
        onOk: function () {
          try { localStorage.removeItem(STORE_KEY); } catch (e) {}
          reservations = copy(sample.reservations);
          entryResult.hidden = true; entryHint.hidden = false; entryInput.value = '';
          seatResult.hidden = true; seatMap.innerHTML = ''; seatFoot.hidden = true; seatTarget = null; seatInput.value = '';
          renderList();
          O.toast('窓口のテストデータに戻しました');
        },
      });
    });
  }

  /* ════════ API 版（Go API → DB）05_gate.md 4-5 ════════
     ※ この IIFE は API のとき先頭で return するため、ここで使う状態はすべて initApi の中で持つ */
  function initApi() {
    var API = window.AdminAPI;
    var REASON = {
      not_today: '本日の上映ではありません',
      ended: '上映が終了しています',
    };
    var BLOCKER = {
      reservation_cancelled: 'キャンセル済み', ticket_invalid: 'キャンセル済み', no_ticket: 'キャンセル済み',
      already_entered: '入場済み', ended: '上映終了後',
    };
    var entryView = null;     // 入場受付で照会中の予約（TicketView）
    var listItems = [];       // 予約一覧に出している予約
    var seatView = null;      // 座席変更で照会中の予約
    var seatData = null;      // 座席マップ（/schedules/{id}/seats）
    var selected = [];        // 変更先の座席（{id, label}）
    var listSeq = 0, searchTimer = null;
    var entryForm, entryInput, entryResult, entryHint;
    var listShow, listStatus, listSearch, listSummary, listBody;
    var seatForm, seatInput, seatResult, seatMap, seatFoot, seatFootText, seatConfirm;

    function hm(rfc) { var m = /T(\d{2}:\d{2})/.exec(rfc || ''); return m ? m[1] : (rfc || ''); }
    function showLabelOf(v) { return O.md(v.show_date, true) + ' ' + v.start_time + '〜' + v.end_time + ' ／ ' + v.screen_name; }
    function sortedLabels(list) { return sortSeats(list || []); }

    function judgeOf(v) {
      var j = v.judgement || {};
      switch (j.result) {
        case 'ok': return { ok: true, tone: 'ok', msg: 'このチケットで入場できます' };
        case 'already_entered': return { tone: 'error', msg: MSG.M21(hm(v.used_at)) };
        case 'cancelled': return { tone: 'error', msg: MSG.M22 };
        default:
          var why = j.reason === 'too_early' ? '入場は ' + j.open_at + ' からです'
                  : j.reason === 'too_late' ? '途中入場は ' + j.close_at + ' までです'
                  : (REASON[j.reason] || '時間外です');
          return { tone: 'warn', msg: MSG.M23(why, showLabelOf(v)) };
      }
    }

    function badgeOf(state) {
      if (state === 'cancelled') return '<span class="badge badge--red">キャンセル</span>';
      if (state === 'entered') return '<span class="badge badge--green">入場済み</span>';
      return '<span class="badge badge--gray">未入場</span>';
    }

    function rowsOf(v) {
      var blocked = v.unusable_seats || [];
      return '<div class="gate-result__rows">' +
        '<span class="gate-result__key">予約番号</span><span><b>' + O.esc(v.reservation_code) + '</b>　' + badgeOf(v.state) + '</span>' +
        '<span class="gate-result__key">作品</span><span>' + O.esc(v.movie_title) + '</span>' +
        '<span class="gate-result__key">上映</span><span>' + O.esc(showLabelOf(v)) + '</span>' +
        '<span class="gate-result__key">座席</span><span>' + O.esc(sortedLabels(v.seat_labels).join(', ')) + '（' + v.count + '名）' +
          (blocked.length ? '<br><span class="badge badge--orange">' + O.esc(blocked.join(', ')) + ' は使用不可（設備の不具合）。座席変更してください</span>' : '') + '</span>' +
        '<span class="gate-result__key">氏名</span><span>' + O.esc(v.name) + (v.is_guest ? '（ゲスト）' : '（会員）') + '</span>' +
        (v.used_at ? '<span class="gate-result__key">入場時刻</span><span>' + O.esc(hm(v.used_at)) + '</span>' : '') +
      '</div>';
    }

    function lookup(key) {
      return API.post('/api/admin/gate/tickets/lookup', { key: String(key || '').trim() });
    }

    function notFound(el, e) {
      el.hidden = false;
      el.className = 'gate-result gate-result--error';
      var msg = e && (e.status === 404 || e.status === 400) ? MSG.M24 : API.message(e, MSG.M24);
      el.innerHTML = '<div class="gate-result__msg">' + O.esc(msg) + '</div>';
    }

    /* ── ① 入場受付 ── */
    function lookupEntry(key) {
      entryHint.hidden = true;
      if (!String(key || '').trim()) return;
      lookup(key).then(function (v) { entryView = v; renderEntry(null); })
        .catch(function (e) { entryView = null; notFound(entryResult, e); });
    }

    function renderEntry(doneMsg) {
      var v = entryView;
      var j = judgeOf(v);
      entryResult.hidden = false;
      entryResult.className = 'gate-result gate-result--' + (doneMsg ? 'ok' : j.tone);
      entryResult.innerHTML =
        '<div class="gate-result__msg">' + O.esc(doneMsg || j.msg) + '</div>' +
        rowsOf(v) +
        (!doneMsg && j.ok && v.ticket_id
          ? '<div class="gate-result__actions"><button class="toolbar__btn toolbar__btn--primary" type="button" id="entry-enter">入場を記録する</button></div>'
          : '') +
        (v.stats ? '<p class="gate-count">この回の入場　<b>' + v.stats.entered + '</b> / ' + v.stats.screen_seats + ' 名（予約 ' + v.stats.reserved + ' 席）</p>' : '');
      var btn = document.getElementById('entry-enter');
      if (btn) {
        btn.addEventListener('click', function () {
          btn.disabled = true;
          enter(v.ticket_id).then(function (r) {
            if (!r) { btn.disabled = false; return; }
            return lookup(v.reservation_code).then(function (fresh) {
              entryView = fresh;
              renderEntry(MSG.M20(r.entered_count));
              entryInput.value = '';
              entryInput.focus();
            });
          });
        });
        btn.focus();
      }
    }

    // 入場を記録（成功なら応答、失敗ならトーストを出して null）
    function enter(ticketId) {
      return API.post('/api/admin/gate/tickets/' + ticketId + '/enter').then(function (r) {
        O.toast(MSG.M20(r.entered_count));
        renderList();
        return r;
      }).catch(function (e) {
        var j = e.body && e.body.judgement;
        var msg = j && j.result === 'already_entered' ? MSG.M21(hm(e.body.used_at)) : API.message(e, '入場を記録できませんでした');
        O.toast(msg, 'error');
        renderList();
        return null;
      });
    }

    // QR 読み取りのテスト：予約一覧に出ている予約から1件選んで照会する
    function simulateScan() {
      if (!listItems.length) { O.toast('予約一覧に予約がありません（本日の上映回を選んでください）', 'error'); return; }
      var ready = listItems.filter(function (r) { return r.judgement && r.judgement.result === 'ok'; });
      var pool = ready.length && Math.random() < 0.65 ? ready : listItems;
      var r = pool[Math.floor(Math.random() * pool.length)];
      openTab('entry');
      entryInput.value = r.reservation_code;
      lookupEntry(r.reservation_code);
    }

    /* ── ② 予約一覧 ── */
    function loadSchedules() {
      return API.get('/api/admin/gate/schedules').then(function (r) {
        var list = r.schedules || [];
        if (!list.length) {
          listShow.innerHTML = '<option value="">本日の上映回はありません</option>';
          renderList();
          return;
        }
        listShow.innerHTML = list.map(function (s) {
          return '<option value="' + s.schedule_id + '">' + O.esc(O.md(s.show_date, true) + ' ' + s.start_time + '〜' + s.end_time + ' ／ ' + s.screen_name + ' ／ ' + s.movie_title) + '</option>';
        }).join('');
        listShow.value = String(r.default_schedule_id || list[0].schedule_id);
        renderList();
      }).catch(function (e) { O.toast(API.message(e, '上映回を読み込めませんでした'), 'error'); });
    }

    function renderList() {
      if (!listBody) return;
      var id = listShow.value;
      if (!id) {
        listItems = [];
        listSummary.textContent = '';
        listBody.innerHTML = '<tr><td colspan="7" class="empty-state">上映回がありません</td></tr>';
        return;
      }
      var my = ++listSeq;
      var q = '?status=' + encodeURIComponent(listStatus.value || 'all') + '&q=' + encodeURIComponent(listSearch.value.trim());
      API.get('/api/admin/gate/schedules/' + id + '/reservations' + q).then(function (r) {
        if (my !== listSeq) return;
        var t = r.totals;
        listItems = r.reservations || [];
        listSummary.innerHTML = '入場 <b>' + t.entered + '</b> / ' + t.screen_seats + ' 名　（予約 ' + t.reserved + ' 席 ／ キャンセル ' + t.cancelled + ' 件）';
        if (!listItems.length) {
          listBody.innerHTML = '<tr><td colspan="7" class="empty-state">該当する予約がありません</td></tr>';
          return;
        }
        listBody.innerHTML = listItems.map(function (x) {
          var blocked = x.unusable_seats || [];
          return '<tr class="' + (x.state === 'cancelled' ? 'row--muted' : '') + '">' +
            '<td><b>' + O.esc(x.reservation_code) + '</b></td>' +
            '<td>' + O.esc(x.name) + (x.is_guest ? '<span class="sub">ゲスト</span>' : '') + '</td>' +
            '<td>' + O.esc(sortedLabels(x.seat_labels).join(', ')) + (blocked.length ? '<span class="sub sub--warn">' + O.esc(blocked.join(', ')) + ' 使用不可</span>' : '') + '</td>' +
            '<td class="numeric">' + x.count + '</td>' +
            '<td>' + badgeOf(x.state) + '</td>' +
            '<td>' + (x.used_at ? O.esc(hm(x.used_at)) : '—') + '</td>' +
            '<td class="actions">' +
              (x.judgement && x.judgement.result === 'ok' && x.ticket_id ? '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" type="button" data-enter="' + x.ticket_id + '">入場を記録</button>' : '') +
              (x.can_change_seats ? '<button class="toolbar__btn toolbar__btn--sm" type="button" data-seat="' + O.esc(x.reservation_code) + '">座席変更</button>' : '') +
            '</td>' +
          '</tr>';
        }).join('');
      }).catch(function (e) {
        if (my !== listSeq) return;
        listBody.innerHTML = '<tr><td colspan="7" class="empty-state">' + O.esc(API.message(e, '予約を読み込めませんでした')) + '</td></tr>';
      });
    }

    /* ── ③ 座席変更 ── */
    function lookupSeat(key) {
      seatView = null; seatData = null; selected = [];
      seatMap.innerHTML = '';
      seatFoot.hidden = true;
      if (!String(key || '').trim()) return;
      lookup(key).then(function (v) {
        if (v.seat_change_blocker) {
          seatResult.hidden = false;
          seatResult.className = 'gate-result gate-result--error';
          seatResult.innerHTML = '<div class="gate-result__msg">' + O.esc(MSG.M27(BLOCKER[v.seat_change_blocker] || v.seat_change_blocker)) + '</div>' + rowsOf(v);
          return;
        }
        seatView = v;
        renderSeatInfo();
        return loadSeatMap();
      }).catch(function (e) { notFound(seatResult, e); });
    }

    function loadSeatMap() {
      var v = seatView;
      return API.get('/api/admin/gate/schedules/' + v.schedule_id + '/seats?reservation_id=' + v.reservation_id).then(function (r) {
        seatData = r;
        renderSeatMap();
      }).catch(function (e) { O.toast(API.message(e, '座席を読み込めませんでした'), 'error'); });
    }

    function renderSeatInfo() {
      var v = seatView;
      var blocked = v.unusable_seats || [];
      seatResult.hidden = false;
      seatResult.className = 'gate-result gate-result--' + (blocked.length ? 'warn' : 'ok');
      seatResult.innerHTML =
        '<div class="gate-result__msg">' +
          (blocked.length
            ? '現在の座席に使用不可の席（' + O.esc(blocked.join(', ')) + '）が含まれています。変更先を ' + v.count + ' 席選んでください'
            : '変更先の座席を ' + v.count + ' 席選んでください') +
        '</div>' + rowsOf(v);
    }

    function isSelected(id) { return selected.some(function (s) { return s.id === id; }); }

    function renderSeatMap() {
      var byRow = {};
      seatData.seats.forEach(function (s) { (byRow[s.row_label] = byRow[s.row_label] || []).push(s); });
      var html = '<div class="seatmap-wrap"><div class="seatmap-screen"></div><div class="seatmap-grid">';
      seatData.rows.forEach(function (row) {
        html += '<div class="seatmap-row"><span class="seatmap-row__label">' + O.esc(row) + '</span>';
        (byRow[row] || []).forEach(function (s) {
          var cls = 'seat-btn';
          var attr = '';
          var title = s.label;
          if (s.status === 'unusable') { cls += ' seat-btn--blocked'; attr = ' disabled'; title += '：使用不可（設備の不具合）'; }
          else if ((s.status === 'reserved' || s.status === 'held') && !s.current) { cls += ' seat-btn--taken'; attr = ' disabled'; title += '：他の予約'; }
          if (s.current) { cls += ' seat-btn--current'; title += '（現在の座席）'; }
          if (isSelected(s.seat_id)) cls += ' seat-btn--selected';
          html += '<button type="button" class="' + cls + '" data-seat-id="' + s.seat_id + '" data-label="' + O.esc(s.label) + '" title="' + O.esc(title) + '" aria-label="' + O.esc(title) + '"' + attr + '>' + s.seat_number + '</button>';
        });
        html += '</div>';
      });
      html += '</div><div class="seatmap-legend">' +
        '<span><span class="seatmap-legend__dot" style="background:var(--ad-surface3)"></span>空席</span>' +
        '<span><span class="seatmap-legend__dot" style="background:#2A2D38"></span>他の予約</span>' +
        '<span><span class="seatmap-legend__dot" style="background:repeating-linear-gradient(135deg,#7f1d1d 0 3px,#2A2D38 3px 6px)"></span>使用不可（設備の不具合）</span>' +
        '<span><span class="seatmap-legend__dot" style="background:var(--ad-red)"></span>現在の座席</span>' +
        '<span><span class="seatmap-legend__dot" style="background:var(--ad-green)"></span>変更先（選択中）</span>' +
      '</div></div>';
      seatMap.innerHTML = html;
      updateSeatFoot();
    }

    function selectedLabels() { return selected.map(function (s) { return s.label; }); }

    function updateSeatFoot() {
      var n = seatView.count;
      var labels = selectedLabels();
      var same = labels.length === n && sortSeats(labels).join(',') === sortSeats(seatView.seat_labels).join(',');
      seatFoot.hidden = false;
      seatFootText.textContent = '変更先：' + (labels.length ? sortSeats(labels).join(', ') : '—') + '（' + labels.length + ' / ' + n + ' 席）' + (same ? '　※ 今と同じ座席です' : '');
      seatConfirm.disabled = !(labels.length === n && !same);
    }

    function toggleSeat(id, label) {
      var i = -1;
      selected.forEach(function (s, k) { if (s.id === id) i = k; });
      if (i !== -1) selected.splice(i, 1);
      else if (selected.length < seatView.count) selected.push({ id: id, label: label });
      else { O.toast('選べるのは ' + seatView.count + ' 席までです。選んだ席をもう一度押すと外せます', 'error'); return; }
      renderSeatMap();
    }

    function confirmSeatChange() {
      var v = seatView;
      O.confirm({
        title: '座席の変更',
        message: MSG.M25(sortSeats(v.seat_labels).join(', '), sortSeats(selectedLabels()).join(', ')),
        okLabel: '変更する',
        onOk: function () {
          API.patch('/api/admin/gate/reservations/' + v.reservation_id + '/seats', { seat_ids: selected.map(function (s) { return s.id; }) })
            .then(function () {
              O.toast(MSG.M26);
              renderList();
              return lookup(v.reservation_code).then(function (fresh) {
                seatView = fresh; selected = [];
                renderSeatInfo();
                return loadSeatMap();
              });
            }).catch(function (e) {
              O.toast(API.message(e, '座席を変更できませんでした（他の予約に取られた可能性があります）'), 'error');
              selected = [];
              loadSeatMap();
            });
        },
      });
    }

    /* ── 初期化 ── */
    AdminData.onReady(function () {
      O = window.Office;
      entryForm = document.getElementById('entry-form');
      entryInput = document.getElementById('entry-input');
      entryResult = document.getElementById('entry-result');
      entryHint = document.getElementById('entry-hint');
      entryInput.placeholder = '予約番号（HAL＋14桁）または QR コード';
      entryForm.addEventListener('submit', function (e) { e.preventDefault(); lookupEntry(entryInput.value); });
      document.getElementById('gate-qr-btn').addEventListener('click', simulateScan);

      listShow = document.getElementById('list-show');
      listStatus = document.getElementById('list-status');
      listSearch = document.getElementById('list-search');
      listSummary = document.getElementById('list-summary');
      listBody = document.getElementById('list-tbody');
      [listShow, listStatus].forEach(function (el) { el.addEventListener('change', renderList); });
      listSearch.addEventListener('input', function () {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(renderList, 250);
      });
      listBody.addEventListener('click', function (e) {
        var t = e.target.closest('button');
        if (!t) return;
        if (t.dataset.enter) {
          t.disabled = true;
          enter(Number(t.dataset.enter));
        } else if (t.dataset.seat) {
          openTab('seat');
          seatInput.value = t.dataset.seat;
          lookupSeat(t.dataset.seat);
        }
      });

      seatForm = document.getElementById('seat-form');
      seatInput = document.getElementById('seat-input');
      seatResult = document.getElementById('seat-result');
      seatMap = document.getElementById('seat-map');
      seatFoot = document.getElementById('seat-foot');
      seatFootText = document.getElementById('seat-foot-text');
      seatConfirm = document.getElementById('seat-confirm');
      seatInput.placeholder = '予約番号（HAL＋14桁）';
      seatForm.addEventListener('submit', function (e) { e.preventDefault(); lookupSeat(seatInput.value); });
      seatMap.addEventListener('click', function (e) {
        var b = e.target.closest('.seat-btn');
        if (b && !b.disabled && seatView) toggleSeat(Number(b.dataset.seatId), b.dataset.label);
      });
      document.getElementById('seat-clear').addEventListener('click', function () { selected = []; if (seatData) renderSeatMap(); });
      seatConfirm.addEventListener('click', confirmSeatChange);

      // テストデータ用の「戻す」ボタンと注記は API では使わない
      var foot = document.querySelector('.gate-foot');
      if (foot) foot.innerHTML = '<p class="note">※ 予約・入場記録・座席変更はサーバー（データベース）に保存されます。</p>';

      loadSchedules();
    });
  }
})();
