/**
 * Kiểm thử đặt lịch buổi chụp có cọc phía app: luật kiểm gói/cấu hình (khớp Go),
 * trạng thái yêu cầu, controller thuần (không React), lời gọi API, luật trang khách
 * (web/rules.js + web/i18n.js) và vẽ màn hình BookingSection bằng Vite SSR (vi/en).
 *
 * Chạy:
 *   cd preview && npx tsx booking-test.ts
 */

import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';
import { ApiError } from '@app/api/client';
import { setLocale, t } from '@app/i18n';
import { createFeaturesApi } from '@app/features/api';
import type {
  BookingAvailability,
  BookingAvailabilityInput,
  BookingLink,
  BookingPackage,
  BookingPackageInput,
  BookingRequest,
  BookingSettings,
  CreatedBookingLink,
} from '@app/features/api';
import {
  bookingActionKey,
  bookingAvailabilityProblem,
  bookingClockMinutes,
  bookingCustomerLine,
  bookingHoldLine,
  bookingMinutesClock,
  bookingPackageProblem,
  bookingPackageSummary,
  bookingRequestWhen,
  bookingSettingsProblem,
  bookingStatusKey,
  bookingWeekdayKey,
  BookingController,
  canTransitionBookingRequest,
  EMPTY_BOOKING_AVAILABILITY,
  EMPTY_BOOKING_SETTINGS,
  formatBookingVnd,
  IDLE_BOOKING,
  nextBookingStatuses,
  toBookingAvailabilityInput,
} from '@app/state/booking';
import type { BookingApi } from '@app/state/booking';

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

async function settle() {
  for (let i = 0; i < 6; i++) await new Promise<void>(r => setImmediate(r));
}

const validPackage = (): BookingPackageInput => ({
  name: 'Cưới căn bản',
  description: 'Chụp 2 giờ ngoài trời',
  durationMinutes: 120,
  price: 3_000_000,
  deposit: 500_000,
  active: true,
});

const validSettings = () => ({
  bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'Nguyễn Văn Anh', message: 'Ghi mã yêu cầu',
});

const validAvailability = (): BookingAvailabilityInput => ({
  timezone: 'Asia/Ho_Chi_Minh', stepMinutes: 30, capacity: 2, holdHours: 24, daysAhead: 14, slotsEnabled: true,
  workingHours: [
    { weekday: 1, startTime: '09:00', endTime: '12:00' },
    { weekday: 1, startTime: '13:30', endTime: '17:30' },
    { weekday: 6, startTime: '08:00', endTime: '11:00' },
  ],
  blackouts: [
    { date: '2027-01-02', startTime: '', endTime: '', reason: 'Nghỉ Tết' },
    { date: '2027-01-05', startTime: '10:00', endTime: '11:00', reason: 'Họp' },
  ],
});

const sampleAvailability = (over: Partial<BookingAvailability> = {}): BookingAvailability => ({
  ...EMPTY_BOOKING_AVAILABILITY, ...toBookingAvailabilityInput(validAvailability()), updatedAt: '2026-12-30T08:00:00Z', ...over,
});

const samplePackage = (over: Partial<BookingPackage> = {}): BookingPackage => ({
  id: 'p1', ...validPackage(), createdAt: '2026-12-30T08:00:00Z', updatedAt: '2026-12-30T08:00:00Z', ...over,
});

const sampleLink = (over: Partial<BookingLink> = {}): BookingLink => ({
  id: 'l1', title: 'Đặt lịch', enabled: true, active: true,
  expiresAt: '2027-01-29T08:00:00Z', createdAt: '2026-12-30T08:00:00Z', updatedAt: '2026-12-30T08:00:00Z', ...over,
});

const sampleRequest = (over: Partial<BookingRequest> = {}): BookingRequest => ({
  id: 'r1', code: 'BK-AB12CD34', linkId: 'l1', packageId: 'p1', packageName: 'Cưới căn bản',
  packageDescription: 'Chụp 2 giờ', durationMinutes: 120, price: 3_000_000, deposit: 500_000,
  customer: { name: 'Cô dâu Lan', phone: '0900000001', email: 'lan@example.test', note: 'Chụp sáng' },
  desiredDate: '2027-01-15', desiredTime: '09:30', status: 'pending', depositPaid: false,
  history: [{ status: 'pending', at: '2026-12-30T08:00:00Z' }],
  createdAt: '2026-12-30T08:00:00Z', updatedAt: '2026-12-30T08:00:00Z', ...over,
});

