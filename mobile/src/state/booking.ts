import { t, type MessageKey } from '../i18n';
import { toApiError, type ApiError } from '../api/client';
import type {
  BookingAvailability,
  BookingAvailabilityInput,
  BookingBlackoutInput,
  BookingConvertResult,
  BookingLink,
  BookingPackage,
  BookingPackageInput,
  BookingRequest,
  BookingRequestStatus,
  BookingSettings,
  BookingSettingsInput,
  BookingWorkingHourInput,
  CreatedBookingLink,
} from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/**
 * Đặt lịch buổi chụp có cọc: kiểm dữ liệu (khớp luật Go), trạng thái yêu cầu và
 * controller thuần không React để kiểm thử trong Node. Máy chủ vẫn là phán quyết cuối.
 */

export const EMPTY_BOOKING_SETTINGS: BookingSettings = {
  bankBin: '', bankAccount: '', bankAccountName: '', message: '',
};

/** Mặc định khớp DefaultAvailability phía Go: chế độ tự do, giờ Việt Nam, giữ chỗ 24 giờ. */
export const EMPTY_BOOKING_AVAILABILITY: BookingAvailability = {
  timezone: 'Asia/Ho_Chi_Minh', stepMinutes: 60, capacity: 1, holdHours: 24, daysAhead: 14,
  slotsEnabled: false, workingHours: [], blackouts: [],
};

const BIN_RE = /^[0-9]{6}$/;
const ACCOUNT_RE = /^[0-9]{6,19}$/;
const CLOCK_RE = /^([01][0-9]|2[0-3]):[0-5][0-9]$/;
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

export function bookingClockMinutes(v: string): number | null {
  const s = v.trim();
  if (!CLOCK_RE.test(s)) return null;
  return Number.parseInt(s.slice(0, 2), 10) * 60 + Number.parseInt(s.slice(3, 5), 10);
}

export function bookingMinutesClock(min: number): string {
  const v = Math.max(0, Math.min(1440, Math.trunc(Number(min) || 0)));
  return `${String(Math.floor(v / 60)).padStart(2, '0')}:${String(v % 60).padStart(2, '0')}`;
}

/** Cùng luật với ValidateAvailability phía Go; trả câu lỗi đã dịch hoặc null. */
export function bookingAvailabilityProblem(input: BookingAvailabilityInput): string | null {
  const tz = input.timezone.trim();
  if (!tz || tz.length > 64 || tz.toLowerCase() === 'local') return t('booking_avail_problem_timezone');
  if (!Number.isInteger(input.stepMinutes) || input.stepMinutes < 15 || input.stepMinutes > 240 || input.stepMinutes % 15 !== 0) {
    return t('booking_avail_problem_step');
  }
  if (!Number.isInteger(input.capacity) || input.capacity < 1 || input.capacity > 20) return t('booking_avail_problem_capacity');
  if (!Number.isInteger(input.holdHours) || input.holdHours < 1 || input.holdHours > 168) return t('booking_avail_problem_hold');
  if (!Number.isInteger(input.daysAhead) || input.daysAhead < 1 || input.daysAhead > 60) return t('booking_avail_problem_days');
  if (input.workingHours.length > 50) return t('booking_avail_problem_hours');
  const hours: { weekday: number; start: number; end: number }[] = [];
  for (const wh of input.workingHours) {
    if (!Number.isInteger(wh.weekday) || wh.weekday < 1 || wh.weekday > 7) return t('booking_avail_problem_weekday');
    const start = bookingClockMinutes(wh.startTime);
    const end = bookingClockMinutes(wh.endTime);
    if (start === null || end === null) return t('booking_avail_problem_clock');
    if (start >= end) return t('booking_avail_problem_range');
    hours.push({ weekday: wh.weekday, start, end });
  }
  hours.sort((a, b) => a.weekday - b.weekday || a.start - b.start || a.end - b.end);
  for (let i = 1; i < hours.length; i++) {
    const cur = hours.at(i);
    const prev = hours.at(i - 1);
    if (cur && prev && cur.weekday === prev.weekday && cur.start < prev.end) {
      return t('booking_avail_problem_overlap');
    }
  }
  if (input.blackouts.length > 200) return t('booking_avail_problem_blackouts');
  for (const b of input.blackouts) {
    if (!DATE_RE.test(b.date.trim())) return t('booking_avail_problem_blackout_date');
    const st = b.startTime.trim();
    const en = b.endTime.trim();
    if (st === '' && en === '') {
      // nghỉ cả ngày
    } else if (st === '' || en === '') {
      return t('booking_avail_problem_blackout_time');
    } else {
      const start = bookingClockMinutes(st);
      const end = bookingClockMinutes(en);
      if (start === null || end === null || start >= end) return t('booking_avail_problem_blackout_time');
    }
    if (b.reason.trim().length > 120) return t('booking_avail_problem_blackout_reason');
  }
  return null;
}

