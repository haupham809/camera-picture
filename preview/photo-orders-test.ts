/**
 * Kiểm thử bán ảnh & đặt in phía app: luật cấu hình bán hàng (khớp Go), trạng thái
 * đơn, controller thuần (không React), lời gọi API và luật trang khách (orders.js).
 *
 * Chạy:
 *   cd preview && npx tsx photo-orders-test.ts
 */

import { readFileSync } from 'node:fs';
import { ApiError } from '@app/api/client';
import { setLocale, t } from '@app/i18n';
import { vi } from '@app/i18n/vi';
import { en } from '@app/i18n/en';
import { createFeaturesApi } from '@app/features/api';
import { shareTraits } from '@app/features/share/status';
import {
  canTransitionOrder, EMPTY_ORDER_SETTINGS, formatVnd, hasPrintItems, IDLE_PHOTO_ORDERS,
  IDLE_PHOTO_ORDER_SETTINGS, labZipFileName, nextOrderStatuses, orderActionKey, orderCustomerLine,
  orderItemText, orderSettingsProblem, orderSheetFileName, orderStatusKey, PhotoOrdersController,
  PhotoOrderSettingsStore,
} from '@app/state/photoOrders';
import type { PhotoOrder, PhotoOrderSettingsInput } from '@app/features/api';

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

const validSettings = (): PhotoOrderSettingsInput => ({
  enabled: true,
  sizes: [{ key: '10x15', label: '10×15 cm', widthMm: 100, heightMm: 150, price: 15000 }],
  digitalPrice: 50000,
  bankBin: '970436',
  bankAccount: '0123456789',
  bankAccountName: 'NGUYEN VAN AN',
  message: 'Ghi mã đơn',
});

const sampleOrder = (over: Partial<PhotoOrder> = {}): PhotoOrder => ({
  id: 'o1', code: 'DH-AB12CD34', shareId: 's1', sessionId: 'se1', status: 'pending', paid: false,
  total: 80000, currency: 'VND',
  customer: { name: 'Cô dâu Lan', phone: '0900000001', email: 'lan@example.test', note: 'Giao trước lễ' },
  items: [
    { imageId: 'i1', filename: 'DSC_0001.NEF', kind: 'print', sizeKey: '10x15', sizeLabel: '10×15 cm', widthMm: 100, heightMm: 150, quantity: 2, unitPrice: 15000, lineTotal: 30000 },
    { imageId: 'i2', filename: 'DSC_0002.NEF', kind: 'digital', quantity: 1, unitPrice: 50000, lineTotal: 50000 },
  ],
  history: [{ status: 'pending', at: '2026-12-30T08:00:00Z' }],
  createdAt: '2026-12-30T08:00:00Z', updatedAt: '2026-12-30T08:00:00Z',
  ...over,
});

console.log('\nĐặt ảnh: từ điển vi/en');
{
  const keys = Object.keys(vi).filter(k => k.startsWith('order_') || k.startsWith('sales_') || k.startsWith('photo_orders_') || k.startsWith('could_not_download_'));
  check('có khoá đặt ảnh trong vi', keys.length >= 50, String(keys.length));
  for (const k of keys) {
    if (!(k in en) || !String((en as Record<string, string>)[k]).trim()) {
      check(`en có khoá ${k}`, false);
    }
  }
  check('đủ khoá tiếng Anh cho mọi khoá đặt ảnh', keys.every(k => k in en && String((en as Record<string, string>)[k]).trim() !== ''));
  setLocale('vi');
  eq('nhãn trạng thái vi', t('order_status_pending'), 'Chờ xác nhận');
  setLocale('en');
  eq('nhãn trạng thái en', t('order_status_delivered'), 'Delivered');
  setLocale('vi');
  check('trait link có đặt ảnh', shareTraits({ id: 's', orders: true }).includes('Nhận đặt ảnh'));
  check('không bật thì không có trait', !shareTraits({ id: 's' }).includes('Nhận đặt'));
  setLocale('en');
  check('trait tiếng Anh', shareTraits({ id: 's', orders: true }).includes('Photo orders'));
  setLocale('vi');
}

