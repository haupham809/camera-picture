import { toApiError, type ApiClient, type ApiError, type SessionSummary } from '../api/client';
import { Observable } from './observable';

export interface SessionListState {
  sessions: readonly SessionSummary[];
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  error: ApiError | null;
}

/** Danh sách buổi chụp, tải theo trang. */
export class SessionList extends Observable<SessionListState> {
  private nextBefore = '';
  private generation = 0;

  constructor(
    private readonly client: ApiClient,
    private readonly pageSize = 50,
  ) {
    super({ sessions: [], loading: false, loadingMore: false, hasMore: false, error: null });
  }

  /** Tải lại từ đầu. Danh sách cũ vẫn hiện trong lúc chờ, và vẫn còn nếu hỏng. */
  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, loadingMore: false });
    try {
      const page = await this.client.listSessions({ limit: this.pageSize });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore;
      this.set({
        sessions: page.sessions,
        hasMore: page.nextBefore !== '',
        loading: false,
        error: null,
      });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, error: toApiError(e) });
    }
  }

  async loadMore(): Promise<void> {
    const { loading, loadingMore, hasMore } = this.getSnapshot();
    // FlatList bắn onEndReached nhiều lần cho cùng một lần cuộn.
    if (loading || loadingMore || !hasMore) return;
    const mine = this.generation;
    this.set({ loadingMore: true });
    try {
      const page = await this.client.listSessions({
        limit: this.pageSize,
        before: this.nextBefore,
      });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore;
      const seen = new Set(this.getSnapshot().sessions.map(s => s.ID));
      this.set({
        sessions: [
          ...this.getSnapshot().sessions,
          ...page.sessions.filter(s => !seen.has(s.ID)),
        ],
        hasMore: page.nextBefore !== '',
        loadingMore: false,
        error: null,
      });
    } catch (e) {
      if (mine === this.generation) this.set({ loadingMore: false, error: toApiError(e) });
    }
  }
}