/** Chuẩn hoá cấu hình về thân PUT (bỏ id máy chủ trả về, trim chuỗi). */
export function toBookingAvailabilityInput(a: BookingAvailability): BookingAvailabilityInput {
  return {
    timezone: a.timezone.trim(),
    stepMinutes: a.stepMinutes,
    capacity: a.capacity,
    holdHours: a.holdHours,
    daysAhead: a.daysAhead,
    slotsEnabled: a.slotsEnabled,
    workingHours: a.workingHours.map((w): BookingWorkingHourInput => ({
      weekday: w.weekday, startTime: w.startTime.trim(), endTime: w.endTime.trim(),
    })),
    blackouts: a.blackouts.map((b): BookingBlackoutInput => ({
      date: b.date.trim(), startTime: (b.startTime || '').trim(), endTime: (b.endTime || '').trim(), reason: (b.reason || '').trim(),
    })),
  };
}

const BOOKING_WEEKDAY_KEYS: Record<number, MessageKey> = {
  1: 'booking_weekday_1', 2: 'booking_weekday_2', 3: 'booking_weekday_3', 4: 'booking_weekday_4',
  5: 'booking_weekday_5', 6: 'booking_weekday_6', 7: 'booking_weekday_7',
};

export function bookingWeekdayKey(weekday: number): MessageKey {
  return BOOKING_WEEKDAY_KEYS[weekday] ?? 'booking_weekday_1';
}

const BOOKING_HOLD_KEYS: Record<string, MessageKey> = {
  held: 'booking_hold_held',
  expired: 'booking_hold_expired',
  confirmed: 'booking_hold_confirmed',
  released: 'booking_hold_released',
};

/** Dòng trạng thái giữ chỗ của yêu cầu theo khung; null với yêu cầu tự do. */
export function bookingHoldLine(req: Pick<BookingRequest, 'holdState' | 'holdExpiresLocal' | 'holdExpiresAt' | 'slotTimezone'>): string | null {
  const key = req.holdState ? BOOKING_HOLD_KEYS[req.holdState] : undefined;
  if (!key) return null;
  if (req.holdState === 'held') {
    return t(key, { p0: req.holdExpiresLocal || req.holdExpiresAt || '', p1: req.slotTimezone || '' });
  }
  return t(key);
}

/** Cùng luật với ValidatePackage phía Go; trả câu lỗi đã dịch hoặc null. */
export function bookingPackageProblem(input: BookingPackageInput): string | null {
  const name = input.name.trim();
  if (!name) return t('booking_package_problem_name');
  if (name.length > 80) return t('booking_package_problem_name');
  if (input.description.length > 500) return t('booking_package_problem_description');
  if (!Number.isInteger(input.durationMinutes) || input.durationMinutes < 15 || input.durationMinutes > 1440) {
    return t('booking_package_problem_duration');
  }
  if (!Number.isInteger(input.price) || input.price < 0 || input.price > 100_000_000) {
    return t('booking_package_problem_price');
  }
  if (!Number.isInteger(input.deposit) || input.deposit < 0 || input.deposit > input.price) {
    return t('booking_package_problem_deposit');
  }
  return null;
}