console.log('\nĐặt lịch: luật kiểm dữ liệu');
{
  setLocale('vi');
  eq('gói hợp lệ', bookingPackageProblem(validPackage()), null);
  eq('gói miễn phí hợp lệ', bookingPackageProblem({ ...validPackage(), price: 0, deposit: 0 }), null);
  const bad = (name: string, mut: (p: BookingPackageInput) => void) => {
    const p = validPackage();
    mut(p);
    check(name, bookingPackageProblem(p) !== null);
  };
  bad('thiếu tên gói', p => { p.name = '   '; });
  bad('tên quá dài', p => { p.name = 'a'.repeat(81); });
  bad('mô tả quá dài', p => { p.description = 'x'.repeat(501); });
  bad('thời lượng 0', p => { p.durationMinutes = 0; });
  bad('thời lượng 1441', p => { p.durationMinutes = 1441; });
  bad('thời lượng không nguyên', p => { p.durationMinutes = 60.5; });
  bad('giá âm', p => { p.price = -1; });
  bad('giá quá trần', p => { p.price = 100_000_001; });
  bad('cọc âm', p => { p.deposit = -1; });
  bad('cọc vượt giá', p => { p.deposit = p.price + 1; });
  eq('cọc bằng giá hợp lệ', bookingPackageProblem({ ...validPackage(), deposit: 3_000_000 }), null);

  eq('cấu hình trống hợp lệ', bookingSettingsProblem({ ...EMPTY_BOOKING_SETTINGS }), null);
  eq('cấu hình đủ hợp lệ', bookingSettingsProblem(validSettings()), null);
  const badSet = (name: string, over: Partial<ReturnType<typeof validSettings>>) => {
    check(name, bookingSettingsProblem({ ...validSettings(), ...over }) !== null);
  };
  badSet('BIN sai', { bankBin: '12345' });
  badSet('BIN 000000', { bankBin: '000000' });
  badSet('số tài khoản sai', { bankAccount: '12ab' });
  badSet('tên chủ quá dài', { bankAccountName: 'x'.repeat(51) });
  badSet('lời nhắn quá dài', { message: 'x'.repeat(301) });
  check('ngân hàng gửi thiếu một trường bị từ chối',
    bookingSettingsProblem({ bankBin: '970436', bankAccount: '', bankAccountName: '', message: '' }) !== null);

  eq('lịch hợp lệ', bookingAvailabilityProblem(validAvailability()), null);
  eq('lịch trống mặc định hợp lệ', bookingAvailabilityProblem(toBookingAvailabilityInput(EMPTY_BOOKING_AVAILABILITY)), null);
  const badAvail = (name: string, mut: (a: BookingAvailabilityInput) => void) => {
    const a = validAvailability();
    mut(a);
    check(name, bookingAvailabilityProblem(a) !== null);
  };
  badAvail('múi giờ rỗng', a => { a.timezone = '  '; });
  badAvail('múi giờ Local', a => { a.timezone = 'local'; });
  badAvail('múi giờ quá dài', a => { a.timezone = 'x'.repeat(65); });
  badAvail('bước 20', a => { a.stepMinutes = 20; });
  badAvail('bước 10', a => { a.stepMinutes = 10; });
  badAvail('bước 245', a => { a.stepMinutes = 245; });
  badAvail('sức chứa 0', a => { a.capacity = 0; });
  badAvail('sức chứa 21', a => { a.capacity = 21; });
  badAvail('giữ chỗ 0', a => { a.holdHours = 0; });
  badAvail('giữ chỗ 169', a => { a.holdHours = 169; });
  badAvail('số ngày 0', a => { a.daysAhead = 0; });
  badAvail('số ngày 61', a => { a.daysAhead = 61; });
  badAvail('thứ 0', a => { a.workingHours[0]!.weekday = 0; });
  badAvail('giờ sai', a => { a.workingHours[0]!.startTime = '9h'; });
  badAvail('kết thúc trước bắt đầu', a => { a.workingHours[0]!.endTime = '08:00'; });
  badAvail('chồng giờ trong ngày', a => { a.workingHours[1] = { weekday: 1, startTime: '11:30', endTime: '13:00' }; });
  badAvail('ngày nghỉ sai', a => { a.blackouts[0]!.date = '02/01/2027'; });
  badAvail('nghỉ thiếu giờ', a => { a.blackouts[0]!.startTime = '09:00'; });
  badAvail('nghỉ kết thúc trước', a => { a.blackouts[1]!.endTime = '09:00'; });
  badAvail('lý do nghỉ dài', a => { a.blackouts[0]!.reason = 'x'.repeat(121); });
  eq('giờ hợp lệ kề nhau', bookingAvailabilityProblem({ ...validAvailability(), workingHours: [
    { weekday: 2, startTime: '13:00', endTime: '17:00' }, { weekday: 2, startTime: '09:00', endTime: '12:00' },
  ] }), null);
  eq('đổi phút↔giờ', [bookingClockMinutes('09:30'), bookingClockMinutes('25:00'), bookingMinutesClock(570), bookingMinutesClock(1440)],
    [570, null, '09:30', '24:00']);
  setLocale('en');
  check('lỗi lịch dịch sang tiếng Anh', !/[àáảãạăâđêôơư]/i.test(bookingAvailabilityProblem({ ...validAvailability(), timezone: '' }) || ''));
  setLocale('vi');

  setLocale('en');
  check('lỗi dịch sang tiếng Anh', !/[àáảãạăâđêôơư]/i.test(bookingSettingsProblem({ ...validSettings(), bankBin: '12' }) || ''));
  setLocale('vi');
}

