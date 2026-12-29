import { t } from '../i18n';
import { toApiError } from '../api/client';
import type { ReferenceLookRequest, ReferenceLookResult } from '../api/client';
import { errorText } from './messages';
import { Observable } from './observable';

/** Cường độ mặc định khi mở mục khớp màu: đủ thấy khác nhưng không gắt. */
export const DEFAULT_REFERENCE_STRENGTH = 0.85;

export interface ReferenceLookState {
  /** Ảnh nguồn đã chọn (base64 thuần), null là chưa chọn. */
  source: string | null;
  /** Ảnh tham chiếu đã chọn (base64 thuần), null là chưa chọn. */
  reference: string | null;
  strength: number;
  busy: boolean;
  result: ReferenceLookResult | null;
  error: string | null;
  /** false khi máy chủ báo chưa bật tính năng — giao diện ẩn hẳn mục này. */
  available: boolean;
}

export const IDLE_REFERENCE_LOOK: ReferenceLookState = {
  source: null,
  reference: null,
  strength: DEFAULT_REFERENCE_STRENGTH,
  busy: false,
  result: null,
  error: null,
  available: true,
};

export type ReferenceLookPicker = () => Promise<{ imageBase64: string } | null>;
export type ReferenceLookSubmit = (req: ReferenceLookRequest) => Promise<ReferenceLookResult>;
export type ReferenceLookCreated = (result: ReferenceLookResult) => void;

/**
 * Chọn ảnh nguồn + ảnh tham chiếu, chọn cường độ, gửi máy chủ dựng preset LUT.
 *
 * Tách khỏi React để kiểm thử trong Node. Chỉ gọi picker khi người dùng bấm; nếu
 * người dùng huỷ hộp chọn ảnh thì giữ nguyên trạng thái cũ, không báo lỗi.
 */
export class ReferenceLookController extends Observable<ReferenceLookState> {
  constructor(
    private readonly submitFn: ReferenceLookSubmit,
    private readonly pick: ReferenceLookPicker,
    private readonly onCreated?: ReferenceLookCreated,
  ) {
    super(IDLE_REFERENCE_LOOK);
  }

  async pickSource(): Promise<void> {
    await this.pickInto('source');
  }

  async pickReference(): Promise<void> {
    await this.pickInto('reference');
  }

  private async pickInto(kind: 'source' | 'reference'): Promise<void> {
    if (this.getSnapshot().busy) return;
    let picked: { imageBase64: string } | null;
    try {
      picked = await this.pick();
    } catch (e) {
      this.set({
        error: e instanceof Error && e.message ? e.message : t('could_not_choose_a_photo'),
      });
      return;
    }
    if (!picked) return;
    if (!picked.imageBase64) {
      this.set({ error: t('could_not_read_the_chosen_photo') });
      return;
    }
    // Đổi ảnh thì kết quả cũ không còn khớp cặp ảnh mới nữa.
    this.set({ [kind]: picked.imageBase64, result: null, error: null } as Partial<ReferenceLookState>);
  }

  setStrength(value: number): void {
    if (!Number.isFinite(value)) return;
    this.set({ strength: Math.min(1, Math.max(0, value)) });
  }

  async submit(name: string): Promise<void> {
    if (this.getSnapshot().busy) return;
    const snap = this.getSnapshot();
    if (!snap.source || !snap.reference) {
      this.set({ error: t('reference_look_need_both') });
      return;
    }
    if (!name.trim()) {
      this.set({ error: t('please_name_the_preset') });
      return;
    }
    this.set({ busy: true, error: null, result: null });
    try {
      const res = await this.submitFn({
        name: name.trim(),
        sourceImageBase64: snap.source,
        referenceImageBase64: snap.reference,
        strength: snap.strength,
      });
      this.set({ busy: false, result: res });
      this.onCreated?.(res);
    } catch (e) {
      if (toApiError(e).isNotConfigured) {
        this.set({ busy: false, available: false });
        return;
      }
      this.set({ busy: false, error: errorText(e) });
    }
  }

  reset(): void {
    if (this.getSnapshot().busy) return;
    this.set({ source: null, reference: null, result: null, error: null });
  }
}
