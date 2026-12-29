import { t } from '../i18n';
import {
  toApiError,
  type ApiError,
  type Client,
  type ClientInput,
  type ClientPage,
  type SessionPage,
  type SessionSummary,
} from '../api/client';
import { Observable } from './observable';

/**
 * Sổ khách hàng: danh sách/tìm kiếm và chi tiết một khách.
 *
 * Tách khỏi React để kiểm thử được trong Node, cùng lý do với SessionList và
 * AuditLog: thứ hay sai là thứ tự câu trả lời về muộn, không phải cách vẽ màn hình.
 */

/** Phần ApiClient mà sổ khách hàng cần — tách ra để test bằng client giả. */
export interface ClientApi {
  listClients(opts?: { limit?: number; before?: string; query?: string }): Promise<ClientPage>;
  createClient(input: ClientInput): Promise<Client>;
  updateClient(id: string, input: ClientInput): Promise<Client>;
  deleteClient(id: string): Promise<void>;
  listClientSessions(id: string): Promise<SessionPage>;
  attachClientSession(clientId: string, sessionId: string): Promise<unknown>;
  detachClientSession(clientId: string, sessionId: string): Promise<void>;
}

export interface ClientBookState {
  clients: readonly Client[];
  loading: boolean;
  loadingMore: boolean;
  hasMore: boolean;
  /** Đã tải xong ít nhất một lần; trước đó "rỗng" chưa có nghĩa gì. */
  loaded: boolean;
  error: ApiError | null;
  /** Từ khoá đang gõ. `clients` là kết quả của nó khi `loading` tắt. */
  query: string;
}

export const IDLE_CLIENT_BOOK: ClientBookState = {
  clients: [],
  loading: false,
  loadingMore: false,
  hasMore: false,
  loaded: false,
  error: null,
  query: '',
};

const SEARCH_DELAY_MS = 300;

export class ClientBook extends Observable<ClientBookState> {
  private nextBefore = '';
  private generation = 0;
  private searchTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(
    private readonly client: ClientApi,
    private readonly pageSize = 50,
    private readonly searchDelayMs = SEARCH_DELAY_MS,
  ) {
    super({ ...IDLE_CLIENT_BOOK });
  }

  /** Tìm theo tên/số điện thoại/email/ghi chú; chờ người dùng ngừng gõ mới hỏi. */
  search(query: string): void {
    if (query === this.getSnapshot().query) return;
    this.cancelSearch();
    this.generation++;
    this.set({ query, loading: true, loadingMore: false });
    this.searchTimer = setTimeout(() => void this.reload(), this.searchDelayMs);
  }

  async reload(): Promise<void> {
    this.cancelSearch();
    const mine = ++this.generation;
    this.set({ loading: true, loadingMore: false });
    try {
      const page = await this.client.listClients({ limit: this.pageSize, query: this.query() });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore;
      this.set({
        clients: page.clients,
        hasMore: page.nextBefore !== '',
        loading: false,
        loaded: true,
        error: null,
      });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, error: toApiError(e) });
    }
  }

  async loadMore(): Promise<void> {
    const { loading, loadingMore, hasMore } = this.getSnapshot();
    if (loading || loadingMore || !hasMore) return;
    const mine = this.generation;
    this.set({ loadingMore: true });
    try {
      const page = await this.client.listClients({
        limit: this.pageSize,
        before: this.nextBefore,
        query: this.query(),
      });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore;
      const seen = new Set(this.getSnapshot().clients.map(c => c.ID));
      this.set({
        clients: [...this.getSnapshot().clients, ...page.clients.filter(c => !seen.has(c.ID))],
        hasMore: page.nextBefore !== '',
        loadingMore: false,
        error: null,
      });
    } catch (e) {
      if (mine === this.generation) this.set({ loadingMore: false, error: toApiError(e) });
    }
  }

  /** Các thao tác ghi NÉM lỗi để form giữ nguyên chữ người dùng đã gõ. */
  async create(input: ClientInput): Promise<Client> {
    const made = await this.client.createClient(cleanClientInput(input));
    this.replace([made, ...this.getSnapshot().clients.filter(c => c.ID !== made.ID)]);
    return made;
  }

  async update(id: string, input: ClientInput): Promise<Client> {
    const saved = await this.client.updateClient(id, cleanClientInput(input));
    const have = this.getSnapshot().clients;
    this.replace(have.some(c => c.ID === id) ? have.map(c => (c.ID === id ? saved : c)) : [saved, ...have]);
    return saved;
  }

  async remove(id: string): Promise<void> {
    try {
      await this.client.deleteClient(id);
    } catch (e) {
      // Máy khác đã xoá trước: đúng thứ người dùng muốn, không phải lỗi.
      if (toApiError(e).code !== 'not_found') throw e;
    }
    this.replace(this.getSnapshot().clients.filter(c => c.ID !== id));
  }

  private replace(clients: readonly Client[]): void {
    this.cancelSearch();
    // Một lượt reload đang bay đã đọc danh sách trước khi sửa; nếu không tăng thế
    // hệ, nó sẽ về sau và ghi đè mất thay đổi vừa làm.
    this.generation++;
    this.set({ clients, loading: false, error: null });
  }

  private cancelSearch(): void {
    if (this.searchTimer !== null) clearTimeout(this.searchTimer);
    this.searchTimer = null;
  }

  private query(): string | undefined {
    return this.getSnapshot().query.trim() || undefined;
  }
}