console.log('\nĐặt lịch: trạng thái và định dạng');
{
  eq('pending→confirmed/cancelled', nextBookingStatuses('pending'), ['confirmed', 'cancelled']);
  eq('confirmed→completed/cancelled', nextBookingStatuses('confirmed'), ['completed', 'cancelled']);
  eq('cancelled không chuyển được', nextBookingStatuses('cancelled'), []);
  eq('completed không chuyển được', nextBookingStatuses('completed'), []);
  check('không nhảy cóc pending→completed', !canTransitionBookingRequest('pending', 'completed'));
  check('không mở lại cancelled', !canTransitionBookingRequest('cancelled', 'confirmed'));
  eq('nhãn trạng thái', ['pending', 'confirmed', 'cancelled', 'completed'].map(bookingStatusKey),
    ['booking_request_status_pending', 'booking_request_status_confirmed', 'booking_request_status_cancelled', 'booking_request_status_completed']);
  eq('nhãn hành động', ['confirmed', 'completed', 'cancelled'].map(bookingActionKey),
    ['booking_request_action_confirm', 'booking_request_action_complete', 'booking_request_action_cancel']);
  eq('định dạng VND', [formatBookingVnd(3000000), formatBookingVnd(0), formatBookingVnd('x')], ['3.000.000', '0', '0']);
  eq('dòng khách', bookingCustomerLine({ customer: { name: 'Lan', phone: '090', email: 'a@b.c' } }), 'Lan · 090 · a@b.c');
  eq('ngày giờ mong muốn', [bookingRequestWhen({ desiredDate: '2027-01-15', desiredTime: '09:30' }), bookingRequestWhen({ desiredDate: '2027-01-15' })],
    ['2027-01-15 09:30', '2027-01-15']);
  eq('tóm tắt gói', bookingPackageSummary({ price: 3000000, deposit: 500000, durationMinutes: 120 }), '3.000.000 đ · 120 · 500.000 đ');
  eq('yêu cầu theo khung kèm múi giờ', bookingRequestWhen({ desiredDate: '2027-01-06', desiredTime: '09:00', slotTimezone: 'Asia/Ho_Chi_Minh' }),
    '2027-01-06 09:00 (Asia/Ho_Chi_Minh)');
  eq('nhãn thứ trong tuần', bookingWeekdayKey(1), 'booking_weekday_1');
  check('dòng giữ chỗ đang giữ hiện hạn', (bookingHoldLine({ holdState: 'held', holdExpiresLocal: '2026-12-31 16:00' }) || '').includes('2026-12-31 16:00'));
  eq('dòng giữ chỗ đã xác nhận', bookingHoldLine({ holdState: 'confirmed' }), t('booking_hold_confirmed'));
  eq('yêu cầu tự do không có dòng giữ chỗ', bookingHoldLine({}), null);
}

class FakeBookingApi implements BookingApi {
  settings: BookingSettings = { ...EMPTY_BOOKING_SETTINGS };
  availability: BookingAvailability = sampleAvailability();
  packages: BookingPackage[] = [];
  links: BookingLink[] = [];
  requests: BookingRequest[] = [];
  calls: string[] = [];
  gate: { wait: Promise<void>; open: () => void } | null = null;
  failNext: ApiError | null = null;

  private maybeGate() {
    if (!this.gate) return Promise.resolve();
    const g = this.gate;
    return g.wait;
  }
  async getBookingSettings() {
    this.calls.push('getSettings');
    return { ...this.settings };
  }
  async putBookingSettings(input: BookingSettings) {
    this.calls.push('putSettings');
    this.settings = { ...input, updatedAt: '2026-12-30T09:00:00Z' };
    return { ...this.settings };
  }
  async getBookingAvailability() {
    this.calls.push('getAvailability');
    return {
      ...this.availability,
      workingHours: this.availability.workingHours.map(w => ({ ...w })),
      blackouts: this.availability.blackouts.map(b => ({ ...b })),
    };
  }
  async putBookingAvailability(input: BookingAvailabilityInput) {
    this.calls.push('putAvailability');
    this.availability = {
      ...input,
      workingHours: input.workingHours.map(w => ({ ...w })),
      blackouts: input.blackouts.map(b => ({ ...b })),
      updatedAt: '2026-12-30T09:00:00Z',
    };
    return { ...this.availability };
  }
  async listBookingPackages() {
    this.calls.push('listPackages');
    return this.packages.map(p => ({ ...p }));
  }
  async createBookingPackage(input: BookingPackageInput) {
    this.calls.push('createPackage');
    if (this.failNext) { const e = this.failNext; this.failNext = null; throw e; }
    const made = { id: 'p' + (this.packages.length + 1), ...input, createdAt: '2026-12-30T09:00:00Z', updatedAt: '2026-12-30T09:00:00Z' };
    this.packages = [...this.packages, made];
    return made;
  }
  async updateBookingPackage(id: string, input: BookingPackageInput) {
    this.calls.push('updatePackage:' + id);
    const cur = this.packages.find(p => p.id === id);
    const saved = { ...(cur as BookingPackage), ...input, updatedAt: '2026-12-30T10:00:00Z' };
    this.packages = this.packages.map(p => (p.id === id ? saved : p));
    return saved;
  }
  async deleteBookingPackage(id: string) {
    this.calls.push('deletePackage:' + id);
    this.packages = this.packages.filter(p => p.id !== id);
  }
  async listBookingLinks() {
    this.calls.push('listLinks');
    return this.links.map(l => ({ ...l }));
  }
  async createBookingLink(opts: { title?: string; expiresInDays?: number } = {}): Promise<CreatedBookingLink> {
    this.calls.push('createLink');
    const made: CreatedBookingLink = {
      ...sampleLink({ id: 'l' + (this.links.length + 1), title: opts.title || '' }),
      url: 'http://book.test/book/tok', token: 'tok',
    };
    this.links = [made, ...this.links];
    return made;
  }
  async updateBookingLink(id: string, patch: { title?: string; enabled?: boolean }) {
    this.calls.push('updateLink:' + id);
    const cur = this.links.find(l => l.id === id) as BookingLink;
    const saved = { ...cur, ...patch, active: (patch.enabled ?? cur.enabled) && !cur.revokedAt };
    this.links = this.links.map(l => (l.id === id ? saved : l));
    return saved;
  }
  async revokeBookingLink(id: string) {
    this.calls.push('revokeLink:' + id);
    this.links = this.links.map(l => (l.id === id ? { ...l, revokedAt: '2026-12-30T11:00:00Z', active: false } : l));
  }
  async listBookingRequests() {
    this.calls.push('listRequests');
    return this.requests.map(r => ({ ...r }));
  }
  async setBookingRequestStatus(id: string, status: BookingRequest['status']) {
    this.calls.push('status:' + id + ':' + status);
    if (this.failNext) { const e = this.failNext; this.failNext = null; throw e; }
    const cur = this.requests.find(r => r.id === id) as BookingRequest;
    const saved = { ...cur, status, history: [...cur.history, { status, at: '2026-12-30T09:00:00Z' }] };
    this.requests = this.requests.map(r => (r.id === id ? saved : r));
    return saved;
  }
  async setBookingRequestDeposit(id: string, paid: boolean, reference = '') {
    this.calls.push('deposit:' + id + ':' + paid + ':' + reference);
    const cur = this.requests.find(r => r.id === id) as BookingRequest;
    const saved = {
      ...cur, depositPaid: paid,
      depositPaidAt: paid ? (cur.depositPaidAt ?? '2026-12-30T09:00:00Z') : undefined,
      depositReference: paid ? reference : '',
    };
    this.requests = this.requests.map(r => (r.id === id ? saved : r));
    return saved;
  }
  async convertBookingRequest(id: string) {
    this.calls.push('convert:' + id);
    await this.maybeGate();
    const cur = this.requests.find(r => r.id === id) as BookingRequest;
    if (cur.clientId && cur.sessionId) {
      return {
        request: cur,
        client: { ID: cur.clientId, UserID: 'u', Name: cur.customer.name, Phone: cur.customer.phone || '', Email: cur.customer.email || '', Note: '', CreatedAt: '', UpdatedAt: '' },
        session: { ID: cur.sessionId, UserID: 'u', Name: cur.packageName, ClientName: cur.customer.name, ClientID: cur.clientId, StartedAt: '2027-01-15T09:30:00Z', Revision: 0 },
        created: false,
      };
    }
    const saved = { ...cur, clientId: 'cl1', sessionId: 'se1' };
    this.requests = this.requests.map(r => (r.id === id ? saved : r));
    return {
      request: saved,
      client: { ID: 'cl1', UserID: 'u', Name: cur.customer.name, Phone: cur.customer.phone || '', Email: cur.customer.email || '', Note: '', CreatedAt: '', UpdatedAt: '' },
      session: { ID: 'se1', UserID: 'u', Name: cur.packageName, ClientName: cur.customer.name, ClientID: 'cl1', StartedAt: '2027-01-15T09:30:00Z', Revision: 0 },
      created: true,
    };
  }
}

