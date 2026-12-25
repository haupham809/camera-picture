import { type ApiError, toApiError, type EditHistoryEntry } from '../api/client';
import { Observable } from './observable';

/** Phần ApiClient lịch sử cần — tách ra để test bằng client giả, không cần mạng. */
export interface HistoryClient {
  editHistory(imageId: string, limit?: number): Promise<EditHistoryEntry[]>;
}

/** Phần SessionSync lịch sử cần: khôi phục đi chung hàng đợi với chỉnh sửa. */
export interface HistorySync {
  restoreEdit(imageId: string, entryId: string): Promise<ApiError | null>;
}

export interface EditHistoryState {
  entries: readonly EditHistoryEntry[];
  loading: boolean;
  /** Đã tải xong ít nhất một lần; trước đó "rỗng" chưa có nghĩa gì. */
  loaded: boolean;
  error: ApiError | null;
  /** false khi máy chủ chưa có endpoint (404/501): giao diện ẩn nút Lịch sử. */
  available: boolean;
  /** Phiên bản đang được khôi phục; null khi không khôi phục gì. */
  restoringId: string | null;
  restoreError: ApiError | null;
}

export const IDLE_EDIT_HISTORY: EditHistoryState = {
  entries: [],
  loading: false,
  loaded: false,
  error: null,
  available: true,
  restoringId: null,
  restoreError: null,
};

/**
 * Lịch sử chỉnh sửa của MỘT ảnh.
 *
 * Khôi phục đi qua SessionSync chứ không gọi thẳng API: SessionSync giữ hàng đợi ghi
 * của ảnh và nhận bản ghi trả về như mọi lần edit khác, nên giao diện cập nhật theo
 * đúng đường đồng bộ bình thường mà không cần biết gì thêm.
 */
export class EditHistoryStore extends Observable<EditHistoryState> {
  /** Tăng mỗi lần tải; kết quả của lượt cũ về muộn không được đè lên lượt mới. */
  private ticket = 0;

  constructor(
    private readonly client: HistoryClient,
    private readonly sync: HistorySync,
    readonly imageId: string,
  ) {
    super({ ...IDLE_EDIT_HISTORY });
  }

  async load(): Promise<void> {
    const ticket = ++this.ticket;
    this.set({ loading: true });
    try {
      const entries = await this.client.editHistory(this.imageId);
      if (ticket !== this.ticket) return;
      this.set({ entries, loading: false, loaded: true, error: null, available: true });
    } catch (e) {
      if (ticket !== this.ticket) return;
      const error = toApiError(e);
      // Máy chủ cũ chưa có endpoint này: ẩn nút chứ đừng doạ người dùng bằng lỗi.
      if (error.status === 404 || error.status === 501 || error.code === 'not_configured') {
        this.set({ entries: [], loading: false, loaded: true, error: null, available: false });
        return;
      }
      this.set({ loading: false, error });
    }
  }

  /** Khôi phục một phiên bản; tải lại danh sách để thấy nó đứng đầu. */
  async restore(entryId: string): Promise<boolean> {
    if (this.getSnapshot().restoringId !== null) return false;
    this.set({ restoringId: entryId, restoreError: null });
    const error = await this.sync.restoreEdit(this.imageId, entryId);
    if (error) {
      this.set({ restoringId: null, restoreError: error });
      return false;
    }
    await this.load();
    this.set({ restoringId: null, restoreError: null });
    return true;
  }

  dismissRestoreError(): void {
    this.set({ restoreError: null });
  }
}