console.log('\nĐặt ảnh: trạng thái và định dạng');
{
  eq('pending đi tiếp', nextOrderStatuses('pending'), ['confirmed', 'cancelled']);
  eq('confirmed đi tiếp', nextOrderStatuses('confirmed'), ['preparing', 'delivered', 'cancelled']);
  eq('preparing đi tiếp', nextOrderStatuses('preparing'), ['delivered', 'cancelled']);
  eq('delivered dừng', nextOrderStatuses('delivered'), []);
  eq('cancelled dừng', nextOrderStatuses('cancelled'), []);
  check('nhảy cóc bị chặn', !canTransitionOrder('pending', 'delivered') && !canTransitionOrder('cancelled', 'pending'));
  eq('khoá nhãn trạng thái', [orderStatusKey('pending'), orderStatusKey('cancelled')], ['order_status_pending', 'order_status_cancelled']);
  eq('khoá hành động', [orderActionKey('confirmed'), orderActionKey('cancelled')], ['order_action_confirm', 'order_action_cancel']);
  eq('định dạng VND', formatVnd(80000), '80.000');
  eq('định dạng VND lớn', formatVnd(1234567890), '1.234.567.890');
  eq('định dạng số âm/rác', [formatVnd(-5), formatVnd(Number.NaN)], ['0', '0']);
  eq('tên file gói lab', labZipFileName({ code: 'DH-AB12CD34' }), 'goi-lab-DH-AB12CD34.zip');
  eq('tên file phiếu', orderSheetFileName({ code: 'DH-AB12CD34' }, 'pdf'), 'phieu-don-DH-AB12CD34.pdf');
  eq('tên file bỏ ký tự lạ', labZipFileName({ code: '../x y' }), 'goi-lab-xy.zip');
  check('đơn có ảnh in', hasPrintItems(sampleOrder()));
  check('đơn chỉ bản số không có ảnh in', !hasPrintItems(sampleOrder({ items: [sampleOrder().items[1]!] })));
  eq('dòng khách', orderCustomerLine(sampleOrder()), 'Cô dâu Lan · 0900000001 · lan@example.test');
  setLocale('vi');
  eq('mô tả dòng in', orderItemText(sampleOrder().items[0]!), 'DSC_0001.NEF · 10×15 cm');
  eq('mô tả dòng số', orderItemText(sampleOrder().items[1]!), 'DSC_0002.NEF · Bản số');
}

console.log('\nĐặt ảnh: kiểm cấu hình bán hàng (khớp Go)');
{
  eq('cấu hình hợp lệ', orderSettingsProblem(validSettings()), null);
  eq('tắt hết trống hợp lệ', orderSettingsProblem({ ...EMPTY_ORDER_SETTINGS }), null);
  const bad = (name: string, mut: (s: PhotoOrderSettingsInput) => void) => {
    const s = validSettings();
    mut(s);
    const p = orderSettingsProblem(s);
    check(`từ chối: ${name}`, typeof p === 'string' && p.length > 0, String(p));
  };
  bad('bật mà không có bảng giá', s => { s.sizes = []; s.digitalPrice = 0; });
  bad('bật mà thiếu ngân hàng', s => { s.bankBin = ''; });
  bad('giá 0', s => { s.sizes[0]!.price = 0; });
  bad('giá quá lớn', s => { s.sizes[0]!.price = 100_000_001; });
  bad('giá không nguyên', s => { s.sizes[0]!.price = 1.5; });
  bad('kích thước nhỏ', s => { s.sizes[0]!.widthMm = 10; });
  bad('mã cỡ sai', s => { s.sizes[0]!.key = '10x15 cm'; });
  bad('mã cỡ trùng', s => { s.sizes.push({ ...s.sizes[0]! }); });
  bad('thiếu tên cỡ', s => { s.sizes[0]!.label = '  '; });
  bad('BIN 5 số', s => { s.bankBin = '97043'; });
  bad('BIN toàn 0', s => { s.bankBin = '000000'; });
  bad('số tài khoản chữ', s => { s.bankAccount = '0123abc'; });
  bad('thiếu tên chủ tài khoản', s => { s.bankAccountName = ' '; });
  bad('giá bản số âm', s => { s.digitalPrice = -1; });
  bad('lời nhắn quá dài', s => { s.message = 'x'.repeat(301); });
  bad('quá 20 cỡ', s => {
    s.sizes = Array.from({ length: 21 }, (_, i) => ({ key: `s${i}`, label: 'x', widthMm: 100, heightMm: 150, price: 1000 }));
  });
  {
    const s = validSettings();
    s.sizes = [];
    s.enabled = true;
    check('chỉ bán bản số vẫn bật được', orderSettingsProblem(s) === null);
  }
}