console.log('\nĐặt lịch: controller thuần (không React)');
async function testController() {
  const api = new FakeBookingApi();
  api.settings = { ...validSettings(), updatedAt: '2026-12-30T08:00:00Z' };
  api.packages = [samplePackage()];
  api.links = [sampleLink()];
  api.requests = [sampleRequest()];
  const c = new BookingController(api);
  eq('trạng thái ban đầu rỗng', c.getSnapshot(), IDLE_BOOKING);
  await c.reload();
  const s0 = c.getSnapshot();
  eq('tải đủ năm phần', [s0.settings.bankBin, s0.availability.timezone, s0.availability.slotsEnabled, s0.packages.length, s0.links.length, s0.requests.length, s0.settingsLoaded, s0.availabilityLoaded, s0.requestsLoaded],
    ['970436', 'Asia/Ho_Chi_Minh', true, 1, 1, 1, true, true, true]);

  // Lưu cấu hình: kiểm trước khi gọi API; lỗi ném ra để form giữ chữ đã nhập.
  let threw = false;
  try { await c.saveSettings({ ...validSettings(), bankBin: '12' }); } catch { threw = true; }
  check('cấu hình sai không gọi API', threw && !api.calls.includes('putSettings'));
  await c.saveSettings({ ...validSettings(), bankBin: ' 970436 ', message: ' Ghi mã ' });
  check('lưu cấu hình đã trim', api.settings.bankBin === '970436' && api.settings.message === 'Ghi mã' && !!c.getSnapshot().settings.updatedAt);

  // Lịch làm việc: kiểm trước khi gọi API; lưu thành công cập nhật state đã chuẩn hoá.
  threw = false;
  try { await c.saveAvailability({ ...validAvailability(), capacity: 0 }); } catch { threw = true; }
  check('lịch sai không gọi API', threw && !api.calls.includes('putAvailability'));
  const savedAvail = await c.saveAvailability({ ...validAvailability(), timezone: ' Asia/Ho_Chi_Minh ', workingHours: [{ weekday: 1, startTime: ' 09:00 ', endTime: '12:00 ' }] });
  check('lưu lịch làm việc đã trim + có id máy chủ', savedAvail.timezone === 'Asia/Ho_Chi_Minh' && savedAvail.workingHours[0]?.startTime === '09:00' &&
    savedAvail.slotsEnabled === true && c.getSnapshot().availability.capacity === 2 && api.calls.includes('putAvailability'));
  const sentBody = (api as unknown as { availability: BookingAvailability }).availability;
  check('thân PUT lịch không kèm id', !('id' in (sentBody.workingHours[0] ?? {})) && sentBody.blackouts.length === 2, JSON.stringify(sentBody));

  // Gói: tạo, sửa, xoá; lỗi kiểm trên máy không gọi API.
  threw = false;
  try { await c.savePackage({ ...validPackage(), deposit: 4_000_000 }); } catch { threw = true; }
  check('gói sai không gọi API', threw && !api.calls.includes('createPackage'));
  const made = await c.savePackage(validPackage());
  check('tạo gói thêm vào danh sách', made.id !== '' && c.getSnapshot().packages.length === 2);
  await c.savePackage({ ...validPackage(), name: 'Đổi tên', price: 4_000_000, deposit: 1_000_000 }, made.id);
  check('sửa gói thay tại chỗ', c.getSnapshot().packages.filter(p => p.id === made.id).length === 1 &&
    c.getSnapshot().packages.find(p => p.id === made.id)?.name === 'Đổi tên');
  await c.removePackage(made.id);
  check('xoá gói khỏi danh sách', c.getSnapshot().packages.length === 1);

  // Link: tạo trả URL một lần; bật/tắt; thu hồi tải lại danh sách.
  await c.createLink('  Đặt cưới  ', 15);
  eq('link vừa tạo hiện URL', c.getSnapshot().linkUrl, 'http://book.test/book/tok');
  check('link vừa tạo đứng đầu', c.getSnapshot().links[0]?.title === 'Đặt cưới' && api.calls.includes('createLink'));
  const target = c.getSnapshot().links[0] as BookingLink;
  await c.setLinkEnabled(target, false);
  check('tắt link', c.getSnapshot().links[0]?.enabled === false && c.getSnapshot().links[0]?.active === false);
  await c.revokeLink(c.getSnapshot().links[0] as BookingLink);
  check('thu hồi link', !!c.getSnapshot().links[0]?.revokedAt && c.getSnapshot().links[0]?.active === false);

  // Yêu cầu: chuyển trạng thái hợp lệ, cùng trạng thái/lùi không gọi API.
  const req0 = c.getSnapshot().requests[0] as BookingRequest;
  await c.setStatus(req0, 'completed');
  check('pending→completed bị bỏ qua', !api.calls.some(x => x.startsWith('status:')));
  await c.setStatus(req0, 'confirmed');
  check('xác nhận cập nhật trạng thái', c.getSnapshot().requests[0]?.status === 'confirmed' && c.getSnapshot().requests[0]?.history.length === 2);
  const req1 = c.getSnapshot().requests[0] as BookingRequest;
  await c.setDeposit(req1, true, 'FT-123');
  check('xác nhận cọc thủ công', c.getSnapshot().requests[0]?.depositPaid === true &&
    c.getSnapshot().requests[0]?.depositReference === 'FT-123' && api.calls.includes('deposit:r1:true:FT-123'));
  await c.setDeposit(c.getSnapshot().requests[0] as BookingRequest, false, '');
  check('bỏ xác nhận cọc', c.getSnapshot().requests[0]?.depositPaid === false && c.getSnapshot().requests[0]?.depositReference === '');

  // Tạo khách + buổi chụp: bấm hai lần liên tiếp khi đang bận chỉ gọi một lần;
  // gọi lại lần nữa sau đó nhận created=false và không nhân bản.
  let open!: () => void;
  api.gate = { wait: new Promise<void>(r => (open = r)), open: () => {} };
  const req2 = c.getSnapshot().requests[0] as BookingRequest;
  const p1 = c.convert(req2);
  const p2 = c.convert(req2);
  check('đang bận thì lần bấm thứ hai bị chặn', c.getSnapshot().busyKey === 'req:r1:convert');
  open();
  await Promise.all([p1, p2]);
  eq('chỉ gọi convert một lần', api.calls.filter(x => x === 'convert:r1').length, 1);
  const after1 = c.getSnapshot();
  check('liên kết khách + buổi chụp vào yêu cầu', after1.requests[0]?.clientId === 'cl1' && after1.requests[0]?.sessionId === 'se1' &&
    after1.lastConvert?.created === true && after1.lastConvert?.clientId === 'cl1' && after1.lastConvert?.sessionId === 'se1');
  api.gate = null;
  await c.convert(c.getSnapshot().requests[0] as BookingRequest);
  const after2 = c.getSnapshot();
  check('bấm lại không nhân bản (created=false, cùng id)', after2.lastConvert?.created === false &&
    after2.lastConvert?.clientId === 'cl1' && after2.requests.length === 1 && after2.requests[0]?.sessionId === 'se1');

  // Lỗi trạng thái từ máy chủ được dịch.
  api.failNext = new ApiError('booking_state', 'x', 409);
  try { await c.setStatus(c.getSnapshot().requests[0] as BookingRequest, 'completed'); } catch { /* lỗi đã vào state */ }
  eq('lỗi booking_state dịch đúng', c.getSnapshot().error, t('booking_state_invalid'));
  check('lỗi xoá busyKey', c.getSnapshot().busyKey === null);

  // reset xoá sạch.
  c.reset();
  eq('reset về trạng thái rỗng', c.getSnapshot(), IDLE_BOOKING);

  // Không có client: reload/setStatus không làm gì, không ném.
  const none = new BookingController(null);
  await none.reload();
  await none.setStatus(sampleRequest(), 'confirmed');
  eq('không có API thì im lặng', none.getSnapshot().busyKey, null);
}

