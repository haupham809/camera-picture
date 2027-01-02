import { t } from '../i18n';
import { toApiError } from '../api/client';
import type { StudioReport, StudioReportGroupBy } from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/**
 * Báo cáo doanh thu phía app: state/controller thuần (không import React) để kiểm
 * thử trong Node. Khoảng nhanh và gom nhóm tính theo NGÀY UTC để khớp đúng quy
 * ước của máy chủ (xem docs/studio-reports.md); máy chủ là phán quyết cuối.
 */

export type ReportRangeKind = 'this_month' | 'last_month' | 'quarter' | 'custom';
export type QuickRangeKind = Exclude<ReportRangeKind, 'custom'>;

export const REPORT_RANGE_KINDS: readonly ReportRangeKind[] = ['this_month', 'last_month', 'quarter', 'custom'];

export interface ReportRange {
  /** YYYY-MM-DD theo UTC. */
  from: string;
  to: string;
}

const DAY_MS = 86_400_000;
const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
const pad2 = (n: number): string => String(n).padStart(2, '0');

/** Ngày UTC dạng YYYY-MM-DD. */
export function reportDate(d: Date): string {
  return `${d.getUTCFullYear()}-${pad2(d.getUTCMonth() + 1)}-${pad2(d.getUTCDate())}`;
}

function utcDate(year: number, month: number, day: number): Date {
  return new Date(Date.UTC(year, month, day));
}

/** Khoảng nhanh theo tháng/quý UTC. Ngày `to` là ngày đầu kỳ kế tiếp (nửa mở). */
export function quickRange(kind: QuickRangeKind, now: Date): ReportRange {
  const y = now.getUTCFullYear();
  const m = now.getUTCMonth();
  switch (kind) {
    case 'last_month':
      return { from: reportDate(utcDate(y, m - 1, 1)), to: reportDate(utcDate(y, m, 1)) };
    case 'quarter': {
      const q = Math.floor(m / 3) * 3;
      return { from: reportDate(utcDate(y, q, 1)), to: reportDate(utcDate(y, q + 3, 1)) };
    }
    case 'this_month':
    default:
      return { from: reportDate(utcDate(y, m, 1)), to: reportDate(utcDate(y, m + 1, 1)) };
  }
}

function parseDay(s: string): number | null {
  if (!DATE_RE.test(s)) return null;
  const ms = Date.parse(`${s}T00:00:00Z`);
  if (!Number.isFinite(ms)) return null;
  // Ngày không tồn tại (vd 2026-02-31) bị Date cuộn sang tháng sau → từ chối.
  return reportDate(new Date(ms)) === s ? ms : null;
}

/** Cùng luật với ParseQuery phía Go: dạng ngày, from ≤ to, tối đa 366 ngày. */
export function validateReportRange(from: string, to: string): string | null {
  const f = parseDay(from.trim());
  const u = parseDay(to.trim());
  if (f === null || u === null) return t('reports_range_format');
  if (f > u) return t('reports_range_order');
  if ((u - f) / DAY_MS + 1 > 366) return t('reports_range_too_long');
  return null;
}

/** Kỳ ≤ 32 ngày gom theo ngày; dài hơn gom theo tháng cho biểu đồ gọn. */
export function groupByFor(from: string, to: string): StudioReportGroupBy {
  const f = parseDay(from);
  const u = parseDay(to);
  if (f === null || u === null) return 'day';
  return (u - f) / DAY_MS + 1 <= 32 ? 'day' : 'month';
}

export function reportRangeText(kind: ReportRangeKind): string {
  switch (kind) {
    case 'last_month':
      return t('reports_range_last_month');
    case 'quarter':
      return t('reports_range_quarter');
    case 'custom':
      return t('reports_range_custom');
    default:
      return t('reports_range_this_month');
  }
}

export function serviceKindText(kind: string): string {
  if (kind === 'print') return t('reports_service_print');
  if (kind === 'digital') return t('reports_service_digital');
  return kind;
}

/** Nhãn trục biểu đồ: ngày trong tháng (1..31) hoặc T1…T12 / M1…M12. */
export function bucketLabel(bucket: string, groupBy: StudioReportGroupBy): string {
  if (groupBy === 'month') {
    const m = Number(bucket.slice(5, 7));
    return Number.isFinite(m) && m > 0 ? t('reports_bucket_month', { p0: m }) : bucket;
  }
  const d = Number(bucket.slice(8, 10));
  return Number.isFinite(d) && d > 0 ? String(d) : bucket;
}

/** Chiều cao cột theo % (0..100); giá trị dương luôn có cột tối thiểu nhìn thấy được. */
export function barPercent(value: number, max: number): number {
  if (!(value > 0) || !(max > 0)) return 0;
  return Math.max(4, Math.round((value / max) * 100));
}

