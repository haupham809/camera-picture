import { t } from '../i18n';
import { toApiError } from '../api/client';
import type {
  AlbumLayoutJob,
  AlbumLayoutMissing,
  AlbumLayoutOrder,
  AlbumLayoutResult,
  AlbumLayoutSize,
  AlbumLayoutSpec,
  AlbumLayoutSummary,
  AlbumLayoutWarning,
  FeaturesApi,
} from '../features/api';
import { pollJobs, type PollOptions, type PollOutcome, type TrackedJob } from '../features/export/jobs';
import { errorText } from './messages';
import { Observable } from './observable';

/**
 * Dàn trang album in: state và controller thuần, không import React.
 *
 * Luật bố cục và xuất PDF nằm ở backend/internal/albumlayout — client chỉ gửi
 * lựa chọn, hiện tóm tắt máy chủ trả về và theo dõi việc. Sửa luật ở backend thì
 * không phải chép lại ở đây.
 */

export const ALBUM_LAYOUT = {
  defaultSize: '20x20' as AlbumLayoutSize,
  sizes: ['20x20', '30x30', '30x20', '20x30'] as const satisfies readonly AlbumLayoutSize[],
  defaultPerPage: 0,
  maxPerPage: 4,
  maxBlankPages: 20,
  defaultMinRating: 0,
  defaultOrder: 'capture' as AlbumLayoutOrder,
  maxImages: 150,
  cropWarnPercent: 30,
  defaultDpi: 300,
  artifactHours: 24,
} as const;

export interface AlbumLayoutDraft {
  size: AlbumLayoutSize;
  cover: boolean;
  /** 0 = tự động, 1..4 = số ảnh mỗi trang. */
  perPage: number;
  minRating: number;
  flaggedOnly: boolean;
  order: AlbumLayoutOrder;
  blankPages: number;
}

export const EMPTY_ALBUM_LAYOUT_DRAFT: AlbumLayoutDraft = {
  size: ALBUM_LAYOUT.defaultSize,
  cover: false,
  perPage: ALBUM_LAYOUT.defaultPerPage,
  minRating: ALBUM_LAYOUT.defaultMinRating,
  flaggedOnly: false,
  order: ALBUM_LAYOUT.defaultOrder,
  blankPages: 0,
};

/** Đổi draft thành body gửi server; bỏ trường vắng để server dùng mặc định. */
export function albumLayoutSpec(d: AlbumLayoutDraft): AlbumLayoutSpec {
  return {
    size: d.size,
    ...(d.cover ? { cover: true } : {}),
    perPage: d.perPage,
    minRating: d.minRating,
    ...(d.flaggedOnly ? { flaggedOnly: true } : {}),
    ...(d.order !== ALBUM_LAYOUT.defaultOrder ? { order: d.order } : {}),
    ...(d.blankPages > 0 ? { blankPages: d.blankPages } : {}),
  };
}

/** Kiểm form trước khi gửi; trả câu giải thích hoặc null. */
export function albumLayoutProblem(d: AlbumLayoutDraft): string | null {
  if (!(ALBUM_LAYOUT.sizes as readonly string[]).includes(d.size)) {
    return t('album_size_invalid');
  }
  if (!Number.isInteger(d.perPage) || d.perPage < 0 || d.perPage > ALBUM_LAYOUT.maxPerPage) {
    return t('album_per_page_invalid_p0_p1', { p0: 0, p1: ALBUM_LAYOUT.maxPerPage });
  }
  if (!Number.isInteger(d.minRating) || d.minRating < 0 || d.minRating > 5) {
    return t('album_rating_invalid');
  }
  if (!Number.isInteger(d.blankPages) || d.blankPages < 0 || d.blankPages > ALBUM_LAYOUT.maxBlankPages) {
    return t('album_blank_pages_invalid_p0', { p0: ALBUM_LAYOUT.maxBlankPages });
  }
  if (!['capture', 'filename', 'rating'].includes(d.order)) {
    return t('album_order_invalid');
  }
  return null;
}

