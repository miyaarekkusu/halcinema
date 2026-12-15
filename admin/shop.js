/* ============================================================
   HAL CINEMA — shop.js（G08 物販 admin/shop.html）
   仕様：docs/admin/07_shop.md 4章
   ・フード／グッズ切替（t_GOODS_ORDER_DETAIL.f_category で絞り込む）
   ・受付：まだ受理していない事前注文・オンライン注文（f_order_status 0 かつ f_accepted_at NULL）→ 受理する
     受理で f_accepted_at（受理日時）と f_staff_id（受理した担当）を記録する（07_shop.md 4-8）
   ・受理中：準備中（f_order_status 0・受理済み）→ 準備完了（1）→ 受け渡し済み（2）／キャンセル（3）
   ・在庫：t_GOODS.f_stock と f_stock_alert_threshold で欠品・残りわずかを表示
   ・POS：店頭販売。f_order_type 2・f_order_status 2（会計と同時に受け渡し）・f_accepted_at = f_ordered_at で登録し、在庫を減らす
   ・履歴：受け渡し済み・キャンセルの注文
   ・受け取り照会：注文番号／QR で照会（右上の「QRコード読み取り（テスト）」も同じ）

   【モック】
   ・商品・在庫・「今日／今」は seed.json（AdminData 経由。開発サーバーでは db.json）
   ・注文は物販専用の data/admin/shop-sample.json（seed.json とは分けておく）
   ・注文の状態変更・POS の会計・在庫の増減はこのブラウザの localStorage に保存する
     （在庫は db.goods の値に「この画面での増減」を足して表示する）
   API 接続時は load / persist を 07_shop.md 4-8 の API に置き換える
   ============================================================ */