console.log('\nĐặt ảnh: store cấu hình và controller đơn');
{
  const calls: unknown[] = [];
  let reply: unknown = { ...validSettings(), sizes: [], bankBin: '', bankAccount: '', bankAccountName: '', message: '', digitalPrice: 0, enabled: false };
  let failNext: unknown = null;
  const store = new PhotoOrderSettingsStore({
    getPhotoOrderSettings: async () => {
      calls.push('get');
      if (failNext) throw failNext;
      return reply as never;
    },
    putPhotoOrderSettings: async input => {
      calls.push(['put', input]);
      if (failNext) throw failNext;
      return { ...input, updatedAt: '2026-12-30T00:00:00Z' };
    },
  });
  eq('trạng thái rỗng ban đầu', store.getSnapshot(), IDLE_PHOTO_ORDER_SETTINGS);
  await store.reload();
  check('tải cấu hình mặc định', store.getSnapshot().loaded && store.getSnapshot().settings.enabled === false &&
    store.getSnapshot().settings.sizes.length === 0, JSON.stringify(store.getSnapshot()));
  await store.save(validSettings());
  eq('lưu bỏ khoảng trắng và key chữ thường',
    (calls[calls.length - 1] as unknown[])[1],
    { ...validSettings(), sizes: [{ ...validSettings().sizes[0], key: '10x15' }] });
  check('sau khi lưu có updatedAt', !!store.getSnapshot().settings.updatedAt);
  let threw = false;
  try {
    await store.save({ ...validSettings(), sizes: [] , digitalPrice: 0 });
  } catch (e) {
    threw = e instanceof Error && e.message.length > 0;
  }
  check('lưu cấu hình sai ném lỗi trước khi gọi máy chủ', threw);
  failNext = new ApiError('invalid_input', 'sai', 400);
  let errText = '';
  try {
    await store.reload();
  } catch { /* reload giữ lỗi trong state */ }
  errText = String(store.getSnapshot().error?.code ?? '');
  eq('lỗi tải nằm trong state', errText, 'invalid_input');

  // Controller đơn: tải, đổi trạng thái hợp lệ, chặn bấm đúp, lỗi order_state.
  const orderCalls: unknown[] = [];
  let gate: Promise<void> | null = null;
  let openGate: (() => void) | null = null;
  let actionError: unknown = null;
  const ctrl = new PhotoOrdersController('s1', {
    list: async shareId => {
      orderCalls.push(['list', shareId]);
      return [sampleOrder()];
    },
    setStatus: async (shareId, orderId, status) => {
      orderCalls.push(['status', shareId, orderId, status]);
      if (gate) await gate;
      if (actionError) throw actionError;
      const cur = sampleOrder();
      return { ...cur, status, history: [...cur.history, { status, at: '2026-12-30T08:10:00Z' }] };
    },
    setPaid: async (shareId, orderId, paid) => {
      orderCalls.push(['paid', shareId, orderId, paid]);
      if (actionError) throw actionError;
      return { ...sampleOrder(), paid, paidAt: paid ? '2026-12-30T08:20:00Z' : undefined };
    },
  });
  eq('trạng thái controller rỗng', ctrl.getSnapshot(), IDLE_PHOTO_ORDERS);
  await ctrl.reload();
  eq('tải được đơn', [ctrl.getSnapshot().loaded, ctrl.getSnapshot().orders.length], [true, 1]);

  // Trạng thái không hợp lệ thì không gọi và không đổi.
  await ctrl.setStatus(sampleOrder(), 'pending');
  eq('cùng trạng thái không gửi', orderCalls.filter(x => Array.isArray(x) && x[0] === 'status').length, 0);
  await ctrl.setStatus(sampleOrder(), 'delivered');
  eq('nhảy cóc không gửi', orderCalls.filter(x => Array.isArray(x) && x[0] === 'status').length, 0);

  gate = new Promise<void>(r => { openGate = r; });
  const first = ctrl.setStatus(sampleOrder(), 'confirmed');
  eq('đang bận khoá theo đơn', ctrl.getSnapshot().busyKey, 'o1:status');
  const second = ctrl.setStatus(sampleOrder(), 'cancelled');
  await Promise.resolve();
  openGate!();
  gate = null;
  openGate = null;
  await Promise.all([first, second]);
  eq('bấm đúp chỉ gửi một lệnh', orderCalls.filter(x => Array.isArray(x) && x[0] === 'status').length, 1);
  eq('gọi đúng share/order/trạng thái', orderCalls[orderCalls.length - 1], ['status', 's1', 'o1', 'confirmed']);
  eq('đơn được cập nhật tại chỗ', [ctrl.getSnapshot().orders[0]?.status, ctrl.getSnapshot().busyKey], ['confirmed', null]);

  await ctrl.setPaid(sampleOrder(), true);
  check('đánh dấu nhận tiền', ctrl.getSnapshot().orders[0]?.paid === true);

  actionError = new ApiError('order_state', 'x', 409);
  await ctrl.setStatus(sampleOrder({ status: 'confirmed' }), 'preparing');
  check('lỗi order_state có câu riêng', (ctrl.getSnapshot().error?.message ?? '').includes('trạng thái'),
    JSON.stringify(ctrl.getSnapshot().error));
  eq('lỗi xong không kẹt bận', ctrl.getSnapshot().busyKey, null);
  actionError = null;

  const noActions = new PhotoOrdersController('s1', null);
  await noActions.reload();
  eq('không có hành động thì đứng yên', noActions.getSnapshot(), IDLE_PHOTO_ORDERS);
}