/** Cùng luật với ValidateSettings phía Go. */
export function bookingSettingsProblem(input: BookingSettingsInput): string | null {
  const bin = input.bankBin.trim();
  if (bin !== '' && (!BIN_RE.test(bin) || bin === '000000')) return t('booking_settings_problem_bin');
  const acct = input.bankAccount.trim();
  if (acct !== '' && !ACCOUNT_RE.test(acct)) return t('booking_settings_problem_account');
  const name = input.bankAccountName.trim();
  if (name.length > 50) return t('booking_settings_problem_name');
  if (input.message.length > 300) return t('booking_settings_problem_message');
  const partial = (bin !== '' || acct !== '' || name !== '') && (bin === '' || acct === '' || name === '');
  if (partial) return t('booking_settings_problem_bank');
  return null;
}

/** Trùng bảng chuyển trạng thái của backend/internal/booking/booking.go. */
export function canTransitionBookingRequest(from: BookingRequestStatus, to: BookingRequestStatus): boolean {
  switch (from) {
    case 'pending':
      return to === 'confirmed' || to === 'cancelled';
    case 'confirmed':
      return to === 'completed' || to === 'cancelled';
    default:
      return false;
  }
}

export type BookingActionStatus = 'confirmed' | 'completed' | 'cancelled';

export function nextBookingStatuses(from: BookingRequestStatus): BookingActionStatus[] {
  return (['confirmed', 'completed', 'cancelled'] as const).filter(to => canTransitionBookingRequest(from, to));
}

const BOOKING_STATUS_KEYS = {
  pending: 'booking_request_status_pending',
  confirmed: 'booking_request_status_confirmed',
  cancelled: 'booking_request_status_cancelled',
  completed: 'booking_request_status_completed',
} as const;

const BOOKING_ACTION_KEYS = {
  confirmed: 'booking_request_action_confirm',
  completed: 'booking_request_action_complete',
  cancelled: 'booking_request_action_cancel',
} as const;

export type BookingStatusKey = (typeof BOOKING_STATUS_KEYS)[BookingRequestStatus];
export type BookingActionKey = (typeof BOOKING_ACTION_KEYS)['confirmed' | 'completed' | 'cancelled'];

export function bookingStatusKey(status: BookingRequestStatus): BookingStatusKey {
  return BOOKING_STATUS_KEYS[status] ?? BOOKING_STATUS_KEYS.pending;
}

export function bookingActionKey(status: BookingActionStatus): BookingActionKey {
  return BOOKING_ACTION_KEYS[status];
}

export function formatBookingVnd(n: number): string {
  const v = Math.max(0, Math.trunc(Number(n) || 0));
  return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
}

export function bookingCustomerLine(req: Pick<BookingRequest, 'customer'>): string {
  const c = req.customer;
  return [c.name, c.phone, c.email].filter(Boolean).join(' · ');
}

export function bookingRequestWhen(req: Pick<BookingRequest, 'desiredDate' | 'desiredTime' | 'slotTimezone'>): string {
  const base = req.desiredTime ? `${req.desiredDate} ${req.desiredTime}` : req.desiredDate;
  return req.slotTimezone ? `${base} (${req.slotTimezone})` : base;
}

export function bookingPackageSummary(p: Pick<BookingPackage, 'price' | 'deposit' | 'durationMinutes'>): string {
  return `${t('booking_vnd', { p0: formatBookingVnd(p.price) })} · ${p.durationMinutes} · ${t('booking_vnd', { p0: formatBookingVnd(p.deposit) })}`;
}