(function () {
  var SAMPLE_URL = '../data/admin/shop-sample.json';
  // テストデータ・保存する形を変えたら番号を上げる
  // v2：注文に accepted_at（f_accepted_at）を追加。v1 の保存データは loadState で移行する
  var STORE_KEY = 'hal_shop_state_v2';
  var OLD_STORE_KEYS = ['hal_shop_state_v1'];
  var CAT_KEY = 'hal_shop_category';      // フード／グッズのどちらを開いていたか
  var URGENT_MIN = 30;                    // 上映開始まで30分以内の事前注文は「まもなく」

  var MSG = {
    M30: function (c) { return '注文を受理しました（' + c + '）'; },
    M31: function (c) { return '準備完了にしました（' + c + '）'; },
    M32: function (c) { return '受け渡しを記録しました（' + c + '）'; },
    M33: function (c) { return '注文 ' + c + ' をキャンセルします。よろしいですか？（在庫は戻ります）'; },
    M34: function (c) { return '注文をキャンセルしました（' + c + '）'; },
    M35: function (t) { return 'この注文はすでに受け渡し済みです（' + t + ' 受け渡し）'; },
    M36: 'この注文はキャンセルされています',
    M37: '注文が見つかりません。注文番号を確認してください',
    M38: function (name, n, unit) { return '在庫が足りません（' + name + ' 残り ' + n + unit + '）'; },
    M39: function (c, total) { return '会計しました（' + c + ' ／ 合計 ' + total + '）'; },
  };

  var TYPE_LABEL = { 1: '事前注文', 2: '店頭販売', 3: 'オンライン' };       // f_order_type
  var PAY_LABEL = { 1: 'クレジット', 2: '電子マネー', 3: '現金' };          // f_payment_method
  var CAT_LABEL = { food: 'フード', goods: 'グッズ' };

  var O, db, sample;
  var orders = [];
  var stockDelta = {};          // goods_id -> この画面での増減（販売で減る、キャンセルで戻る）
  var cat = 'food';
  var carts = { food: [], goods: [] };   // [{ goods_id, qty }]
  var payMethod = 3;
  var today = '2026-12-02';
  var now = '14:30';
  var me = 'admin';

  /* ── 読み込み ─────────────────────────── */
  AdminData.onReady(function (adminDb) {
    O = window.Office;
    db = adminDb;
    if (db.meta) {
      today = db.meta.today || today;
      now = db.meta.now || now;
    }
    try { me = sessionStorage.getItem('hal_admin_id') || me; } catch (e) {}
    try { if (localStorage.getItem(CAT_KEY) === 'goods') cat = 'goods'; } catch (e) {}
    fetch(SAMPLE_URL, { cache: 'no-store' })
      .then(function (res) { if (!res.ok) throw new Error('HTTP ' + res.status); return res.json(); })
      .then(function (data) {
        sample = data;
        loadState();
        init();
      })
      .catch(function (e) {
        document.querySelector('.page-section').insertAdjacentHTML('afterbegin',
          '<div class="form-alert">物販のテストデータを読み込めませんでした（' + O.esc(e.message) + '）。data/admin/shop-sample.json があるか確認してください。</div>');
      });
  });

  function copy(v) { return JSON.parse(JSON.stringify(v)); }

  function loadState() {
    try {
      var saved = JSON.parse(localStorage.getItem(STORE_KEY));
      if (saved && Array.isArray(saved.orders) && saved.orders.length) {
        orders = saved.orders;
        stockDelta = saved.stockDelta || {};
        return;
      }
    } catch (e) {}
    if (migrateOldState()) return;
    orders = copy(sample.orders);
    stockDelta = {};
  }

  // v1（accepted_at なし。「status 0 で staff が空」を未受理としていた）の保存データを v2 に移す
  function migrateOldState() {
    for (var i = 0; i < OLD_STORE_KEYS.length; i++) {
      var saved = null;
      try { saved = JSON.parse(localStorage.getItem(OLD_STORE_KEYS[i])); } catch (e) {}
      if (!saved || !Array.isArray(saved.orders) || !saved.orders.length) continue;
      orders = saved.orders.map(function (o) {
        if (o.accepted_at === undefined) o.accepted_at = guessAcceptedAt(o);
        return o;
      });
      stockDelta = saved.stockDelta || {};
      persist();
      try { OLD_STORE_KEYS.forEach(function (k) { localStorage.removeItem(k); }); } catch (e) {}
      return true;
    }
    return false;
  }
  function guessAcceptedAt(o) {
    if (o.type === 2) return o.ordered_at;                       // 店頭販売は会計時に受理済み
    if (!o.staff) return null;                                   // v1 の未受理（キャンセル済みも含む）
    var s = byId(sample.orders, o.id);
    if (s && s.code === o.code) {
      if (s.accepted_at) return s.accepted_at;                   // テストデータの受理日時
      if (o.status === 3) return null;                           // v1 はキャンセルでも staff を入れていたので未受理扱い
    }
    return stamp();                                              // この画面で受理した分（モックの「今」）
  }

  function persist() {
    try { localStorage.setItem(STORE_KEY, JSON.stringify({ orders: orders, stockDelta: stockDelta })); } catch (e) {}
  }

  /* ── 商品・在庫 ───────────────────────── */
  function byId(list, id) { return (list || []).filter(function (x) { return x.id === id; })[0]; }
  // t_GOODS.f_goods_type → 明細の f_category（フード・ドリンクは food、グッズ・一般は goods）
  function catOfGoods(g) { return g.type === 'フード' || g.type === 'ドリンク' ? 'food' : 'goods'; }
  function goodsOf(c) { return (db.goods || []).filter(function (g) { return catOfGoods(g) === c; }); }
  function stockOf(g) { return Math.max(0, g.stock + (stockDelta[g.id] || 0)); }
  function addStock(goodsId, diff) { stockDelta[goodsId] = (stockDelta[goodsId] || 0) + diff; }

  // DATABASE.md t_GOODS の判定式：0 → 欠品、しきい値以下 → 残りわずか
  function stockState(g) {
    if (!g.active) return 'off';
    var s = stockOf(g);
    if (s <= 0) return 'out';
    if (s <= g.threshold) return 'low';
    return 'ok';
  }
  function stockBadge(state) {
    return {
      off: '<span class="badge badge--gray">販売停止</span>',
      out: '<span class="badge badge--red">欠品</span>',
      low: '<span class="badge badge--yellow">残りわずか</span>',
      ok: '<span class="badge badge--green">十分</span>',
    }[state];
  }

  /* ── 注文 ─────────────────────────────── */
  function hasCat(o, c) { return o.items.some(function (l) { return l.category === c; }); }
  // 受付待ち = f_order_status 0 かつ f_accepted_at NULL（07_shop.md 4-8）
  function isAccepted(o) { return !!o.accepted_at; }
  function isPending(o) { return o.status === 0 && !isAccepted(o); }   // 受付（未受理）
  function isMaking(o) { return o.status === 0 && isAccepted(o); }     // 受理済み・準備中
  function isReady(o) { return o.status === 1; }
  function isFinal(o) { return o.status === 2 || o.status === 3; }
  function makingLabel() { return cat === 'food' ? '調理中' : '準備中'; }

  function statusBadge(o) {
    if (o.status === 3) return '<span class="badge badge--red">キャンセル</span>';
    if (o.status === 2) return '<span class="badge badge--gray">受け渡し済み</span>';
    if (o.status === 1) return '<span class="badge badge--green">準備完了</span>';
    if (isMaking(o)) return '<span class="badge badge--yellow">' + makingLabel() + '</span>';
    return '<span class="badge badge--blue">受付待ち</span>';
  }

  function toMin(t) { var p = t.split(':'); return Number(p[0]) * 60 + Number(p[1]); }
  function stamp() { return today + ' ' + now; }
  // 本日なら「14:05」、それ以外は「12/01 18:12」
  function timeText(ts) {
    if (!ts) return '—';
    return ts.slice(0, 10) === today ? ts.slice(11, 16) : O.md(ts.slice(0, 10)) + ' ' + ts.slice(11, 16);
  }

  function minutesToShow(o) {
    if (o.type !== 1 || !o.pickup || o.pickup.date !== today) return null;
    return toMin(o.pickup.start) - toMin(now);
  }
  function isUrgent(o) {
    var m = minutesToShow(o);
    return !isFinal(o) && m !== null && m <= URGENT_MIN;
  }
  function dueKey(o) { return o.type === 1 && o.pickup ? o.pickup.date + ' ' + o.pickup.start : o.ordered_at; }
  function byDue(a, b) {
    if (isUrgent(a) !== isUrgent(b)) return isUrgent(a) ? -1 : 1;
    return dueKey(a) < dueKey(b) ? -1 : dueKey(a) > dueKey(b) ? 1 : 0;
  }

  function pickupText(o) {
    if (o.type === 1 && o.pickup) {
      return o.reservation_no + ' ／ ' + O.md(o.pickup.date, true) + ' ' + o.pickup.start + ' ' + o.pickup.screen + ' の上映前';
    }
    if (o.type === 3) return '来場時に受け取り（予約なし）';
    return '店頭で会計';
  }
  function whoText(o) {
    if (o.type === 2) return '店頭';
    return (o.name || '（氏名なし）') + (o.type === 3 ? '（会員）' : '');
  }

  function itemsHtml(o) {
    return '<ul class="shop-items">' + o.items.map(function (l) {
      var other = l.category !== cat;
      return '<li class="' + (other ? 'is-other' : '') + '"><span>' + O.esc(l.name) +
        (other ? '（' + CAT_LABEL[l.category] + '）' : '') + '</span><span class="shop-items__qty">×' + l.qty + '</span></li>';
    }).join('') + '</ul>';
  }
  // 「注文 14:21　受理 14:25　担当 staff01」（店頭販売は注文＝受理なので受理を省く）
  function timesText(o) {
    return '注文 ' + timeText(o.ordered_at) +
      (isAccepted(o) && o.type !== 2 ? '　受理 ' + timeText(o.accepted_at) : '') +
      (o.staff ? '　担当 ' + o.staff : '');
  }
  function itemsText(o) {
    return o.items.map(function (l) { return l.name + ' ×' + l.qty; }).join(' / ');
  }

  function find(query) {
    var q = String(query || '').trim().toUpperCase();
    if (!q) return null;
    return orders.filter(function (o) {
      if (o.code === q || (o.qr && o.qr === q)) return true;
      return /^\d{6}$/.test(q) && o.code.slice(-7) === '-' + q;   // 数字6桁だけでも照会できる
    })[0] || null;
  }

  function nextCode(prefix) {
    var max = 0;
    orders.forEach(function (o) {
      if (o.code.indexOf(prefix + '-') === 0) max = Math.max(max, Number(o.code.slice(prefix.length + 1)));
    });
    return prefix + '-' + String(max + 1).padStart(6, '0');
  }

  /* ── 状態の変更（f_order_status） ─────────── */
  function accept(o) {
    if (!isPending(o)) return false;
    o.accepted_at = stamp();                       // f_accepted_at（受理日時。モックの「今」）
    o.staff = me;                                  // f_staff_id（受理した担当）
    done(MSG.M30(o.code));
    return true;
  }
  function markReady(o) {
    if (!isMaking(o)) return false;
    o.status = 1;
    done(MSG.M31(o.code));
    return true;
  }
  function deliver(o) {
    if (isFinal(o) || isPending(o)) return false;  // 受け渡しは受理済み（準備中・準備完了）の注文だけ
    o.status = 2;
    o.delivered_at = stamp();                      // f_delivered_at（モックの「今」）
    o.staff = o.staff || me;
    done(MSG.M32(o.code));
    return true;
  }
  function cancel(o, after) {
    if (isFinal(o)) return;
    O.confirm({
      title: '注文のキャンセル',
      message: MSG.M33(o.code),
      okLabel: 'キャンセルする',
      onOk: function () {
        if (isFinal(o)) return;
        o.status = 3;                              // f_accepted_at はそのまま（未受理のキャンセルは NULL のまま）
        o.staff = o.staff || me;
        o.items.forEach(function (l) { if (l.goods_id) addStock(l.goods_id, l.qty); });   // 在庫を戻す
        done(MSG.M34(o.code));
        if (after) after();
      },
    });
  }
  function done(message) {
    persist();
    O.toast(message);
    renderAll();
  }

  /* ════════ 注文カード（受付・受理中） ════════ */
  function cardHtml(o) {
    var m = minutesToShow(o);
    var urgent = isUrgent(o);
    var cls = 'shop-card' + (urgent ? ' shop-card--urgent' : '') + (isReady(o) ? ' shop-card--ready' : '');
    var actions = '';
    if (isPending(o)) {
      actions = '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--ghost-red" type="button" data-act="cancel" data-id="' + o.id + '">キャンセル</button>' +
        '<button class="toolbar__btn toolbar__btn--primary" type="button" data-act="accept" data-id="' + o.id + '">受理する</button>';
    } else if (isMaking(o)) {
      actions = '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--ghost-red" type="button" data-act="cancel" data-id="' + o.id + '">キャンセル</button>' +
        '<button class="toolbar__btn toolbar__btn--primary" type="button" data-act="ready" data-id="' + o.id + '">準備完了にする</button>';
    } else if (isReady(o)) {
      actions = '<button class="toolbar__btn toolbar__btn--sm toolbar__btn--ghost-red" type="button" data-act="cancel" data-id="' + o.id + '">キャンセル</button>' +
        '<button class="toolbar__btn toolbar__btn--primary" type="button" data-act="deliver" data-id="' + o.id + '">受け渡す</button>';
    }
    return '<div class="' + cls + '">' +
      '<div class="shop-card__top"><span class="shop-card__code">' + O.esc(o.code) + '</span>' +
        '<span>' + (urgent ? '<span class="badge badge--red">' + (m < 0 ? '上映開始済み' : 'あと' + m + '分') + '</span> ' : '') + statusBadge(o) + '</span></div>' +
      '<div class="shop-card__meta"><b>' + O.esc(TYPE_LABEL[o.type]) + '</b>　' + O.esc(whoText(o)) + '<br>' +
        O.esc(pickupText(o)) + '<br>' + O.esc(timesText(o)) + '</div>' +
      itemsHtml(o) +
      '<div class="shop-card__total"><span>合計（' + O.esc(PAY_LABEL[o.payment]) + '・支払済み）</span><b>' + O.yen(o.total) + '</b></div>' +
      '<div class="shop-card__actions">' + actions + '</div>' +
    '</div>';
  }
  function cardsHtml(list, emptyText) {
    if (!list.length) return '<div class="shop-empty">' + O.esc(emptyText) + '</div>';
    return list.map(cardHtml).join('');
  }

  /* ════════ ① 受付 ════════ */
  function renderReception() {
    var list = orders.filter(function (o) { return isPending(o) && hasCat(o, cat); }).sort(byDue);
    var urgent = list.filter(isUrgent).length;
    document.getElementById('reception-summary').innerHTML =
      '受付待ち <b>' + list.length + '</b> 件' + (urgent ? '　（うち上映開始まで' + URGENT_MIN + '分以内 ' + urgent + ' 件）' : '') +
      '　／ 上映の近い順に並んでいます';
    document.getElementById('reception-list').innerHTML = cardsHtml(list, '受付待ちの' + CAT_LABEL[cat] + 'の注文はありません');
  }

  /* ════════ ② 受理中 ════════ */
  function matchSearch(o, q) {
    if (!q) return true;
    return [o.code, o.name || '', o.reservation_no || ''].some(function (v) { return v.toUpperCase().indexOf(q) !== -1; });
  }
  function renderProcessing() {
    var q = document.getElementById('processing-search').value.trim().toUpperCase();
    var base = orders.filter(function (o) { return hasCat(o, cat) && matchSearch(o, q); });
    var ready = base.filter(isReady).sort(byDue);
    var making = base.filter(isMaking).sort(byDue);
    document.getElementById('processing-ready-title').textContent = '準備完了（受け渡し待ち） ' + ready.length + ' 件';
    document.getElementById('processing-making-title').textContent = makingLabel() + ' ' + making.length + ' 件';
    document.getElementById('processing-ready').innerHTML = cardsHtml(ready, '受け渡し待ちの注文はありません');
    document.getElementById('processing-making').innerHTML = cardsHtml(making, makingLabel() + 'の注文はありません');
  }

  /* ════════ ③ 在庫 ════════ */
  function renderInventory() {
    var onlyAlert = document.getElementById('inventory-filter').value === 'alert';
    var list = goodsOf(cat);
    var cnt = { out: 0, low: 0, off: 0 };
    list.forEach(function (g) { var s = stockState(g); if (cnt[s] != null) cnt[s]++; });
    document.getElementById('inventory-summary').innerHTML =
      '欠品 <b>' + cnt.out + '</b>　残りわずか <b>' + cnt.low + '</b>　販売停止 ' + cnt.off + '　（全 ' + list.length + ' 品）';
    var rows = list.filter(function (g) { var s = stockState(g); return !onlyAlert || s === 'out' || s === 'low'; });
    document.getElementById('inventory-tbody').innerHTML = rows.length ? rows.map(function (g) {
      var s = stockState(g);
      var diff = stockDelta[g.id] || 0;
      return '<tr class="' + (s === 'out' ? 'shop-row--out' : s === 'low' ? 'shop-row--low' : s === 'off' ? 'row--muted' : '') + '">' +
        '<td>' + O.esc(g.name) + '</td>' +
        '<td>' + O.esc(g.type) + '</td>' +
        '<td class="numeric">' + O.yen(g.price) + '</td>' +
        '<td class="numeric"><span class="shop-stock-num">' + stockOf(g) + '</span> ' + O.esc(g.unit) +
          (diff ? '<span class="sub">この画面で ' + (diff > 0 ? '+' : '') + diff + '</span>' : '') + '</td>' +
        '<td class="numeric">' + g.threshold + '</td>' +
        '<td>' + stockBadge(s) + '</td>' +
      '</tr>';
    }).join('') : '<tr><td colspan="6" class="empty-state">欠品・残りわずかの商品はありません</td></tr>';
  }

  /* ════════ ④ POS（店頭販売） ════════ */
  function cart() { return carts[cat]; }
  function cartQty(goodsId) {
    var line = cart().filter(function (l) { return l.goods_id === goodsId; })[0];
    return line ? line.qty : 0;
  }
  function cartTotal() {
    return cart().reduce(function (sum, l) { return sum + byId(db.goods, l.goods_id).price * l.qty; }, 0);
  }

  function renderPosProducts() {
    var list = goodsOf(cat).filter(function (g) { return g.active; });
    document.getElementById('pos-products').innerHTML = list.map(function (g) {
      var s = stockState(g);
      var left = stockOf(g) - cartQty(g.id);
      return '<button class="pos-product" type="button" data-goods="' + g.id + '"' + (s === 'out' ? ' disabled' : '') + '>' +
        '<span class="pos-product__name">' + O.esc(g.name) + '</span>' +
        '<span class="pos-product__price">' + O.yen(g.price) + '</span>' +
        '<span class="pos-product__stock' + (s === 'low' ? ' pos-product__stock--low' : '') + '">' +
          (s === 'out' ? '欠品' : '残り ' + left + O.esc(g.unit)) + '</span>' +
      '</button>';
    }).join('');
  }

  function renderCart() {
    var list = cart();
    var listEl = document.getElementById('pos-cart-list');
    document.getElementById('pos-cart-empty').hidden = list.length > 0;
    listEl.innerHTML = list.map(function (l) {
      var g = byId(db.goods, l.goods_id);
      return '<div class="shop-cart-row">' +
        '<span class="shop-cart-row__name">' + O.esc(g.name) + '</span>' +
        '<span class="shop-cart-row__sub">' + O.yen(g.price * l.qty) + '</span>' +
        '<span class="shop-qty">' +
          '<button type="button" data-cart="dec" data-goods="' + g.id + '" aria-label="' + O.esc(g.name) + 'を1つ減らす">−</button>' +
          '<span>' + l.qty + '</span>' +
          '<button type="button" data-cart="inc" data-goods="' + g.id + '" aria-label="' + O.esc(g.name) + 'を1つ増やす">＋</button>' +
        '</span>' +
        '<button type="button" class="pos-cart__row-remove" data-cart="remove" data-goods="' + g.id + '" aria-label="' + O.esc(g.name) + 'を取り消す">×</button>' +
      '</div>';
    }).join('');
    document.getElementById('pos-total').textContent = O.yen(cartTotal());
    updatePay();
    renderPosProducts();
  }

  // 現金：お預かりが空なら「ちょうど」。合計より少なければ会計できない
  function updatePay() {
    var total = cartTotal();
    var cash = payMethod === 3;
    var input = document.getElementById('pos-cash');
    var received = input.value === '' ? null : Number(input.value);
    var short = cash && received !== null && received < total;
    document.getElementById('pos-cash-row').hidden = !cash;
    document.getElementById('pos-change-row').hidden = !cash || received === null || short;
    document.getElementById('pos-change').textContent = O.yen(cash && received !== null ? received - total : 0);
    document.getElementById('pos-cash-hint').hidden = !short;
    document.getElementById('pos-checkout').disabled = !cart().length || short;
    document.querySelectorAll('#pos-pay button').forEach(function (b) {
      b.classList.toggle('is-active', Number(b.dataset.pay) === payMethod);
    });
  }

  function changeCart(goodsId, diff) {
    var g = byId(db.goods, goodsId);
    var list = cart();
    var line = list.filter(function (l) { return l.goods_id === goodsId; })[0];
    var qty = (line ? line.qty : 0) + diff;
    if (diff > 0 && qty > stockOf(g)) { O.toast(MSG.M38(g.name, stockOf(g), g.unit), 'error'); return; }
    if (!line) { line = { goods_id: goodsId, qty: 0 }; list.push(line); }
    line.qty = qty;
    if (line.qty <= 0) list.splice(list.indexOf(line), 1);
    document.getElementById('pos-receipt').hidden = true;
    renderCart();
  }

  function checkout() {
    var list = cart();
    if (!list.length) return;
    for (var i = 0; i < list.length; i++) {
      var g0 = byId(db.goods, list[i].goods_id);
      if (list[i].qty > stockOf(g0)) { O.toast(MSG.M38(g0.name, stockOf(g0), g0.unit), 'error'); return; }
    }
    var total = cartTotal();
    var input = document.getElementById('pos-cash');
    var received = payMethod === 3 ? (input.value === '' ? total : Number(input.value)) : null;
    var at = stamp();
    var order = {
      id: orders.reduce(function (m, o) { return Math.max(m, o.id); }, 0) + 1,
      code: nextCode(cat === 'food' ? 'F' : 'G'),
      type: 2,                  // f_order_type 2:POS店頭販売
      reservation_no: null,
      name: null,
      pickup: null,
      status: 2,                // 会計と同時に受け渡し済み
      staff: me,
      accepted_at: at,          // f_accepted_at = f_ordered_at（店頭販売は受理済みで登録）
      qr: null,
      payment: payMethod,
      ordered_at: at,
      delivered_at: at,         // f_delivered_at（会計時刻）
      total: total,
      items: list.map(function (l) {
        var g = byId(db.goods, l.goods_id);
        return { goods_id: g.id, name: g.name, qty: l.qty, price: g.price, category: catOfGoods(g) };   // 明細は注文時点のスナップショット
      }),
    };
    order.items.forEach(function (l) { addStock(l.goods_id, -l.qty); });
    orders.push(order);
    carts[cat] = [];
    input.value = '';
    persist();
    O.toast(MSG.M39(order.code, O.yen(total)));
    var receipt = document.getElementById('pos-receipt');
    receipt.hidden = false;
    receipt.textContent = order.code + '　' + PAY_LABEL[payMethod] + '　合計 ' + O.yen(total) +
      (received !== null ? '　お預かり ' + O.yen(received) + '　おつり ' + O.yen(received - total) : '');
    renderAll();
  }

  /* ════════ ⑤ 履歴 ════════ */
  function eventAt(o) { return o.delivered_at || o.ordered_at; }
  function renderHistory() {
    var date = document.getElementById('history-date').value;
    var type = document.getElementById('history-type').value;
    var status = document.getElementById('history-status').value;
    var q = document.getElementById('history-search').value.trim().toUpperCase();
    var rows = orders.filter(function (o) {
      if (!isFinal(o) || !hasCat(o, cat)) return false;
      if (date === 'today' && eventAt(o).slice(0, 10) !== today) return false;
      if (type && o.type !== Number(type)) return false;
      if (status && o.status !== Number(status)) return false;
      return matchSearch(o, q);
    }).sort(function (a, b) {   // 注文日時の新しい順
      return a.ordered_at < b.ordered_at ? 1 : a.ordered_at > b.ordered_at ? -1 : b.id - a.id;
    });

    var sum = rows.filter(function (o) { return o.status === 2; }).reduce(function (n, o) {
      return n + o.items.reduce(function (m, l) { return m + (l.category === cat ? l.price * l.qty : 0); }, 0);
    }, 0);
    document.getElementById('history-summary').innerHTML =
      '表示中 <b>' + rows.length + '</b> 件　受け渡し済みの' + CAT_LABEL[cat] + '合計 <b>' + O.yen(sum) + '</b>';

    document.getElementById('history-tbody').innerHTML = rows.length ? rows.map(function (o) {
      return '<tr class="' + (o.status === 3 ? 'row--muted' : '') + '">' +
        '<td><b>' + O.esc(o.code) + '</b>' + (o.reservation_no ? '<span class="sub">' + O.esc(o.reservation_no) + '</span>' : '') + '</td>' +
        '<td>' + O.esc(timeText(o.ordered_at)) + '</td>' +
        '<td>' + O.esc(TYPE_LABEL[o.type]) + (o.type !== 2 ? '<span class="sub">' + O.esc(whoText(o)) + '</span>' : '') + '</td>' +
        '<td>' + O.esc(itemsText(o)) + '</td>' +
        '<td class="numeric">' + O.yen(o.total) + '</td>' +
        '<td>' + O.esc(PAY_LABEL[o.payment]) + '</td>' +
        '<td>' + statusBadge(o) + '</td>' +
        '<td>' + O.esc(timeText(o.accepted_at)) + '</td>' +    // f_accepted_at（未受理のままキャンセルした注文は —）
        '<td>' + O.esc(timeText(o.delivered_at)) + '</td>' +
        '<td>' + O.esc(o.staff || '—') + '</td>' +
      '</tr>';
    }).join('') : '<tr><td colspan="10" class="empty-state">該当する注文がありません</td></tr>';
  }

  /* ════════ 受け取り照会（注文番号／QR） ════════ */
  var lookupModal, lookupBody, lookupFoot;
  var lookupTarget = null;

  function lookup(query) {
    var o = find(query);
    lookupTarget = o;
    if (o && !hasCat(o, cat)) setCat(o.items[0].category);   // グッズの注文を読んだらグッズに切り替える
    renderLookup(null);
    lookupModal.hidden = false;
  }

  function renderLookup(doneMsg) {
    var o = lookupTarget;
    var tone, msg, buttons = '';
    if (!o) {
      tone = 'error'; msg = MSG.M37;
    } else if (o.status === 2) {
      tone = doneMsg ? 'ok' : 'error'; msg = doneMsg || MSG.M35(timeText(o.delivered_at));
    } else if (o.status === 3) {
      tone = 'error'; msg = doneMsg || MSG.M36;
    } else {
      tone = 'ok';
      if (isPending(o)) {
        msg = doneMsg || 'まだ受理していない注文です。受理してから準備してください';
        tone = doneMsg ? 'ok' : 'warn';
        buttons = '<button class="toolbar__btn toolbar__btn--primary" type="button" data-look="accept">受理する</button>';
      } else if (isMaking(o)) {
        msg = doneMsg || makingLabel() + 'の注文です';
        buttons = '<button class="toolbar__btn" type="button" data-look="ready">準備完了にする</button>' +
          '<button class="toolbar__btn toolbar__btn--primary" type="button" data-look="deliver">受け渡す</button>';
      } else {
        msg = doneMsg || '準備完了。受け渡しできます';
        buttons = '<button class="toolbar__btn toolbar__btn--primary" type="button" data-look="deliver">受け渡す</button>';
      }
      buttons = '<button class="toolbar__btn toolbar__btn--ghost-red" type="button" data-look="cancel">キャンセル</button>' + buttons;
    }
    lookupBody.className = 'ad-modal__body shop-result--' + tone;
    lookupBody.innerHTML = '<div class="shop-result__msg">' + O.esc(msg) + '</div>' + (o ?
      '<div class="shop-result__rows">' +
        '<span class="shop-result__key">注文番号</span><span><b>' + O.esc(o.code) + '</b>　' + statusBadge(o) + '</span>' +
        '<span class="shop-result__key">種別</span><span>' + O.esc(TYPE_LABEL[o.type]) + '　' + O.esc(whoText(o)) + '</span>' +
        '<span class="shop-result__key">受け取り</span><span>' + O.esc(pickupText(o)) + '</span>' +
        '<span class="shop-result__key">内容</span><span>' + itemsHtml(o) + '</span>' +
        '<span class="shop-result__key">合計</span><span><b>' + O.yen(o.total) + '</b>（' + O.esc(PAY_LABEL[o.payment]) + '・支払済み）</span>' +
        '<span class="shop-result__key">日時</span><span>' + O.esc(timesText(o)) +
          (o.delivered_at ? '　受け渡し ' + O.esc(timeText(o.delivered_at)) : '') + '</span>' +
      '</div>' : '');
    lookupFoot.innerHTML = buttons + '<button class="toolbar__btn" type="button" data-close-modal>閉じる</button>';
  }

  function lookupAction(act) {
    var o = lookupTarget;
    if (!o) return;
    if (act === 'accept' && accept(o)) renderLookup(MSG.M30(o.code));
    else if (act === 'ready' && markReady(o)) renderLookup(MSG.M31(o.code));
    else if (act === 'deliver' && deliver(o)) renderLookup(MSG.M32(o.code));
    else if (act === 'cancel') cancel(o, function () { renderLookup(MSG.M34(o.code)); });
  }

  // QR 読み取りのテスト：QR のある注文（事前・オンライン）から1件選んで、読み取ったものとして照会する
  function simulateScan() {
    var withQr = orders.filter(function (o) { return o.qr; });
    var open = withQr.filter(function (o) { return !isFinal(o); });
    var pool = open.length && Math.random() < 0.75 ? open : withQr;
    var o = pool[Math.floor(Math.random() * pool.length)];
    document.getElementById('lookup-input').value = o.qr;
    lookup(o.qr);
  }

  /* ── 全体 ─────────────────────────────── */
  function setCat(c) {
    cat = c === 'goods' ? 'goods' : 'food';
    try { localStorage.setItem(CAT_KEY, cat); } catch (e) {}
    document.querySelectorAll('#shop-cat button').forEach(function (b) {
      b.classList.toggle('is-active', b.dataset.cat === cat);
    });
    document.getElementById('pos-receipt').hidden = true;
    renderAll();
  }

  function setCount(id, n, hot) {
    var el = document.getElementById(id);
    el.textContent = n;
    el.classList.toggle('shop-count--hot', !!hot);
  }

  function renderAll() {
    var mine = orders.filter(function (o) { return hasCat(o, cat); });
    var pending = mine.filter(isPending);
    var processing = mine.filter(function (o) { return isMaking(o) || isReady(o); });
    var alerts = goodsOf(cat).filter(function (g) { var s = stockState(g); return s === 'out' || s === 'low'; });
    setCount('count-reception', pending.length, pending.some(isUrgent));
    setCount('count-processing', processing.length, processing.some(isUrgent));
    setCount('count-inventory', alerts.length, alerts.some(function (g) { return stockState(g) === 'out'; }));
    renderReception();
    renderProcessing();
    renderInventory();
    renderCart();
    renderHistory();
    if (lookupModal && !lookupModal.hidden && lookupTarget) renderLookup(null);
  }

  function init() {
    lookupModal = document.getElementById('lookup-modal');
    lookupBody = document.getElementById('lookup-body');
    lookupFoot = document.getElementById('lookup-foot');

    document.querySelectorAll('#shop-cat button').forEach(function (b) {
      b.addEventListener('click', function () { setCat(b.dataset.cat); });
    });

    document.getElementById('lookup-form').addEventListener('submit', function (e) {
      e.preventDefault();
      lookup(document.getElementById('lookup-input').value);
    });
    document.getElementById('shop-qr-btn').addEventListener('click', simulateScan);
    lookupFoot.addEventListener('click', function (e) {
      var b = e.target.closest('[data-look]');
      if (b) lookupAction(b.dataset.look);
    });

    // 受付・受理中のカードのボタン
    document.querySelector('.page-section').addEventListener('click', function (e) {
      var b = e.target.closest('[data-act]');
      if (!b) return;
      var o = byId(orders, Number(b.dataset.id));
      if (!o) return;
      if (b.dataset.act === 'accept') accept(o);
      else if (b.dataset.act === 'ready') markReady(o);
      else if (b.dataset.act === 'deliver') deliver(o);
      else if (b.dataset.act === 'cancel') cancel(o);
    });

    document.getElementById('processing-search').addEventListener('input', renderProcessing);
    document.getElementById('inventory-filter').addEventListener('change', renderInventory);
    ['history-date', 'history-type', 'history-status'].forEach(function (id) {
      document.getElementById(id).addEventListener('change', renderHistory);
    });
    document.getElementById('history-search').addEventListener('input', renderHistory);

    // POS
    document.getElementById('pos-products').addEventListener('click', function (e) {
      var b = e.target.closest('.pos-product');
      if (b && !b.disabled) changeCart(Number(b.dataset.goods), 1);
    });
    document.getElementById('pos-cart-list').addEventListener('click', function (e) {
      var b = e.target.closest('[data-cart]');
      if (!b) return;
      var id = Number(b.dataset.goods);
      if (b.dataset.cart === 'inc') changeCart(id, 1);
      else if (b.dataset.cart === 'dec') changeCart(id, -1);
      else changeCart(id, -cartQty(id));
    });
    document.querySelectorAll('#pos-pay button').forEach(function (b) {
      b.addEventListener('click', function () { payMethod = Number(b.dataset.pay); updatePay(); });
    });
    document.getElementById('pos-cash').addEventListener('input', updatePay);
    document.getElementById('pos-checkout').addEventListener('click', checkout);
    document.getElementById('pos-clear').addEventListener('click', function () {
      carts[cat] = [];
      document.getElementById('pos-cash').value = '';
      renderCart();
    });

    document.getElementById('shop-reset').addEventListener('click', function () {
      O.confirm({
        title: '物販のテストデータに戻す',
        message: 'このブラウザに保存した受理・受け渡し・キャンセル・会計・在庫の増減を消して、テストデータの状態に戻します。よろしいですか？',
        okLabel: '戻す',
        onOk: function () {
          try { [STORE_KEY].concat(OLD_STORE_KEYS).forEach(function (k) { localStorage.removeItem(k); }); } catch (e) {}
          orders = copy(sample.orders);
          stockDelta = {};
          carts = { food: [], goods: [] };
          document.getElementById('pos-receipt').hidden = true;
          renderAll();
          O.toast('物販のテストデータに戻しました');
        },
      });
    });

    setCat(cat);
  }
})();
