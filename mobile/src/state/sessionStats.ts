import type { SessionStats } from '../api/client';
import { errorText } from './messages';
import { Observable } from './observable';

/** Phần API mà controller cần; tách ra để test trong Node không cần fetch. */
export interface SessionStatsClient {
  sessionStats(sessionId: string): Promise<SessionStats>;
}

export interface SessionStatsState {
  stats: SessionStats | null;
  loading: boolean;
  /** Đã tải xong ít nhất một lần; trước đó "rỗng" chưa có nghĩa gì. */
  loaded: boolean;
  error: string | null;
}

export const IDLE_SESSION_STATS: SessionStatsState = {
  stats: null,
  loading: false,
  loaded: false,
  error: null,
};

/**
 * Thống kê của buổi chụp đang mở.
 *
 * Mỗi lượt tải mang số hiệu riêng: kết quả về muộn sau khi rời bảng (hoặc sau
 * một lượt hỏi lại mới hơn) bị bỏ, không ghi đè trạng thái đang hiện.
 */
export class SessionStatsWatcher extends Observable<SessionStatsState> {
  private generation = 0;

  constructor(
    private readonly client: SessionStatsClient,
    private readonly sessionId: string,
  ) {
    super({ ...IDLE_SESSION_STATS });
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const stats = await this.client.sessionStats(this.sessionId);
      if (mine !== this.generation) return;
      this.set({ stats, loading: false, loaded: true, error: null });
    } catch (e) {
      if (mine !== this.generation) return;
      this.set({ loading: false, error: errorText(e) });
    }
  }

  /** Rời bảng thống kê: kết quả đang về không còn ai nhận. */
  stop(): void {
    this.generation++;
  }
}
