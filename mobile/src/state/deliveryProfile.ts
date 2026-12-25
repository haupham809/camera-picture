import { toApiError, type ApiClient, type ApiError } from '../api/client';
import {
  EMPTY_DELIVERY_PROFILE,
  normalizeDeliveryProfile,
  type DeliveryProfile,
} from '../export/jpegMeta';
import { Observable } from './observable';

export interface DeliveryProfileState {
  profile: DeliveryProfile;
  loading: boolean;
  loaded: boolean;
  /** false khi máy chủ trả 501: ẩn phần này trong Cài đặt thay vì báo lỗi. */
  enabled: boolean;
  error: ApiError | null;
  saving: boolean;
}

export const IDLE_DELIVERY_PROFILE: DeliveryProfileState = {
  profile: EMPTY_DELIVERY_PROFILE,
  loading: false,
  loaded: false,
  enabled: true,
  error: null,
  saving: false,
};

/** Hồ sơ giao ảnh của người dùng, giữ trong state để bản xuất trên máy đọc lúc dựng. */
export class DeliveryProfileStore extends Observable<DeliveryProfileState> {
  private generation = 0;

  constructor(
    private readonly client: Pick<ApiClient, 'deliveryProfile' | 'putDeliveryProfile'>,
  ) {
    super(IDLE_DELIVERY_PROFILE);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const p = normalizeDeliveryProfile(await this.client.deliveryProfile());
      if (mine !== this.generation) return;
      this.set({ profile: p, loading: false, loaded: true, enabled: true, error: null });
    } catch (e) {
      if (mine !== this.generation) return;
      const err = toApiError(e);
      if (err.isNotConfigured) {
        this.set({ loading: false, loaded: true, enabled: false, error: null });
      } else {
        this.set({ loading: false, error: err });
      }
    }
  }

  /** Lưu hồ sơ; NÉM lỗi để form giữ lại thứ người dùng đã nhập. */
  async save(input: DeliveryProfile): Promise<DeliveryProfile> {
    // Tăng thế hệ: một lượt reload đang bay đã đọc hồ sơ CŨ, để nó ghi đè là mất
    // thứ vừa lưu.
    const mine = ++this.generation;
    this.set({ saving: true, error: null });
    try {
      const saved = normalizeDeliveryProfile(await this.client.putDeliveryProfile(input));
      if (mine === this.generation) {
        this.set({ profile: saved, saving: false, loaded: true, enabled: true, error: null });
      }
      return saved;
    } catch (e) {
      if (mine === this.generation) this.set({ saving: false, error: toApiError(e) });
      throw e;
    }
  }
}