console.log('\nĐặt ảnh: lời gọi API');
{
  const calls: [string, string, unknown][] = [];
  let reply: unknown = {};
  const api = createFeaturesApi((async (m: string, p: string, b?: unknown) => {
    calls.push([m, p, b]);
    return reply;
  }) as never);
  const last = () => calls[calls.length - 1];

  await api.createShare('s', { orders: true });
  eq('cờ orders gửi khi tạo link', last(), ['POST', '/v1/sessions/s/shares', { orders: true }]);

  reply = null;
  const def = await api.getPhotoOrderSettings();
  eq('cấu hình mặc định khi máy chủ trả null', [def.enabled, def.sizes, def.digitalPrice, last()!],
    [false, [], 0, ['GET', '/v1/me/photo-orders', undefined]]);
  reply = { enabled: true, sizes: [{ key: '10x15', label: '10×15 cm', widthMm: 100, heightMm: 150, price: 15000 }], digitalPrice: 50000, bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'A' };
  const st = await api.getPhotoOrderSettings();
  eq('đọc cấu hình', [st.enabled, st.sizes.length, st.sizes[0]?.price, st.digitalPrice, st.message], [true, 1, 15000, 50000, '']);
  await api.putPhotoOrderSettings(validSettings());
  eq('lưu cấu hình đúng đường dẫn', last(), ['PUT', '/v1/me/photo-orders', validSettings()]);

  reply = { orders: [{ ...sampleOrder(), items: null, history: null }] };
  const list = await api.listSharePhotoOrders('s1');
  eq('danh sách đơn null thành mảng rỗng', [list.length, list[0]?.items, list[0]?.history, last()!],
    [1, [], [], ['GET', '/v1/shares/s1/photo-orders', undefined]]);
  reply = { orders: null };
  eq('session orders null thành rỗng', (await api.listSessionPhotoOrders('se1')).length, 0);
  await api.getPhotoOrder('s1', 'o1');
  eq('chi tiết đơn', last(), ['GET', '/v1/shares/s1/photo-orders/o1', undefined]);
  reply = sampleOrder({ status: 'confirmed' });
  await api.setPhotoOrderStatus('s1', 'o1', 'confirmed');
  eq('đổi trạng thái', last(), ['POST', '/v1/shares/s1/photo-orders/o1/status', { status: 'confirmed' }]);
  await api.setPhotoOrderPaid('s1', 'o1', true);
  eq('xác nhận nhận tiền', last(), ['PUT', '/v1/shares/s1/photo-orders/o1/paid', { paid: true }]);
}

