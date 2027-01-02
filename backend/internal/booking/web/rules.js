'use strict';
// Luật thuần của trang đặt lịch, tách khỏi DOM để test được trong Node.
// Nội dung do khách hoặc studio nhập chỉ được đưa vào trang bằng textContent
// (CSP bật Trusted Types nên gán chuỗi HTML thô sẽ ném lỗi ngay).
const bookingRules = {
  formatVnd(n) {
    const v = Math.max(0, Math.trunc(Number(n) || 0));
    return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
  },

  newKey(cryptoObj) {
    const b = new Uint8Array(16);
    if (cryptoObj && cryptoObj.getRandomValues) cryptoObj.getRandomValues(b);
    else for (let i = 0; i < b.length; i++) b[i] = Math.floor(Math.random() * 256);
    return Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
  },

  today(now) {
    return new Date(now.getTime()).toISOString().slice(0, 10);
  },

  // Cùng luật với cleanGuestCustomer + parseDesired phía Go; máy chủ vẫn phán quyết cuối.
  // slotsMode: khách phải chọn một khung giờ thay vì tự nhập ngày giờ.
  validateForm(f, slotsMode) {
    const v = f || {};
    if (!v.packageId) return { ok: false, errorKey: 'packageRequired' };
    const name = String(v.name || '').trim();
    if (!name) return { ok: false, errorKey: 'nameRequired' };
    const phone = String(v.phone || '').replace(/[\s.\-()]/g, '');
    if (!phone) return { ok: false, errorKey: 'phoneRequired' };
    if (!/^\+?[0-9]{7,15}$/.test(phone)) return { ok: false, errorKey: 'phoneInvalid' };
    const email = String(v.email || '').trim();
    if (email && !/^[^\s@<>()",;:]+@[^\s@<>()",;:]+\.[A-Za-z]{2,}$/.test(email)) {
      return { ok: false, errorKey: 'emailInvalid' };
    }
    if (slotsMode) {
      const slot = String(v.slotStart || '').trim();
      if (!slot) return { ok: false, errorKey: 'slotRequired' };
      if (Number.isNaN(Date.parse(slot))) return { ok: false, errorKey: 'slotInvalid' };
      return { ok: true, errorKey: '' };
    }
    const date = String(v.date || '').trim();
    if (!date) return { ok: false, errorKey: 'dateRequired' };
    if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) return { ok: false, errorKey: 'dateInvalid' };
    const time = String(v.time || '').trim();
    if (time && !/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(time)) return { ok: false, errorKey: 'timeInvalid' };
    return { ok: true, errorKey: '' };
  },

  payload(f, key) {
    const c = f || {};
    const out = {
      idempotencyKey: key,
      packageId: String(c.packageId || ''),
      customer: {
        name: String(c.name || '').trim(),
        phone: String(c.phone || '').trim(),
        email: String(c.email || '').trim(),
        note: String(c.note || '').trim(),
      },
      desiredDate: String(c.date || '').trim(),
      desiredTime: String(c.time || '').trim(),
    };
    const slot = String(c.slotStart || '').trim();
    if (slot) out.slotStart = slot;
    return out;
  },

  // Gom khung giờ theo ngày địa phương của studio để vẽ nhóm chọn.
  groupSlots(slots) {
    const out = [];
    let cur = null;
    for (const slot of Array.isArray(slots) ? slots : []) {
      const date = String(slot.date || '');
      if (!cur || cur.date !== date) {
        cur = { date, weekday: Number(slot.weekday) || 0, items: [] };
        out.push(cur);
      }
      cur.items.push(slot);
    }
    return out;
  },

  // Các dòng cần hiển thị để khách chuyển cọc: nhãn là khoá i18n, giá trị là chữ.
  paymentLines(payment) {
    if (!payment) return [];
    const out = [];
    if (payment.bankBin) out.push({ key: 'bank', value: String(payment.bankBin) });
    if (payment.bankAccount) out.push({ key: 'account', value: String(payment.bankAccount) });
    if (payment.bankAccountName) out.push({ key: 'accountName', value: String(payment.bankAccountName) });
    if (payment.amount) out.push({ key: 'amount', value: `${this.formatVnd(payment.amount)} đ` });
    if (payment.content) out.push({ key: 'content', value: String(payment.content) });
    return out;
  },

  statusKey(status) {
    switch (status) {
      case 'confirmed': return 'statusConfirmed';
      case 'cancelled': return 'statusCancelled';
      case 'completed': return 'statusCompleted';
      case 'pending': return 'statusPending';
    }
    return 'statusPending';
  },

  normalizeCode(v) {
    return String(v || '').trim().toUpperCase();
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
};