/** Tên file PDF gợi ý: theo tên buổi chụp, bỏ ký tự cấm như tên bảng ghép. */
export function albumLayoutFileName(sessionName: string): string {
  const clean = sessionName.replace(/[\\/:*?"<>|\u0000-\u001f]/g, ' ').trim();
  const base = Array.from(clean).slice(0, 60).join('').trim() || 'hfoto';
  return t('p0_album_layout_pdf', { p0: base });
}

/** Câu giải thích ảnh thiếu theo mã ổn định; mã lạ giữ câu server gửi. */
export function albumMissingReasonText(m: Pick<AlbumLayoutMissing, 'code' | 'reason'>): string {
  switch (m.code) {
    case 'no_source':
      return t('album_missing_no_source');
    case 'no_dimensions':
      return t('album_missing_no_dimensions');
    case 'not_found':
      return t('album_missing_not_found');
    case 'render':
      return t('album_missing_render');
    default:
      return m.reason;
  }
}

function normalizeMissing(raw: unknown): AlbumLayoutMissing[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw.map(item => {
    const m = (item ?? {}) as Partial<AlbumLayoutMissing>;
    return {
      imageId: typeof m.imageId === 'string' ? m.imageId : '',
      filename: typeof m.filename === 'string' ? m.filename : '',
      code: typeof m.code === 'string' ? m.code : '',
      reason: typeof m.reason === 'string' ? m.reason : '',
    };
  });
}

function normalizeWarnings(raw: unknown): AlbumLayoutWarning[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  return raw.map(item => {
    const w = (item ?? {}) as Partial<AlbumLayoutWarning>;
    return {
      imageId: typeof w.imageId === 'string' ? w.imageId : '',
      filename: typeof w.filename === 'string' ? w.filename : '',
      page: typeof w.page === 'number' ? w.page : 0,
      cropPercent: typeof w.cropPercent === 'number' ? w.cropPercent : 0,
    };
  });
}

/** Đọc result của việc dàn trang từ JSON thô của server. */
export function parseAlbumLayoutResult(raw: unknown): AlbumLayoutResult {
  const r = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const out: AlbumLayoutResult = {};
  if (typeof r.storageKey === 'string' && r.storageKey) out.storageKey = r.storageKey;
  if (typeof r.byteSize === 'number') out.byteSize = r.byteSize;
  if (typeof r.pageCount === 'number') out.pageCount = r.pageCount;
  if (typeof r.physicalPages === 'number') out.physicalPages = r.physicalPages;
  if (typeof r.perPage === 'number') out.perPage = r.perPage;
  const missing = normalizeMissing(r.missing);
  if (missing) out.missing = missing;
  const warnings = normalizeWarnings(r.warnings);
  if (warnings) out.warnings = warnings;
  return out;
}

export type AlbumLayoutStatus = 'idle' | 'queued' | 'running' | 'done' | 'failed';

export interface AlbumLayoutState {
  draft: AlbumLayoutDraft;
  preview: AlbumLayoutSummary | null;
  previewing: boolean;
  previewError: string | null;
  /** false khi máy chủ trả 501 not_configured: ẩn cả thẻ. */
  enabled: boolean;
  jobId: string | null;
  status: AlbumLayoutStatus;
  error: string | null;
  result: AlbumLayoutResult | null;
  outcome: PollOutcome | null;
}

export const IDLE_ALBUM_LAYOUT: AlbumLayoutState = {
  draft: EMPTY_ALBUM_LAYOUT_DRAFT,
  preview: null,
  previewing: false,
  previewError: null,
  enabled: true,
  jobId: null,
  status: 'idle',
  error: null,
  result: null,
  outcome: null,
};

export type AlbumLayoutApi = Pick<
  FeaturesApi,
  'previewAlbumLayout' | 'createAlbumLayout' | 'getAlbumLayoutJob'
>;

export class AlbumLayoutController extends Observable<AlbumLayoutState> {
  private previewSeq = 0;
  private runSeq = 0;
  private abort: AbortController | null = null;

  constructor(
    private readonly api: AlbumLayoutApi,
    private readonly sessionId: string,
    /** Chỉ để test khỏi phải chờ thật. */
    private readonly poll: Pick<PollOptions, 'sleep' | 'initialDelayMs' | 'maxDelayMs'> = {},
  ) {
    super(IDLE_ALBUM_LAYOUT);
  }

  /** Đổi lựa chọn: bỏ tóm tắt cũ và dừng theo dõi lượt cũ (máy chủ vẫn chạy tiếp). */
  update(patch: Partial<AlbumLayoutDraft>): void {
    this.previewSeq++;
    this.stop();
    this.set({
      draft: { ...this.getSnapshot().draft, ...patch },
      preview: null,
      previewing: false,
      previewError: null,
      jobId: null,
      status: 'idle',
      error: null,
      result: null,
      outcome: null,
    });
  }

  /** Xin tóm tắt bố cục; lượt trả về muộn của lựa chọn cũ bị bỏ. */
  async preview(): Promise<void> {
    const snap = this.getSnapshot();
    if (!snap.enabled) return;
    const problem = albumLayoutProblem(snap.draft);
    if (problem) {
      this.set({ preview: null, previewing: false, previewError: problem });
      return;
    }
    const seq = ++this.previewSeq;
    this.set({ previewing: true, previewError: null });
    try {
      const preview = await this.api.previewAlbumLayout(this.sessionId, albumLayoutSpec(snap.draft));
      if (seq !== this.previewSeq) return;
      this.set({ preview, previewing: false, previewError: null });
    } catch (e) {
      if (seq !== this.previewSeq) return;
      const err = toApiError(e);
      if (err.isNotConfigured) {
        this.set({ enabled: false, previewing: false, preview: null, previewError: null });
        return;
      }
      this.set({ previewing: false, previewError: errorText(err) });
    }
  }

  /** Xếp việc dàn trang rồi theo dõi tới khi PDF xong. */
  async start(): Promise<void> {
    const snap = this.getSnapshot();
    if (!snap.enabled) return;
    const problem = albumLayoutProblem(snap.draft);
    if (problem) {
      this.set({ error: problem });
      return;
    }
    const run = ++this.runSeq;
    this.stop();
    this.set({ error: null, result: null, jobId: null, status: 'queued', outcome: null });
    try {
      const made = await this.api.createAlbumLayout(this.sessionId, albumLayoutSpec(snap.draft));
      if (run !== this.runSeq) return;
      const { jobId, status, ...summary } = made;
      this.set({ jobId, status, preview: summary });
      void this.track(run, jobId);
    } catch (e) {
      if (run !== this.runSeq) return;
      const err = toApiError(e);
      if (err.isNotConfigured) {
        this.set({ enabled: false, status: 'idle', error: null });
        return;
      }
      const msg = err.code === 'conflict' ? t('album_no_photos_match') : errorText(err);
      this.set({ status: 'idle', error: msg });
    }
  }

  /** Chỉ dừng theo dõi; máy chủ vẫn dàn trang tiếp. */
  stop(): void {
    this.abort?.abort();
    this.abort = null;
  }

  private async track(run: number, jobId: string): Promise<void> {
    if (!jobId) {
      this.set({ status: 'failed', error: t('album_layout_failed') });
      return;
    }
    const abort = (this.abort = new AbortController());
    const getJob = async (id: string) => {
      const j: AlbumLayoutJob = await this.api.getAlbumLayoutJob(id);
      return {
        id: j.id,
        kind: j.kind,
        status: j.status,
        error: j.error,
        imageId: '',
        result: j.result as unknown as Record<string, unknown> | undefined,
      };
    };
    const res = await pollJobs(getJob, [jobId], {
      ...this.poll,
      signal: abort.signal,
      onUpdate: fresh => {
        if (run !== this.runSeq) return;
        const job = fresh[0];
        if (job) this.applyJob(run, job);
      },
    });
    if (run !== this.runSeq || this.abort !== abort) return;
    const last = res.jobs[0];
    if (last) this.applyJob(run, last);
    if (res.outcome !== 'finished') this.set({ outcome: res.outcome });
  }

  private applyJob(run: number, job: TrackedJob): void {
    if (run !== this.runSeq) return;
    switch (job.status) {
      case 'done':
        this.set({
          status: 'done',
          result: parseAlbumLayoutResult(job.result),
          error: null,
          outcome: 'finished',
        });
        break;
      case 'failed':
      case 'lost':
        this.set({ status: 'failed', error: t('album_layout_failed'), outcome: 'finished' });
        break;
      case 'running':
        this.set({ status: 'running' });
        break;
      case 'queued':
        this.set({ status: 'queued' });
        break;
    }
  }
}

/** Có thể bấm tải PDF chưa: việc xong và có file. */
export function albumLayoutDownloadReady(s: AlbumLayoutState): boolean {
  return s.enabled && !!s.jobId && s.status === 'done' && !!s.result?.storageKey;
}
