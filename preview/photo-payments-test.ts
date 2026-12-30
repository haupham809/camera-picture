/**
 * Kiểm thử đối soát chuyển khoản phía app (TN-20): từ điển vi/en, câu theo mã lý
 * do, controller thuần (không React) và lời gọi API của createFeaturesApi.
 *
 * Chạy:
 *   cd preview && npx tsx photo-payments-test.ts
 */

import { ApiError } from '@app/api/client';
import { setLocale, t } from '@app/i18n';
import { vi } from '@app/i18n/vi';
import { en } from '@app/i18n/en';
import { createFeaturesApi } from '@app/features/api';
import { auditLabel } from '@app/state/audit';
import { formatVnd } from '@app/state/photoOrders';
import {
  IDLE_PHOTO_PAYMENTS, importableCount, paymentFilterText, paymentMatchText, paymentOutcomeText,
  paymentRowText, paymentSourceText, paymentTimeText, PhotoPaymentsController,
} from '@app/state/photoPayments';
import type {
  PaymentAwaitingOrder, PaymentImportResult, PaymentImportRow, PaymentListFilter, PaymentTransaction,
} from '@app/features/api';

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

const sampleTx = (over: Partial<PaymentTransaction> = {}): PaymentTransaction => ({
  id: 'p1', source: 'csv', externalId: 'FT-001', amount: 105000, content: 'DH-AB12CD34',
  occurredAt: '2026-12-30T09:00:00Z', matchStatus: 'matched', orderId: 'o1', orderCode: 'DH-AB12CD34',
  matchMethod: 'auto', matchedAt: '2026-12-30T09:05:00Z', createdAt: '2026-12-30T09:05:00Z',
  ...over,
});

const sampleAwaiting = (over: Partial<PaymentAwaitingOrder> = {}): PaymentAwaitingOrder => ({
  id: 'o2', code: 'DH-ZZZZ9999', shareId: 's1', total: 50000, status: 'pending', paid: false,
  customerName: 'Cô dâu Lan', createdAt: '2026-12-30T08:00:00Z',
  ...over,
});

const previewResult = (over: Partial<PaymentImportResult> = {}): PaymentImportResult => ({
  dryRun: true, applied: false,
  rows: [
    { line: 2, status: 'matched', externalId: 'FT-1', amount: 105000, orderCode: 'DH-AB12CD34', orderTotal: 105000, wouldImport: true },
    { line: 3, status: 'underpaid', reason: 'amount_short', externalId: 'FT-2', amount: 50000, orderCode: 'DH-ZZZZ9999', orderTotal: 80000, wouldImport: true },
    { line: 4, status: 'duplicate', reason: 'already_imported', externalId: 'FT-3', wouldImport: false },
    { line: 5, status: 'invalid', reason: 'bad_amount', message: 'lỗi máy chủ không hiện' },
  ],
  total: 4, matched: 1, underpaid: 1, ambiguous: 0, notFound: 0, duplicate: 1, invalid: 1,
  imported: 0, skipped: 1,
  ...over,
});

console.log('\nĐối soát chuyển khoản: từ điển vi/en');
{
  const keys = Object.keys(vi).filter(k => k.startsWith('payment_'));
  check('có đủ khoá payment_', keys.length >= 60, String(keys.length));
  check('en có đủ khoá payment_ không rỗng',
    keys.every(k => k in en && String((en as Record<string, string>)[k]).trim() !== ''));
  setLocale('vi');
  eq('nhãn mục vi', t('payment_section'), 'Đối soát chuyển khoản');
  eq('trạng thái vi', paymentOutcomeText('matched'), 'Khớp đơn');
  eq('nguồn vi', paymentSourceText('webhook'), 'Webhook');
  eq('bộ lọc vi', paymentFilterText('unmatched'), 'Chưa khớp');
  eq('khớp đơn vi', paymentMatchText('duplicate'), 'Nghi trùng');
  setLocale('en');
  eq('nhãn mục en', t('payment_section'), 'Bank transfer reconciliation');
  eq('trạng thái en', paymentOutcomeText('underpaid'), 'Underpaid');
  check('câu tiếng Anh không có dấu Việt',
    !/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđ]/i.test(t('payment_intro')));
  eq('nhãn nhật ký en', auditLabel('payment.import'), 'Bank transfer reconciliation: imported statement');
  setLocale('vi');
  eq('nhãn nhật ký vi', auditLabel('payment.match'), 'Đối soát chuyển khoản: gắn giao dịch vào đơn');
}