export function maxBucketRevenue(report: StudioReport | null): number {
  if (!report) return 0;
  return report.series.reduce((m, b) => Math.max(m, b.revenue), 0);
}

function reportErrorText(e: unknown): string {
  if ((e as { name?: unknown } | null)?.name === 'UserError') return (e as Error).message;
  const err = toApiError(e);
  switch (err.code) {
    case 'not_found':
      return t('reports_error_not_found');
    case 'forbidden':
      return t('reports_error_forbidden');
    case 'invalid_input':
      return t('reports_error_invalid');
    default:
      return errorText(e);
  }
}

export interface StudioReportState {
  ownerId: string | null;
  rangeKind: ReportRangeKind;
  /** Khoảng đang xem (YYYY-MM-DD UTC). */
  from: string;
  to: string;
  groupBy: StudioReportGroupBy;
  /** Hai ô nhập của chế độ tuỳ chọn. */
  customFrom: string;
  customTo: string;
  loading: boolean;
  loaded: boolean;
  loadedKey: string | null;
  report: StudioReport | null;
  error: string | null;
}

export const IDLE_STUDIO_REPORTS: StudioReportState = {
  ownerId: null, rangeKind: 'this_month', from: '', to: '', groupBy: 'day',
  customFrom: '', customTo: '', loading: false, loaded: false, loadedKey: null, report: null, error: null,
};

export interface StudioReportActions {
  load: (args: { ownerId: string; from: string; to: string; groupBy: StudioReportGroupBy }) => Promise<StudioReport>;
}

export class StudioReportController extends Observable<StudioReportState> {
  private generation = 0;
  private inflightKey: string | null = null;

  constructor(
    private readonly actions: StudioReportActions | null,
    private readonly now: () => Date = () => new Date(),
  ) {
    super(IDLE_STUDIO_REPORTS);
  }

  reset(): void {
    this.generation++;
    this.inflightKey = null;
    this.set(IDLE_STUDIO_REPORTS);
  }

  /** Vào màn hình báo cáo của studio ownerId: studio mới thì về khoảng tháng này, rồi tải. */
  async open(ownerId: string): Promise<void> {
    if (!this.actions || !ownerId) return;
    const cur = this.getSnapshot();
    if (cur.ownerId !== ownerId) {
      const r = quickRange('this_month', this.now());
      this.set({
        ownerId, rangeKind: 'this_month', from: r.from, to: r.to, groupBy: groupByFor(r.from, r.to),
        customFrom: r.from, customTo: r.to, report: null, loaded: false, loadedKey: null, error: null,
      });
    }
    await this.reload();
  }

  async reload(): Promise<void> {
    const { ownerId, from, to, groupBy } = this.getSnapshot();
    if (!this.actions || !ownerId || !from || !to) return;
    const key = `${ownerId}|${from}|${to}|${groupBy}`;
    if (this.inflightKey === key) return;
    this.inflightKey = key;
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const report = await this.actions.load({ ownerId, from, to, groupBy });
      if (mine !== this.generation) return;
      this.inflightKey = null;
      this.set({ loading: false, loaded: true, loadedKey: key, report, error: null });
    } catch (e) {
      if (mine !== this.generation) return;
      this.inflightKey = null;
      this.set({ loading: false, loaded: true, error: reportErrorText(e) });
    }
  }

  async selectRange(kind: ReportRangeKind): Promise<void> {
    if (kind === 'custom') {
      this.set({ rangeKind: 'custom', error: null });
      return;
    }
    const r = quickRange(kind, this.now());
    this.set({
      rangeKind: kind, from: r.from, to: r.to, groupBy: groupByFor(r.from, r.to),
      customFrom: r.from, customTo: r.to, error: null,
    });
    await this.reload();
  }

  setCustomFrom(value: string): void {
    this.set({ customFrom: value });
  }

  setCustomTo(value: string): void {
    this.set({ customTo: value });
  }

  /** Áp khoảng tuỳ chọn sau khi kiểm cùng luật máy chủ; sai thì báo lỗi, giữ báo cáo cũ. */
  async applyCustom(): Promise<void> {
    const { customFrom, customTo } = this.getSnapshot();
    const from = customFrom.trim();
    const to = customTo.trim();
    const problem = validateReportRange(from, to);
    if (problem) {
      this.set({ error: problem });
      return;
    }
    this.set({
      rangeKind: 'custom', from, to, groupBy: groupByFor(from, to), customFrom: from, customTo: to, error: null,
    });
    await this.reload();
  }
}
