'use strict';
// Trang duyệt ảnh cho khách. Không thư viện, không bước build.
//
// Quy tắc cứng: nội dung do người khác nhập (tiêu đề, tên, nhận xét, tên file) chỉ
// được đưa vào trang bằng textContent hoặc thuộc tính. CSP bật Trusted Types nên
// innerHTML sẽ ném lỗi ngay — đừng tìm cách tắt nó.
(() => {
  const $ = (id) => document.getElementById(id);
  const base = location.pathname;
  const SVG = 'http://www.w3.org/2000/svg';

  const state = {
    photos: [], tiles: [], next: '', loading: null, generation: 0,
    onlyFav: false, total: 0, favs: 0, index: -1, commentsFor: '',
  };

  class ApiError extends Error {
    constructor(status, code, message) { super(message); this.status = status; this.code = code; }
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
      throw new ApiError(0, 'network', 'Không có kết nối mạng. Hãy thử lại.');
    }
    if (res.status === 204) return null;
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new ApiError(res.status, data.code || '', data.message || '');
    return data;
  }

  const capitalise = (s) => s.charAt(0).toUpperCase() + s.slice(1);

  // Trả true nếu lỗi đã đổi cả màn hình (hết phiên), không cần báo gì thêm.
  function handled(err) {
    if (err.code === 'password_required') {
      closeViewer();
      show('lock');
      $('lock-error').textContent = 'Phiên xem đã hết. Hãy nhập lại mật khẩu.';
      $('password').focus();
      return true;
    }
    return false;
  }

  function explain(err) {
    if (err.status === 404) return 'Ảnh hoặc album này không còn được chia sẻ.';
    if (err.status === 409) return 'Album đã đạt giới hạn, không lưu thêm được.';
    if (err.status >= 500 || !err.message) return 'Có lỗi xảy ra. Hãy thử lại sau ít phút.';
    return capitalise(err.message.replace(/^dữ liệu không hợp lệ: /, ''));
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
      state.total = info.total;
      state.favs = info.favourites;
      $('title').textContent = info.title || 'Album ảnh';
      document.title = info.title || 'Album ảnh';
      const until = new Date(info.expiresAt).toLocaleDateString('vi-VN', { day: 'numeric', month: 'numeric', year: 'numeric' });
      $('summary').textContent = `${info.total} ảnh. Xem được đến ${until}.`;
      $('downloads').hidden = $('download-one').hidden = !info.download;
      show('gallery');
      if (focus) $('title').focus();
      renderCounts();
      await reload();
    } catch (err) {
      if (err.status === 404) {
        message('Không mở được album', 'Đường link này không đúng hoặc không còn hiệu lực. Hãy nhờ nhiếp ảnh gia gửi link mới.', false);
      } else {
        message('Chưa tải được album', explain(err), true);
      }
    }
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

  const label = (p, i) => (p.filename ? `Ảnh ${i + 1}, ${p.filename}` : `Ảnh ${i + 1}`);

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
    fail.textContent = 'Chưa tải được ảnh';
    open.append(img, fail);
    open.addEventListener('click', () => openViewer(i));

    const notes = document.createElement('span');
    notes.className = 'tile-notes';
    const count = document.createElement('span');
    const unit = document.createElement('span');
    notes.append(icon('i-note'), count);
    notes.setAttribute('role', 'img');

    const heart = document.createElement('button');
    heart.type = 'button';
    heart.className = 'tile-heart heart';
    heart.setAttribute('aria-label', `Yêu thích ảnh ${i + 1}`);
    heart.append(icon('i-heart'));
    heart.addEventListener('click', () => toggleFavourite(p));

    li.append(open, notes, heart);
    const update = () => {
      heart.setAttribute('aria-pressed', String(p.favourite));
      notes.hidden = !p.comments;
      count.textContent = String(p.comments);
      notes.setAttribute('aria-label', `${p.comments} nhận xét`);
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
    $('grid').replaceChildren();
    $('empty').hidden = true;
    $('more').hidden = true;
    await loadMore(true);
  }

  function loadMore(first) {
    if (state.loading) return state.loading;
    if (!first && !state.next) return Promise.resolve();
    const generation = state.generation;
    const run = (async () => {
      const q = new URLSearchParams();
      if (state.next) q.set('cursor', state.next);
      if (state.onlyFav) q.set('favourites', '1');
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
        $('more').textContent = 'Xem thêm ảnh';
        $('more').hidden = !page.next;
        $('empty').hidden = state.photos.length > 0;
        $('empty').textContent = state.onlyFav
          ? 'Bạn chưa chọn ảnh nào. Chạm vào trái tim trên ảnh để thêm vào đây.'
          : 'Album chưa có ảnh nào để xem. Hãy quay lại sau.';
      } catch (err) {
        if (generation !== state.generation || handled(err)) return;
        $('more').textContent = 'Tải lại';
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
    $('fav-count').textContent = String(state.favs);
    $('download-fav').setAttribute('aria-disabled', String(state.favs === 0));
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
      if (err.status === 400) toast('Chưa có ảnh nào để tải.');
      else if (err.status === 429) toast('Đang có nhiều lượt tải cùng lúc. Hãy đợi vài phút rồi thử lại.');
      else toast(explain(err));
    } finally {
      button.disabled = false;
    }
  }

  const zipStarted = 'Đang tải file ZIP. Album nhiều ảnh có thể mất vài phút.';
  $('download-all').addEventListener('click', (e) => download(e.currentTarget, '/download', zipStarted));
  $('download-fav').addEventListener('click', (e) => {
    if (state.favs === 0) toast('Chạm vào trái tim trên ảnh để chọn ảnh muốn tải.');
    else download(e.currentTarget, '/download?favourites=1', zipStarted);
  });
  $('download-one').addEventListener('click', (e) => {
    const p = state.photos[state.index];
    if (p) download(e.currentTarget, `/photos/${p.id}/download`, 'Đang tải ảnh.');
  });

  // ---- yêu thích ----

  const saving = new Set();

  async function toggleFavourite(p) {
    // Chờ lần trước xong: hai request ngược nhau có thể tới server sai thứ tự.
    if (saving.has(p.id)) return;
    saving.add(p.id);
    const set = (on) => {
      p.favourite = on;
      state.favs += on ? 1 : -1;
      renderCounts();
      state.tiles[state.photos.indexOf(p)]?.update();
      if (state.photos[state.index] === p) $('fav').setAttribute('aria-pressed', String(on));
    };
    const on = !p.favourite;
    // Đổi ngay rồi mới gửi: trên mạng di động chờ phản hồi sẽ thấy nút bị "đơ".
    set(on);
    try {
      await api(`/photos/${p.id}/favourite`, { method: on ? 'PUT' : 'DELETE' });
    } catch (err) {
      set(!on);
      if (!handled(err)) toast(explain(err));
    } finally {
      saving.delete(p.id);
    }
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
    const t = state.tiles[state.index];
    state.index = -1;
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
    state.index = i;
    photo.alt = label(p, i);
    loadPhoto(p);
    $('fav').setAttribute('aria-pressed', String(p.favourite));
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
    $('photo-status').textContent = 'Đang tải ảnh…';
    $('photo-retry').hidden = true;
    photo.src = `${base}/photos/${p.id}/image/preview${attempt ? '?r=' + attempt : ''}`;
  }
  photo.addEventListener('load', () => {
    photo.classList.remove('pending');
    $('photo-status').textContent = '';
  });
  photo.addEventListener('error', () => {
    if (state.index < 0) return;
    $('photo-status').textContent = 'Chưa tải được ảnh này.';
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
  $('fav').addEventListener('click', () => toggleFavourite(state.photos[state.index]));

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
    const when = new Date(c.createdAt).toLocaleString('vi-VN', { dateStyle: 'short', timeStyle: 'short' });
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
    if (!text) { $('note-error').textContent = 'Hãy viết nhận xét trước khi gửi.'; $('text').focus(); return; }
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
      toast('Đã gửi nhận xét.');
    } catch (err) {
      if (!handled(err)) $('note-error').textContent = explain(err);
    } finally {
      button.disabled = false;
    }
  });

  start(false);
})();
