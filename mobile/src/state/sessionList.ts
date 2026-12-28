import { toApiError, type ApiClient, type ApiError, type SessionSummary } from '../api/client';
import { Observable } from './observable';

export interface SessionListState {
  sessions: readonly SessionSummary[];
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  error: ApiError | null;
  /** Từ khoá đang gõ. `sessions` là kết quả của nó khi `loading` tắt. */
  query: string;
}

const SEARCH_DELAY_MS = 300;

/** Danh sách buổi chụp, tải theo trang. */
export class SessionList extends Observable<SessionListState> {
  private nextBefore = '';
  private generation = 0;
  private searchTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly client: ApiClient,
    private readonly pageSize = 50,
    private readonly searchDelayMs = SEARCH_DELAY_MS,
  ) {
    super({ sessions: [], loading: false, loadingMore: false, hasMore: false, error: null, query: '' });
  }

  /**
   * Tìm theo tên buổi hoặc tên khách. Chờ người dùng ngừng gõ rồi mới hỏi máy chủ.
   *
   * `generation` tăng NGAY khi gõ chứ không đợi tới lúc gửi: câu trả lời của từ khoá
   * cũ về trong khoảng chờ đó không được phép hiện dưới từ khoá mới.
   */
  search(query: string): void {
    if (query === this.getSnapshot().query) return;
    this.cancelSearch();
    this.generation++;
    this.set({ query, loading: true, loadingMore: false });
    this.searchTimer = setTimeout(() => void this.reload(), this.searchDelayMs);
  }

  /** Ném lỗi khi hỏng, để form giữ nguyên chữ đã gõ. */
  async rename(id: string, name: string, clientName: string, clientId?: string | null): Promise<void> {
    const saved = await this.client.renameSession(id, name, clientName, clientId);
    // Chỉ thay tên/khách: bản trả về không có số ảnh.
    this.set({
      sessions: this.getSnapshot().sessions.map(s =>
        s.ID === id
          ? { ...s, Name: saved.Name, ClientName: saved.ClientName, ClientID: saved.ClientID }
          : s,
      ),
    });
    this.refreshIfLoading();
  }

  async remove(id: string): Promise<void> {
    try {
      await this.client.deleteSession(id);
    } catch (e) {
      // Máy khác đã xoá trước: đúng thứ người dùng muốn, không phải lỗi.
      if (toApiError(e).code !== 'not_found') throw e;
    }
    this.set({ sessions: this.getSnapshot().sessions.filter(s => s.ID !== id) });
    this.refreshIfLoading();
  }

  /** Danh sách đang tải dở được chụp TRƯỚC thay đổi, nên sẽ ghi đè nó khi về tới. */
  private refreshIfLoading(): void {
    if (this.getSnapshot().loading) void this.reload();
  }

  private cancelSearch(): void {
    if (this.searchTimer !== null) clearTimeout(this.searchTimer);
    this.searchTimer = null;
  }

  /** Tải lại từ đầu. Danh sách cũ vẫn hiện trong lúc chờ, và vẫn còn nếu hỏng. */
  async reload(): Promise<void> {
    this.cancelSearch();
    const mine = ++this.generation;
    this.set({ loading: true, loadingMore: false });
    try {
      const page = await this.client.listSessions({ limit: this.pageSize, query: this.query() });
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
        query: this.query(),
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

  private query(): string | undefined {
    return this.getSnapshot().query.trim() || undefined;
  }
}
