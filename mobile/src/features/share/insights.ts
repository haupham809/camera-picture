import { t } from '../../i18n';
import type { FeaturesApi, ShareInsightPhoto, ShareInsights } from '../api';
import { errorText } from '../../state/messages';
import { Observable } from '../../state/observable';

export interface AttentionRow {
  imageId: string;
  filename: string;
  opens: number;
  reopen: number;
  dwellMs: number;
}

export interface AttentionSummary {
  /** Ảnh xem lâu nhất trước. */
  longest: AttentionRow[];
  /** Ảnh chưa ai mở (opens = 0), giữ thứ tự album. */
  skipped: AttentionRow[];
  skippedCount: number;
  totalOpens: number;
  totalDwellMs: number;
}

/** Xếp ảnh theo mức chú ý để bảng "xem lâu nhất" và "bị bỏ qua" luôn cùng một luật. */
export function rankAttention(photos: readonly ShareInsightPhoto[], limit = 5): AttentionSummary {
  const rows: AttentionRow[] = photos.map(p => ({
    imageId: p.imageId,
    filename: p.filename ?? '',
    opens: p.opens,
    reopen: p.reopen,
    dwellMs: p.dwellMs,
  }));
  const longest = rows
    .filter(r => r.opens > 0 || r.dwellMs > 0)
    .sort((a, b) =>
      b.dwellMs - a.dwellMs || b.opens - a.opens ||
      a.filename.localeCompare(b.filename) || a.imageId.localeCompare(b.imageId))
    .slice(0, limit);
  const skippedAll = rows.filter(r => r.opens === 0);
  return {
    longest,
    skipped: skippedAll.slice(0, limit),
    skippedCount: skippedAll.length,
    totalOpens: rows.reduce((n, r) => n + r.opens, 0),
    totalDwellMs: rows.reduce((n, r) => n + r.dwellMs, 0),
  };
}

export function watchingText(count: number): string {
  return count <= 0 ? t('no_clients_viewing_right_now') : t('p0_clients_viewing', { p0: count });
}

export function formatDwell(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return t('p0_seconds', { p0: s });
  const m = Math.floor(s / 60);
  const rest = s % 60;
  return rest ? t('p0_minutes_p1_seconds', { p0: m, p1: rest }) : t('p0_minutes', { p0: m });
}

export function attentionLine(row: AttentionRow): string {
  const reopen = row.reopen > 0 ? t('replayed_p0', { p0: row.reopen }) : '';
  return t('p0_views_p1_p2', { p0: row.opens, p1: reopen, p2: formatDwell(row.dwellMs) });
}

export interface GuestInsightsState {
  report: ShareInsights | null;
  loading: boolean;
  error: string | null;
  updatedAt: number | null;
}

/** Tự làm mới khi màn hình đang mở để "Đang có N khách xem" không bị cũ. */
export const INSIGHTS_REFRESH_MS = 10000;

export class GuestInsights extends Observable<GuestInsightsState> {
  private running: Promise<void> | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private active = false;

  constructor(
    private readonly api: Pick<FeaturesApi, 'getShareInsights'>,
    private readonly shareId: string,
    private readonly now: () => number = () => Date.now(),
  ) {
    super({ report: null, loading: false, error: null, updatedAt: null });
  }

  reload(): Promise<void> {
    if (this.running) return this.running;
    if (this.getSnapshot().report === null) this.set({ loading: true, error: null });
    this.running = this.load().finally(() => {
      this.running = null;
    });
    return this.running;
  }

  private async load(): Promise<void> {
    try {
      const report = await this.api.getShareInsights(this.shareId);
      this.set({ report, loading: false, error: null, updatedAt: this.now() });
    } catch (e) {
      this.set({ loading: false, error: errorText(e) });
    }
  }

  watch(intervalMs = INSIGHTS_REFRESH_MS): void {
    this.active = true;
    this.schedule(intervalMs);
  }

  stop(): void {
    this.active = false;
    if (this.timer !== null) {
      clearTimeout(this.timer);
      this.timer = null;
    }
  }

  private schedule(intervalMs: number): void {
    if (!this.active || this.timer !== null) return;
    this.timer = setTimeout(() => {
      this.timer = null;
      if (!this.active) return;
      void this.reload().finally(() => this.schedule(intervalMs));
    }, intervalMs);
  }
}
