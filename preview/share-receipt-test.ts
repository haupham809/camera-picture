/**
 * Kiểm thử biên nhận giao ảnh phía app: luật thuần của trang khách
 * (backend/internal/gallery/web/receipt.js), câu chữ vi/en, controller tải PDF /
 * mở lại biên nhận và lời gọi API — chạy trong Node, không cần React hay backend.
 *
 * Chạy:
 *   cd preview && npx tsx share-receipt-test.ts
 */

import { readFileSync } from 'node:fs';
import { ApiError } from '@app/api/client';
import { setLocale } from '@app/i18n';
import { createFeaturesApi } from '@app/features/api';
import { shareTraits } from '@app/features/share/status';
import {
  IDLE_SHARE_RECEIPT,
  receiptFileName,
  receiptHeadline,
  ShareReceiptController,
  type ReceiptActions,
} from '@app/state/shareReceipt';
import type { ShareSummary } from '@app/features/api';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

console.log('\nBiên nhận: câu chữ và tên file');
{
  setLocale('vi');
  eq('tóm tắt vi', receiptHeadline({ id: 'r', name: 'Lan', confirmedAt: '2026-12-29T00:00:00Z', count: 12 }, '29/12'), 'Lan đã xác nhận nhận 12 ảnh lúc 29/12.');
  eq('không tên khách dùng chữ Khách',
    receiptHeadline({ id: 'r', name: '', confirmedAt: '2026-12-29T00:00:00Z', count: 1 }, 'X'), 'Khách đã xác nhận nhận 1 ảnh lúc X.');
  check('trait danh sách link có biên nhận', shareTraits({ id: 's', receipt: true }).includes('Biên nhận giao ảnh'));
  check('không bật thì trait không có biên nhận', !shareTraits({ id: 's' }).includes('Biên nhận'));
  eq('tên file theo id hợp lệ', receiptFileName({ id: 'AbC-12345678' }), 'bien-nhan-AbC-1234.pdf');
  eq('tên file bỏ ký tự lạ', receiptFileName({ id: '../../x y z' }), 'bien-nhan-xyz.pdf');
  eq('id rỗng có tên dự phòng', receiptFileName({ id: '' }), 'bien-nhan-giao-anh.pdf');

  setLocale('en');
  eq('tóm tắt en', receiptHeadline({ id: 'r', name: 'Lan', confirmedAt: '2026-12-29T00:00:00Z', count: 12 }, 'Dec 29'), 'Lan confirmed receipt of 12 photos at Dec 29.');
  check('trait tiếng Anh', shareTraits({ id: 's', receipt: true }).includes('Photo delivery receipt'));
  setLocale('vi');
}

console.log('\nBiên nhận: controller tải PDF / mở lại');
{
  const calls: unknown[] = [];
  let gate: Promise<void> | null = null;
  let openGate: (() => void) | null = null;
  let fail: unknown = null;
  const actions: ReceiptActions = {
    downloadPdf: async s => {
      calls.push(['pdf', s.id]);
      if (gate) await gate;
      if (fail) throw fail;
    },
    reopen: async (shareId, receiptId) => {
      calls.push(['reopen', shareId, receiptId]);
      if (fail) throw fail;
    },
  };
  const share: ShareSummary = {
    id: 's1', receipt: true,
    receiptSummary: { id: 'r1', name: 'Lan', confirmedAt: '2026-12-29T00:00:00Z', count: 3 },
  };
  const ctrl = new ShareReceiptController(actions);
  eq('rảnh ban đầu', ctrl.getSnapshot(), IDLE_SHARE_RECEIPT);
  check('có nút tải PDF và mở lại khi đã có biên nhận', ctrl.canDownload(share) && ctrl.canReopen(share));
  check('link chưa xác nhận không có nút', !ctrl.canDownload({ id: 's1', receipt: true }) && !ctrl.canReopen({ id: 's1', receipt: true }));

  // Hai lượt bấm liền nhau chỉ gửi một lệnh.
  gate = new Promise<void>(r => { openGate = r; });
  const first = ctrl.download(share);
  eq('đang bận thì ghi id và việc', [ctrl.getSnapshot().busyId, ctrl.getSnapshot().busyKind], ['s1', 'download']);
  const second = ctrl.download(share);
  await Promise.resolve();
  openGate!();
  gate = null;
  openGate = null;
  await Promise.all([first, second]);
  eq('chỉ một lượt tải', calls.filter(x => Array.isArray(x) && x[0] === 'pdf').length, 1);
  eq('xong thì rảnh', ctrl.getSnapshot(), IDLE_SHARE_RECEIPT);

  await ctrl.reopen(share);
  eq('mở lại gửi đúng share và receipt', calls[calls.length - 1], ['reopen', 's1', 'r1']);

  fail = new ApiError('receipt_invalid', 'x', 409);
  await ctrl.download(share);
  check('lỗi biên nhận không nguyên vẹn có câu riêng',
    ctrl.getSnapshot().error?.id === 's1' && ctrl.getSnapshot().error.message.includes('không còn nguyên vẹn'),
    JSON.stringify(ctrl.getSnapshot().error));
  eq('lỗi xong không kẹt bận', ctrl.getSnapshot().busyId, null);

  const noActions = new ShareReceiptController(null);
  check('không có hành động thì ẩn cả hai nút', !noActions.canDownload(share) && !noActions.canReopen(share));
  await noActions.download(share);
  eq('không có hành động thì không lỗi', noActions.getSnapshot(), IDLE_SHARE_RECEIPT);
}

