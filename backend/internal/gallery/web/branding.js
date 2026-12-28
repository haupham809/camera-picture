'use strict';
// Luật thuần của thương hiệu trên trang khách. Tách khỏi app.js để
// preview/album-branding-test.ts chạy được đúng đoạn này trong Node.
const branding = {
  HEX: /^#[0-9a-f]{6}$/i,

  // Chỉ chấp nhận đúng mã hex 6 chữ số. Chuỗi này được đặt vào biến CSS bằng
  // CSSOM; không bao giờ được chứa dấu chấm phẩy, ngoặc hay chữ khác.
  hex(value) {
    if (typeof value !== 'string') return '';
    const s = value.trim();
    return this.HEX.test(s) ? s.toLowerCase() : '';
  },

  // Trả dữ liệu đã lọc kiểu để app.js gán bằng textContent và setProperty.
  parse(raw) {
    const b = raw && typeof raw === 'object' ? raw : {};
    const text = (v) => (typeof v === 'string' ? v : '');
    return {
      studioName: text(b.studioName),
      greeting: text(b.greeting),
      accent: this.hex(b.accent),
      accentInk: this.hex(b.accentInk),
      hasLogo: b.hasLogo === true,
      hasCover: b.hasCover === true,
    };
  },
};