console.log('\nĐặt lịch: lời gọi API');
async function testApi() {
  const calls: { method: string; path: string; body: unknown }[] = [];
  let reply: unknown = null;
  const api = createFeaturesApi(async <T,>(method: string, path: string, body?: unknown): Promise<T> => {
    calls.push({ method, path, body });
    return reply as T;
  });
  const last = () => calls[calls.length - 1];

  reply = null;
  const def = await api.getBookingSettings();
  eq('cấu hình mặc định khi null', [def.bankBin, def.bankAccount, def.bankAccountName, def.message, last()],
    ['', '', '', '', { method: 'GET', path: '/v1/me/booking/settings', body: undefined }]);
  reply = { bankBin: '970436', bankAccount: '012', bankAccountName: 'A', message: 'x', updatedAt: 't' };
  const got = await api.getBookingSettings();
  eq('đọc cấu hình', [got.bankBin, got.updatedAt], ['970436', 't']);
  await api.putBookingSettings({ ...validSettings() });
  eq('lưu cấu hình', last(), { method: 'PUT', path: '/v1/me/booking/settings', body: validSettings() });

  reply = null;
  const defAvail = await api.getBookingAvailability();
  eq('lịch mặc định khi null', [defAvail.timezone, defAvail.stepMinutes, defAvail.capacity, defAvail.holdHours, defAvail.daysAhead, defAvail.slotsEnabled, defAvail.workingHours.length, last()],
    ['Asia/Ho_Chi_Minh', 60, 1, 24, 14, false, 0, { method: 'GET', path: '/v1/me/booking/availability', body: undefined }]);
  reply = { timezone: 'America/New_York', stepMinutes: 30, capacity: 2, holdHours: 12, daysAhead: 7, slotsEnabled: true,
    workingHours: [{ id: 'w1', weekday: 1, startTime: '09:00', endTime: '12:00' }], blackouts: [{ id: 'b1', date: '2027-01-02', startTime: '', endTime: '', reason: 'Nghỉ' }], updatedAt: 't' };
  const gotAvail = await api.getBookingAvailability();
  eq('đọc lịch làm việc', [gotAvail.timezone, gotAvail.workingHours[0]?.id, gotAvail.blackouts[0]?.startTime, gotAvail.updatedAt], ['America/New_York', 'w1', '', 't']);
  const availInput = validAvailability();
  await api.putBookingAvailability(availInput);
  eq('lưu lịch làm việc', last(), { method: 'PUT', path: '/v1/me/booking/availability', body: availInput });

  reply = { packages: null };
  eq('danh sách gói null thành rỗng', (await api.listBookingPackages()).length, 0);
  reply = { packages: [{ ...samplePackage(), description: undefined, active: 1 }] };
  const pkgs = await api.listBookingPackages();
  eq('chuẩn hoá gói', [pkgs[0]?.description, pkgs[0]?.active], ['', true]);
  await api.createBookingPackage(validPackage());
  eq('tạo gói', last(), { method: 'POST', path: '/v1/booking/packages', body: validPackage() });
  await api.updateBookingPackage('p1', validPackage());
  eq('sửa gói', last(), { method: 'PUT', path: '/v1/booking/packages/p1', body: validPackage() });
  await api.deleteBookingPackage('p1');
  eq('xoá gói', last(), { method: 'DELETE', path: '/v1/booking/packages/p1', body: undefined });

  reply = { links: null };
  eq('danh sách link null thành rỗng', (await api.listBookingLinks()).length, 0);
  reply = { url: 'https://x/book/t', token: 't', ...sampleLink() };
  await api.createBookingLink({ title: 'Cưới', expiresInDays: 7 });
  eq('tạo link', last(), { method: 'POST', path: '/v1/booking/links', body: { title: 'Cưới', expiresInDays: 7 } });
  await api.updateBookingLink('l1', { enabled: false });
  eq('sửa link', last(), { method: 'PATCH', path: '/v1/booking/links/l1', body: { enabled: false } });
  await api.revokeBookingLink('l1');
  eq('thu hồi link', last(), { method: 'DELETE', path: '/v1/booking/links/l1', body: undefined });

  reply = { requests: [{ ...sampleRequest(), history: null }] };
  const reqs = await api.listBookingRequests({ linkId: 'l1', clientId: '', sessionId: 'se1' });
  eq('danh sách yêu cầu lọc bỏ trường rỗng', [reqs.length, reqs[0]?.history, last()],
    [1, [], { method: 'GET', path: '/v1/booking/requests?linkId=l1&sessionId=se1', body: undefined }]);
  reply = { requests: null };
  eq('danh sách yêu cầu null thành rỗng', (await api.listBookingRequests()).length, 0);
  reply = sampleRequest();
  await api.setBookingRequestStatus('r1', 'confirmed');
  eq('đổi trạng thái yêu cầu', last(), { method: 'POST', path: '/v1/booking/requests/r1/status', body: { status: 'confirmed' } });
  await api.setBookingRequestDeposit('r1', true, 'FT-1');
  eq('xác nhận cọc kèm mã giao dịch', last(), { method: 'PUT', path: '/v1/booking/requests/r1/deposit', body: { paid: true, reference: 'FT-1' } });
  await api.setBookingRequestDeposit('r1', false);
  eq('bỏ cọc không gửi reference rỗng', last(), { method: 'PUT', path: '/v1/booking/requests/r1/deposit', body: { paid: false } });
  await api.convertBookingRequest('r1');
  eq('tạo khách + buổi chụp', last(), { method: 'POST', path: '/v1/booking/requests/r1/convert', body: undefined });
}

