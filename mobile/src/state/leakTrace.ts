import { t } from '../i18n';
import { toApiError } from '../api/client';
import type { LeakTraceResult, LeakTraceShare } from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/** Trạng thái đọc được của link: cùng nghĩa với backend/internal/gallery/trace.go. */
export const LEAK_TRACE_STATUS: Record<string, string> = {
  get active() { return t('active_3'); },
  get revoked() { return t('revoked'); },
  get expired() { return t('expired'); },
};

export function leakTraceStatusLabel(status: string): string {
  return LEAK_TRACE_STATUS[status] ?? status;
}

export interface LeakTraceState {
  /** false khi máy chủ báo chưa bật tính năng — giao diện ẩn hẳn phần này. */
  available: boolean;
  busy: boolean;
  found: LeakTraceShare | null;
  notFound: boolean;
  error: string | null;
}

export const IDLE_LEAK_TRACE: LeakTraceState = {
  available: true,
  busy: false,
  found: null,
  notFound: false,
  error: null,
};

export type LeakTracePicker = () => Promise<{ imageBase64: string } | null>;
export type LeakTraceVerifier = (imageBase64: string) => Promise<LeakTraceResult>;

/**
 * Chọn ảnh nghi rò rỉ rồi hỏi máy chủ link nào đã tạo ra nó.
 *
 * Tách khỏi React để kiểm thử trong Node; giữ `found` / `notFound` / `error` tách
 * bạch để giao diện nói đúng "tìm thấy", "không có dấu" hay "hỏng".
 */
export class LeakTraceController extends Observable<LeakTraceState> {
  constructor(
    private readonly verify: LeakTraceVerifier,
    private readonly pick: LeakTracePicker,
  ) {
    super(IDLE_LEAK_TRACE);
  }

  async run(): Promise<void> {
    if (this.getSnapshot().busy) return;
    this.set({ busy: true, error: null, found: null, notFound: false });
    let picked: { imageBase64: string } | null;
    try {
      picked = await this.pick();
    } catch (e) {
      this.set({
        busy: false,
        error: e instanceof Error && e.message ? e.message : t('could_not_choose_a_photo'),
      });
      return;
    }
    if (!picked) {
      this.set({ busy: false });
      return;
    }
    if (!picked.imageBase64) {
      this.set({ busy: false, error: t('could_not_read_the_chosen_photo') });
      return;
    }
    try {
      const res = await this.verify(picked.imageBase64);
      if (res.found && res.share) this.set({ busy: false, found: res.share });
      else this.set({ busy: false, notFound: true });
    } catch (e) {
      if (toApiError(e).isNotConfigured) {
        this.set({ busy: false, available: false });
        return;
      }
      this.set({ busy: false, error: errorText(e) });
    }
  }

  clear(): void {
    if (this.getSnapshot().busy) return;
    this.set({ found: null, notFound: false, error: null });
  }
}
