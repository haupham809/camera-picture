import { toApiError } from '../api/client';
import { t } from '../i18n';
import {
  normalizeProvenanceResult,
  type ProvenanceVerifyResult,
} from '../export/provenance';
import { errorText } from './messages';
import { Observable } from './observable';

export interface ProvenanceState {
  /** false khi máy chủ báo chưa cấu hình khoá — ẩn phần này thay vì báo lỗi. */
  available: boolean;
  busy: boolean;
  result: ProvenanceVerifyResult | null;
  error: string | null;
}

export const IDLE_PROVENANCE: ProvenanceState = {
  available: true,
  busy: false,
  result: null,
  error: null,
};

export type ProvenancePicker = () => Promise<{ imageBase64: string } | null>;
export type ProvenanceVerifier = (imageBase64: string) => Promise<ProvenanceVerifyResult>;

/**
 * Chọn ảnh JPEG đã xuất rồi hỏi máy chủ xác minh chữ ký và digest nguồn gốc.
 *
 * Tách khỏi React để kiểm thử trong Node; kết quả không hợp lệ vẫn là một câu
 * trả lời (kèm lý do), chỉ lỗi gọi API mới vào `error`.
 */
export class ProvenanceController extends Observable<ProvenanceState> {
  constructor(
    private readonly verify: ProvenanceVerifier,
    private readonly pick: ProvenancePicker,
  ) {
    super(IDLE_PROVENANCE);
  }

  async run(): Promise<void> {
    if (this.getSnapshot().busy) return;
    this.set({ busy: true, error: null, result: null });
    let picked: { imageBase64: string } | null;
    try {
      picked = await this.pick();
    } catch (e) {
      this.set({
        busy: false,
        error: e instanceof Error && e.message ? e.message : t('provenance_pick_failed'),
      });
      return;
    }
    if (!picked) {
      this.set({ busy: false });
      return;
    }
    if (!picked.imageBase64) {
      this.set({ busy: false, error: t('provenance_read_failed') });
      return;
    }
    try {
      const res = normalizeProvenanceResult(await this.verify(picked.imageBase64));
      this.set({ busy: false, result: res });
    } catch (e) {
      if (toApiError(e).isNotConfigured) {
        this.set({ busy: false, available: false, result: null, error: null });
        return;
      }
      this.set({ busy: false, error: errorText(e) });
    }
  }

  clear(): void {
    if (this.getSnapshot().busy) return;
    this.set({ result: null, error: null });
  }
}