console.log('\nĐối soát chuyển khoản: câu theo mã lý do (không dùng message máy chủ)');
{
  const row = (over: Partial<PaymentImportRow>): PaymentImportRow => ({ line: 2, status: 'underpaid', ...over });
  setLocale('vi');
  check('lệch thiếu', paymentRowText(row({ reason: 'amount_short' })).includes('ít hơn'));
  check('trùng đã nhập', paymentRowText(row({ status: 'duplicate', reason: 'already_imported' })).includes('trước đó'));
  check('nhiều mã', paymentRowText(row({ status: 'ambiguous', reason: 'multiple_codes' })).includes('nhiều mã'));
  check('đơn đã trả', paymentRowText(row({ status: 'not_found', reason: 'order_already_paid' })).includes('đã được ghi nhận'));
  eq('dòng lỗi có lý do', paymentRowText(row({ status: 'invalid', reason: 'bad_amount', message: 'KHÔNG HIỆN' })),
    'Số tiền không hợp lệ (phải là số nguyên VND dương).');
  eq('lý do lạ rơi về trạng thái', paymentRowText(row({ status: 'not_found', reason: 'la_xyz' })), 'Không tìm thấy đơn');
  setLocale('en');
  eq('lý do en', paymentRowText(row({ status: 'invalid', reason: 'missing_date' })), 'Missing transaction date.');
  check('en không lộ message máy chủ', !paymentRowText(row({ status: 'invalid', reason: 'bad_amount', message: 'lỗi tiếng Việt' })).includes('lỗi'));
  setLocale('vi');
}

console.log('\nĐối soát chuyển khoản: hàm thuần');
{
  const res = previewResult();
  eq('số dòng sẽ ghi mới', importableCount(res), 2);
  eq('không có xem trước', importableCount(null), 0);
  eq('giờ giao dịch hợp lệ', paymentTimeText('2026-12-30T09:00:00Z').length > 0, true);
  eq('giờ giao dịch rác giữ nguyên', paymentTimeText('khong-phai-gio'), 'khong-phai-gio');
  eq('định dạng tiền', formatVnd(105000), '105.000');
}

console.log('\nĐối soát chuyển khoản: controller thuần');
async function controllerTest() {
  const calls: unknown[] = [];
  let failImport: unknown = null;
  let failMatch: unknown = null;
  let transactions: PaymentTransaction[] = [sampleTx()];
  let awaiting: PaymentAwaitingOrder[] = [sampleAwaiting()];
  let gate: Promise<void> | null = null;
  let openGate: (() => void) | null = null;
  const ctrl = new PhotoPaymentsController({
    list: async (filter: PaymentListFilter) => {
      calls.push(['list', filter]);
      if (gate) await gate;
      return transactions.filter(x => filter === 'all' || x.matchStatus === filter);
    },
    importCsv: async (csv: string, apply: boolean) => {
      calls.push(['import', csv, apply]);
      if (failImport) throw failImport;
      return apply
        ? previewResult({ dryRun: false, applied: true, imported: 2, skipped: 1 })
        : previewResult();
    },
    match: async (paymentId: string, orderId: string) => {
      calls.push(['match', paymentId, orderId]);
      if (failMatch) throw failMatch;
      transactions = [sampleTx({ id: paymentId, externalId: 'FT-2' })];
      awaiting = [];
      return {};
    },
    awaitingOrders: async () => {
      calls.push(['awaiting']);
      return awaiting;
    },
  });
  eq('trạng thái rỗng ban đầu', ctrl.getSnapshot(), IDLE_PHOTO_PAYMENTS);
  await ctrl.reload();
  eq('tải danh sách', [ctrl.getSnapshot().loaded, ctrl.getSnapshot().transactions.length], [true, 1]);
  await ctrl.setFilter('unmatched');
  eq('đổi bộ lọc gọi list đúng bộ lọc', calls[calls.length - 1], ['list', 'unmatched']);
  eq('bộ lọc lưu trong state', ctrl.getSnapshot().filter, 'unmatched');

  // Xem trước cần có CSV.
  await ctrl.preview();
  check('thiếu CSV báo lỗi', (ctrl.getSnapshot().error ?? '').includes('CSV'), JSON.stringify(ctrl.getSnapshot().error));
  ctrl.setCsv('a,b\n1,2');
  eq('sửa CSV xoá lỗi và xem trước', [ctrl.getSnapshot().error, ctrl.getSnapshot().preview], [null, null]);

  // Chưa xem trước thì không áp dụng.
  await ctrl.apply();
  check('áp dụng khi chưa xem trước bị chặn', (ctrl.getSnapshot().error ?? '').length > 0 &&
    calls.filter(c => Array.isArray(c) && c[0] === 'import' && c[2] === true).length === 0);

  await ctrl.preview();
  eq('xem trước gọi apply=false', calls[calls.length - 1], ['import', 'a,b\n1,2', false]);
  eq('xem trước lưu kết quả', [ctrl.getSnapshot().preview?.matched, ctrl.getSnapshot().preview?.dryRun], [1, true]);
  await ctrl.apply();
  eq('áp dụng gọi apply=true', calls[calls.length - 1], ['list', 'unmatched']);
  const lastImport = calls.map(x => Array.isArray(x) ? x : null).filter(Boolean).filter(c => c![0] === 'import' && c![2] === true);
  eq('đã gửi áp dụng đúng một lần', lastImport.length, 1);
  eq('sau áp dụng: xoá nháp, lưu kết quả, tải lại',
    [ctrl.getSnapshot().csv, ctrl.getSnapshot().preview, ctrl.getSnapshot().lastApplied?.imported, ctrl.getSnapshot().lastApplied?.skipped],
    ['', null, 2, 1]);

  // Xem trước lỗi invalid_input: hiện câu dịch, không lộ message máy chủ.
  failImport = new ApiError('invalid_input', 'tiêu đề thiếu cột ngày', 400);
  ctrl.setCsv('sai');
  await ctrl.preview();
  eq('lỗi nhập hiện câu dịch', ctrl.getSnapshot().error, t('payment_error_invalid'));
  failImport = null;

  // Gắn thủ công: bận khoá theo giao dịch, lỗi payment_state có câu riêng.
  await ctrl.loadAwaitingOrders();
  eq('tải đơn chờ', [ctrl.getSnapshot().awaitingLoaded, ctrl.getSnapshot().awaitingOrders.length], [true, 1]);
  gate = new Promise<void>(r => { openGate = r; });
  const first = ctrl.matchPayment('p1', 'o2');
  eq('đang bận gắn khoá theo giao dịch', ctrl.getSnapshot().busyPaymentId, 'p1');
  const second = ctrl.matchPayment('p1', 'o2');
  await Promise.resolve();
  openGate!();
  gate = null;
  openGate = null;
  const [ok1, ok2] = await Promise.all([first, second]);
  eq('bấm đúp chỉ gửi một lệnh gắn', [ok1, ok2, calls.filter(c => Array.isArray(c) && c[0] === 'match').length], [true, false, 1]);
  eq('gắn xong tải lại danh sách và đơn chờ', [ctrl.getSnapshot().busyPaymentId, ctrl.getSnapshot().matchError], [null, null]);

  failMatch = new ApiError('payment_state', 'x', 409);
  const ok3 = await ctrl.matchPayment('p1', 'o2');
  eq('lỗi payment_state có câu dịch', [ok3, ctrl.getSnapshot().matchError?.paymentId, ctrl.getSnapshot().matchError?.message],
    [false, 'p1', t('payment_error_state')]);
  failMatch = null;

  const noActions = new PhotoPaymentsController(null);
  await noActions.reload();
  await noActions.preview();
  await noActions.apply();
  eq('không có hành động thì đứng yên', noActions.getSnapshot(), IDLE_PHOTO_PAYMENTS);

  ctrl.reset();
  eq('reset về rỗng', ctrl.getSnapshot(), IDLE_PHOTO_PAYMENTS);

  // Khoá bận khi không có dòng nào sẽ ghi: không gọi áp dụng.
  const zero = new PhotoPaymentsController({
    list: async () => [],
    importCsv: async (_csv, apply) => {
      calls.push(['zero-import', apply]);
      return previewResult({ rows: [{ line: 2, status: 'duplicate', reason: 'already_imported' }], total: 1, duplicate: 1, skipped: 1, matched: 0, underpaid: 0, invalid: 0 });
    },
    match: async () => ({}),
    awaitingOrders: async () => [],
  });
  zero.setCsv('trung');
  await zero.preview();
  await zero.apply();
  eq('không có gì để ghi thì không gọi apply', calls.filter(c => Array.isArray(c) && c[0] === 'zero-import' && c[1] === true).length, 0);
}

