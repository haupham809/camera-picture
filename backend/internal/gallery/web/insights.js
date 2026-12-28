'use strict';
// Luật thuần của phần đo mức chú ý và gửi gộp trên trang khách. Tách khỏi app.js
// để preview/insights-test.ts chạy được đúng đoạn này trong Node.
const insights = {
  // Khớp backend/internal/gallery/insights.go: quá mức này máy chủ tự cắt.
  MAX_VIEW_MS: 120000,
  MAX_BATCH: 20,
  MAX_BYTES: 4096,
  FLUSH_EVERY: 10000,
  PRESENCE_EVERY: 10000,

  // Bộ đo thời gian dừng theo từng ảnh. Chỉ cộng thời gian tab đang hiện: tab ẩn
  // thì pause, hiện lại thì resume, nên khoảng ẩn không bao giờ thành thời gian xem.
  // Một lượt xem đóng lại thành một sự kiện {imageId, reopen, dwellMs}; reopen là
  // lần mở lại ảnh đã xem trong cùng tab (chỉ nhớ trong RAM của trang).
  createTracker(now) {
    const seen = new Set();
    let current = null;
    let pending = [];

    function stop() {
      if (current && current.since !== null) {
        const elapsed = Math.max(0, now() - current.since);
        current.acc = Math.min(insights.MAX_VIEW_MS, current.acc + elapsed);
        current.since = null;
      }
    }

    function finish() {
      if (!current) return null;
      stop();
      const dwellMs = Math.max(0, Math.min(insights.MAX_VIEW_MS, Math.round(current.acc)));
      const ev = { imageId: current.imageId, reopen: seen.has(current.imageId), dwellMs };
      seen.add(current.imageId);
      current = null;
      pending.push(ev);
      return ev;
    }

    function start(imageId) {
      if (current) finish();
      current = { imageId, acc: 0, since: now() };
    }

    function pause() {
      stop();
    }

    function resume() {
      if (current && current.since === null) current.since = now();
    }

    function takeBatch() {
      if (pending.length === 0) return null;
      const events = [];
      let size = '{"events":[]}'.length;
      for (const ev of pending) {
        const extra = JSON.stringify(ev).length + (events.length ? 1 : 0);
        if (events.length > 0 && (events.length >= insights.MAX_BATCH || size + extra > insights.MAX_BYTES)) break;
        events.push(ev);
        size += extra;
      }
      pending = pending.slice(events.length);
      const body = JSON.stringify({ events });
      return { events, body, bytes: body.length };
    }

    return {
      start, pause, resume, finish, takeBatch,
      active: () => (current ? current.imageId : ''),
      pendingCount: () => pending.length,
    };
  },

  presenceBody(viewer, imageId) {
    return JSON.stringify({ viewer: String(viewer || ''), imageId: String(imageId || '') });
  },

  // Mã ẩn danh của một tab để gộp nhiều nhịp "đang xem" của cùng khách; không phải
  // danh tính và không được lưu ở máy chủ quá thời hạn vài mươi giây.
  newViewerId(cryptoObj) {
    const bytes = new Uint8Array(16);
    if (cryptoObj && typeof cryptoObj.getRandomValues === 'function') cryptoObj.getRandomValues(bytes);
    else for (let i = 0; i < bytes.length; i++) bytes[i] = Math.floor(Math.random() * 256);
    let bin = '';
    for (const b of bytes) bin += String.fromCharCode(b);
    if (typeof btoa === 'function') return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
    return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  },
};