function bookingErrorText(e: unknown): string {
  return errorText(e);
}

export interface BookingApi {
  getBookingSettings(): Promise<BookingSettings>;
  putBookingSettings(input: BookingSettingsInput): Promise<BookingSettings>;
  getBookingAvailability(): Promise<BookingAvailability>;
  putBookingAvailability(input: BookingAvailabilityInput): Promise<BookingAvailability>;
  listBookingPackages(): Promise<BookingPackage[]>;
  createBookingPackage(input: BookingPackageInput): Promise<BookingPackage>;
  updateBookingPackage(id: string, input: BookingPackageInput): Promise<BookingPackage>;
  deleteBookingPackage(id: string): Promise<void>;
  listBookingLinks(): Promise<BookingLink[]>;
  createBookingLink(opts?: { title?: string; expiresInDays?: number }): Promise<CreatedBookingLink>;
  updateBookingLink(id: string, patch: { title?: string; enabled?: boolean }): Promise<BookingLink>;
  revokeBookingLink(id: string): Promise<void>;
  listBookingRequests(filter?: { linkId?: string; clientId?: string; sessionId?: string }): Promise<BookingRequest[]>;
  setBookingRequestStatus(id: string, status: BookingRequestStatus): Promise<BookingRequest>;
  setBookingRequestDeposit(id: string, paid: boolean, reference?: string): Promise<BookingRequest>;
  convertBookingRequest(id: string): Promise<BookingConvertResult>;
}

export interface BookingState {
  settings: BookingSettings;
  settingsLoading: boolean;
  settingsLoaded: boolean;
  settingsSaving: boolean;
  availability: BookingAvailability;
  availabilityLoading: boolean;
  availabilityLoaded: boolean;
  availabilitySaving: boolean;
  packages: readonly BookingPackage[];
  packagesLoading: boolean;
  packagesLoaded: boolean;
  links: readonly BookingLink[];
  linksLoading: boolean;
  requests: readonly BookingRequest[];
  requestsLoading: boolean;
  requestsLoaded: boolean;
  /** Khoá bận đang chạy: `pkg:save`, `pkg:<id>`, `link:create`, `link:<id>`, `req:<id>:status|deposit|convert`. */
  busyKey: string | null;
  error: string | null;
  /** URL link vừa tạo (token chỉ có một lần) để hiện và sao chép/chia sẻ. */
  linkUrl: string;
  lastConvert: { requestId: string; clientId: string; sessionId: string; created: boolean } | null;
}

export const IDLE_BOOKING: BookingState = {
  settings: EMPTY_BOOKING_SETTINGS,
  settingsLoading: false,
  settingsLoaded: false,
  settingsSaving: false,
  availability: EMPTY_BOOKING_AVAILABILITY,
  availabilityLoading: false,
  availabilityLoaded: false,
  availabilitySaving: false,
  packages: [],
  packagesLoading: false,
  packagesLoaded: false,
  links: [],
  linksLoading: false,
  requests: [],
  requestsLoading: false,
  requestsLoaded: false,
  busyKey: null,
  error: null,
  linkUrl: '',
  lastConvert: null,
};

/** Trạng thái + thao tác khu đặt lịch trong Cài đặt; không import React. */
export class BookingController extends Observable<BookingState> {
  private generation = 0;

  constructor(private readonly client: BookingApi | null) {
    super(IDLE_BOOKING);
  }

  reset(): void {
    this.generation++;
    this.set(IDLE_BOOKING);
  }