console.log('\nĐối soát chuyển khoản: lời gọi API');
async function apiTest() {
  const calls: [string, string, unknown][] = [];
  let reply: unknown = {};
  const api = createFeaturesApi((async (m: string, p: string, b?: unknown) => {
    calls.push([m, p, b]);
    return reply;
  }) as never);
  const last = () => calls[calls.length - 1];

  reply = { payments: [sampleTx()] };
  const list = await api.listPhotoPayments('unmatched');
  eq('lọc giao dịch theo trạng thái', [list.length, list[0]?.externalId, last()],
    [1, 'FT-001', ['GET', '/v1/me/photo-payments?status=unmatched', undefined]]);
  reply = { payments: null };
  await api.listPhotoPayments('all');
  eq('tất cả không thêm query', last()[1], '/v1/me/photo-payments');

  reply = previewResult();
  await api.importPhotoPayments('csv', false);
  eq('import xem trước', last(), ['POST', '/v1/me/photo-payments/import', { csv: 'csv', apply: false }]);
  reply = null;
  const empty = await api.importPhotoPayments('csv', true);
  eq('import trả null thành rỗng', [empty.rows, empty.total, empty.imported, empty.dryRun, empty.applied], [[], 0, 0, false, true]);

  reply = { payment: sampleTx(), order: { id: 'o2' } };
  await api.matchPhotoPayment('p/1', 'o2');
  eq('gắn thủ công', last(), ['POST', '/v1/me/photo-payments/p%2F1/match', { orderId: 'o2' }]);

  reply = { orders: [sampleAwaiting()] };
  const awaiting = await api.listPhotoPaymentOrders();
  eq('đơn chờ thanh toán', [awaiting.length, awaiting[0]?.code, last()],
    [1, 'DH-ZZZZ9999', ['GET', '/v1/me/photo-payments/orders', undefined]]);
}

(async () => {
  await controllerTest();
  await apiTest();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed === 0 ? 0 : 1);
})();