console.log('\nĐặt lịch: trang khách (rules.js + i18n.js)');
{
  const i18nSrc = readFileSync(new URL('../backend/internal/booking/web/i18n.js', import.meta.url), 'utf8');
  const src = readFileSync(new URL('../backend/internal/booking/web/rules.js', import.meta.url), 'utf8');
  const { bookingRules, bookingI18n } = new Function(`${i18nSrc}; ${src}; return { bookingRules, bookingI18n };`)() as {
    bookingRules: {
      formatVnd(n: unknown): string;
      newKey(c: unknown): string;
      today(d: Date): string;
      validateForm(f: unknown, slotsMode?: boolean): { ok: boolean; errorKey: string };
      payload(f: unknown, key: string): Record<string, unknown>;
      paymentLines(p: unknown): { key: string; value: string }[];
      statusKey(s: string): string;
      normalizeCode(v: unknown): string;
      drawQr(ctx: unknown, qr: unknown, quiet?: number): boolean;
      groupSlots(slots: unknown): { date: string; weekday: number; items: { start: string; startTime: string }[] }[];
    };
    bookingI18n: { setLang(l: string): void; t(k: string, p?: Record<string, string>): string };
  };
  bookingI18n.setLang('vi');
  eq('định dạng VND', [bookingRules.formatVnd(500000), bookingRules.formatVnd(0), bookingRules.formatVnd('x')], ['500.000', '0', '0']);
  eq('ngày tối thiểu theo UTC', bookingRules.today(new Date('2026-12-30T23:00:00Z')), '2026-12-30');
  eq('khoá idempotency 32 hex', bookingRules.newKey({ getRandomValues: (a: Uint8Array) => a.fill(9) }), '09'.repeat(16));
  eq('mã yêu cầu viết hoa', bookingRules.normalizeCode(' bk-ab12cd34 '), 'BK-AB12CD34');

  const form = { packageId: 'p1', name: ' Lan ', phone: '090 000 0001', email: 'lan@example.test', note: ' ghi chú ', date: '2027-01-15', time: '09:30' };
  eq('form hợp lệ', bookingRules.validateForm(form), { ok: true, errorKey: '' });
  eq('thiếu gói', bookingRules.validateForm({ ...form, packageId: '' }).errorKey, 'packageRequired');
  eq('thiếu tên', bookingRules.validateForm({ ...form, name: ' ' }).errorKey, 'nameRequired');
  eq('thiếu sđt', bookingRules.validateForm({ ...form, phone: '' }).errorKey, 'phoneRequired');
  eq('sđt sai', bookingRules.validateForm({ ...form, phone: '12ab' }).errorKey, 'phoneInvalid');
  eq('email sai', bookingRules.validateForm({ ...form, email: 'a@b' }).errorKey, 'emailInvalid');
  eq('email tuỳ chọn', bookingRules.validateForm({ ...form, email: '' }).ok, true);
  eq('thiếu ngày', bookingRules.validateForm({ ...form, date: '' }).errorKey, 'dateRequired');
  eq('ngày sai', bookingRules.validateForm({ ...form, date: '15/01/2027' }).errorKey, 'dateInvalid');
  eq('giờ sai', bookingRules.validateForm({ ...form, time: '25:00' }).errorKey, 'timeInvalid');
  eq('payload không có trường giá', bookingRules.payload(form, 'k'.repeat(16)), {
    idempotencyKey: 'k'.repeat(16), packageId: 'p1',
    customer: { name: 'Lan', phone: '090 000 0001', email: 'lan@example.test', note: 'ghi chú' },
    desiredDate: '2027-01-15', desiredTime: '09:30',
  });
  const slotForm = { ...form, slotStart: '2027-01-06T02:00:00Z' };
  eq('form khung giờ cần chọn khung', bookingRules.validateForm({ ...form, slotStart: '' }, true).errorKey, 'slotRequired');
  eq('form khung giờ sai dạng', bookingRules.validateForm({ ...form, slotStart: 'khung-rac' }, true).errorKey, 'slotInvalid');
  eq('form khung giờ hợp lệ không cần ngày giờ', bookingRules.validateForm({ ...form, date: '', time: '', slotStart: '2027-01-06T02:00:00Z' }, true), { ok: true, errorKey: '' });
  eq('payload khung giờ gửi kèm slotStart', bookingRules.payload(slotForm, 'k'.repeat(16)).slotStart, '2027-01-06T02:00:00Z');
  eq('payload tự do không có slotStart', 'slotStart' in bookingRules.payload(form, 'k'.repeat(16)), false);
  const grouped = bookingRules.groupSlots([
    { date: '2027-01-06', weekday: 3, start: 'a', startTime: '09:00', endTime: '10:00' },
    { date: '2027-01-06', weekday: 3, start: 'b', startTime: '10:00', endTime: '11:00' },
    { date: '2027-01-07', weekday: 4, start: 'c', startTime: '09:00', endTime: '10:00' },
  ]);
  eq('gom khung theo ngày', grouped.map(g => [g.date, g.weekday, g.items.length]), [['2027-01-06', 3, 2], ['2027-01-07', 4, 1]]);

  const lines = bookingRules.paymentLines({ bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'A', amount: 500000, content: 'BK-AB12CD34' });
  eq('dòng chuyển khoản', lines.map(x => x.key), ['bank', 'account', 'accountName', 'amount', 'content']);
  eq('số tiền có dấu chấm', lines.find(x => x.key === 'amount')?.value, '500.000 đ');
  eq('nội dung là mã yêu cầu', lines.find(x => x.key === 'content')?.value, 'BK-AB12CD34');
  eq('nhãn trạng thái', ['pending', 'confirmed', 'cancelled', 'completed', 'la'].map(bookingRules.statusKey),
    ['statusPending', 'statusConfirmed', 'statusCancelled', 'statusCompleted', 'statusPending']);

  const fills: { fill: string; x: number; y: number }[] = [];
  const ctx = {
    canvas: { width: 240, height: 240 }, fillStyle: '',
    fillRect(x: number, y: number) { fills.push({ fill: this.fillStyle, x, y }); },
  };
  const qr = { size: 5, rows: ['10000', '01000', '00100', '00010', '00001'] };
  check('vẽ QR ok', bookingRules.drawQr(ctx, qr, 4));
  eq('nền trắng phủ toàn canvas', fills[0], { fill: '#ffffff', x: 0, y: 0 });
  eq('đủ 5 ô đen', fills.filter(c => c.fill === '#000000').length, 5);
  check('không vẽ QR rỗng', !bookingRules.drawQr(ctx, null, 4) && !bookingRules.drawQr(ctx, { size: 0, rows: [] }, 4));

  bookingI18n.setLang('en');
  check('câu lỗi tiếng Anh', bookingI18n.t('phoneInvalid').length > 0 && !/[àáảãạ]/i.test(bookingI18n.t('phoneInvalid')));
  eq('trạng thái tiếng Anh', bookingI18n.t('statusPending'), 'Pending confirmation');
  bookingI18n.setLang('vi');
  eq('trạng thái tiếng Việt', bookingI18n.t('statusConfirmed'), 'Đã xác nhận');
  check('câu khung giờ hai thứ tiếng', bookingI18n.t('slotRequired').length > 0 && bookingI18n.t('err.slotFull').length > 0 &&
    bookingI18n.t('holdHeld', { p0: 'A', p1: 'B' }).includes('A') && bookingI18n.t('holdHeld', { p0: 'A', p1: 'B' }).includes('B'));
  bookingI18n.setLang('en');
  check('câu khung giờ tiếng Anh', !/[àáảãạăằắẳẵặâầấẩẫậđ]/.test(bookingI18n.t('slotRequired') + bookingI18n.t('err.slotFull') + bookingI18n.t('err.slotUnavailable')));
  bookingI18n.setLang('vi');
}