console.log('\nBiên nhận: trang khách (receipt.js + i18n.js)');
{
  const i18nSrc = readFileSync(new URL('../backend/internal/gallery/web/i18n.js', import.meta.url), 'utf8');
  const src = readFileSync(new URL('../backend/internal/gallery/web/receipt.js', import.meta.url), 'utf8');
  const { receiptRules, galleryI18n } = new Function(`${i18nSrc}; ${src}; return { receiptRules, galleryI18n };`)() as {
    receiptRules: {
      toBase64(v: unknown): string;
      validate(name: unknown, hasInk: unknown): { ok: boolean; errorKey: string };
      payload(name: unknown, note: unknown, url: unknown): { name: string; note: string; signaturePngBase64: string };
      confirmedText(c: { count: number }, when: string): string;
      codeText(code: string): string;
    };
    galleryI18n: { setLang(l: string): void };
  };
  galleryI18n.setLang('vi');
  eq('thiếu họ tên', receiptRules.validate('  ', true), { ok: false, errorKey: 'receiptNameRequired' });
  eq('chưa ký', receiptRules.validate('Lan', false), { ok: false, errorKey: 'receiptSignatureRequired' });
  eq('đủ dữ liệu', receiptRules.validate(' Lan ', true), { ok: true, errorKey: '' });
  eq('bóc tiền tố data URL', receiptRules.toBase64('data:image/png;base64,AAAA'), 'AAAA');
  eq('không phải PNG base64 thì rỗng', receiptRules.toBase64('data:image/jpeg;base64,AAAA'), '');
  eq('payload bỏ khoảng trắng tên, giữ ghi chú',
    receiptRules.payload('  Lan  ', 'đã nhận', 'data:image/png;base64,AAAA'),
    { name: 'Lan', note: 'đã nhận', signaturePngBase64: 'AAAA' });
  eq('câu xác nhận vi', receiptRules.confirmedText({ count: 5 }, '29/12'), 'Bạn đã xác nhận nhận 5 ảnh lúc 29/12.');
  eq('mã xác thực vi', receiptRules.codeText('ABCD-1234-EF56'), 'Mã xác thực: ABCD-1234-EF56');

  galleryI18n.setLang('en');
  eq('thiếu tên en', receiptRules.validate('', true).errorKey, 'receiptNameRequired');
  eq('câu xác nhận en', receiptRules.confirmedText({ count: 5 }, 'Dec 29'), 'You confirmed receipt of 5 photos at Dec 29.');
  eq('mã xác thực en', receiptRules.codeText('ABCD-1234-EF56'), 'Verification code: ABCD-1234-EF56');
  galleryI18n.setLang('vi');
}

console.log('\nBiên nhận: lời gọi API');
{
  const calls: [string, string, unknown][] = [];
  let reply: unknown = {};
  const api = createFeaturesApi((async (m: string, p: string, b?: unknown) => {
    calls.push([m, p, b]);
    return reply;
  }) as never);
  const last = () => calls[calls.length - 1];

  await api.createShare('s', { receipt: true });
  eq('bật biên nhận được gửi đi', last(), ['POST', '/v1/sessions/s/shares', { receipt: true }]);
  await api.createShare('s', { receipt: false });
  eq('tắt biên nhận vẫn gửi false (không bị bỏ rơi)', last()![2], { receipt: false });

  reply = { shares: [{ id: 'a', receipt: true, receiptSummary: { id: 'r', name: 'Lan', confirmedAt: '2026-12-29T00:00:00Z', count: 2 } }] };
  const list = await api.listShares('s');
  eq('danh sách link có trạng thái biên nhận', [list[0]!.receipt, list[0]!.receiptSummary?.name], [true, 'Lan']);

  reply = { receipts: [{ id: 'r', shareId: 's', name: 'Lan', confirmedAt: '2026-12-29T00:00:00Z', count: 1,
    signaturePngBase64: 'AA==', code: 'A-B-C', verified: true, photos: null }] };
  const receipts = await api.listReceipts('s1');
  eq('photos null thành mảng rỗng', [receipts.length, receipts[0]!.photos, last()!], [1, [], ['GET', '/v1/shares/s1/receipts', undefined]]);

  reply = undefined;
  await api.reopenReceipt('s1', 'r1');
  eq('mở lại biên nhận đúng đường dẫn', last(), ['POST', '/v1/shares/s1/receipts/r1/reopen', undefined]);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
