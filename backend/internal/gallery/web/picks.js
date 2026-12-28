'use strict';
// Câu chữ và luật của phần chốt ảnh. Tách khỏi app.js, không đụng tới trang, để
// preview/features-test.ts chạy được đúng đoạn này trong Node.
const picks = {
  // Thanh dưới cùng khi chưa chốt. limit 0 là không giới hạn.
  bar(count, limit) {
    if (count === 0) {
      return {
        ready: false, over: false,
        text: limit ? galleryI18n.t('picks.barEmptyLimit', { p0: limit }) : galleryI18n.t('picks.barEmpty'),
      };
    }
    if (limit && count > limit) {
      return {
        ready: false, over: true,
        text: galleryI18n.t('picks.barOver', { p0: count, p1: limit, p2: count - limit }),
      };
    }
    return {
      ready: true, over: false,
      text: limit
        ? galleryI18n.t('picks.barChosenLimit', { p0: count, p1: limit })
        : galleryI18n.t('picks.barChosen', { p0: count }),
    };
  },

  // Chọn thiếu vẫn chốt được, nhưng phải nói ra: khách có thể tưởng đã đủ.
  confirm(count, limit) {
    const missing = limit > count
      ? galleryI18n.t('picks.confirmMissing', { p0: limit - count })
      : '';
    return galleryI18n.t('picks.confirm', { p0: count, p1: missing });
  },

  locked(sub, when) {
    const gone = sub.count - sub.shown;
    const head = sub.mine
      ? galleryI18n.t('picks.lockedMine', { p0: sub.count, p1: when })
      : galleryI18n.t('picks.lockedOther', { p0: sub.name, p1: sub.count, p2: when });
    return head +
      (gone > 0 ? galleryI18n.t('picks.lockedGone', { p0: gone }) : '') +
      galleryI18n.t('picks.lockedReopen');
  },
};