  async reload(): Promise<void> {
    if (!this.client) return;
    const mine = ++this.generation;
    this.set({
      settingsLoading: true, availabilityLoading: true, packagesLoading: true, linksLoading: true, requestsLoading: true, error: null,
    });
    try {
      const [settings, availability, packages, links, requests] = await Promise.all([
        this.client.getBookingSettings(),
        this.client.getBookingAvailability(),
        this.client.listBookingPackages(),
        this.client.listBookingLinks(),
        this.client.listBookingRequests(),
      ]);
      if (mine !== this.generation) return;
      this.set({
        settings: settings ?? EMPTY_BOOKING_SETTINGS,
        settingsLoading: false, settingsLoaded: true,
        availability: { ...EMPTY_BOOKING_AVAILABILITY, ...availability },
        availabilityLoading: false, availabilityLoaded: true,
        packages, packagesLoading: false, packagesLoaded: true,
        links, linksLoading: false,
        requests, requestsLoading: false, requestsLoaded: true,
        error: null,
      });
    } catch (e) {
      if (mine !== this.generation) return;
      this.set({
        settingsLoading: false, settingsLoaded: true, availabilityLoading: false, availabilityLoaded: true,
        packagesLoading: false, packagesLoaded: true,
        linksLoading: false, requestsLoading: false, requestsLoaded: true, error: errorText(e),
      });
    }
  }

  /** Lưu cấu hình ngân hàng/lời nhắn; ném lỗi để form giữ nội dung đã nhập. */
  async saveSettings(input: BookingSettingsInput): Promise<BookingSettings> {
    if (!this.client) throw new Error(t('booking_busy'));
    const problem = bookingSettingsProblem(input);
    if (problem) throw new Error(problem);
    this.set({ settingsSaving: true, error: null });
    try {
      const saved = await this.client.putBookingSettings({
        bankBin: input.bankBin.trim(),
        bankAccount: input.bankAccount.trim(),
        bankAccountName: input.bankAccountName.trim(),
        message: input.message.trim(),
      });
      this.set({ settings: { ...EMPTY_BOOKING_SETTINGS, ...saved }, settingsLoaded: true });
      return saved;
    } catch (e) {
      this.set({ error: errorText(e) });
      throw e;
    } finally {
      this.set({ settingsSaving: false });
    }
  }

  /** Lưu lịch làm việc, khoảng giờ, ngày nghỉ và chế độ chọn khung; ném lỗi để form giữ nội dung. */
  async saveAvailability(input: BookingAvailabilityInput): Promise<BookingAvailability> {
    if (!this.client) throw new Error(t('booking_busy'));
    const problem = bookingAvailabilityProblem(input);
    if (problem) throw new Error(problem);
    this.set({ availabilitySaving: true, error: null });
    try {
      const saved = await this.client.putBookingAvailability(toBookingAvailabilityInput(input));
      const availability = { ...EMPTY_BOOKING_AVAILABILITY, ...saved };
      this.set({ availability, availabilityLoaded: true });
      return availability;
    } catch (e) {
      this.set({ error: errorText(e) });
      throw e;
    } finally {
      this.set({ availabilitySaving: false });
    }
  }

  async savePackage(input: BookingPackageInput, id?: string): Promise<BookingPackage> {
    if (!this.client) throw new Error(t('booking_busy'));
    const problem = bookingPackageProblem(input);
    if (problem) throw new Error(problem);
    const body: BookingPackageInput = {
      name: input.name.trim(), description: input.description.trim(),
      durationMinutes: input.durationMinutes, price: input.price, deposit: input.deposit, active: input.active,
    };
    return this.run(id ? `pkg:${id}` : 'pkg:save', async () => {
      const saved = id ? await this.client!.updateBookingPackage(id, body) : await this.client!.createBookingPackage(body);
      const cur = this.getSnapshot().packages;
      const packages = cur.some(p => p.id === saved.id)
        ? cur.map(p => (p.id === saved.id ? saved : p))
        : [...cur, saved];
      this.set({ packages, packagesLoaded: true });
      return saved;
    });
  }

  async removePackage(id: string): Promise<void> {
    if (!this.client) return;
    await this.run(`pkg:${id}`, async () => {
      await this.client!.deleteBookingPackage(id);
      this.set({ packages: this.getSnapshot().packages.filter(p => p.id !== id) });
    });
  }