export interface ClientDetailState {
  sessions: readonly SessionSummary[];
  loading: boolean;
  loaded: boolean;
  error: ApiError | null;
}

export const IDLE_CLIENT_DETAIL: ClientDetailState = {
  sessions: [],
  loading: false,
  loaded: false,
  error: null,
};

/** Chi tiết một khách: các buổi chụp đã gắn, gắn/gỡ buổi. */
export class ClientDetail extends Observable<ClientDetailState> {
  private generation = 0;

  constructor(
    private readonly client: ClientApi,
    readonly clientId: string,
  ) {
    super({ ...IDLE_CLIENT_DETAIL });
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const page = await this.client.listClientSessions(this.clientId);
      if (mine !== this.generation) return;
      this.set({ sessions: page.sessions, loading: false, loaded: true, error: null });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, loaded: true, error: toApiError(e) });
    }
  }

  async attach(sessionId: string): Promise<void> {
    await this.client.attachClientSession(this.clientId, sessionId);
    await this.reload();
  }

  async detach(sessionId: string): Promise<void> {
    try {
      await this.client.detachClientSession(this.clientId, sessionId);
    } catch (e) {
      if (toApiError(e).code !== 'not_found') throw e;
    }
    await this.reload();
  }
}

const MAX_NAME = 120;
const MAX_NOTE = 2000;

/** Bỏ khoảng trắng hai đầu; server vẫn chuẩn hoá lần cuối. */
export function cleanClientInput(input: ClientInput): ClientInput {
  return {
    name: input.name.trim(),
    phone: input.phone.trim(),
    email: input.email.trim(),
    note: input.note.trim(),
  };
}

/**
 * Kiểm tra nhẹ trước khi gửi để báo lỗi ngay tại ô nhập. Cố ý nới hơn server
 * về định dạng số/email: không chặn số quốc tế hay cách ghi Việt Nam phổ biến;
 * server vẫn là bên phán quyết cuối.
 */
export function clientProblem(input: ClientInput): string | null {
  const name = input.name.trim();
  if (!name) return t('please_enter_the_client_name');
  if ([...name].length > MAX_NAME) return t('client_name_is_at_most_p0_characters', { p0: MAX_NAME });

  const phone = input.phone.trim();
  if (phone) {
    if ([...phone].length > 40) return t('phone_number_is_too_long');
    if (!/^[0-9+\-.() ]+$/.test(phone)) return t('phone_number_may_only_contain_digits_and_the_cha');
    const digits = phone.replace(/[^0-9]/g, '');
    if (digits.length < 7 || digits.length > 15) return t('phone_number_must_have_7_to_15_digits');
  }

  const email = input.email.trim();
  if (email) {
    if (email.length > 254) return t('email_is_too_long');
    if (!/^[^\s@<>(),;:]+@[^\s@<>(),;:]+\.[^\s@<>(),;:]+$/.test(email)) return t('invalid_email');
  }

  if ([...input.note.trim()].length > MAX_NOTE) return t('notes_are_at_most_p0_characters', { p0: MAX_NOTE });
  return null;
}