console.log('\nĐặt lịch: màn hình Cài đặt vi/en (Vite SSR)');
async function testScreen() {
  const previewRoot = fileURLToPath(new URL('.', import.meta.url));
  const server = await createServer({
    configFile: join(previewRoot, 'vite.config.ts'),
    root: previewRoot, server: { middlewareMode: true }, appType: 'custom', logLevel: 'error',
  });
  try {
    const ssrI18n = await server.ssrLoadModule('/../mobile/src/i18n/index.ts') as { setLocale(l: string): void };
    const mod = await server.ssrLoadModule('/../mobile/src/screens/BookingSection.tsx') as { BookingSection: (p: unknown) => unknown };
    const noop = async () => {};
    const asciiSettings = { bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'NGUYEN VAN AN', message: 'Pay note' };
    const asciiPkg = samplePackage({ name: 'Basic wedding', description: 'Outdoor' });
    const asciiReq = (over: Partial<BookingRequest> = {}): BookingRequest => sampleRequest({
      packageName: 'Basic wedding', packageDescription: 'Outdoor',
      customer: { name: 'Lan', phone: '0900000001', email: 'lan@example.test', note: 'Morning' },
      ...over,
    });
    const req = asciiReq({
      depositPaid: true, depositReference: 'FT-1', clientId: 'cl-12345678', sessionId: 'se-12345678',
      slotStart: '2027-01-06T02:00:00Z', slotEnd: '2027-01-06T04:00:00Z', slotTimezone: 'Asia/Ho_Chi_Minh',
      holdExpiresAt: '2026-12-31T09:00:00Z', holdExpiresLocal: '2026-12-31 16:00', holdState: 'held',
    });
    const asciiAvail = sampleAvailability({
      workingHours: [{ id: 'w1', weekday: 1, startTime: '09:00', endTime: '12:00' }],
      blackouts: [{ id: 'b1', date: '2027-01-02', startTime: '', endTime: '', reason: 'Holiday' }],
    });
    const props = {
      booking: {
        settings: asciiSettings, settingsLoading: false, settingsLoaded: true, settingsSaving: false,
        availability: asciiAvail, availabilityLoading: false, availabilityLoaded: true, availabilitySaving: false,
        packages: [asciiPkg], packagesLoading: false, packagesLoaded: true,
        links: [sampleLink({ title: 'Booking' }), sampleLink({ id: 'l2', title: 'Off', enabled: false, active: false })],
        linksLoading: false, linkUrl: 'https://anh.test/book/tok',
        requests: [req, asciiReq({ id: 'r2', code: 'BK-ZZZZ9999', status: 'confirmed', depositPaid: false })],
        requestsLoading: false, requestsLoaded: true, busyKey: null, error: null,
        onReload: () => {}, saveSettings: noop, saveAvailability: noop, savePackage: noop, removePackage: noop, createLink: noop,
        setLinkEnabled: noop, revokeLink: noop, setStatus: noop, setDeposit: noop, convert: noop, copyText: noop,
      },
    };
    ssrI18n.setLocale('en');
    const en = renderToStaticMarkup(createElement(mod.BookingSection, props));
    check('BookingSection en: tiêu đề, gói, link, yêu cầu', en.includes('Session booking') && en.includes('Basic wedding') &&
      en.includes('Pending confirmation') && en.includes('Create client + session') && en.includes('Deposit received') &&
      en.includes('Copy link') && en.includes('BK-AB12CD34'));
    const enSlotChecks = ['Working schedule', 'time slots', 'Enable time-slot mode for booking links', 'Weekly working hours',
      'hours off', 'Holiday', '09:00', '2027-01-15 09:30 (Asia/Ho_Chi_Minh)', 'Slot held until 2026-12-31 16:00 (Asia/Ho_Chi_Minh)'];
    check('BookingSection en: lịch làm việc, khung giờ, giữ chỗ', enSlotChecks.every(x => en.includes(x)),
      enSlotChecks.filter(x => !en.includes(x)).join(' | '));
    check('BookingSection en: không có chữ Việt', !/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]/.test(en), (en.match(/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ].{0,60}/g) || []).join(' | '));
    ssrI18n.setLocale('vi');
    const vi = renderToStaticMarkup(createElement(mod.BookingSection, props));
    check('BookingSection vi đổi lại câu chữ', vi.includes('Đặt lịch chụp') && vi.includes('Chờ xác nhận') &&
      vi.includes('Tạo khách + buổi chụp') && vi.includes('Đã nhận cọc'));
    const viSlotChecks = ['Lịch làm việc', 'khung giờ', 'Khung làm việc trong tuần', 'Ngày', 'giờ nghỉ',
      'Đang giữ chỗ đến 2026-12-31 16:00 (Asia/Ho_Chi_Minh)'];
    check('BookingSection vi: lịch làm việc, khung giờ, giữ chỗ', viSlotChecks.every(x => vi.includes(x)),
      viSlotChecks.filter(x => !vi.includes(x)).join(' | '));
  } finally {
    await server.close();
  }
}

async function main() {
  await testController();
  await testApi();
  await testScreen();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed === 0 ? 0 : 1);
}

void main().catch(e => {
  console.error(e);
  process.exit(1);
});
