import { t } from '../i18n';
import type { ApiError } from '../api/client';
import { runBatch } from '../features/batch';
import { invertPlan, toPatch, type PlannedEdit } from '../features/cull/selection';
import { errorText } from './messages';
import { Observable } from './observable';
import type { EditPatch } from './sessionSync';

export interface BatchState {
  progress: { finished: number; total: number } | null;
  /** Kết quả lô gần nhất, dạng câu đọc được. */
  message: string | null;
  /** Có ảnh không lưu được. */
  failed: readonly PlannedEdit[];
  undo: readonly PlannedEdit[];
}

export const IDLE_BATCH: BatchState = { progress: null, message: null, failed: [], undo: [] };

/**
 * Chạy một kế hoạch sửa nhiều ảnh, rồi nói rõ ảnh nào hỏng và cho hoàn tác.
 *
 * Hoàn tác chỉ gồm ảnh ĐÃ lưu được: đưa cả ảnh hỏng vào thì hoàn tác sẽ ghi "bản
 * cũ" lên một ảnh mà máy khác có thể vừa sửa.
 */
export class BatchEditor extends Observable<BatchState> {
  constructor(private readonly put: (id: string, patch: EditPatch) => Promise<ApiError | null>) {
    super(IDLE_BATCH);
  }

  /** `label` là việc vừa làm, ví dụ "Đã loại". Trả false khi không có gì để làm. */
  async apply(plan: readonly PlannedEdit[], label: string, undoable = true): Promise<boolean> {
    // Hai lô chồng nhau thì "bản cũ" của lô sau là trạng thái dở dang của lô trước.
    if (this.getSnapshot().progress) return false;
    if (plan.length === 0) {
      this.set({ ...IDLE_BATCH, message: t('these_photos_are_already_like_that') });
      return false;
    }
    this.set({ ...IDLE_BATCH, progress: { finished: 0, total: plan.length } });
    const res = await runBatch(
      plan,
      async p => {
        const error = await this.put(p.imageId, toPatch(p));
        if (error) throw error;
      },
      { onProgress: (finished, total) => this.set({ progress: { finished, total } }) },
    );
    const bad = res.failed.map(f => f.item);
    const ok = t('p0_p1_photos_2', { p0: label, p1: res.succeeded.length });
    this.set({
      progress: null,
      failed: bad,
      undo: undoable ? invertPlan(res.succeeded) : [],
      message:
        bad.length === 0
          ? ok
          : t('p0_p1_photos_could_not_be_saved_p2', { p0: res.succeeded.length > 0 ? `${ok} ` : '', p1: bad.length, p2: errorText(res.failed[0]!.error) }),
    });
    return bad.length === 0;
  }

  async undo(): Promise<void> {
    const { undo, progress } = this.getSnapshot();
    if (progress || undo.length === 0) return;
    await this.apply(undo, t('undone'), false);
  }

  async retry(): Promise<void> {
    const { failed, undo, progress } = this.getSnapshot();
    if (progress || failed.length === 0) return;
    await this.apply(failed, t('saved'));
    // Lô thử lại thuộc về cùng một thao tác, nên hoàn tác phải lùi cả hai phần.
    this.set({ undo: [...undo, ...this.getSnapshot().undo] });
  }

  dismiss(): void {
    if (!this.getSnapshot().progress) this.set(IDLE_BATCH);
  }
}
