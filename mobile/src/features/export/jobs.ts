/**
 * Theo dõi việc xuất ảnh chạy nền trên máy chủ.
 *
 * Hỏi dồn dập mỗi 200ms cho 300 ảnh là tự tấn công server của mình; hỏi thưa thì
 * ảnh đầu tiên xong rồi mà màn hình vẫn đứng im. Nên khoảng chờ bắt đầu ngắn, giãn
 * dần khi không có gì đổi, và ngắn lại ngay khi có tiến triển.
 */

import type { AbortLike } from '../batch';
import type { Job } from '../api';

/** Trạng thái một việc nhìn từ client. `lost` là không hỏi được nữa — KHÁC `failed`:
 *  ảnh có thể vẫn đang được xuất bình thường, chỉ là ta không biết. */
export type TrackedStatus = Job['status'] | 'lost';

export interface TrackedJob {
  id: string;
  status: TrackedStatus;
  imageId?: string;
  error?: string;
  result?: Job['result'];
}

export interface JobSummary {
  total: number;
  done: number;
  failed: number;
  lost: number;
  running: number;
  queued: number;
  /** 0..1, tính theo việc đã KẾT THÚC kể cả hỏng, để thanh tiến độ luôn tới đích. */
  progress: number;
  finished: boolean;
}

export type PollOutcome = 'finished' | 'cancelled' | 'timeout';

export interface PollOptions {
  signal?: AbortLike & {
    addEventListener?(type: 'abort', fn: () => void): void;
    removeEventListener?(type: 'abort', fn: () => void): void;
  };
  onUpdate?: (jobs: TrackedJob[]) => void;
  initialDelayMs?: number;
  maxDelayMs?: number;
  /** Tổng thời gian chờ tối đa kể từ lần TIẾN TRIỂN gần nhất. */
  stallTimeoutMs?: number;
  concurrency?: number;
  /** Tiêm được để test không phải chờ thật. */
  sleep?: (ms: number) => Promise<void>;
  now?: () => number;
}

const settled = (s: TrackedStatus) => s === 'done' || s === 'failed' || s === 'lost';

export function summarize(jobs: readonly TrackedJob[]): JobSummary {
  const n = (s: TrackedStatus) => jobs.filter(j => j.status === s).length;
  const [done, failed, lost] = [n('done'), n('failed'), n('lost')];
  const over = done + failed + lost;
  return {
    total: jobs.length,
    done,
    failed,
    lost,
    running: n('running'),
    queued: n('queued'),
    progress: jobs.length === 0 ? 0 : over / jobs.length,
    finished: over === jobs.length,
  };
}

/** Lỗi đáng thử lại: mất mạng, server quá tải. 404/403 thì hỏi bao nhiêu lần cũng vậy. */
export function isTransient(e: unknown): boolean {
  const o = e as { code?: unknown; status?: unknown } | null;
  if (!o || typeof o !== 'object') return false;
  if (o.code === 'network') return true;
  const status = typeof o.status === 'number' ? o.status : 0;
  return status === 408 || status === 429 || status >= 500;
}

/**
 * Hỏi cho tới khi mọi việc kết thúc, bị huỷ, hoặc đứng im quá lâu.
 *
 * Huỷ chỉ dừng việc THEO DÕI. Máy chủ vẫn xuất tiếp, và giao diện phải nói đúng
 * như vậy thay vì hứa là đã dừng xuất.
 */
export async function pollJobs(
  getJob: (id: string) => Promise<Job>,
  ids: readonly string[],
  opts: PollOptions = {},
): Promise<{ outcome: PollOutcome; jobs: TrackedJob[] }> {
  const initial = opts.initialDelayMs ?? 500;
  const max = opts.maxDelayMs ?? 8_000;
  const stall = opts.stallTimeoutMs ?? 5 * 60_000;
  const now = opts.now ?? Date.now;
  const { signal } = opts;

  const jobs = new Map<string, TrackedJob>(ids.map(id => [id, { id, status: 'queued' }]));
  const list = () => [...jobs.values()];
  let delay = initial;
  let lastProgress = now();

  for (;;) {
    if (signal?.aborted) return { outcome: 'cancelled', jobs: list() };

    const open = list().filter(j => !settled(j.status));
    if (open.length === 0) return { outcome: 'finished', jobs: list() };

    let moved = false;
    let cursor = 0;
    const lane = async () => {
      while (cursor < open.length && !signal?.aborted) {
        const prev = open[cursor++]!;
        let next: TrackedJob = prev;
        try {
          const j = await getJob(prev.id);
          next = { id: prev.id, status: j.status, imageId: j.imageId, error: j.error, result: j.result };
        } catch (e) {
          // Lỗi thoáng qua thì giữ nguyên trạng thái và hỏi lại ở vòng sau.
          if (isTransient(e)) continue;
          next = { ...prev, status: 'lost', error: e instanceof Error ? e.message : String(e) };
        }
        if (next.status !== prev.status) moved = true;
        jobs.set(prev.id, next);
      }
    };
    await Promise.all(Array.from({ length: Math.min(opts.concurrency ?? 4, open.length) }, lane));

    // Huỷ trong lúc đang hỏi: không báo cập nhật nữa, màn hình có thể đã đóng.
    if (signal?.aborted) return { outcome: 'cancelled', jobs: list() };
    if (moved) opts.onUpdate?.(list());
    if (list().every(j => settled(j.status))) return { outcome: 'finished', jobs: list() };

    if (moved) {
      delay = initial;
      lastProgress = now();
    } else {
      if (now() - lastProgress >= stall) return { outcome: 'timeout', jobs: list() };
    }
    await wait(delay, opts.sleep, signal);
    delay = Math.min(max, delay * 2);
  }
}

/** Ngủ nhưng tỉnh ngay khi bị huỷ, để rời màn hình không phải chờ hết 8 giây. */
function wait(ms: number, sleep: PollOptions['sleep'], signal: PollOptions['signal']): Promise<void> {
  if (sleep) return sleep(ms);
  return new Promise(resolve => {
    const finish = () => {
      clearTimeout(timer);
      signal?.removeEventListener?.('abort', finish);
      resolve();
    };
    const timer = setTimeout(finish, ms);
    signal?.addEventListener?.('abort', finish);
  });
}
