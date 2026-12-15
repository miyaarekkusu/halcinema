/* ============================================================
   HAL CINEMA — sales.js（G05 売上・精算）
   ※ モック：売上は日付から決まる疑似乱数のサンプル。締め・精算の操作はメモリ上のみ（再読み込みで戻る）
   API 接続時の置き換え先：
     GET    /api/admin/sales?from=&to=&group=day|movie|screen
     POST   /api/admin/closings/{date}      DELETE /api/admin/closings/{date}
     POST   /api/admin/settlements/calculate?month=YYYY-MM
     GET    /api/admin/settlements?month=   PATCH /api/admin/settlements/{id}
     GET    /api/admin/settlements/export?month=
   【API】（AdminAPI.mock でないとき）上記をそのまま使う（initApi）。日次締めの一覧は GET /api/admin/closings?month=
   ============================================================ */
(function () {
  var O = window.Office;
  var M = window.AdminModel;
  var ADMIN_NAME = sessionStorage.getItem('hal_admin_id') || 'admin';
  if (window.AdminAPI && !window.AdminAPI.mock) {
    AdminData.useApi();
    initApi();
    return;
  }
  var addDays = M.addDays, dayShows = M.dayShows, dayTotals = M.dayTotals;

  // データ読み込み後（AdminData.onReady）に入る
  var TODAY, SCREENS, MOVIES, DISTS, CONTRACTS, FIRST_DAY, closings, settlements;

  function monthsList() {
    var list = [];
    var d = O.parseDate(FIRST_DAY);
    var end = O.parseDate(TODAY);
    while (d <= end) {
      list.push(d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0'));
      d.setMonth(d.getMonth() + 1);
    }
    return list;
  }

  function monthLabel(m) { var p = m.split('-'); return p[0] + '年' + Number(p[1]) + '月'; }

  function daysOfMonth(m) {
    var p = m.split('-').map(Number);
    var last = new Date(p[0], p[1], 0).getDate();
    var out = [];
    for (var i = 1; i <= last; i++) out.push(m + '-' + String(i).padStart(2, '0'));
    return out;
  }

  function unclosedDays(m) {
    return daysOfMonth(m).filter(function (d) { return d <= TODAY && !closings[d]; });
  }

  function renderClosing() {
    var m = document.getElementById('closing-month').value;
    var tbody = document.getElementById('closing-tbody');
    var sum = { ticket: 0, food: 0, goods: 0, total: 0, admitted: 0, sold: 0 };

    tbody.innerHTML = daysOfMonth(m).map(function (d) {
      var future = d > TODAY;
      var cl = closings[d];
      if (future) {
        return '<tr class="row--muted"><td>' + O.md(d, true) + '</td>' +
          '<td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td>' +
          '<td><span class="sub">（未来）</span></td><td></td></tr>';
      }
      var v = cl ? cl.values : dayTotals(d);
      Object.keys(sum).forEach(function (k) { sum[k] += v[k]; });
      var numStyle = cl ? '' : ' style="color:var(--ad-text-muted)"';
      var status = cl
        ? '<span class="badge badge--green">✔ 締め済</span><span class="sub">' + O.esc(cl.by) + ' ' + cl.at + '</span>'
        : (d === TODAY ? '<span class="badge badge--blue">本日・集計中</span>' : '<span class="badge badge--yellow">未締め</span>');
      var action = cl
        ? '<button class="toolbar__btn toolbar__btn--sm" data-undo="' + d + '">解除</button>'
        : '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" data-close="' + d + '">締める</button>';
      return '<tr class="' + (!cl && d < TODAY ? 'row--warn' : '') + '">' +
        '<td>' + O.md(d, true) + '</td>' +
        '<td class="numeric"' + numStyle + '>' + O.yen(v.ticket) + '</td>' +
        '<td class="numeric"' + numStyle + '>' + O.yen(v.food) + '</td>' +
        '<td class="numeric"' + numStyle + '>' + O.yen(v.goods) + '</td>' +
        '<td class="numeric"' + numStyle + '><b>' + O.yen(v.total) + '</b></td>' +
        '<td class="numeric"' + numStyle + '>' + v.admitted.toLocaleString() + ' / ' + v.sold.toLocaleString() + '</td>' +
        '<td>' + status + '</td>' +
        '<td class="actions">' + action + '</td>' +
      '</tr>';
    }).join('');

    var un = unclosedDays(m).filter(function (d) { return d < TODAY; }).length;
    document.getElementById('closing-tfoot').innerHTML =
      '<tr><td>月計</td><td class="numeric">' + O.yen(sum.ticket) + '</td><td class="numeric">' + O.yen(sum.food) + '</td>' +
      '<td class="numeric">' + O.yen(sum.goods) + '</td><td class="numeric">' + O.yen(sum.total) + '</td>' +
      '<td class="numeric">' + sum.admitted.toLocaleString() + ' / ' + sum.sold.toLocaleString() + '</td>' +
      '<td colspan="2">' + (un ? '<span class="badge badge--yellow">未締め ' + un + '日</span>' : '<span class="badge badge--green">すべて締め済</span>') + '</td></tr>';
    document.getElementById('closing-unclosed').textContent = '';
  }

  function doClose(date) {
    var v = dayTotals(date);
    O.confirm({
      title: O.md(date, true) + ' の締め',
      html: (date === TODAY ? '<span style="color:#fb923c">本日の営業がまだ終わっていない可能性があります。</span><br>' : '') +
        '以下の金額で確定します。よろしいですか？' +
        '<dl class="kv"><dt>チケット</dt><dd>' + O.yen(v.ticket) + '</dd><dt>フード</dt><dd>' + O.yen(v.food) + '</dd>' +
        '<dt>グッズ</dt><dd>' + O.yen(v.goods) + '</dd><dt>合計</dt><dd>' + O.yen(v.total) + '</dd>' +
        '<dt>入場 / 販売</dt><dd>' + v.admitted + ' / ' + v.sold + '</dd></dl>',
      okLabel: '確定する',
      onOk: function () {
        var now = new Date();
        closings[date] = { values: v, by: ADMIN_NAME, at: String(now.getHours()).padStart(2, '0') + ':' + String(now.getMinutes()).padStart(2, '0') };
        AdminData.save('closings');
        O.toast(O.md(date) + ' の売上を確定しました');
        renderClosing();
        renderSettlement();
      },
    });
  }

  function undoClose(date) {
    O.confirm({
      title: '締めの解除',
      message: O.md(date, true) + ' の締めを解除すると数字が再集計されます。よろしいですか？（支配人のみ）',
      okLabel: '解除する',
      onOk: function () {
        delete closings[date];
        AdminData.save('closings');
        O.toast(O.md(date) + ' の締めを解除しました');
        renderClosing();
        renderSettlement();
      },
    });
  }

  /* ════════ 売上集計 ════════ */
  var group = 'day';

  function aggregate(from, to) {
    var days = [];
    var byMovie = {};
    var byScreen = {};
    var total = { ticket: 0, food: 0, goods: 0, sold: 0, admitted: 0, capacity: 0 };
    for (var d = from; d <= to && d <= TODAY; d = addDays(d, 1)) {
      var t = dayTotals(d);
      days.push({ date: d, ticket: t.ticket, food: t.food, goods: t.goods, total: t.total, sold: t.sold, admitted: t.admitted });
      ['ticket', 'food', 'goods', 'sold', 'admitted', 'capacity'].forEach(function (k) { total[k] += t[k]; });
      dayShows(d).forEach(function (s) {
        [[byMovie, s.movie_id], [byScreen, s.screen_id]].forEach(function (pair) {
          var o = pair[0][pair[1]] || (pair[0][pair[1]] = { key: pair[1], shows: 0, sold: 0, ticket: 0, capacity: 0 });
          o.shows += s.count; o.capacity += s.capacity;
          o.sold += s.sold; o.ticket += s.ticket;
        });
      });
    }
    return { days: days, byMovie: byMovie, byScreen: byScreen, total: total };
  }

  function renderSummary() {
    var from = document.getElementById('sum-from').value;
    var to = document.getElementById('sum-to').value;
    var chart = document.getElementById('sum-chart');
    var thead = document.getElementById('sum-thead');
    var tbody = document.getElementById('sum-tbody');

    if (!from || !to || from > to) {
      chart.innerHTML = '<div class="empty-state">期間を正しく指定してください</div>';
      thead.innerHTML = ''; tbody.innerHTML = '';
      document.getElementById('sum-stats').innerHTML = '';
      return;
    }

    var a = aggregate(from, to);
    var tot = a.total;
    var sales = tot.ticket + tot.food + tot.goods;
    document.getElementById('sum-stats').innerHTML = [
      ['総売上', O.yen(sales)],
      ['チケット売上（興収）', O.yen(tot.ticket)],
      ['動員', tot.admitted.toLocaleString() + '人'],
      ['平均単価', tot.sold ? O.yen(tot.ticket / tot.sold) : '—'],
    ].map(function (s) {
      return '<div class="stat-card"><div class="stat-card__body"><span class="stat-card__label">' + s[0] + '</span><span class="stat-card__value">' + s[1] + '</span></div></div>';
    }).join('');

    var legend = document.getElementById('sum-legend');
    var title = document.getElementById('sum-chart-title');

    if (!a.days.length) {
      chart.innerHTML = '<div class="empty-state">この期間の売上はまだありません</div>';
      thead.innerHTML = ''; tbody.innerHTML = '';
      return;
    }

    if (group === 'day') {
      title.textContent = '日別売上';
      legend.innerHTML = '<span><i class="c-ticket"></i>チケット</span><span><i class="c-food"></i>フード</span><span><i class="c-goods"></i>グッズ</span>';
      var max = Math.max.apply(null, a.days.map(function (d) { return d.total; })) || 1;
      var step = Math.ceil(a.days.length / 16);
      chart.innerHTML =
        '<div class="vbars">' + a.days.map(function (d) {
          return '<div class="vbars__col" title="' + O.md(d.date, true) + ' ' + O.yen(d.total) + '">' +
            '<span class="c-ticket" style="height:' + (d.ticket / max * 100) + '%"></span>' +
            '<span class="c-food" style="height:' + (d.food / max * 100) + '%"></span>' +
            '<span class="c-goods" style="height:' + (d.goods / max * 100) + '%"></span></div>';
        }).join('') + '</div>' +
        '<div class="vbars__labels">' + a.days.map(function (d, i) {
          return '<span>' + (i % step === 0 ? O.md(d.date).replace(/^0/, '') : '') + '</span>';
        }).join('') + '</div>';
      thead.innerHTML = '<tr><th>日付</th><th class="numeric">チケット</th><th class="numeric">フード</th><th class="numeric">グッズ</th><th class="numeric">合計</th><th class="numeric">動員</th></tr>';
      tbody.innerHTML = a.days.slice().reverse().map(function (d) {
        return '<tr><td>' + O.md(d.date, true) + '</td><td class="numeric">' + O.yen(d.ticket) + '</td><td class="numeric">' + O.yen(d.food) +
          '</td><td class="numeric">' + O.yen(d.goods) + '</td><td class="numeric"><b>' + O.yen(d.total) + '</b></td><td class="numeric">' + d.admitted.toLocaleString() + '</td></tr>';
      }).join('');
      return;
    }

    var isMovie = group === 'movie';
    var rows = Object.values(isMovie ? a.byMovie : a.byScreen).sort(function (x, y) { return y.ticket - x.ticket; });
    var name = function (r) { return isMovie ? MOVIES[r.key] : SCREENS[r.key - 1].name; };
    var top = rows.length ? rows[0].ticket : 1;
    title.textContent = isMovie ? '作品別 興行収入' : 'スクリーン別 興行収入';
    legend.innerHTML = '<span><i class="c-ticket"></i>チケット売上</span>';
    chart.innerHTML = '<div class="hbars">' + rows.map(function (r) {
      return '<div class="hbar"><span class="hbar__label" title="' + O.esc(name(r)) + '">' + O.esc(name(r)) + '</span>' +
        '<span class="hbar__track"><span class="hbar__fill" style="display:block;width:' + (r.ticket / top * 100) + '%"></span></span>' +
        '<span class="hbar__val">' + O.yen(r.ticket) + '</span></div>';
    }).join('') + '</div>';
    thead.innerHTML = '<tr><th>' + (isMovie ? '作品' : 'スクリーン') + '</th><th class="numeric">上映回数</th><th class="numeric">動員</th><th class="numeric">興収</th><th class="numeric">平均単価</th><th class="numeric">座席稼働率</th></tr>';
    tbody.innerHTML = rows.map(function (r) {
      return '<tr><td><b>' + O.esc(name(r)) + '</b></td><td class="numeric">' + r.shows + '回</td><td class="numeric">' + r.sold.toLocaleString() +
        '</td><td class="numeric">' + O.yen(r.ticket) + '</td><td class="numeric">' + (r.sold ? O.yen(r.ticket / r.sold) : '—') +
        '</td><td class="numeric">' + (r.capacity ? (r.sold / r.capacity * 100).toFixed(1) + '%' : '—') + '</td></tr>';
    }).join('');
  }

  /* ════════ 配給精算 ════════ */
  // status 0:下書き / 1:確定 / 2:支払済

  function calcMonth(m) {
    var days = daysOfMonth(m).filter(function (d) { return d <= TODAY; });
    var rows = [];
    CONTRACTS.forEach(function (c) {
      var box = 0, adm = 0;
      days.forEach(function (d) {
        if (d < c.start || d > c.end) return;
        dayShows(d).forEach(function (s) {
          if (s.contract_id === c.id) { box += s.ticket; adm += s.admitted; }
        });
      });
      if (!box) return;
      var byShare = Math.round(box * c.share / 100);
      rows.push({
        id: m + '-' + c.id, contract_id: c.id, movie: MOVIES[c.movie_id], dist: DISTS[c.dist_id],
        box: box, adm: adm, share: c.share, byShare: byShare, mg: c.mg,
        pay: Math.max(byShare, c.mg), mgApplied: c.mg > byShare, status: 0, paid_at: null,
      });
    });
    return rows;
  }

  var SETTLE_BADGE = ['<span class="badge badge--gray">下書き</span>', '<span class="badge badge--blue">確定</span>', '<span class="badge badge--green">支払済</span>'];

  function renderSettlement() {
    var m = document.getElementById('settle-month').value;
    var rows = settlements[m];
    var tbody = document.getElementById('settle-tbody');
    var tfoot = document.getElementById('settle-tfoot');
    var notice = document.getElementById('settle-notice');
    var un = unclosedDays(m);

    notice.hidden = !un.length;
    if (un.length) notice.textContent = '⚠ 未締めの日が ' + un.length + '日 あります（' + un.map(function (d) { return O.md(d); }).join('、') + '）。締めてから精算してください。';

    var csvBtn = document.getElementById('settle-csv-btn');
    if (!rows || !rows.length) {
      tbody.innerHTML = '<tr><td colspan="10" class="empty-state">' + monthLabel(m) + 'の精算はまだ計算していません。「精算を計算する」を押してください</td></tr>';
      tfoot.innerHTML = '';
      csvBtn.disabled = true;
      return;
    }
    csvBtn.disabled = !rows.some(function (r) { return r.status >= 1; });

    tbody.innerHTML = rows.map(function (r) {
      var action = r.status === 0 ? '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" data-approve="' + r.id + '">承認</button>'
                 : r.status === 1 ? '<button class="toolbar__btn toolbar__btn--sm" data-paid="' + r.id + '">支払済</button>'
                 : '<span class="sub">' + O.md(r.paid_at) + ' 支払</span>';
      return '<tr>' +
        '<td><b>' + O.esc(r.movie) + '</b></td><td>' + O.esc(r.dist) + '</td>' +
        '<td class="numeric">' + O.yen(r.box) + '</td><td class="numeric">' + r.adm.toLocaleString() + '</td>' +
        '<td class="numeric">' + O.pct(r.share) + '</td><td class="numeric">' + O.yen(r.byShare) + '</td>' +
        '<td class="numeric">' + O.yen(r.mg) + '</td>' +
        '<td class="numeric"><b>' + O.yen(r.pay) + '</b>' + (r.mgApplied ? ' ※' : '') + '</td>' +
        '<td>' + SETTLE_BADGE[r.status] + '</td><td class="actions">' + action + '</td></tr>';
    }).join('');

    var sumBox = rows.reduce(function (s, r) { return s + r.box; }, 0);
    var sumPay = rows.reduce(function (s, r) { return s + r.pay; }, 0);
    var sumAdm = rows.reduce(function (s, r) { return s + r.adm; }, 0);
    tfoot.innerHTML = '<tr><td colspan="2">合計</td><td class="numeric">' + O.yen(sumBox) + '</td><td class="numeric">' + sumAdm.toLocaleString() +
      '</td><td colspan="3"></td><td class="numeric">' + O.yen(sumPay) + '</td><td colspan="2"></td></tr>';
  }

  function calculate() {
    var m = document.getElementById('settle-month').value;
    var run = function () {
      var prev = settlements[m] || [];
      var fresh = calcMonth(m);
      // 確定・支払済の行は上書きしない。下書きだけ作り直す
      var kept = prev.filter(function (r) { return r.status >= 1; });
      var keptIds = kept.map(function (r) { return r.contract_id; });
      settlements[m] = kept.concat(fresh.filter(function (r) { return keptIds.indexOf(r.contract_id) === -1; }))
        .sort(function (a, b) { return a.contract_id - b.contract_id; });
      saveSettlements();
      O.toast(monthLabel(m) + 'の精算を計算しました（下書き ' + (settlements[m].length - kept.length) + '件）');
      renderSettlement();
    };
    var un = unclosedDays(m);
    if (un.length) {
      O.confirm({
        title: '未締めの日があります',
        message: '未締めの日が ' + un.length + '日 あります。このまま計算しますか？（未締めの日はその時点の集計値で計算します）',
        okLabel: '計算する',
        onOk: run,
      });
    } else {
      run();
    }
  }

  // 精算データを保存（表示用に付けた作品名・配給会社名は保存しない）
  function saveSettlements() {
    var db = AdminData.db;
    var plain = {};
    Object.keys(settlements).forEach(function (m) {
      plain[m] = settlements[m].map(function (r) {
        var o = Object.assign({}, r);
        delete o.movie;
        delete o.dist;
        return o;
      });
    });
    db.settlements = plain;
    AdminData.save('settlements');
    db.settlements = settlements;   // 画面ではこれまでどおり名前つきのデータを使う
  }

  function findRow(id) {
    var m = id.slice(0, 7);
    return (settlements[m] || []).find(function (r) { return r.id === id; });
  }

  function approve(id) {
    var r = findRow(id);
    O.confirm({
      title: '精算の承認',
      html: '<b>' + O.esc(r.movie) + '</b>（' + O.esc(r.dist) + '）<br>支払額 <b>' + O.yen(r.pay) + '</b> で確定します。<br>承認すると再計算できなくなります。よろしいですか？',
      okLabel: '承認する',
      onOk: function () { r.status = 1; saveSettlements(); O.toast('承認しました'); renderSettlement(); },
    });
  }

  var payingId = null;
  function openPaid(id) {
    var r = findRow(id);
    payingId = id;
    document.getElementById('paid-target').innerHTML = '<b>' + O.esc(r.movie) + '</b>（' + O.esc(r.dist) + '）<br>支払額 ' + O.yen(r.pay);
    var input = document.getElementById('pf-date');
    input.value = TODAY;
    O.clearFormErrors(document.getElementById('paid-form'));
    O.openModal('paid-modal');
  }

  function savePaid() {
    var input = document.getElementById('pf-date');
    if (!input.value) { O.setFieldError(input, '支払日を入力してください'); return; }
    var r = findRow(payingId);
    r.status = 2;
    r.paid_at = input.value;
    saveSettlements();
    O.closeModal('paid-modal');
    O.toast('支払済にしました');
    renderSettlement();
  }

  var downloadCsv = O.downloadCsv;

  function exportSettlement() {
    var m = document.getElementById('settle-month').value;
    var rows = (settlements[m] || []).filter(function (r) { return r.status >= 1; });
    downloadCsv('settlement_' + m + '.csv', [['対象月', '作品', '配給会社', '興収', '動員', '歩合率(%)', '興収×歩合', '最低保証', '支払額', '状態', '支払日']]
      .concat(rows.map(function (r) {
        return [m, r.movie, r.dist, r.box, r.adm, r.share, r.byShare, r.mg, r.pay, ['下書き', '確定', '支払済'][r.status], r.paid_at || ''];
      })));
  }

  function exportSummary() {
    var from = document.getElementById('sum-from').value;
    var to = document.getElementById('sum-to').value;
    if (!from || !to || from > to) return;
    var a = aggregate(from, to);
    if (group === 'day') {
      downloadCsv('sales_day_' + from + '_' + to + '.csv', [['日付', 'チケット', 'フード', 'グッズ', '合計', '動員']]
        .concat(a.days.map(function (d) { return [d.date, d.ticket, d.food, d.goods, d.total, d.admitted]; })));
    } else {
      var isMovie = group === 'movie';
      downloadCsv('sales_' + group + '_' + from + '_' + to + '.csv', [[isMovie ? '作品' : 'スクリーン', '上映回数', '動員', '興収']]
        .concat(Object.values(isMovie ? a.byMovie : a.byScreen).map(function (r) {
          return [isMovie ? MOVIES[r.key] : SCREENS[r.key - 1].name, r.shows, r.sold, r.ticket];
        })));
    }
  }

  /* ════════ 初期化 ════════ */
  AdminData.onReady(function (db) {
    TODAY = O.today;
    SCREENS = M.SCREENS; MOVIES = M.MOVIES; DISTS = M.DISTS; CONTRACTS = M.CONTRACTS; FIRST_DAY = M.FIRST_DAY;
    closings = M.closings;   // 11/29 と 今日 が未締め
    settlements = db.settlements;
    // 精算データには契約IDしかないので、表示用に作品名・配給会社名を付ける
    Object.keys(settlements).forEach(function (m) {
      settlements[m].forEach(function (r) {
        var c = CONTRACTS.find(function (x) { return x.id === r.contract_id; });
        r.movie = MOVIES[c.movie_id];
        r.dist = DISTS[c.dist_id];
      });
    });

    var months = monthsList();
    var current = TODAY.slice(0, 7);
    var opts = months.slice().reverse().map(function (m) { return '<option value="' + m + '">' + monthLabel(m) + '</option>'; }).join('');
    document.getElementById('closing-month').innerHTML = opts;
    document.getElementById('settle-month').innerHTML = opts;
    document.getElementById('closing-month').value = current;
    // 精算は前月を初期表示（当月は月末まで確定できないため）
    document.getElementById('settle-month').value = months[months.length - 2] || current;

    document.getElementById('sum-from').value = current + '-01';
    document.getElementById('sum-to').value = TODAY;
    // 当月の頭だとデータが少ないので、前月1日からにする
    document.getElementById('sum-from').value = (months[months.length - 2] || current) + '-01';

    renderClosing();
    renderSummary();
    renderSettlement();

    document.getElementById('closing-month').addEventListener('input', renderClosing);
    document.getElementById('settle-month').addEventListener('input', renderSettlement);
    document.getElementById('sum-from').addEventListener('input', renderSummary);
    document.getElementById('sum-to').addEventListener('input', renderSummary);
    document.querySelectorAll('#sum-group button').forEach(function (btn) {
      btn.addEventListener('click', function () {
        group = btn.dataset.group;
        document.querySelectorAll('#sum-group button').forEach(function (b) { b.classList.toggle('is-active', b === btn); });
        renderSummary();
      });
    });
    document.getElementById('settle-calc-btn').addEventListener('click', calculate);
    document.getElementById('settle-csv-btn').addEventListener('click', exportSettlement);
    document.getElementById('sum-csv-btn').addEventListener('click', exportSummary);
    document.getElementById('paid-save-btn').addEventListener('click', savePaid);

    document.addEventListener('click', function (e) {
      var t = e.target;
      if (t.dataset.close) doClose(t.dataset.close);
      else if (t.dataset.undo) undoClose(t.dataset.undo);
      else if (t.dataset.approve) approve(t.dataset.approve);
      else if (t.dataset.paid) openPaid(t.dataset.paid);
    });
  });

  /* ════════ API 版（Go API → DB）════════
     ※ この IIFE は API のとき先頭で return するため、上の var（SETTLE_BADGE など）は使えない。必要なものはここで定義する */
  function initApi() {
    var API = window.AdminAPI;
    var BADGE = ['<span class="badge badge--gray">下書き</span>', '<span class="badge badge--blue">確定</span>', '<span class="badge badge--green">支払済</span>'];
    var today = O.toISO(new Date());
    var groupBy = 'day';
    var closingData = null;   // 最後に読んだ /api/admin/closings
    var settleData = null;    // 最後に読んだ /api/admin/settlements
    var sumData = null;       // 最後に読んだ /api/admin/sales
    var seq = { closing: 0, sum: 0, settle: 0 };
    var payingId = null;

    function err(e, fallback) { O.toast(API.message(e, fallback), 'error'); }
    function atLabel(v) { return (v || '').replace('T', ' ').slice(5, 16); }

    function monthsBack(n) {
      var out = [];
      var d = O.parseDate(today.slice(0, 7) + '-01');
      for (var i = 0; i < n; i++) {
        out.push(d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0'));
        d.setMonth(d.getMonth() - 1);
      }
      return out;   // 新しい順
    }

    /* ── 日次締め ── */
    function loadClosing() {
      var m = document.getElementById('closing-month').value;
      var my = ++seq.closing;
      return API.get('/api/admin/closings?month=' + m).then(function (r) {
        if (my !== seq.closing) return;
        closingData = r;
        renderClosingApi();
      }).catch(function (e) { err(e, '日次締めを読み込めませんでした'); });
    }

    function renderClosingApi() {
      var r = closingData;
      document.getElementById('closing-tbody').innerHTML = r.days.map(function (row) {
        var d = row.date;
        if (row.future) {
          return '<tr class="row--muted"><td>' + O.md(d, true) + '</td>' +
            '<td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td><td class="numeric">—</td>' +
            '<td><span class="sub">（未来）</span></td><td></td></tr>';
        }
        var v = row.values;
        var numStyle = row.closed ? '' : ' style="color:var(--ad-text-muted)"';
        var status = row.closed
          ? '<span class="badge badge--green">✔ 締め済</span><span class="sub">' + O.esc(row.by || '') + ' ' + atLabel(row.at) + '</span>'
          : (d === r.today ? '<span class="badge badge--blue">本日・集計中</span>' : '<span class="badge badge--yellow">未締め</span>');
        var action = row.closed
          ? (HalAdmin.can(['manager']) ? '<button class="toolbar__btn toolbar__btn--sm" data-undo="' + d + '">解除</button>' : '')
          : '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" data-close="' + d + '">締める</button>';
        return '<tr class="' + (!row.closed && d < r.today ? 'row--warn' : '') + '">' +
          '<td>' + O.md(d, true) + '</td>' +
          '<td class="numeric"' + numStyle + '>' + O.yen(v.ticket) + '</td>' +
          '<td class="numeric"' + numStyle + '>' + O.yen(v.food) + '</td>' +
          '<td class="numeric"' + numStyle + '>' + O.yen(v.goods) + '</td>' +
          '<td class="numeric"' + numStyle + '><b>' + O.yen(v.total) + '</b></td>' +
          '<td class="numeric"' + numStyle + '>' + v.admitted.toLocaleString() + ' / ' + v.sold.toLocaleString() + '</td>' +
          '<td>' + status + '</td>' +
          '<td class="actions">' + action + '</td>' +
        '</tr>';
      }).join('');
      var s = r.total;
      var un = (r.unclosed_dates || []).length;
      document.getElementById('closing-tfoot').innerHTML =
        '<tr><td>月計</td><td class="numeric">' + O.yen(s.ticket) + '</td><td class="numeric">' + O.yen(s.food) + '</td>' +
        '<td class="numeric">' + O.yen(s.goods) + '</td><td class="numeric">' + O.yen(s.total) + '</td>' +
        '<td class="numeric">' + s.admitted.toLocaleString() + ' / ' + s.sold.toLocaleString() + '</td>' +
        '<td colspan="2">' + (un ? '<span class="badge badge--yellow">未締め ' + un + '日</span>' : '<span class="badge badge--green">すべて締め済</span>') + '</td></tr>';
      document.getElementById('closing-unclosed').textContent = '';
    }

    function closeDay(date) {
      var row = closingData && closingData.days.filter(function (x) { return x.date === date; })[0];
      var v = row && row.values;
      if (!v) return;
      O.confirm({
        title: O.md(date, true) + ' の締め',
        html: (date === closingData.today ? '<span style="color:#fb923c">本日の営業がまだ終わっていない可能性があります。</span><br>' : '') +
          '以下の金額で確定します。よろしいですか？' +
          '<dl class="kv"><dt>チケット</dt><dd>' + O.yen(v.ticket) + '</dd><dt>フード</dt><dd>' + O.yen(v.food) + '</dd>' +
          '<dt>グッズ</dt><dd>' + O.yen(v.goods) + '</dd><dt>合計</dt><dd>' + O.yen(v.total) + '</dd>' +
          '<dt>入場 / 販売</dt><dd>' + v.admitted + ' / ' + v.sold + '</dd></dl>' +
          '<span class="sub">※ 確定する金額は、実行した時点でサーバーが集計し直した値です</span>',
        okLabel: '確定する',
        onOk: function () {
          API.post('/api/admin/closings/' + date).then(function () {
            O.toast(O.md(date) + ' の売上を確定しました');
          }).catch(function (e) { err(e, '締めを保存できませんでした'); })
            .then(function () { loadClosing(); loadSettle(); });
        },
      });
    }

    function undoDay(date) {
      O.confirm({
        title: '締めの解除',
        message: O.md(date, true) + ' の締めを解除すると数字が再集計されます。よろしいですか？（支配人のみ）',
        okLabel: '解除する',
        onOk: function () {
          API.del('/api/admin/closings/' + date).then(function () {
            O.toast(O.md(date) + ' の締めを解除しました');
          }).catch(function (e) { err(e, '締めを解除できませんでした'); })
            .then(function () { loadClosing(); loadSettle(); });
        },
      });
    }

    /* ── 売上集計 ── */
    function loadSummary() {
      var from = document.getElementById('sum-from').value;
      var to = document.getElementById('sum-to').value;
      var chart = document.getElementById('sum-chart');
      if (!from || !to || from > to) {
        sumData = null;
        chart.innerHTML = '<div class="empty-state">期間を正しく指定してください</div>';
        document.getElementById('sum-thead').innerHTML = '';
        document.getElementById('sum-tbody').innerHTML = '';
        document.getElementById('sum-stats').innerHTML = '';
        return;
      }
      if (to > today) to = today;   // 未来の日は出さない（モックと同じ）
      var my = ++seq.sum;
      API.get('/api/admin/sales?from=' + from + '&to=' + to + '&group=' + groupBy).then(function (r) {
        if (my !== seq.sum) return;
        sumData = r;
        renderSummaryApi();
      }).catch(function (e) {
        if (my !== seq.sum) return;
        chart.innerHTML = '<div class="empty-state">' + O.esc(API.message(e, '売上を読み込めませんでした')) + '</div>';
      });
    }

    function renderSummaryApi() {
      var r = sumData;
      var tot = r.total;
      var chart = document.getElementById('sum-chart');
      var thead = document.getElementById('sum-thead');
      var tbody = document.getElementById('sum-tbody');
      document.getElementById('sum-stats').innerHTML = [
        ['総売上', O.yen(tot.total)],
        ['チケット売上（興収）', O.yen(tot.ticket)],
        ['動員', tot.admitted.toLocaleString() + '人'],
        ['平均単価', tot.sold ? O.yen(tot.ticket / tot.sold) : '—'],
      ].map(function (s) {
        return '<div class="stat-card"><div class="stat-card__body"><span class="stat-card__label">' + s[0] + '</span><span class="stat-card__value">' + s[1] + '</span></div></div>';
      }).join('');

      var legend = document.getElementById('sum-legend');
      var title = document.getElementById('sum-chart-title');
      var rows = r.rows || [];
      if (!rows.length) {
        chart.innerHTML = '<div class="empty-state">この期間の売上はまだありません</div>';
        thead.innerHTML = ''; tbody.innerHTML = '';
        return;
      }

      if (r.group === 'day') {
        title.textContent = '日別売上';
        legend.innerHTML = '<span><i class="c-ticket"></i>チケット</span><span><i class="c-food"></i>フード</span><span><i class="c-goods"></i>グッズ</span>';
        var max = Math.max.apply(null, rows.map(function (d) { return d.total; })) || 1;
        var step = Math.ceil(rows.length / 16);
        chart.innerHTML =
          '<div class="vbars">' + rows.map(function (d) {
            return '<div class="vbars__col" title="' + O.md(d.date, true) + ' ' + O.yen(d.total) + '">' +
              '<span class="c-ticket" style="height:' + (d.ticket / max * 100) + '%"></span>' +
              '<span class="c-food" style="height:' + (d.food / max * 100) + '%"></span>' +
              '<span class="c-goods" style="height:' + (d.goods / max * 100) + '%"></span></div>';
          }).join('') + '</div>' +
          '<div class="vbars__labels">' + rows.map(function (d, i) {
            return '<span>' + (i % step === 0 ? O.md(d.date).replace(/^0/, '') : '') + '</span>';
          }).join('') + '</div>';
        thead.innerHTML = '<tr><th>日付</th><th class="numeric">チケット</th><th class="numeric">フード</th><th class="numeric">グッズ</th><th class="numeric">合計</th><th class="numeric">動員</th></tr>';
        tbody.innerHTML = rows.slice().reverse().map(function (d) {
          return '<tr><td>' + O.md(d.date, true) + '</td><td class="numeric">' + O.yen(d.ticket) + '</td><td class="numeric">' + O.yen(d.food) +
            '</td><td class="numeric">' + O.yen(d.goods) + '</td><td class="numeric"><b>' + O.yen(d.total) + '</b></td><td class="numeric">' + d.admitted.toLocaleString() + '</td></tr>';
        }).join('');
        return;
      }

      var isMovie = r.group === 'movie';
      var top = rows[0].ticket || 1;
      title.textContent = isMovie ? '作品別 興行収入' : 'スクリーン別 興行収入';
      legend.innerHTML = '<span><i class="c-ticket"></i>チケット売上</span>';
      chart.innerHTML = '<div class="hbars">' + rows.map(function (g) {
        return '<div class="hbar"><span class="hbar__label" title="' + O.esc(g.name) + '">' + O.esc(g.name) + '</span>' +
          '<span class="hbar__track"><span class="hbar__fill" style="display:block;width:' + (g.ticket / top * 100) + '%"></span></span>' +
          '<span class="hbar__val">' + O.yen(g.ticket) + '</span></div>';
      }).join('') + '</div>';
      thead.innerHTML = '<tr><th>' + (isMovie ? '作品' : 'スクリーン') + '</th><th class="numeric">上映回数</th><th class="numeric">動員</th><th class="numeric">興収</th><th class="numeric">平均単価</th><th class="numeric">座席稼働率</th></tr>';
      tbody.innerHTML = rows.map(function (g) {
        return '<tr><td><b>' + O.esc(g.name) + '</b></td><td class="numeric">' + g.shows + '回</td><td class="numeric">' + g.sold.toLocaleString() +
          '</td><td class="numeric">' + O.yen(g.ticket) + '</td><td class="numeric">' + (g.sold ? O.yen(g.avg_price) : '—') +
          '</td><td class="numeric">' + (g.capacity ? g.occupancy.toFixed(1) + '%' : '—') + '</td></tr>';
      }).join('');
    }

    function exportSummaryApi() {
      var r = sumData;
      if (!r) return;
      if (r.group === 'day') {
        O.downloadCsv('sales_day_' + r.from + '_' + r.to + '.csv', [['日付', 'チケット', 'フード', 'グッズ', '合計', '動員']]
          .concat(r.rows.map(function (d) { return [d.date, d.ticket, d.food, d.goods, d.total, d.admitted]; })));
      } else {
        var isMovie = r.group === 'movie';
        O.downloadCsv('sales_' + r.group + '_' + r.from + '_' + r.to + '.csv', [[isMovie ? '作品' : 'スクリーン', '上映回数', '動員', '興収']]
          .concat(r.rows.map(function (g) { return [g.name, g.shows, g.sold, g.ticket]; })));
      }
    }

    /* ── 配給精算 ── */
    function loadSettle() {
      var m = document.getElementById('settle-month').value;
      var my = ++seq.settle;
      return API.get('/api/admin/settlements?month=' + m).then(function (r) {
        if (my !== seq.settle) return;
        settleData = r;
        renderSettleApi();
      }).catch(function (e) { err(e, '配給精算を読み込めませんでした'); });
    }

    function renderSettleApi() {
      var r = settleData;
      var rows = r.rows || [];
      var m = r.month;
      var tbody = document.getElementById('settle-tbody');
      var tfoot = document.getElementById('settle-tfoot');
      var notice = document.getElementById('settle-notice');
      var un = r.unclosed_dates || [];
      notice.hidden = !un.length;
      if (un.length) notice.textContent = '⚠ 未締めの日が ' + un.length + '日 あります（' + un.map(function (d) { return O.md(d); }).join('、') + '）。締めてから精算してください。';

      var csvBtn = document.getElementById('settle-csv-btn');
      if (!rows.length) {
        tbody.innerHTML = '<tr><td colspan="10" class="empty-state">' + monthLabel(m) + 'の精算はまだ計算していません。「精算を計算する」を押してください</td></tr>';
        tfoot.innerHTML = '';
        csvBtn.disabled = true;
        return;
      }
      csvBtn.disabled = !rows.some(function (x) { return x.status >= 1; });
      var isManager = HalAdmin.can(['manager']);   // 承認・支払済は支配人のみ（API も 403）
      tbody.innerHTML = rows.map(function (x) {
        var action = x.status === 0 ? (isManager ? '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--primary" data-approve="' + x.id + '">承認</button>' : '')
                   : x.status === 1 ? (isManager ? '<button class="toolbar__btn toolbar__btn--sm" data-paid="' + x.id + '">支払済</button>' : '')
                   : '<span class="sub">' + (x.paid_at ? O.md(x.paid_at) : '') + ' 支払</span>';
        return '<tr>' +
          '<td><b>' + O.esc(x.movie) + '</b></td><td>' + O.esc(x.dist) + '</td>' +
          '<td class="numeric">' + O.yen(x.box) + '</td><td class="numeric">' + x.adm.toLocaleString() + '</td>' +
          '<td class="numeric">' + O.pct(x.share) + '</td><td class="numeric">' + O.yen(x.by_share) + '</td>' +
          '<td class="numeric">' + O.yen(x.mg) + '</td>' +
          '<td class="numeric"><b>' + O.yen(x.pay) + '</b>' + (x.mg_applied ? ' ※' : '') + '</td>' +
          '<td>' + BADGE[x.status] + '</td><td class="actions">' + action + '</td></tr>';
      }).join('');
      var sumBox = rows.reduce(function (s, x) { return s + x.box; }, 0);
      var sumPay = rows.reduce(function (s, x) { return s + x.pay; }, 0);
      var sumAdm = rows.reduce(function (s, x) { return s + x.adm; }, 0);
      tfoot.innerHTML = '<tr><td colspan="2">合計</td><td class="numeric">' + O.yen(sumBox) + '</td><td class="numeric">' + sumAdm.toLocaleString() +
        '</td><td colspan="3"></td><td class="numeric">' + O.yen(sumPay) + '</td><td colspan="2"></td></tr>';
    }

    function findSettle(id) {
      return ((settleData && settleData.rows) || []).filter(function (x) { return String(x.id) === String(id); })[0];
    }

    function calculateApi() {
      var m = document.getElementById('settle-month').value;
      var run = function () {
        API.post('/api/admin/settlements/calculate?month=' + m).then(function (r) {
          settleData = r;
          renderSettleApi();
          O.toast(monthLabel(m) + 'の精算を計算しました（下書き ' + r.drafts + '件）');
        }).catch(function (e) { err(e, '精算を計算できませんでした'); });
      };
      var un = (settleData && settleData.month === m && settleData.unclosed_dates) || [];
      if (un.length) {
        O.confirm({
          title: '未締めの日があります',
          message: '未締めの日が ' + un.length + '日 あります。このまま計算しますか？（未締めの日はその時点の集計値で計算します）',
          okLabel: '計算する',
          onOk: run,
        });
      } else {
        run();
      }
    }

    function approveApi(id) {
      var x = findSettle(id);
      if (!x) return;
      O.confirm({
        title: '精算の承認',
        html: '<b>' + O.esc(x.movie) + '</b>（' + O.esc(x.dist) + '）<br>支払額 <b>' + O.yen(x.pay) + '</b> で確定します。<br>承認すると再計算できなくなります。よろしいですか？',
        okLabel: '承認する',
        onOk: function () {
          API.patch('/api/admin/settlements/' + x.id, { status: 1 }).then(function () { O.toast('承認しました'); })
            .catch(function (e) { err(e, '承認できませんでした'); })
            .then(loadSettle);
        },
      });
    }

    function openPaidApi(id) {
      var x = findSettle(id);
      if (!x) return;
      payingId = x.id;
      document.getElementById('paid-target').innerHTML = '<b>' + O.esc(x.movie) + '</b>（' + O.esc(x.dist) + '）<br>支払額 ' + O.yen(x.pay);
      document.getElementById('pf-date').value = today;
      O.clearFormErrors(document.getElementById('paid-form'));
      O.openModal('paid-modal');
    }

    function savePaidApi() {
      var input = document.getElementById('pf-date');
      if (!input.value) { O.setFieldError(input, '支払日を入力してください'); return; }
      API.patch('/api/admin/settlements/' + payingId, { status: 2, paid_at: input.value }).then(function () {
        O.closeModal('paid-modal');
        O.toast('支払済にしました');
      }).catch(function (e) { O.setFieldError(input, API.message(e, '保存できませんでした')); })
        .then(loadSettle);
    }

    function exportSettleApi() {
      var r = settleData;
      if (!r) return;
      var rows = (r.rows || []).filter(function (x) { return x.status >= 1; });
      O.downloadCsv('settlement_' + r.month + '.csv', [['対象月', '作品', '配給会社', '興収', '動員', '歩合率(%)', '興収×歩合', '最低保証', '支払額', '状態', '支払日']]
        .concat(rows.map(function (x) {
          return [r.month, x.movie, x.dist, x.box, x.adm, x.share, x.by_share, x.mg, x.pay, ['下書き', '確定', '支払済'][x.status], x.paid_at || ''];
        })));
    }

    /* ── 初期化 ── */
    AdminData.onReady(function () {
      // サーバーの「今日」（JST）を今月の締め一覧から受け取ってから月の選択肢を作る
      API.get('/api/admin/closings').then(function (r) { today = r.today || today; }).catch(function () {}).then(function () {
        var months = monthsBack(13);   // 今月を含めて13か月
        var opts = months.map(function (m) { return '<option value="' + m + '">' + monthLabel(m) + '</option>'; }).join('');
        document.getElementById('closing-month').innerHTML = opts;
        document.getElementById('settle-month').innerHTML = opts;
        document.getElementById('closing-month').value = months[0];
        // 精算は前月を初期表示（当月は月末まで確定できないため）
        document.getElementById('settle-month').value = months[1];
        document.getElementById('sum-from').value = months[1] + '-01';
        document.getElementById('sum-to').value = today;

        loadClosing();
        loadSummary();
        loadSettle();
      });

      document.getElementById('closing-month').addEventListener('input', loadClosing);
      document.getElementById('settle-month').addEventListener('input', loadSettle);
      document.getElementById('sum-from').addEventListener('input', loadSummary);
      document.getElementById('sum-to').addEventListener('input', loadSummary);
      document.querySelectorAll('#sum-group button').forEach(function (btn) {
        btn.addEventListener('click', function () {
          groupBy = btn.dataset.group;
          document.querySelectorAll('#sum-group button').forEach(function (b) { b.classList.toggle('is-active', b === btn); });
          loadSummary();
        });
      });
      document.getElementById('settle-calc-btn').addEventListener('click', calculateApi);
      document.getElementById('settle-csv-btn').addEventListener('click', exportSettleApi);
      document.getElementById('sum-csv-btn').addEventListener('click', exportSummaryApi);
      document.getElementById('paid-save-btn').addEventListener('click', savePaidApi);

      document.addEventListener('click', function (e) {
        var t = e.target;
        if (t.dataset.close) closeDay(t.dataset.close);
        else if (t.dataset.undo) undoDay(t.dataset.undo);
        else if (t.dataset.approve) approveApi(t.dataset.approve);
        else if (t.dataset.paid) openPaidApi(t.dataset.paid);
      });
    });
  }
})();
