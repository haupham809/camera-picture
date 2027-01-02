'use strict';
// Trang duyệt ảnh cho khách. Không thư viện, không bước build.
//
// Quy tắc cứng: nội dung do người khác nhập (tiêu đề, tên, nhận xét, tên file) chỉ
// được đưa vào trang bằng textContent hoặc thuộc tính. CSP bật Trusted Types nên
// innerHTML sẽ ném lỗi ngay — đừng tìm cách tắt nó.
(() => {
  const $ = (id) => document.getElementById(id);
  const T = (key, params) => galleryI18n.t(key, params);
  const base = location.pathname;
  const SVG = 'http://www.w3.org/2000/svg';

  const state = {
    photos: [], tiles: [], next: '', loading: null, generation: 0,
    onlyFav: false, total: 0, favs: 0, index: -1, commentsFor: '',
    // selection null: link không nhận chốt. submission null: chưa ai chốt.
    selection: null, submission: null,
    // receipt false: link không bật biên nhận. receiptConfirmed null: chưa ai ký.
    receipt: false, receiptConfirmed: null,
    // orders null: link không nhận đặt ảnh (hoặc studio đang tắt).
    orders: null, ordersReady: false, orderCart: [], orderQuote: null, orderItemIndex: -1,
    orderBusy: false, orderKey: '', orderCode: '', orderPayment: null,
    linkLive: false, expiresAt: '', freshFirstId: '',
  };

  class ApiError extends Error {
    constructor(status, code, message, retryAfter) {
      super(message); this.status = status; this.code = code; this.retryAfter = retryAfter || 0;
    }
  }

  async function api(path, options = {}) {
    let res;
    try {
      res = await fetch(base + path, {
        method: options.method || 'GET',
        headers: options.body ? { 'Content-Type': 'application/json' } : {},
        body: options.body ? JSON.stringify(options.body) : undefined,
        credentials: 'same-origin', cache: 'no-store',
      });
    } catch {
      throw new ApiError(0, 'network', T('network'));
    }
    if (res.status === 204) return null;
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new ApiError(res.status, data.code || '', data.message || '',
      Number(res.headers.get('Retry-After')) || 0);
    return data;
  }


  // ---- đo mức chú ý (fire-and-forget) ----
  const meter = insights.createTracker(() => Date.now());
  const viewerKey = insights.newViewerId(typeof crypto !== 'undefined' ? crypto : null);

  // Không bao giờ báo lỗi hay hiện toast: mất số liệu còn hơn làm hỏng trang khách.
  function insightPost(path, body, beacon) {
    try {
      if (beacon && navigator.sendBeacon) {
        const blob = new Blob([body], { type: 'application/json' });
        if (navigator.sendBeacon(base + path, blob)) return;
      }
      fetch(base + path, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body,
        credentials: 'same-origin',
        keepalive: true,
        cache: 'no-store',
      }).catch(() => {});
    } catch { /* trang phải sống tiếp */ }
  }

  function flushInsights(beacon) {
    for (;;) {
      const batch = meter.takeBatch();
      if (!batch) return;
      insightPost('/insights', batch.body, beacon);
    }
  }

  // Nhịp "đang xem" chỉ gửi khi tab đang hiện; máy chủ tự hết hạn nếu không có nhịp.
  function touchPresence() {
    if (document.hidden || $('gallery').hidden) return;
    const p = state.index >= 0 ? state.photos[state.index] : null;
    insightPost('/presence', insights.presenceBody(viewerKey, p ? p.id : ''), false);
  }

  // Trả true nếu lỗi đã đổi cả màn hình (hết phiên), không cần báo gì thêm.
  function handled(err) {
    if (err.code === 'password_required') {
      stopLive();
      closePresent();
      closeViewer();
      closeConfirm();
      show('lock');
      $('lock-error').textContent = T('sessionExpired');
      $('password').focus();
      return true;
    }
    return false;
  }

  // Chọn câu theo MÃ lỗi của server, không dựa vào message tiếng Việt của server
  // để đổi ngôn ngữ giao diện mà không phải đổi API (client cũ vẫn đọc message cũ).
  function explain(err) {
    if (err.status === 404) return T('err.notFound');
    const codeMap = {
      password_required: 'err.wrongPassword',
      wrong_password: 'err.wrongPassword',
      selection_locked: 'err.selectionLocked',
      selection_changed: 'err.selectionChanged',
      selection_over_limit: 'err.selectionOverLimit',
      receipt_exists: 'err.receiptExists',
      receipt_invalid: 'err.receiptInvalid',
      order_state: 'err.orderState',
      orders_closed: 'err.ordersClosed',
      order_not_found: 'err.orderNotFound',
      download_busy: 'err.downloadBusy',
      storage_offline: 'err.storageOffline',
      forbidden: 'err.forbidden',
      invalid_input: 'err.invalidInput',
    };
    if (err.code && codeMap[err.code]) return T(codeMap[err.code]);
    if (err.code && err.code.startsWith('selection_')) return T('err.selection');
    if (err.status === 409) return T('err.limit');
    if (err.status === 429) return T('err.downloadBusy');
    if (err.status >= 500 || !err.message) return T('err.generic');
    return T('err.generic');
  }

  let toastTimer = 0;
  function toast(text) {
    // Phần ngoài <dialog> bị inert khi dialog mở, nên thông báo phải nằm bên trong.
    const el = $('viewer').open ? $('toast-dialog') : $('toast');
    el.textContent = text;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { $('toast').textContent = ''; $('toast-dialog').textContent = ''; }, 4000);
  }

  function show(id) {
    for (const s of ['message', 'lock', 'gallery']) $(s).hidden = s !== id;
  }

  function message(title, text, retry) {
    show('message');
    $('message-title').textContent = title;
    $('message-text').textContent = text;
    $('message-retry').hidden = !retry;
    $('message-title').focus();
  }

  // ---- khởi động và mở khoá ----

  async function start(focus) {
    try {
      const info = await api('/info');
      if (info.locked) {
        show('lock');
        $('password').focus();
        return;
      }
      applyInfo(info);
      $('title').textContent = info.title || T('album');
      document.title = info.branding && info.branding.studioName
        ? `${info.title || T('album')} · ${info.branding.studioName}` : (info.title || T('album'));
      $('downloads').hidden = $('download-one').hidden = !info.download;
      show('gallery');
      touchPresence();
      if (focus) $('title').focus();
      await reload();
      startLive();
      if (state.linkLive && live.wantsPresent(location.search)) presentStart(true);
    } catch (err) {
      stopLive();
      if (err.status === 404) {
        message(T('cannotOpenAlbum'), T('linkInvalid'), false);
      } else {
        message(T('loadAlbumFailed'), explain(err), true);
      }
    }
  }

  function renderSummary() {
    const until = new Date(state.expiresAt).toLocaleDateString(galleryI18n.locale(), { day: 'numeric', month: 'numeric', year: 'numeric' });
    $('summary').textContent = T('summary', { p0: state.total, p1: until });
  }

  // Thương hiệu studio: mọi chữ người dùng nhập đi qua textContent; màu chỉ là
  // mã hex đã lọc rồi đặt vào biến CSS bằng CSSOM (không dựng chuỗi CSS).
  function applyBranding(raw) {
    const b = branding.parse(raw);
    if (b.accent) document.documentElement.style.setProperty('--accent', b.accent);
    if (b.accentInk) document.documentElement.style.setProperty('--accent-ink', b.accentInk);
    const name = $('brand-name');
    name.textContent = b.studioName;
    name.hidden = !b.studioName;
    const greeting = $('brand-greeting');
    greeting.textContent = b.greeting;
    greeting.hidden = !b.greeting;
    const logo = $('brand-logo');
    if (b.hasLogo) {
      logo.alt = b.studioName ? T('brand.logoAltNamed', { p0: b.studioName }) : T('brand.logoAlt');
      logo.src = `${base}/branding/logo`;
      logo.hidden = false;
    } else {
      logo.alt = '';
      logo.removeAttribute('src');
      logo.hidden = true;
    }
    const coverWrap = $('brand-cover-wrap');
    const cover = $('brand-cover');
    if (b.hasCover) {
      cover.alt = b.studioName ? T('brand.coverAltNamed', { p0: b.studioName }) : T('brand.coverAlt');
      cover.src = `${base}/branding/cover`;
      coverWrap.hidden = false;
    } else {
      cover.alt = '';
      cover.removeAttribute('src');
      coverWrap.hidden = true;
    }
    $('brand').hidden = !(b.studioName || b.greeting || b.hasLogo || b.hasCover);
  }

  function applyInfo(info) {
    applyBranding(info.branding);
    state.total = info.total;
    state.expiresAt = info.expiresAt;
    state.linkLive = !!info.live;
    $('live-tools').hidden = !state.linkLive;
    renderSummary();
    state.favs = info.favourites;
    state.selection = info.selection || null;
    state.submission = info.submission || null;
    const sub = state.submission;
    $('fav-label').textContent = sub ? T('finalized') : T('favourite');
    $('download-fav-label').textContent = sub ? T('downloadFinalized') : T('downloadFavourites');
    $('pick-bar').hidden = !state.selection || !!sub;
    $('picked').hidden = !sub;
    if (sub) {
      const when = new Date(sub.submittedAt).toLocaleString(galleryI18n.locale(), { dateStyle: 'short', timeStyle: 'short' });
      $('picked').textContent = picks.locked(sub, when);
    }
    applyReceipt(info);
    applyOrders(info);
    renderCounts();
  }

  $('message-retry').addEventListener('click', () => start(true));

  $('lock-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const button = e.submitter || $('lock-form').querySelector('button');
    if (button.disabled) return;
    button.disabled = true;
    $('lock-error').textContent = '';
    try {
      await api('/unlock', { method: 'POST', body: { password: $('password').value } });
      $('password').value = '';
      await start(true);
    } catch (err) {
      $('lock-error').textContent = explain(err);
      $('password').select();
    } finally {
      button.disabled = false;
    }
  });

  // ---- lưới ảnh ----

  function icon(id) {
    const svg = document.createElementNS(SVG, 'svg');
    svg.setAttribute('aria-hidden', 'true');
    const use = document.createElementNS(SVG, 'use');
    use.setAttribute('href', '#' + id);
    svg.append(use);
    return svg;
  }

  const label = (p, i) => (p.filename ? T('photoAltNamed', { p0: i + 1, p1: p.filename }) : T('photoAlt', { p0: i + 1 }));

  function tile(p, i) {
    const li = document.createElement('li');
    const ratio = p.width && p.height ? Math.min(Math.max(p.width / p.height, 0.5), 2.5) : 1.5;
    li.style.flex = `${ratio} 1 calc(var(--row) * ${ratio})`;
    li.style.aspectRatio = String(ratio);

    const open = document.createElement('button');
    open.type = 'button';
    open.className = 'open';
    const img = document.createElement('img');
    img.loading = 'lazy';
    img.decoding = 'async';
    img.alt = label(p, i);
    img.addEventListener('error', () => open.classList.add('failed'));
    img.src = `${base}/photos/${p.id}/image/thumb`;
    const fail = document.createElement('span');
    fail.className = 'fail';
    fail.textContent = T('imageFailed');
    open.append(img, fail);
    // Tra vị trí hiện tại theo id: danh sách có thể đã được đối chiếu lại.
    open.addEventListener('click', () => openViewer(state.photos.indexOf(p)));

    const notes = document.createElement('span');
    notes.className = 'tile-notes';
    const count = document.createElement('span');
    const unit = document.createElement('span');
    notes.append(icon('i-note'), count);
    notes.setAttribute('role', 'img');

    const heart = document.createElement('button');
    heart.type = 'button';
    heart.className = 'tile-heart heart';
    heart.setAttribute('aria-label', T('favPhoto', { p0: i + 1 }));
    heart.append(icon('i-heart'));
    heart.addEventListener('click', () => favourite(p));

    li.append(open, notes, heart);
    if (state.orders) {
      const ord = document.createElement('button');
      ord.type = 'button';
      ord.className = 'tile-order';
      ord.textContent = '+';
      ord.setAttribute('aria-label', T('orderAddPhoto', { p0: i + 1 }));
      ord.addEventListener('click', () => openOrderItem(state.photos.indexOf(p)));
      li.append(ord);
    }
    const update = () => {
      renderHeart(heart, p);
      notes.hidden = !p.comments;
      count.textContent = String(p.comments);
      notes.setAttribute('aria-label', T('commentsCount', { p0: p.comments }));
    };
    update();
    return { li, update, open };
  }

  async function reload() {
    state.generation++;
    state.photos = [];
    state.tiles = [];
    state.next = '';
    state.loading = null;
    state.freshFirstId = '';
    $('grid').replaceChildren();
    $('empty').hidden = true;
    $('more').hidden = true;
    $('live-new').hidden = true;
    await loadMore(true);
  }

  function loadMore(first) {
    if (state.loading) return state.loading;
    if (!first && !state.next) return Promise.resolve();
    const generation = state.generation;
    const run = (async () => {
      const q = new URLSearchParams();
      if (state.next) q.set('cursor', state.next);
      if (state.onlyFav) q.set(state.submission ? 'submitted' : 'favourites', '1');
      try {
        const page = await api('/photos?' + q);
        // Khách đã đổi bộ lọc trong lúc chờ: trang này thuộc danh sách cũ.
        if (generation !== state.generation) return;
        for (const p of page.photos) {
          const t = tile(p, state.photos.length);
          state.photos.push(p);
          state.tiles.push(t);
          $('grid').append(t.li);
        }
        state.next = page.next;
        $('more').textContent = T('morePhotos');
        $('more').hidden = !page.next;
        $('empty').hidden = state.photos.length > 0;
        $('empty').textContent = state.onlyFav && state.submission
          ? T('emptyFinalized')
          : state.onlyFav ? T('emptyFavourites')
          : T('emptyAlbum');
      } catch (err) {
        if (generation !== state.generation || handled(err)) return;
        $('more').textContent = T('reload');
        $('more').hidden = false;
        toast(explain(err));
      } finally {
        if (generation === state.generation) state.loading = null;
        renderViewerNav();
      }
    })();
    state.loading = run;
    return run;
  }

  $('more').addEventListener('click', () => loadMore(state.photos.length === 0));
  // Tự tải khi cuộn gần tới; nút vẫn ở đó cho bàn phím và khi tải lỗi.
  new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting) && state.next) autoLoad();
  }, { rootMargin: '800px' }).observe($('more-wrap'));

  // Observer chỉ báo khi trạng thái ĐỔI. Trang ảnh đầu thấp hơn màn hình thì chân
  // trang chưa từng rời khỏi vùng nhìn, nên phải tự kiểm tra lại sau mỗi lần tải.
  async function autoLoad() {
    const before = state.photos.length;
    await loadMore(false);
    if (state.photos.length > before && state.next &&
        $('more-wrap').getBoundingClientRect().top < innerHeight + 800) autoLoad();
  }

  function setFilter(onlyFav) {
    if (state.onlyFav === onlyFav) return;
    state.onlyFav = onlyFav;
    $('filter-all').setAttribute('aria-pressed', String(!onlyFav));
    $('filter-fav').setAttribute('aria-pressed', String(onlyFav));
    reload();
  }
  $('filter-all').addEventListener('click', () => setFilter(false));
  $('filter-fav').addEventListener('click', () => setFilter(true));

  function renderCounts() {
    const chosen = state.submission ? state.submission.shown : state.favs;
    $('fav-count').textContent = String(chosen);
    $('download-fav').setAttribute('aria-disabled', String(chosen === 0));
    $('viewer-picks').hidden = !state.selection || !!state.submission;
    if (!state.selection) return;
    const limit = state.selection.limit || 0;
    const bar = picks.bar(state.favs, limit);
    $('pick-count').textContent = bar.text;
    $('pick-count').classList.toggle('over', bar.over);
    $('pick-open').setAttribute('aria-disabled', String(!bar.ready));
    $('viewer-picks').textContent = limit ? T('selectedOfLimit', { p0: state.favs, p1: limit }) : T('selectedCount', { p0: state.favs });
    $('viewer-picks').classList.toggle('over', bar.over);
  }

  // ---- tải về ----

  async function download(button, path, started) {
    if (button.disabled) return;
    button.disabled = true;
    try {
      // Hỏi trước bằng HEAD: lỗi của chính lượt tải chỉ hiện trong danh sách tải xuống
      // của trình duyệt, không kèm lý do.
      await api(path, { method: 'HEAD' });
      const a = document.createElement('a');
      a.href = base + path;
      a.download = '';
      a.click();
      toast(started);
    } catch (err) {
      // HEAD không có thân nên mã lỗi phải suy từ HTTP status.
      if (err.status === 401) err.code = 'password_required';
      if (handled(err)) return;
      if (err.status === 400) toast(T('nothingToDownload'));
      else if (err.status === 429) toast(T('err.downloadBusy'));
      else toast(explain(err));
    } finally {
      button.disabled = false;
    }
  }

  const zipStarted = T('zipStarted');
  $('download-all').addEventListener('click', (e) => download(e.currentTarget, '/download', zipStarted));
  $('download-fav').addEventListener('click', (e) => {
    if (state.submission) {
      if (state.submission.shown > 0) download(e.currentTarget, '/download?submitted=1', zipStarted);
    } else if (state.favs === 0) toast(T('tapHeartToDownload'));
    else download(e.currentTarget, '/download?favourites=1', zipStarted);
  });
  $('download-one').addEventListener('click', (e) => {
    const p = state.photos[state.index];
    if (p) download(e.currentTarget, `/photos/${p.id}/download`, T('downloadingPhoto'));
  });

  // ---- yêu thích ----

  const saving = new Set();
  const inflight = new Set();

  // Đã chốt thì trái tim cho thấy ảnh nào nằm trong bản chốt, giống nhau với mọi người
  // xem, thay vì lượt thích riêng của máy này.
  function renderHeart(el, p) {
    el.setAttribute('aria-pressed', String(state.submission ? !!p.submitted : p.favourite));
    el.setAttribute('aria-disabled', String(!!state.submission));
  }

  function favourite(p) {
    if (state.submission) {
      toast(T('selectionFinalized'));
      return;
    }
    const run = toggleFavourite(p).finally(() => inflight.delete(run));
    inflight.add(run);
  }

  async function toggleFavourite(p) {
    // Chờ lần trước xong: hai request ngược nhau có thể tới server sai thứ tự.
    if (saving.has(p.id)) return;
    saving.add(p.id);
    const set = (on) => {
      p.favourite = on;
      state.favs += on ? 1 : -1;
      renderCounts();
      state.tiles[state.photos.indexOf(p)]?.update();
      if (state.photos[state.index] === p) renderHeart($('fav'), p);
    };
    const on = !p.favourite;
    // Đổi ngay rồi mới gửi: trên mạng di động chờ phản hồi sẽ thấy nút bị "đơ".
    set(on);
    try {
      await api(`/photos/${p.id}/favourite`, { method: on ? 'PUT' : 'DELETE' });
    } catch (err) {
      set(!on);
      if (handled(err)) return;
      // Người khác vừa chốt trong lúc trang này còn mở.
      if (err.code === 'selection_locked') await refresh();
      toast(explain(err));
    } finally {
      saving.delete(p.id);
    }
  }

  // ---- chốt danh sách ----

  const confirm = $('confirm');
  let picked = 0;

  // Hỏi lại xem link đã chốt hay vừa được mở lại, rồi vẽ lại lưới nếu có đổi.
  async function refresh() {
    let info;
    try {
      info = await api('/info');
    } catch {
      return;
    }
    if (info.locked) { handled({ code: 'password_required' }); return; }
    const subKey = () => state.submission?.submittedAt || '';
    const receiptKey = () => state.receiptConfirmed?.id || '';
    const beforeSub = subKey();
    const beforeReceipt = receiptKey();
    applyInfo(info);
    if (beforeSub === subKey() && beforeReceipt === receiptKey()) return;
    // Biên nhận vừa đổi ở máy khác: chỉ phần biên nhận cần vẽ lại, lưới giữ nguyên.
    if (beforeSub === subKey()) return;
    // Lưới sắp dựng lại nên số thứ tự của ảnh đang mở không còn đúng.
    closeViewer();
    closeConfirm();
    await reload();
  }

  // Khách hay để trang mở rồi quay lại sau khi nhắn nhiếp ảnh gia mở lại danh sách.
  // Tab ẩn thì dừng hẳn nhịp hỏi ảnh mới và nhịp trình chiếu; hiện lại thì hỏi ngay.
  document.addEventListener('visibilitychange', async () => {
    if (document.hidden) {
      meter.pause();
      flushInsights(true);
      clearTimeout(liveState.timer);
      liveState.timer = 0;
      clearTimeout(presentState.timer);
      presentState.timer = 0;
      return;
    }
    meter.resume();
    touchPresence();
    if (liveState.on) pollLive(liveState.epoch);
    if (presentState.open) presentSchedule();
    if ((!state.selection && !state.receipt) || $('gallery').hidden) return;
    await Promise.all(inflight);
    refresh();
  });

  function closeConfirm() {
    if (confirm.open) confirm.close();
  }
  confirm.addEventListener('close', () => {
    if (history.state?.confirm) history.back();
    $('pick-open').focus({ preventScroll: true });
  });
  addEventListener('popstate', closeConfirm);
  $('confirm-cancel').addEventListener('click', closeConfirm);

  // Đọc lại từ server thay vì đếm trên trang: lưới mới tải một phần album, còn đây phải
  // là đúng danh sách sắp gửi đi.
  async function loadPicks() {
    const items = [];
    let next = '';
    do {
      const page = await api('/photos?' + new URLSearchParams({ favourites: '1', limit: '200', cursor: next }));
      for (const p of page.photos) {
        const li = document.createElement('li');
        const img = document.createElement('img');
        img.loading = 'lazy';
        img.decoding = 'async';
        img.alt = p.filename || T('photoAlt', { p0: items.length + 1 });
        img.src = `${base}/photos/${p.id}/image/thumb`;
        li.append(img);
        items.push(li);
      }
      next = page.next;
    } while (next);
    picked = items.length;
    state.favs = picked;
    renderCounts();
    const limit = state.selection.limit || 0;
    const { ready, text } = picks.bar(picked, limit);
    $('confirm-title').textContent = ready ? T('confirmTitle', { p0: picked }) : T('confirmNotReady');
    $('confirm-text').textContent = ready ? picks.confirm(picked, limit) : text;
    $('confirm-submit').textContent = T('confirmSubmit', { p0: picked });
    $('confirm-submit').disabled = !ready;
    $('confirm-photos').replaceChildren(...items);
  }

  $('pick-open').addEventListener('click', async () => {
    const button = $('pick-open');
    const { ready, text } = picks.bar(state.favs, state.selection.limit || 0);
    if (!ready) { toast(text); return; }
    if (button.disabled) return;
    button.disabled = true;
    try {
      // Lượt chạm trái tim cuối có thể còn đang gửi.
      await Promise.all(inflight);
      await loadPicks();
      // Trong lúc chờ, một lượt khác có thể đã thấy link vừa bị chốt.
      if (state.submission) return;
      if (!$('confirm-name').value) $('confirm-name').value = $('author').value;
      $('confirm-error').textContent = '';
      confirm.showModal();
      history.pushState({ confirm: true }, '');
      $('confirm-title').focus();
    } catch (err) {
      if (!handled(err)) toast(explain(err));
    } finally {
      button.disabled = false;
    }
  });

  $('confirm-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const button = $('confirm-submit');
    if (button.disabled) return;
    button.disabled = true;
    $('confirm-error').textContent = '';
    try {
      await api('/submission', {
        method: 'POST',
        body: { name: $('confirm-name').value, note: $('confirm-note').value, count: picked },
      });
      $('confirm-note').value = '';
      await locked(T('confirmDone'));
    } catch (err) {
      if (handled(err)) return;
      // Gồm cả lúc chính lần gửi trước đã tới nơi mà mất câu trả lời.
      if (err.code === 'selection_locked') { await locked(T('confirmLocked')); return; }
      if (err.code.startsWith('selection_')) await loadPicks().catch(() => {});
      $('confirm-error').textContent = explain(err);
    } finally {
      // Danh sách vừa đọc lại có thể đã hết ảnh, khi đó nút phải ở lại trạng thái tắt.
      button.disabled = !picks.bar(picked, state.selection?.limit || 0).ready;
    }
  });

  async function locked(text) {
    await refresh();
    closeConfirm();
    toast(text);
    scrollTo({ top: 0 });
    $('picked').focus({ preventScroll: true });
  }

  // ---- xem từng ảnh ----

  const viewer = $('viewer');
  const photo = $('photo');

  function openViewer(i) {
    if (!viewer.open) {
      viewer.showModal();
      // Để nút Back của điện thoại đóng ảnh thay vì rời khỏi album.
      history.pushState({ viewer: true }, '');
    }
    showPhoto(i);
  }

  function closeViewer() {
    if (viewer.open) viewer.close();
  }

  viewer.addEventListener('close', () => {
    meter.finish();
    flushInsights(false);
    const t = state.tiles[state.index];
    state.index = -1;
    touchPresence();
    photo.removeAttribute('src');
    if (history.state?.viewer) history.back();
    // Trả tiêu điểm về đúng ảnh vừa xem, không phải ảnh đã mở lúc đầu.
    if (t) { t.open.focus({ preventScroll: true }); t.li.scrollIntoView({ block: 'nearest' }); }
  });
  addEventListener('popstate', closeViewer);
  $('close').addEventListener('click', closeViewer);

  function showPhoto(i) {
    const p = state.photos[i];
    if (!p) return;
    if (meter.active() !== p.id) {
      if (meter.active()) {
        meter.finish();
        if (meter.pendingCount() >= insights.MAX_BATCH) flushInsights(false);
      }
      meter.start(p.id);
    }
    state.index = i;
    touchPresence();
    photo.alt = label(p, i);
    loadPhoto(p);
    renderHeart($('fav'), p);
    $('order-one').hidden = !state.orders;
    $('note-error').textContent = '';
    renderViewerNav();
    renderNotesCount(p);
    $('notes-list').replaceChildren();
    state.commentsFor = '';
    if (notesVisible()) loadComments();
    if (i >= state.photos.length - 5) loadMore(false);
  }

  let attempt = 0;
  function loadPhoto(p) {
    photo.classList.add('pending');
    $('photo-status').textContent = T('loadingPhoto');
    $('photo-retry').hidden = true;
    photo.src = `${base}/photos/${p.id}/image/preview${attempt ? '?r=' + attempt : ''}`;
  }
  photo.addEventListener('load', () => {
    photo.classList.remove('pending');
    $('photo-status').textContent = '';
  });
  photo.addEventListener('error', () => {
    if (state.index < 0) return;
    $('photo-status').textContent = T('photoFailedOne');
    $('photo-retry').hidden = false;
  });
  $('photo-retry').addEventListener('click', () => {
    attempt++;
    loadPhoto(state.photos[state.index]);
  });

  function renderViewerNav() {
    const i = state.index;
    if (i < 0) return;
    const p = state.photos[i];
    const total = state.onlyFav ? state.photos.length : Math.max(state.total, state.photos.length);
    const more = state.onlyFav && state.next ? '+' : '';
    $('viewer-title').textContent = `${i + 1} / ${total}${more}${p.filename ? ', ' + p.filename : ''}`;
    // aria-disabled thay vì disabled: tắt hẳn nút đang giữ tiêu điểm sẽ ném người
    // dùng bàn phím ra khỏi hộp thoại.
    $('prev').setAttribute('aria-disabled', String(i === 0));
    $('next').setAttribute('aria-disabled', String(i >= state.photos.length - 1));
  }

  function step(delta) {
    const i = state.index + delta;
    if (state.index < 0 || i < 0 || i >= state.photos.length) return;
    showPhoto(i);
  }
  $('prev').addEventListener('click', () => step(-1));
  $('next').addEventListener('click', () => step(1));
  $('fav').addEventListener('click', () => favourite(state.photos[state.index]));

  viewer.addEventListener('keydown', (e) => {
    if (e.target.matches('input, textarea') || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === 'ArrowLeft') step(-1);
    else if (e.key === 'ArrowRight') step(1);
    else return;
    e.preventDefault();
  });

  let touch = null;
  $('stage').addEventListener('touchstart', (e) => {
    // Đang phóng to thì vuốt là để xem chỗ khác của ảnh, không phải để chuyển ảnh.
    const zoomed = window.visualViewport && window.visualViewport.scale > 1.01;
    touch = e.touches.length === 1 && !zoomed ? { x: e.touches[0].clientX, y: e.touches[0].clientY } : null;
  }, { passive: true });
  $('stage').addEventListener('touchend', (e) => {
    if (!touch) return;
    const dx = e.changedTouches[0].clientX - touch.x;
    const dy = e.changedTouches[0].clientY - touch.y;
    touch = null;
    if (Math.abs(dx) > 50 && Math.abs(dx) > 2 * Math.abs(dy)) step(dx < 0 ? 1 : -1);
  }, { passive: true });

  // ---- album trực tiếp ----

  const liveState = {
    on: false, epoch: 0, cursor: null, total: 0, attempt: 0, timer: 0, busy: false,
    inBurst: false, burstBefore: 0, burstAdded: 0,
  };
  let reconciling = null;

  function stopLive() {
    liveState.on = false;
    liveState.epoch++;
    liveState.busy = false;
    liveState.inBurst = false;
    clearTimeout(liveState.timer);
    liveState.timer = 0;
    $('live-new').hidden = true;
  }

  function startLive() {
    stopLive();
    if (!state.linkLive) return;
    liveState.on = true;
    liveState.epoch++;
    liveState.cursor = null;
    liveState.total = state.total;
    liveState.attempt = 0;
    liveState.inBurst = false;
    pollLive(liveState.epoch);
  }

  function scheduleLive(epoch, ms) {
    clearTimeout(liveState.timer);
    liveState.timer = 0;
    if (!liveState.on || epoch !== liveState.epoch || document.hidden) return;
    liveState.timer = setTimeout(() => pollLive(epoch), ms);
  }

  function liveLost() {
    stopLive();
    closePresent();
    closeViewer();
    closeConfirm();
    message(T('liveLostTitle'), T('liveLostText'), false);
  }

  async function pollLive(epoch) {
    if (!liveState.on || epoch !== liveState.epoch || document.hidden || liveState.busy) return;
    liveState.busy = true;
    try {
      const snapshot = liveState.cursor === null;
      const q = new URLSearchParams();
      if (!snapshot) q.set('after', liveState.cursor);
      const generation = state.generation;
      let page;
      try {
        page = await api('/live' + (snapshot ? '' : '?' + q));
      } catch (err) {
        if (!liveState.on || epoch !== liveState.epoch) return;
        if (err.code === 'password_required') { stopLive(); handled(err); return; }
        if (err.status === 404) { stopLive(); liveLost(); return; }
        liveState.attempt++;
        scheduleLive(epoch, live.backoff(liveState.attempt, err.retryAfter));
        return;
      }
      if (!liveState.on || epoch !== liveState.epoch || document.hidden) return;
      if (generation !== state.generation || state.loading) {
        scheduleLive(epoch, live.interval());
        return;
      }
      liveState.attempt = 0;
      applyLive(page, snapshot);
      if (!liveState.on || epoch !== liveState.epoch) return;
      scheduleLive(epoch, page.more ? 0 : live.interval());
    } finally {
      liveState.busy = false;
    }
  }

  function applyLive(page, snapshot) {
    if (snapshot) {
      liveState.cursor = page.cursor || '';
      liveState.total = page.total;
      state.total = page.total;
      renderSummary();
      if (!state.onlyFav && !state.next && state.photos.length !== page.total) liveReconcile();
      return;
    }
    const incoming = page.photos || [];
    if (!liveState.inBurst) {
      liveState.inBurst = true;
      liveState.burstBefore = liveState.total;
      liveState.burstAdded = 0;
    }
    liveState.burstAdded += incoming.length;
    liveState.cursor = page.cursor || liveState.cursor || '';
    liveState.total = page.total;
    state.total = page.total;
    renderSummary();
    let added = 0;
    if (!state.onlyFav && incoming.length) {
      const before = state.photos.length;
      const inc = live.appendFresh(state.photos, incoming);
      state.photos = inc.photos;
      if (inc.added.length) {
        added = inc.added.length;
        for (let k = before; k < state.photos.length; k++) {
          const t = tile(state.photos[k], k);
          t.li.classList.add('fresh');
          state.tiles.push(t);
          $('grid').append(t.li);
        }
        state.freshFirstId = inc.added[0].id;
        const badge = $('live-new');
        badge.textContent = live.freshLabel(inc.added.length);
        badge.hidden = false;
        $('empty').hidden = true;
      }
    }
    if (state.index >= 0) renderViewerNav();
    // Chỉ khi thật sự có ảnh mới: hẹn giờ trình chiếu đặt lại mỗi lượt hỏi rỗng
    // sẽ làm trình chiếu không bao giờ tự chuyển.
    if (presentState.open && added) presentPhotosChanged();
    if (!page.more) {
      liveState.inBurst = false;
      if (!state.onlyFav && live.mismatch(liveState.burstBefore, liveState.burstAdded, page.total)) liveReconcile();
    }
  }

  $('live-new').addEventListener('click', () => {
    const i = state.photos.findIndex((p) => p.id === state.freshFirstId);
    const el = state.tiles[i]?.li;
    $('live-new').hidden = true;
    if (!el) return;
    const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
    el.scrollIntoView({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
  });

  // Có thay đổi không nằm ở cuối danh sách (ảnh cũ vừa lọt bộ lọc, hoặc bị loại):
  // đọc lại toàn bộ rồi ghép, giữ nguyên ô và đối tượng ảnh đang có.
  function liveReconcile() {
    if (reconciling || state.onlyFav) return reconciling;
    const epoch = liveState.epoch;
    reconciling = (async () => {
      try {
        const list = [];
        let next = '';
        do {
          const page = await api('/photos?' + new URLSearchParams({ limit: '200', cursor: next }));
          for (const p of page.photos) list.push(p);
          next = page.next;
          if (!liveState.on || epoch !== liveState.epoch) return;
        } while (next);
        if (!liveState.on || epoch !== liveState.epoch || state.onlyFav) return;
        applyReconcile(live.reconcile(state.photos, list));
      } catch (err) {
        if (!liveState.on || epoch !== liveState.epoch) return;
        if (err.code === 'password_required') { stopLive(); handled(err); return; }
        if (err.status === 404) { stopLive(); liveLost(); }
        // Lỗi mạng: lần hỏi ảnh mới sau sẽ gặp lại độ lệch và thử đối chiếu lại.
      } finally {
        reconciling = null;
      }
    })();
    return reconciling;
  }

  function applyReconcile(merged) {
    const previous = state.photos;
    const viewed = state.index >= 0 ? previous[state.index] : null;
    const presentId = presentState.open && presentState.index >= 0 ? previous[presentState.index]?.id : '';
    const oldTiles = new Map(previous.map((p, i) => [p.id, state.tiles[i]]));
    state.photos = merged.photos;
    state.next = '';
    $('more').hidden = true;
    const grid = $('grid');
    if (merged.appendOnly) {
      for (let k = previous.length; k < merged.photos.length; k++) {
        const t = tile(merged.photos[k], k);
        t.li.classList.add('fresh');
        state.tiles.push(t);
        grid.append(t.li);
      }
    } else {
      const nodes = [];
      state.tiles = [];
      merged.photos.forEach((p, i) => {
        let t = oldTiles.get(p.id);
        if (t) {
          state.tiles.push(t);
        } else {
          t = tile(p, i);
          t.li.classList.add('fresh');
          state.tiles.push(t);
        }
        nodes.push(t.li);
      });
      grid.replaceChildren(...nodes);
    }
    if (merged.added.length) {
      state.freshFirstId = merged.added[0].id;
      const badge = $('live-new');
      badge.textContent = live.freshLabel(merged.added.length);
      badge.hidden = false;
    }
    $('empty').hidden = state.photos.length > 0;
    $('empty').textContent = state.onlyFav && state.submission
      ? T('emptyFinalized')
      : state.onlyFav ? T('emptyFavourites')
      : T('emptyAlbum');
    state.total = state.photos.length;
    renderSummary();
    if (viewed) {
      const idx = state.photos.findIndex((p) => p.id === viewed.id);
      if (idx >= 0) {
        state.index = idx;
        renderViewerNav();
      } else {
        closeViewer();
      }
    }
    if (presentState.open) {
      const pi = presentId ? state.photos.findIndex((p) => p.id === presentId) : -1;
      if (pi >= 0) {
        presentState.index = pi;
        presentPhotosChanged();
      } else if (state.photos.length) {
        presentShow(Math.min(Math.max(presentState.index, 0), state.photos.length - 1));
        presentSchedule();
      } else {
        presentShow(-1);
      }
    }
  }

  // ---- trình chiếu ----

  const present = $('present');
  const presentPhoto = $('present-photo');
  const PRESENT_DELAY = 6000;
  const presentState = { open: false, epoch: 0, index: -1, timer: 0, loadToken: 0, fs: false };

  function presentShow(i) {
    const p = state.photos[i];
    const token = ++presentState.loadToken;
    if (!p) {
      presentState.index = -1;
      presentPhoto.removeAttribute('src');
      $('present-status').textContent = T('presentEmpty');
      return;
    }
    presentState.index = i;
    $('present-status').textContent = `${i + 1} / ${state.photos.length}`;
    const url = `${base}/photos/${p.id}/image/preview`;
    // Nạp xong mới đổi ảnh: đổi src ngay sẽ nháy nền đen giữa hai tấm.
    const pre = new Image();
    pre.onload = () => {
      if (!presentState.open || token !== presentState.loadToken) return;
      presentPhoto.src = url;
      presentPhoto.alt = label(p, i);
    };
    pre.onerror = () => {
      if (!presentState.open || token !== presentState.loadToken) return;
      $('present-status').textContent = T('presentPhotoFailed', { p0: i + 1, p1: state.photos.length });
    };
    pre.src = url;
    const nextP = state.photos.length > 1 ? state.photos[(i + 1) % state.photos.length] : null;
    if (nextP) new Image().src = `${base}/photos/${nextP.id}/image/preview`;
  }

  function presentSchedule() {
    clearTimeout(presentState.timer);
    presentState.timer = 0;
    if (!presentState.open || document.hidden || state.photos.length <= 1) return;
    const epoch = presentState.epoch;
    presentState.timer = setTimeout(() => {
      if (!presentState.open || epoch !== presentState.epoch || document.hidden) return;
      presentStep(1);
    }, PRESENT_DELAY);
  }

  function presentPhotosChanged() {
    if (!presentState.open) return;
    const n = state.photos.length;
    if (n === 0) {
      presentShow(-1);
      return;
    }
    if (presentState.index < 0 || presentState.index >= n) presentShow(0);
    else $('present-status').textContent = `${presentState.index + 1} / ${n}`;
    presentSchedule();
  }

  async function presentStep(delta) {
    if (!presentState.open) return;
    if (!state.photos.length) { presentSchedule(); return; }
    if (delta > 0 && presentState.index >= state.photos.length - 1 && state.next) {
      await loadMore(false);
      if (!presentState.open) return;
    }
    const n = state.photos.length;
    if (!n) { presentPhotosChanged(); return; }
    presentShow(delta > 0 ? live.presentNext(presentState.index, n) : live.presentPrev(presentState.index, n));
    presentSchedule();
  }

  async function presentStart(fromQuery) {
    if (!state.linkLive || present.open) return;
    if (state.onlyFav) {
      // Trình chiếu luôn đi qua toàn bộ ảnh lọt bộ lọc của link, không riêng mục đang lọc.
      state.onlyFav = false;
      $('filter-all').setAttribute('aria-pressed', 'true');
      $('filter-fav').setAttribute('aria-pressed', 'false');
      await reload();
      if (!state.linkLive || present.open) return;
    }
    closeViewer();
    closeConfirm();
    present.showModal();
    presentState.open = true;
    presentState.epoch++;
    presentState.timer = 0;
    if (!fromQuery) history.pushState({ present: true }, '');
    else {
      const u = new URL(location.href);
      u.searchParams.delete('present');
      history.replaceState(history.state, '', u.pathname + u.search + u.hash);
    }
    // Xin toàn màn hình chỉ làm được trong cử chỉ bấm nút; ?present=1 vẫn phủ kín
    // màn hình nhưng không xin được quyền đó.
    if (!fromQuery && present.requestFullscreen) {
      present.requestFullscreen().then(() => {
        if (presentState.open) presentState.fs = true;
        else if (document.fullscreenElement === present) document.exitFullscreen?.().catch(() => {});
      }).catch(() => {});
    }
    if (state.photos.length) presentShow(0);
    else presentShow(-1);
    presentSchedule();
  }

  function closePresent() {
    if (present.open) present.close();
  }

  function presentClosed() {
    if (!presentState.open) return;
    presentState.open = false;
    presentState.epoch++;
    presentState.loadToken++;
    clearTimeout(presentState.timer);
    presentState.timer = 0;
    presentPhoto.removeAttribute('src');
    if (document.fullscreenElement === present) document.exitFullscreen?.().catch(() => {});
    presentState.fs = false;
    if (history.state?.present) history.back();
  }

  $('present-open').addEventListener('click', () => presentStart(false));
  present.addEventListener('close', presentClosed);
  $('present-close').addEventListener('click', closePresent);
  $('present-prev').addEventListener('click', () => presentStep(-1));
  $('present-next').addEventListener('click', () => presentStep(1));
  present.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowLeft') presentStep(-1);
    else if (e.key === 'ArrowRight') presentStep(1);
    else if (e.key === ' ' || e.key === 'Spacebar') presentStep(1);
    else return;
    e.preventDefault();
  });
  addEventListener('popstate', closePresent);
  document.addEventListener('fullscreenchange', () => {
    if (presentState.open && presentState.fs && !document.fullscreenElement) closePresent();
  });

  // ---- nhận xét ----

  const wide = matchMedia('(min-width: 900px)');
  const notesVisible = () => wide.matches || viewer.classList.contains('notes-open');

  $('notes-toggle').addEventListener('click', () => {
    const open = viewer.classList.toggle('notes-open');
    $('notes-toggle').setAttribute('aria-expanded', String(open));
    if (open) loadComments();
  });
  wide.addEventListener('change', () => { if (state.index >= 0 && notesVisible()) loadComments(); });

  function renderNotesCount(p) {
    $('notes-count').textContent = p.comments ? String(p.comments) : '';
  }

  function noteItem(c) {
    const li = document.createElement('li');
    const who = document.createElement('p');
    who.className = 'who';
    const name = document.createElement('b');
    name.textContent = c.author;
    const when = new Date(c.createdAt).toLocaleString(galleryI18n.locale(), { dateStyle: 'short', timeStyle: 'short' });
    who.append(name, ' ' + when);
    const what = document.createElement('p');
    what.className = 'what';
    what.textContent = c.text;
    li.append(who, what);
    return li;
  }

  async function loadComments() {
    const p = state.photos[state.index];
    if (!p || state.commentsFor === p.id) return;
    state.commentsFor = p.id;
    try {
      const { comments } = await api(`/photos/${p.id}/comments`);
      if (state.photos[state.index] !== p) return;
      $('notes-list').replaceChildren(...comments.map(noteItem));
      p.comments = comments.length;
      renderNotesCount(p);
      state.tiles[state.index].update();
    } catch (err) {
      state.commentsFor = '';
      if (!handled(err)) toast(explain(err));
    }
  }

  $('note-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const p = state.photos[state.index];
    const button = $('note-form').querySelector('button');
    if (!p || button.disabled) return;
    const text = $('text').value.trim();
    if (!text) { $('note-error').textContent = T('noteRequired'); $('text').focus(); return; }
    button.disabled = true;
    $('note-error').textContent = '';
    try {
      const c = await api(`/photos/${p.id}/comments`, { method: 'POST', body: { author: $('author').value, text } });
      p.comments++;
      state.tiles[state.photos.indexOf(p)]?.update();
      $('text').value = '';
      if (state.photos[state.index] === p) {
        $('notes-list').append(noteItem(c));
        renderNotesCount(p);
      }
      toast(T('noteSent'));
    } catch (err) {
      if (!handled(err)) $('note-error').textContent = explain(err);
    } finally {
      button.disabled = false;
    }
  });

  // Trang bị ẩn/đóng giữa lúc đang xem: chốt lượt xem còn dở và gửi bằng beacon
  // để request kịp rời trình duyệt; trình duyệt khôi phục lại thì mở lượt mới.
  addEventListener('pagehide', () => {
    meter.finish();
    flushInsights(true);
  });
  addEventListener('pageshow', (e) => {
    if (!e.persisted) return;
    const p = state.index >= 0 ? state.photos[state.index] : null;
    if (p) meter.start(p.id);
    touchPresence();
  });
  setInterval(() => {
    if (!document.hidden) flushInsights(false);
  }, insights.FLUSH_EVERY);

  // ---- xác nhận đã nhận ảnh (biên nhận giao ảnh) ----

  function applyReceipt(info) {
    const section = $('receipt');
    const confirmed = info.receiptConfirmed || null;
    state.receipt = !!info.receipt;
    state.receiptConfirmed = confirmed;
    section.hidden = !state.receipt;
    if (!state.receipt) return;
    $('receipt-form').hidden = !!confirmed;
    $('receipt-done').hidden = !confirmed;
    if (confirmed) {
      const when = new Date(confirmed.confirmedAt).toLocaleString(galleryI18n.locale(), { dateStyle: 'short', timeStyle: 'short' });
      $('receipt-done-text').textContent = receiptRules.confirmedText(confirmed, when);
      $('receipt-code').textContent = receiptRules.codeText(confirmed.code);
    }
  }

  const receiptCanvas = $('receipt-signature');
  const receiptCtx = receiptCanvas.getContext('2d');
  const receiptPad = { hasInk: false, drawing: false, last: null };

  function receiptPoint(e) {
    const r = receiptCanvas.getBoundingClientRect();
    return {
      x: (e.clientX - r.left) * receiptCanvas.width / Math.max(1, r.width),
      y: (e.clientY - r.top) * receiptCanvas.height / Math.max(1, r.height),
    };
  }

  function receiptClear() {
    receiptCtx.fillStyle = '#ffffff';
    receiptCtx.fillRect(0, 0, receiptCanvas.width, receiptCanvas.height);
    receiptPad.hasInk = false;
    receiptPad.drawing = false;
    receiptPad.last = null;
  }

  receiptCanvas.addEventListener('pointerdown', (e) => {
    if (e.button !== undefined && e.button !== 0) return;
    e.preventDefault();
    receiptPad.drawing = true;
    try { receiptCanvas.setPointerCapture(e.pointerId); } catch { /* trình duyệt cũ */ }
    const p = receiptPoint(e);
    const radius = Math.max(1.5, receiptCanvas.width / 400);
    receiptCtx.fillStyle = '#111111';
    receiptCtx.beginPath();
    receiptCtx.arc(p.x, p.y, radius, 0, Math.PI * 2);
    receiptCtx.fill();
    receiptPad.hasInk = true;
    receiptPad.last = p;
    $('receipt-error').textContent = '';
  });
  receiptCanvas.addEventListener('pointermove', (e) => {
    if (!receiptPad.drawing) return;
    e.preventDefault();
    const p = receiptPoint(e);
    const l = receiptPad.last || p;
    receiptCtx.strokeStyle = '#111111';
    receiptCtx.lineWidth = Math.max(2, receiptCanvas.width / 180);
    receiptCtx.lineCap = 'round';
    receiptCtx.lineJoin = 'round';
    receiptCtx.beginPath();
    receiptCtx.moveTo(l.x, l.y);
    receiptCtx.lineTo(p.x, p.y);
    receiptCtx.stroke();
    receiptPad.hasInk = true;
    receiptPad.last = p;
  });
  const receiptEnd = () => { receiptPad.drawing = false; receiptPad.last = null; };
  receiptCanvas.addEventListener('pointerup', receiptEnd);
  receiptCanvas.addEventListener('pointercancel', receiptEnd);
  receiptCanvas.addEventListener('lostpointercapture', receiptEnd);
  receiptClear();
  $('receipt-clear').addEventListener('click', receiptClear);

  $('receipt-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const button = $('receipt-submit');
    if (button.disabled) return;
    const name = $('receipt-name').value;
    const note = $('receipt-note').value;
    const check = receiptRules.validate(name, receiptPad.hasInk);
    if (!check.ok) { $('receipt-error').textContent = T(check.errorKey); return; }
    const body = receiptRules.payload(name, note, receiptCanvas.toDataURL('image/png'));
    if (!body.signaturePngBase64) { $('receipt-error').textContent = T('receiptSignatureRequired'); return; }
    button.disabled = true;
    $('receipt-error').textContent = '';
    try {
      await api('/receipt', { method: 'POST', body });
      $('receipt-note').value = '';
      receiptClear();
      await refresh();
      toast(T('receiptDone'));
    } catch (err) {
      if (handled(err)) return;
      if (err.code === 'receipt_exists') { await refresh(); toast(T('err.receiptExists')); return; }
      $('receipt-error').textContent = explain(err);
    } finally {
      button.disabled = false;
    }
  });
  $('receipt-download').addEventListener('click', (e) => download(e.currentTarget, '/receipt/pdf', T('receiptDownloadStarted')));


  // ---- đặt ảnh in / bản số cho khách ----
  //
  // Giá chỉ đến từ máy chủ: giỏ hàng giữ ảnh/cỡ/số lượng, còn từng dòng tiền và
  // tạm tính lấy từ /orders/quote. Không tự nhân giá ở trình duyệt.

  function orderStorageKey() { return 'hfoto:order:' + location.pathname; }
  function savedOrderCode() {
    try { return localStorage.getItem(orderStorageKey()) || ''; } catch { return ''; }
  }
  function saveOrderCode(code) {
    try { if (code) localStorage.setItem(orderStorageKey(), code); else localStorage.removeItem(orderStorageKey()); } catch { /* trình duyệt chặn lưu trữ */ }
  }

  function orderPhotoLabel(imageId) {
    const i = state.photos.findIndex(p => p.id === imageId);
    return i >= 0 ? T('orderPhoto', { p0: i + 1 }) : T('orderPhoto', { p0: '?' });
  }

  function applyOrders(info) {
    const cfg = info.orders && (info.orders.sizes && info.orders.sizes.length || info.orders.digitalPrice > 0) ? info.orders : null;
    state.orders = cfg;
    $('orders').hidden = !cfg;
    if (!cfg) return;
    $('orders-message').textContent = cfg.message || '';
    $('orders-message').hidden = !cfg.message;
    if (!state.ordersReady) {
      state.ordersReady = true;
      renderOrderCart();
      const saved = savedOrderCode();
      if (saved) {
        $('order-lookup-code').value = saved;
        loadOrder(saved, true);
      }
    }
  }

  function openOrderItem(index) {
    const p = state.photos[index];
    const cfg = state.orders;
    if (!p || !cfg) return;
    state.orderItemIndex = index;
    $('order-item-title').textContent = T('orderItemTitle', { p0: index + 1 });
    $('order-item-error').textContent = '';
    const select = $('order-item-kind');
    const opts = orderRules.options(cfg);
    select.replaceChildren(...opts.map(opt => {
      const o = document.createElement('option');
      o.value = opt.value;
      o.textContent = orderRules.optionLabel(opt, T('orderDigital'));
      return o;
    }));
    $('order-item-qty').value = '1';
    $('order-item-qty').disabled = select.value === 'digital';
    $('order-item').showModal();
    select.focus();
  }

  $('order-one').addEventListener('click', () => {
    if (state.index >= 0) openOrderItem(state.index);
  });
  $('order-item-cancel').addEventListener('click', () => $('order-item').close());
  $('order-item-kind').addEventListener('change', () => {
    const digital = $('order-item-kind').value === 'digital';
    $('order-item-qty').disabled = digital;
    if (digital) $('order-item-qty').value = '1';
  });
  $('order-item-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const p = state.photos[state.orderItemIndex];
    if (!p || !state.orders) return;
    const value = $('order-item-kind').value;
    const qty = Math.trunc(Number($('order-item-qty').value) || 0);
    const digital = value === 'digital';
    if (!digital && (qty < 1 || qty > orderRules.MAX_QTY)) {
      $('order-item-error').textContent = T('orderQtyHint');
      return;
    }
    const sizeKey = digital ? '' : value.slice('print:'.length);
    state.orderCart = orderRules.addItem(state.orderCart, { imageId: p.id, kind: digital ? 'digital' : 'print', sizeKey, quantity: digital ? 1 : qty });
    state.orderKey = '';
    $('order-item').close();
    $('order-done').hidden = true;
    $('order-cart-wrap').hidden = false;
    void refreshOrderQuote();
    toast(T('orderItemAdd'));
    $('order-error').textContent = '';
  });

  function renderOrderCart() {
    const list = $('order-cart-list');
    const cart = state.orderCart;
    const quote = state.orderQuote;
    $('order-cart-empty').hidden = cart.length > 0;
    list.replaceChildren(...cart.map((item, i) => {
      const li = document.createElement('li');
      const server = quote && quote.items && quote.items[i];
      const sizeKey = item.sizeKey;
      let sizeText = T('orderDigital');
      if (item.kind !== 'digital') {
        const found = ((state.orders && state.orders.sizes) || []).find(s => s.key === sizeKey);
        sizeText = found ? found.label : sizeKey;
      }
      const text = document.createElement('span');
      const name = server && server.filename ? `#${item.imageId.slice(-4)} ${server.filename}` : `${orderPhotoLabel(item.imageId)} · ${sizeText}`;
      text.textContent = server
        ? T('orderLine', { p0: name, p1: sizeText, p2: item.quantity, p3: orderRules.formatVnd(server.lineTotal) })
        : `${name} × ${item.quantity}`;
      const rm = document.createElement('button');
      rm.type = 'button';
      rm.className = 'btn';
      rm.textContent = T('orderRemove');
      rm.addEventListener('click', () => {
        state.orderCart = orderRules.removeItem(state.orderCart, i);
        state.orderKey = '';
        state.orderQuote = null;
        $('order-error').textContent = '';
        void refreshOrderQuote();
      });
      li.append(text, rm);
      return li;
    }));
    $('order-total').textContent = quote && cart.length ? T('orderTotal', { p0: orderRules.formatVnd(quote.total) }) : '';
  }

  let orderQuoteSeq = 0;
  async function refreshOrderQuote() {
    const seq = ++orderQuoteSeq;
    const items = orderRules.quoteItems(state.orderCart);
    if (!items.length) { state.orderQuote = null; renderOrderCart(); return; }
    renderOrderCart();
    try {
      const q = await api('/orders/quote', { method: 'POST', body: { items } });
      if (seq !== orderQuoteSeq) return;
      state.orderQuote = q;
    } catch (err) {
      if (seq !== orderQuoteSeq) return;
      state.orderQuote = null;
      if (!handled(err)) $('order-error').textContent = explain(err);
    }
    renderOrderCart();
  }

  function renderOrderStatus(order) {
    const text = `${T(orderRules.statusKey(order.status))} · ${T(order.paid ? 'orderPaid' : 'orderUnpaid')}`;
    $('order-status').textContent = T('orderStatusLine', { p0: order.code, p1: text });
  }

  function showOrderDone(order, payment) {
    state.orderCode = order.code;
    state.orderPayment = payment || null;
    $('order-cart-wrap').hidden = true;
    $('order-done').hidden = false;
    $('order-done-text').textContent = T('orderDone');
    $('order-code').textContent = T('orderCodeLabel', { p0: order.code });
    const dl = $('order-payment');
    const rows = orderRules.paymentLines(payment);
    dl.replaceChildren(...rows.flatMap(line => {
      const dt = document.createElement('dt');
      dt.textContent = T(line.key);
      const dd = document.createElement('dd');
      dd.textContent = line.value;
      dd.selectable = true;
      return [dt, dd];
    }));
    const canvas = $('order-qr');
    const ctx = canvas.getContext('2d');
    const ok = payment && orderRules.drawQr(ctx, payment.qr, 4);
    canvas.hidden = !ok;
    canvas.setAttribute('aria-label', T('orderQrAlt', { p0: order.code }));
    $('order-qr-failed').hidden = ok;
    if (!ok) $('order-qr-failed').textContent = T('orderQrFailed');
    renderOrderStatus(order);
  }

  function showOrderCart() {
    $('order-done').hidden = true;
    $('order-cart-wrap').hidden = false;
    renderOrderCart();
  }

  async function loadOrder(code, quiet) {
    const errEl = quiet ? $('order-lookup-error') : $('order-lookup-error');
    try {
      const res = await api(`/orders/${encodeURIComponent(code)}`);
      saveOrderCode(res.order.code);
      $('order-lookup-error').textContent = '';
      showOrderDone(res.order, res.payment);
      return true;
    } catch (err) {
      if (err.status === 404) {
        if (quiet) saveOrderCode('');
        else errEl.textContent = T('err.orderNotFound');
      } else if (!handled(err)) {
        errEl.textContent = explain(err);
      }
      return false;
    }
  }

  $('order-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    if (state.orderBusy) return;
    const errEl = $('order-error');
    if (!state.orderCart.length) { errEl.textContent = T('orderCartRequired'); return; }
    const customer = { name: $('order-name').value, phone: $('order-phone').value, email: $('order-email').value, note: $('order-note').value };
    const check = orderRules.validateCustomer(customer);
    if (!check.ok) { errEl.textContent = T(check.errorKey); return; }
    if (!state.orderKey) state.orderKey = orderRules.newKey(typeof crypto !== 'undefined' ? crypto : null);
    const button = $('order-submit');
    state.orderBusy = true;
    button.disabled = true;
    button.textContent = T('orderSending');
    errEl.textContent = '';
    try {
      // Gửi kèm ngôn ngữ đang xem để thư xác nhận đúng vi/en.
      const res = await api('/orders?lang=' + encodeURIComponent(galleryI18n.lang), { method: 'POST', body: orderRules.payload(state.orderCart, customer, state.orderKey) });
      saveOrderCode(res.order.code);
      state.orderKey = '';
      state.orderCart = [];
      state.orderQuote = null;
      state.orderBusy = false;
      $('order-lookup-code').value = res.order.code;
      showOrderDone(res.order, res.payment);
      renderOrderCart();
      toast(T('orderLookupSaved'));
    } catch (err) {
      if (!handled(err)) errEl.textContent = explain(err);
    } finally {
      state.orderBusy = false;
      button.disabled = false;
      button.textContent = T('orderSubmit');
    }
  });

  $('order-status-refresh').addEventListener('click', () => {
    if (state.orderCode) void loadOrder(state.orderCode, false);
  });
  $('order-new').addEventListener('click', () => {
    state.orderCode = '';
    state.orderPayment = null;
    state.orderCart = [];
    state.orderQuote = null;
    state.orderKey = '';
    saveOrderCode('');
    $('order-lookup-code').value = '';
    $('order-lookup-error').textContent = '';
    showOrderCart();
  });
  $('order-lookup-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const code = $('order-lookup-code').value.trim().toUpperCase();
    if (!code) { $('order-lookup-error').textContent = T('orderLookupMissing'); return; }
    void loadOrder(code, false);
  });

  setInterval(touchPresence, insights.PRESENCE_EVERY);

  start(false);
})();
