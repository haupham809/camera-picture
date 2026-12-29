'use strict';
// Luật thuần của album trực tiếp và trình chiếu. Tách khỏi app.js để
// preview/live-test.ts chạy được đúng đoạn này trong Node.
const live = {
  // Nhịp hỏi khi mọi thứ ổn. Đủ nhanh để tiệc thấy ảnh mới, đủ thưa để không
  // thành tải cho máy chủ khi cả phòng cùng mở link.
  INTERVAL: 5000,
  MAX_BACKOFF: 60000,

  interval() {
    return this.INTERVAL;
  },

  // Lỗi mạng/5xx: giãn gấp đôi tới trần. Máy chủ trả Retry-After thì tôn trọng
  // ít nhất mốc đó, đừng thử sớm hơn lời nó đã nói.
  backoff(attempt, retryAfter) {
    const n = Math.max(0, Math.min(attempt - 1, 4));
    const wait = Math.min(this.MAX_BACKOFF, 4000 * Math.pow(2, n));
    return Math.max(wait, retryAfter > 0 ? retryAfter * 1000 : 0);
  },

  // Ảnh mới hỏi sau mốc luôn nằm sau danh sách đã có. Giữ nguyên đối tượng cũ để
  // lượt yêu thích, số nhận xét đang có không bị ghi đè.
  appendFresh(current, incoming) {
    const seen = new Set(current.map((p) => p.id));
    const photos = current.slice();
    const added = [];
    for (const p of incoming) {
      if (seen.has(p.id)) continue;
      seen.add(p.id);
      photos.push(p);
      added.push(p);
    }
    return { photos, added };
  },

  // Dựng lại danh sách từ toàn bộ ảnh server trả khi có thay đổi không nằm ở cuối
  // (ảnh cũ vừa lọt bộ lọc, hoặc ảnh bị loại/xoá). appendOnly nói rằng có thể chỉ
  // thêm vào cuối lưới mà không phải xáo lại các ô đang có.
  reconcile(current, fresh) {
    const byId = new Map(current.map((p) => [p.id, p]));
    const seen = new Set();
    const photos = [];
    const added = [];
    for (const p of fresh) {
      if (seen.has(p.id)) continue;
      seen.add(p.id);
      const old = byId.get(p.id);
      if (old) photos.push(old);
      else {
        photos.push(p);
        added.push(p);
      }
    }
    const removed = current.filter((p) => !seen.has(p.id)).map((p) => p.id);
    const appendOnly = removed.length === 0 && current.every((p, i) => photos[i] === p);
    return { photos, added, removed, appendOnly };
  },

  // Tổng số ảnh lệch với số ảnh đã thêm sau mốc nghĩa là có thay đổi khác (ảnh
  // cũ vừa lọt bộ lọc, hoặc ảnh vừa bị loại/xoá) nên phải đối chiếu lại cả danh sách.
  mismatch(beforeTotal, addedCount, afterTotal) {
    return afterTotal !== beforeTotal + addedCount;
  },

  // Trình chiếu chạy vòng: hết ảnh cuối quay lại ảnh đầu.
  presentNext(index, length) {
    if (length <= 0) return -1;
    return index < 0 || index >= length - 1 ? 0 : index + 1;
  },

  presentPrev(index, length) {
    if (length <= 0) return -1;
    return index <= 0 ? length - 1 : index - 1;
  },

  wantsPresent(search) {
    return new URLSearchParams(search).get('present') === '1';
  },

  freshLabel(count) {
    return galleryI18n.t('live.fresh', { p0: count });
  },
};
