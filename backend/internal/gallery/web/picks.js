'use strict';
// Câu chữ và luật của phần chốt ảnh. Tách khỏi app.js, không đụng tới trang, để
// preview/features-test.ts chạy được đúng đoạn này trong Node.
const picks = {
  // Thanh dưới cùng khi chưa chốt. limit 0 là không giới hạn.
  bar(count, limit) {
    if (count === 0) {
      return {
        ready: false, over: false,
        text: limit ? `Chạm trái tim để chọn, tối đa ${limit} ảnh` : 'Chạm trái tim để chọn ảnh',
      };
    }
    if (limit && count > limit) {
      return { ready: false, over: true, text: `Đã chọn ${count}/${limit} ảnh. Hãy bỏ bớt ${count - limit} ảnh.` };
    }
    return { ready: true, over: false, text: limit ? `Đã chọn ${count}/${limit} ảnh` : `Đã chọn ${count} ảnh` };
  },

  // Chọn thiếu vẫn chốt được, nhưng phải nói ra: khách có thể tưởng đã đủ.
  confirm(count, limit) {
    const missing = limit > count ? ` Bạn còn được chọn thêm ${limit - count} ảnh.` : '';
    return `Nhiếp ảnh gia sẽ nhận đúng ${count} ảnh bạn đã thích trên máy này.${missing}` +
      ' Chốt xong, mọi người mở link này đều không đổi được nữa.';
  },

  locked(sub, when) {
    const gone = sub.count - sub.shown;
    return `${sub.mine ? 'Bạn' : sub.name} đã chốt ${sub.count} ảnh lúc ${when}.` +
      (gone > 0 ? ` ${gone} ảnh trong đó không còn hiện trong album.` : '') +
      ' Muốn đổi, hãy nhờ nhiếp ảnh gia mở lại.';
  },
};
