import type { FeaturesApi, ShareSummary, SubmissionSummary } from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

export interface ShareInboxState {
  /** null khi chưa tải xong lần nào. */
  shares: readonly ShareSummary[] | null;
  error: string | null;
  /** Bản chốt vừa tới trong lúc buổi chụp đang mở, chưa ai đọc. */
  arrived: { submission: SubmissionSummary; limit?: number } | null;
}

export const IDLE_INBOX: ShareInboxState = { shares: null, error: null, arrived: null };

/**
 * Các link chia sẻ của một buổi chụp, và phát hiện khách vừa chốt danh sách.
 *
 * Lời nhắc của máy chủ chỉ nói "link nào đó có gì mới", không mang dữ liệu; so với danh
 * sách đã thấy mới biết đó là một bản chốt chứ không phải thêm một lượt yêu thích.
 */
export class ShareInbox extends Observable<ShareInboxState> {
  private running: Promise<void> | null = null;
  private again = false;
  private readonly seen = new Set<string>();

  constructor(
    private readonly api: Pick<FeaturesApi, 'listShares'>,
    private readonly sessionId: string,
  ) {
    super(IDLE_INBOX);
  }

  /** Lỗi nằm trong state, không ném: link vừa tạo xong mà báo "hỏng" thì người dùng tạo thêm. */
  reload(): Promise<void> {
    // Lượt gọi giữa chừng được gộp thành một lượt chạy thêm: nó có thể đến từ link vừa
    // tạo, sau khi lượt đang chạy đã đọc.
    if (this.running) {
      this.again = true;
      return this.running;
    }
    this.running = this.run();
    return this.running;
  }

  /** Nhịp hỏi định kỳ: chỉ tốn một request khi có link đang chờ khách chốt. */
  poll(): Promise<void> {
    const waiting = this.getSnapshot().shares?.some(s => s.selection && !s.revokedAt);
    return waiting ? this.reload() : Promise.resolve();
  }

  /** Đã đọc. */
  dismiss(): void {
    this.set({ arrived: null });
  }

  private async run(): Promise<void> {
    do {
      this.again = false;
      try {
        this.accept(await this.api.listShares(this.sessionId));
      } catch (e) {
        this.set({ error: errorText(e) });
      }
    } while (this.again);
    this.running = null;
  }

  private accept(shares: ShareSummary[]): void {
    const { shares: before, arrived: old } = this.getSnapshot();
    const open = shares.flatMap(s => (s.submission ? [{ submission: s.submission, limit: s.selection?.limit }] : []));
    // Nhiếp ảnh gia mở lại từ máy khác thì thông báo cũ không còn đúng.
    let arrived = old && open.some(x => x.submission.id === old.submission.id) ? old : null;
    for (const x of open) {
      if (this.seen.has(x.submission.id)) continue;
      this.seen.add(x.submission.id);
      // Lần tải đầu là chuyện đã có từ trước, không phải vừa xảy ra.
      if (before) arrived = x;
    }
    this.set({ shares, error: null, arrived });
  }
}
