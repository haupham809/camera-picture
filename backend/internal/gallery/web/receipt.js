'use strict';
// Luật thuần của mục xác nhận biên nhận giao ảnh, tách khỏi app.js để test được
// trong Node và giữ câu chữ ở cùng một chỗ với i18n.js.
const receiptRules = {
  toBase64(dataUrl) {
    const s = String(dataUrl || '');
    const prefix = 'data:image/png;base64,';
    return s.startsWith(prefix) ? s.slice(prefix.length) : '';
  },
  validate(name, hasInk) {
    if (!String(name || '').trim()) return { ok: false, errorKey: 'receiptNameRequired' };
    if (!hasInk) return { ok: false, errorKey: 'receiptSignatureRequired' };
    return { ok: true, errorKey: '' };
  },
  payload(name, note, dataUrl) {
    return {
      name: String(name || '').trim(),
      note: String(note || ''),
      signaturePngBase64: this.toBase64(dataUrl),
    };
  },
  confirmedText(confirmed, when) {
    return galleryI18n.t('receiptConfirmed', { p0: confirmed.count, p1: when });
  },
  codeText(code) {
    return galleryI18n.t('receiptCode', { p0: code });
  },
};