  async createLink(title: string, expiresInDays: number): Promise<CreatedBookingLink> {
    if (!this.client) throw new Error(t('booking_busy'));
    return this.run('link:create', async () => {
      const created = await this.client!.createBookingLink({ title: title.trim(), expiresInDays });
      this.set({ links: [created, ...this.getSnapshot().links], linkUrl: created.url });
      return created;
    });
  }

  async setLinkEnabled(link: BookingLink, enabled: boolean): Promise<void> {
    if (!this.client) return;
    await this.run(`link:${link.id}`, async () => {
      const saved = await this.client!.updateBookingLink(link.id, { enabled });
      this.set({ links: this.getSnapshot().links.map(l => (l.id === saved.id ? saved : l)) });
    });
  }

  async revokeLink(link: BookingLink): Promise<void> {
    if (!this.client) return;
    await this.run(`link:${link.id}`, async () => {
      await this.client!.revokeBookingLink(link.id);
      const links = await this.client!.listBookingLinks();
      this.set({ links });
    });
  }

  async reloadRequests(): Promise<void> {
    if (!this.client) return;
    this.set({ requestsLoading: true });
    try {
      const requests = await this.client.listBookingRequests();
      this.set({ requests, requestsLoading: false, requestsLoaded: true });
    } catch (e) {
      this.set({ requestsLoading: false, error: errorText(e) });
    }
  }

  async setStatus(req: BookingRequest, to: BookingRequestStatus): Promise<void> {
    if (!this.client || this.getSnapshot().busyKey !== null) return;
    if (!canTransitionBookingRequest(req.status, to)) return;
    await this.run(`req:${req.id}:status`, async () => {
      const updated = await this.client!.setBookingRequestStatus(req.id, to);
      this.replaceRequest(updated);
    });
  }

  async setDeposit(req: BookingRequest, paid: boolean, reference = ''): Promise<void> {
    if (!this.client || this.getSnapshot().busyKey !== null) return;
    await this.run(`req:${req.id}:deposit`, async () => {
      const updated = await this.client!.setBookingRequestDeposit(req.id, paid, reference);
      this.replaceRequest(updated);
    });
  }

  /** Tạo khách + buổi chụp từ yêu cầu; bấm lại không nhân bản (máy chủ idempotent). */
  async convert(req: BookingRequest): Promise<void> {
    if (!this.client || this.getSnapshot().busyKey !== null) return;
    await this.run(`req:${req.id}:convert`, async () => {
      const res = await this.client!.convertBookingRequest(req.id);
      this.replaceRequest(res.request);
      this.set({
        lastConvert: {
          requestId: res.request.id,
          clientId: res.client?.ID ?? res.request.clientId ?? '',
          sessionId: res.session?.ID ?? res.request.sessionId ?? '',
          created: !!res.created,
        },
      });
    });
  }

  private replaceRequest(updated: BookingRequest): void {
    const cur = this.getSnapshot().requests;
    this.set({
      requests: cur.some(r => r.id === updated.id)
        ? cur.map(r => (r.id === updated.id ? updated : r))
        : [updated, ...cur],
    });
  }

  private async run<T>(key: string, fn: () => Promise<T>): Promise<T> {
    if (this.getSnapshot().busyKey !== null) throw new Error(t('booking_busy'));
    this.set({ busyKey: key, error: null });
    try {
      return await fn();
    } catch (e) {
      const problem = e instanceof Error && e.name === 'UserError' ? e.message : bookingErrorText(e);
      this.set({ error: problem });
      throw e;
    } finally {
      this.set({ busyKey: null });
    }
  }
}

/** ApiError đã chuẩn hoá để giao diện đọc mã lỗi nếu cần. */
export function bookingApiErrorCode(e: unknown): ApiError['code'] {
  return toApiError(e).code;
}
