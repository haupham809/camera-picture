import { toApiError } from '../api/client';
import type { FeaturesApi, RenderOptions, SessionExportOptions } from '../features/api';
import { runBatch } from '../features/batch';
import { pollJobs, type PollOptions, type PollOutcome, type TrackedJob } from '../features/export/jobs';
import { lookPatch, unpinnedIds, type Look } from './look';
import { errorText } from './messages';
import { Observable } from './observable';
import type { SessionSync } from './sessionSync';

export interface ExportState {
  jobs: TrackedJob[] | null;
  skipped: number;
  outcome: PollOutcome | null;
}

const IDLE: ExportState = { jobs: null, skipped: 0, outcome: null };

type Api = Pick<FeaturesApi, 'exportImage' | 'exportSession' | 'getJob'>;

/**
 * Một lượt xuất ảnh: xếp việc rồi theo dõi tới khi xong.
 *
 * Sống ngoài màn hình: xuất 300 ảnh mất vài phút, và người dùng phải rời bảng xuất
 * để chụp tiếp rồi quay lại xem được.
 */
export class ExportTracker extends Observable<ExportState> {
  private abort: AbortController | null = null;

  constructor(
    private readonly api: Api,
    /** Chỉ để test khỏi phải chờ thật. */
    private readonly poll: Pick<PollOptions, 'sleep' | 'initialDelayMs'> = {},
  ) {
    super(IDLE);
  }

  /** NÉM lỗi khi không xếp được việc nào. */
  async startSession(sessionId: string, opts: SessionExportOptions): Promise<void> {
    const { jobIds, skipped } = await this.api.exportSession(sessionId, opts);
    this.begin(jobIds.map(id => ({ id, status: 'queued' })), skipped);
  }

  /** Xuất đúng những ảnh này. Máy chủ không có lệnh xuất theo danh sách. */
  async startImages(ids: readonly string[], opts: RenderOptions): Promise<void> {
    const jobs: TrackedJob[] = [];
    const res = await runBatch(ids, async imageId => {
      const { jobId, status } = await this.api.exportImage(imageId, opts);
      jobs.push({ id: jobId, status, imageId });
    });
    // 409 là "chưa có bản JPEG trên máy chủ" — cùng nghĩa với `skipped` của lệnh
    // xuất cả buổi, không phải sự cố.
    const noSource = res.failed.filter(f => toApiError(f.error).code === 'conflict');
    const broken = res.failed.filter(f => toApiError(f.error).code !== 'conflict');
    if (jobs.length === 0 && broken.length > 0) throw broken[0]!.error;
    for (const f of broken) {
      jobs.push({ id: `khong-xep:${f.item}`, status: 'failed', imageId: f.item, error: errorText(f.error) });
    }
    this.begin(jobs, noSource.length);
  }

  /** Chỉ dừng THEO DÕI; máy chủ vẫn xuất tiếp. */
  stop(): void {
    this.abort?.abort();
  }

  resume(): void {
    void this.track();
  }

  private begin(jobs: TrackedJob[], skipped: number): void {
    this.abort?.abort();
    this.set({ jobs, skipped, outcome: null });
    void this.track();
  }

  private async track(): Promise<void> {
    this.abort?.abort();
    const abort = (this.abort = new AbortController());
    const all = this.getSnapshot().jobs ?? [];
    // Việc đã có kết cục thì không hỏi lại: hỏng từ khâu xếp hàng thì máy chủ còn
    // không biết nó là gì.
    const open = all.filter(j => j.status !== 'done' && j.status !== 'failed');
    const merge = (fresh: TrackedJob[]) => {
      const by = new Map(fresh.map(j => [j.id, j]));
      return all.map(j => {
        const f = by.get(j.id);
        // Máy chủ chỉ trả imageId sau lượt hỏi đầu; đừng để nó làm mất tên file.
        return f ? { ...f, imageId: f.imageId ?? j.imageId } : j;
      });
    };
    this.set({ outcome: null });
    const res = await pollJobs(this.api.getJob, open.map(j => j.id), {
      ...this.poll,
      signal: abort.signal,
      onUpdate: fresh => this.set({ jobs: merge(fresh) }),
    });
    // Một lượt mới đã bắt đầu thì kết cục của lượt cũ không còn nghĩa gì.
    if (this.abort === abort) this.set({ jobs: merge(res.jobs), outcome: res.outcome });
  }
}

/**
 * Đưa máy chủ về đúng thứ đang hiện trên màn hình trước khi xuất. NÉM lỗi nếu có
 * ảnh không lưu được: xuất tiếp là ra file sai màu mà không ai biết.
 */
export async function settleLooks(
  session: Pick<SessionSync, 'putEdit' | 'flush' | 'getSnapshot'>,
  ids: readonly string[],
  look: Look,
): Promise<void> {
  const pending = await session.flush();
  if (pending) throw pending;
  const res = await runBatch(unpinnedIds(ids, session.getSnapshot().edits, look), async id => {
    const error = await session.putEdit(id, lookPatch(look));
    if (error) throw error;
  });
  if (res.failed.length > 0) throw res.failed[0]!.error;
}

/** PHẢI khớp với bộ lọc của POST /v1/sessions/{id}/export, vốn luôn bỏ ảnh đã loại. */
export function matchesExport(
  shot: { rejected: boolean; rating: number; flagged: boolean },
  f: { minRating?: number; flaggedOnly?: boolean },
): boolean {
  return !shot.rejected && shot.rating >= (f.minRating ?? 0) && (!f.flaggedOnly || shot.flagged);
}
