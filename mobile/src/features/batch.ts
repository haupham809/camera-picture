/**
 * Chạy một việc trên nhiều ảnh.
 *
 * Tách riêng vì dán look, chấm sao hàng loạt và xuất ảnh đều cần đúng ba điều này:
 * giới hạn số request song song (300 request cùng lúc trên WiFi sảnh cưới là tự
 * làm nghẽn mình), một ảnh hỏng không chặn các ảnh còn lại, và dừng được giữa chừng.
 */

export interface AbortLike {
  readonly aborted: boolean;
}

export interface BatchResult<T> {
  succeeded: T[];
  /** Giữ nguyên phần tử để giao diện thử lại đúng những cái hỏng. */
  failed: { item: T; error: unknown }[];
  /** Chưa chạy vì bị huỷ. Tách khỏi `failed`: đây không phải lỗi. */
  skipped: T[];
}

export async function runBatch<T>(
  items: readonly T[],
  worker: (item: T) => Promise<unknown>,
  opts: {
    concurrency?: number;
    signal?: AbortLike;
    onProgress?: (finished: number, total: number) => void;
  } = {},
): Promise<BatchResult<T>> {
  const out: BatchResult<T> = { succeeded: [], failed: [], skipped: [] };
  let next = 0;
  let finished = 0;

  const lane = async () => {
    while (next < items.length && !opts.signal?.aborted) {
      const item = items[next++]!;
      try {
        await worker(item);
        out.succeeded.push(item);
      } catch (error) {
        out.failed.push({ item, error });
      }
      opts.onProgress?.(++finished, items.length);
    }
  };

  const lanes = Math.max(1, Math.min(opts.concurrency ?? 4, items.length));
  await Promise.all(Array.from({ length: lanes }, lane));
  out.skipped = items.slice(next);
  return out;
}