console.log('\nĐặt ảnh: trang khách (orders.js + i18n.js)');
{
  const i18nSrc = readFileSync(new URL('../backend/internal/gallery/web/i18n.js', import.meta.url), 'utf8');
  const src = readFileSync(new URL('../backend/internal/gallery/web/orders.js', import.meta.url), 'utf8');
  const { orderRules, galleryI18n } = new Function(`${i18nSrc}; ${src}; return { orderRules, galleryI18n };`)() as {
    orderRules: {
      MAX_QTY: number;
      formatVnd(n: unknown): string;
      options(c: unknown): { value: string; kind: string; sizeKey: string; label: string; price: number }[];
      optionLabel(o: { kind: string; label: string; price: number }, digital: string): string;
      cartKey(x: unknown): string;
      addItem(cart: unknown[], item: unknown): { imageId: string; kind: string; sizeKey: string; quantity: number }[];
      removeItem(cart: unknown[], i: number): unknown[];
      quoteItems(cart: unknown[]): unknown[];
      validateCustomer(c: unknown): { ok: boolean; errorKey: string };
      newKey(c: unknown): string;
      payload(cart: unknown[], customer: unknown, key: string): unknown;
      drawQr(ctx: unknown, qr: unknown, quiet?: number): boolean;
      paymentLines(p: unknown): { key: string; value: string }[];
      statusKey(s: string): string;
    };
    galleryI18n: { setLang(l: string): void; t(k: string, p?: Record<string, string>): string };
  };
  galleryI18n.setLang('vi');
  const cfg = {
    sizes: [
      { key: '10x15', label: '10×15 cm', widthMm: 100, heightMm: 150, price: 15000 },
      { key: '13x18', label: '13×18 cm', widthMm: 130, heightMm: 180, price: 25000 },
    ],
    digitalPrice: 50000,
  };
  const opts = orderRules.options(cfg);
  eq('tuỳ chọn cỡ in + bản số', opts.map(o => o.value), ['print:10x15', 'print:13x18', 'digital']);
  eq('nhãn tuỳ chọn có giá VND', orderRules.optionLabel(opts[2]!, 'Bản số'), 'Bản số · 50.000 đ');
  eq('không bán bản số thì không có lựa chọn', orderRules.options({ sizes: cfg.sizes, digitalPrice: 0 }).length, 2);
  eq('định dạng VND phía web', [orderRules.formatVnd(80000), orderRules.formatVnd(0), orderRules.formatVnd('x')], ['80.000', '0', '0']);

  let cart = orderRules.addItem([], { imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 2 });
  cart = orderRules.addItem(cart, { imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 3 });
  eq('bản in cùng cỡ cộng dồn số lượng', cart, [{ imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 5 }]);
  cart = orderRules.addItem(cart, { imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 999 });
  eq('số lượng bị chặn trần', cart[0]!.quantity, orderRules.MAX_QTY);
  cart = orderRules.addItem(cart, { imageId: 'i1', kind: 'digital', quantity: 4 });
  cart = orderRules.addItem(cart, { imageId: 'i1', kind: 'digital', quantity: 3 });
  eq('bản số mỗi ảnh chỉ một bản', cart.filter(x => x.kind === 'digital').map(x => x.quantity), [1]);
  eq('bỏ một dòng', orderRules.removeItem(cart, 0).length, 1);
  eq('gửi quote chỉ gồm ảnh/loại/cỡ/số lượng', orderRules.quoteItems(cart)[0], { imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 50 });

  eq('thiếu tên', orderRules.validateCustomer({ name: ' ', phone: '0900000001' }), { ok: false, errorKey: 'orderNameRequired' });
  eq('thiếu liên hệ', orderRules.validateCustomer({ name: 'Lan' }), { ok: false, errorKey: 'orderContactRequired' });
  eq('SĐT sai', orderRules.validateCustomer({ name: 'Lan', phone: '12ab' }), { ok: false, errorKey: 'orderPhoneInvalid' });
  eq('email sai', orderRules.validateCustomer({ name: 'Lan', email: 'a@b' }), { ok: false, errorKey: 'orderEmailInvalid' });
  eq('email đủ', orderRules.validateCustomer({ name: 'Lan', email: 'lan@example.test' }), { ok: true, errorKey: '' });
  eq('SĐT có khoảng trắng', orderRules.validateCustomer({ name: 'Lan', phone: '090 000 0001' }), { ok: true, errorKey: '' });

  const key = orderRules.newKey(null);
  check('khoá idempotency 32 hex', /^[0-9a-f]{32}$/.test(key) && orderRules.newKey({ getRandomValues: (a: Uint8Array) => a.fill(7) }) === '07'.repeat(16));
  eq('payload không có trường giá', orderRules.payload(cart, { name: ' Lan ', phone: ' 0900000001 ', email: '', note: ' ghi chú ' }, 'k'.repeat(16)),
    { idempotencyKey: 'k'.repeat(16), customer: { name: 'Lan', phone: '0900000001', email: '', note: ' ghi chú ' }, items: [{ imageId: 'i1', kind: 'print', sizeKey: '10x15', quantity: 50 }, { imageId: 'i1', kind: 'digital', sizeKey: '', quantity: 1 }] });

  const lines = orderRules.paymentLines({ bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'A', amount: 80000, content: 'DH-AB12CD34' });
  eq('dòng chuyển khoản', lines.map(x => x.key), ['orderBank', 'orderAccount', 'orderAccountName', 'orderAmount', 'orderContent']);
  eq('số tiền có dấu chấm', lines.find(x => x.key === 'orderAmount')?.value, '80.000 đ');
  eq('nội dung là mã đơn', lines.find(x => x.key === 'orderContent')?.value, 'DH-AB12CD34');
  eq('nhãn trạng thái', ['pending', 'confirmed', 'preparing', 'delivered', 'cancelled', 'la'].map(orderRules.statusKey),
    ['orderStatusPending', 'orderStatusConfirmed', 'orderStatusPreparing', 'orderStatusDelivered', 'orderStatusCancelled', 'orderStatusPending']);

  // Vẽ QR: nền trắng trước, rồi mỗi ô '1' là một fillRect đen; có vùng yên.
  const calls: { fill: string; x: number; y: number; w: number; h: number }[] = [];
  const ctx = {
    canvas: { width: 240, height: 240 },
    fillStyle: '',
    fillRect(x: number, y: number, w: number, h: number) {
      calls.push({ fill: this.fillStyle, x, y, w, h });
    },
  };
  const qr = { size: 5, rows: ['10000', '01000', '00100', '00010', '00001'] };
  const ok = orderRules.drawQr(ctx, qr, 4);
  check('vẽ QR ok', ok);
  eq('nền trắng phủ toàn canvas', calls[0], { fill: '#ffffff', x: 0, y: 0, w: 240, h: 240 });
  const dark = calls.filter(c => c.fill === '#000000');
  eq('đủ 5 ô đen', dark.length, 5);
  const cell = 240 / (5 + 8);
  check('ô đầu nằm sau vùng yên 4 module', Math.abs(dark[0]!.x - Math.floor(4 * cell)) <= 1 && Math.abs(dark[0]!.y - Math.floor(4 * cell)) <= 1,
    JSON.stringify(dark[0]));
  check('không vẽ QR rỗng', !orderRules.drawQr(ctx, { size: 0, rows: [] }, 4) && !orderRules.drawQr(ctx, null, 4));
  galleryI18n.setLang('en');
  eq('câu lỗi en', galleryI18n.t('orderContactRequired').length > 0 && !/[àáảãạ]/i.test(galleryI18n.t('orderContactRequired')), true);
  galleryI18n.setLang('vi');
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
