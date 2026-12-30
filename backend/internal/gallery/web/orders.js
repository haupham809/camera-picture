'use strict';
// Luật thuần của mục đặt ảnh in / bản số trên trang khách. Tách khỏi app.js để
// test được trong Node; giá và tạm tính CHỈ đến từ máy chủ qua /orders/quote.
const orderRules = {
  MAX_QTY: 50,

  formatVnd(n) {
    const v = Math.max(0, Math.trunc(Number(n) || 0));
    return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
  },

  // Lựa chọn trong hộp chọn cỡ: từng cỡ in của studio + bản số nếu có giá.
  options(config) {
    const out = [];
    for (const s of (config && config.sizes) || []) {
      out.push({ value: 'print:' + s.key, kind: 'print', sizeKey: s.key, label: String(s.label || ''), price: s.price });
    }
    if (config && Number(config.digitalPrice) > 0) {
      out.push({ value: 'digital', kind: 'digital', sizeKey: '', label: '', price: config.digitalPrice });
    }
    return out;
  },

  optionLabel(opt, digitalLabel) {
    const name = opt.kind === 'digital' ? digitalLabel : opt.label;
    return `${name} · ${this.formatVnd(opt.price)} đ`;
  },

  cartKey(item) {
    return `${item.kind}|${item.imageId}|${item.sizeKey || ''}`;
  },

  addItem(cart, item) {
    const key = this.cartKey(item);
    const qty = Math.max(1, Math.min(this.MAX_QTY, Math.trunc(Number(item.quantity) || 1)));
    const next = cart.map(x => ({ ...x }));
    const found = next.find(x => this.cartKey(x) === key);
    if (found) {
      // Bản số mỗi ảnh chỉ mua một bản; bản in thì cộng dồn tới trần.
      if (found.kind !== 'digital') found.quantity = Math.min(this.MAX_QTY, found.quantity + qty);
      return next;
    }
    next.push({
      imageId: item.imageId,
      kind: item.kind,
      sizeKey: item.kind === 'digital' ? '' : String(item.sizeKey || ''),
      quantity: item.kind === 'digital' ? 1 : qty,
    });
    return next;
  },

  removeItem(cart, index) {
    return cart.filter((_, i) => i !== index);
  },

  quoteItems(cart) {
    return (cart || []).map(x => ({
      imageId: x.imageId, kind: x.kind, sizeKey: x.kind === 'digital' ? '' : (x.sizeKey || ''), quantity: x.quantity,
    }));
  },

  // Cùng luật với cleanCustomer phía Go; server vẫn là nơi phán quyết cuối.
  validateCustomer(c) {
    const name = String((c && c.name) || '').trim();
    if (!name) return { ok: false, errorKey: 'orderNameRequired' };
    const phone = String((c && c.phone) || '').replace(/[\s.\-()]/g, '');
    const email = String((c && c.email) || '').trim();
    if (phone && !/^\+?[0-9]{9,15}$/.test(phone)) return { ok: false, errorKey: 'orderPhoneInvalid' };
    if (email && !/^[^\s@<>()",;:]+@[^\s@<>()",;:]+\.[A-Za-z]{2,}$/.test(email)) return { ok: false, errorKey: 'orderEmailInvalid' };
    if (!phone && !email) return { ok: false, errorKey: 'orderContactRequired' };
    return { ok: true, errorKey: '' };
  },

  newKey(cryptoObj) {
    const b = new Uint8Array(16);
    if (cryptoObj && cryptoObj.getRandomValues) cryptoObj.getRandomValues(b);
    else for (let i = 0; i < b.length; i++) b[i] = Math.floor(Math.random() * 256);
    return Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
  },

  payload(cart, customer, key) {
    const c = customer || {};
    return {
      idempotencyKey: key,
      customer: {
        name: String(c.name || '').trim(),
        phone: String(c.phone || '').trim(),
        email: String(c.email || '').trim(),
        note: String(c.note || ''),
      },
      items: this.quoteItems(cart),
    };
  },

  // Vẽ ma trận QR do máy chủ trả (module vuông canvas), có vùng yên 4 module.
  drawQr(ctx, qr, quiet) {
    const q = quiet === undefined ? 4 : quiet;
    if (!qr || !Array.isArray(qr.rows) || !qr.size) return false;
    const canvas = ctx.canvas;
    const n = qr.size + q * 2;
    const cell = canvas.width / n;
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    ctx.fillStyle = '#000000';
    for (let r = 0; r < qr.rows.length; r++) {
      const row = String(qr.rows[r] || '');
      for (let c = 0; c < row.length; c++) {
        if (row.charAt(c) === '1') {
          const x = Math.floor((c + q) * cell);
          const y = Math.floor((r + q) * cell);
          ctx.fillRect(x, y, Math.max(1, Math.ceil((c + q + 1) * cell) - x), Math.max(1, Math.ceil((r + q + 1) * cell) - y));
        }
      }
    }
    return true;
  },

  // Các dòng cần hiển thị để khách chuyển khoản: nhãn là khoá i18n, giá trị là chữ.
  paymentLines(payment) {
    if (!payment) return [];
    const out = [];
    if (payment.bankBin) out.push({ key: 'orderBank', value: String(payment.bankBin) });
    if (payment.bankAccount) out.push({ key: 'orderAccount', value: String(payment.bankAccount) });
    if (payment.bankAccountName) out.push({ key: 'orderAccountName', value: String(payment.bankAccountName) });
    out.push({ key: 'orderAmount', value: `${this.formatVnd(payment.amount)} đ` });
    if (payment.content) out.push({ key: 'orderContent', value: String(payment.content) });
    return out;
  },

  statusKey(status) {
    switch (status) {
      case 'pending': return 'orderStatusPending';
      case 'confirmed': return 'orderStatusConfirmed';
      case 'preparing': return 'orderStatusPreparing';
      case 'delivered': return 'orderStatusDelivered';
      case 'cancelled': return 'orderStatusCancelled';
    }
    return 'orderStatusPending';
  },
};
