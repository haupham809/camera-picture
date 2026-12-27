/**
 * Sao chép look giữa các ảnh.
 *
 * "Look" là preset cộng chỉnh màu, và CHỈ có vậy. Sao, cờ và loại là nhận xét về
 * một tấm ảnh cụ thể: dán look cho 80 ảnh mà kéo theo cả 5 sao của ảnh mẫu là xoá
 * sạch công chọn lọc của người dùng.
 */

import type { EditRecord } from '../../api/client';
import { sameAdjustments, sanitize, type Adjustments } from '../../color/adjust';
import { toRequest, type PlannedEdit } from '../cull/selection';

export interface Look {
  /** Chuỗi rỗng là "không preset", và khi dán nó GỠ preset của ảnh đích. */
  presetId: string;
  adjustments: Adjustments;
}

export interface PasteParts {
  preset: boolean;
  adjustments: boolean;
}

export const PASTE_ALL: PasteParts = { preset: true, adjustments: true };

/**
 * Sao chép look ĐANG HIỂN THỊ của ảnh nguồn.
 *
 * Ảnh chưa chọn màu riêng thì dùng màu của buổi chụp lúc nó tới (xem state/look.ts), nên
 * bên gọi phải truyền preset và cường độ đang hiệu lực chứ không phải bản ghi trống
 * — nếu không, thứ dán ra khác thứ người dùng vừa nhìn thấy.
 */
export function copyLook(edit: Pick<EditRecord, 'presetId' | 'overrides'> | undefined): Look {
  return { presetId: edit?.presetId ?? '', adjustments: { ...sanitize(edit?.overrides) } };
}

/**
 * Kế hoạch dán look lên nhiều ảnh, bỏ qua ảnh vốn đã giống hệt.
 *
 * Trả PlannedEdit như thao tác cull hàng loạt, nên dùng chung được đường gửi và
 * đường hoàn tác (`invertPlan`).
 */
export function planPaste(
  look: Look,
  ids: Iterable<string>,
  edits: ReadonlyMap<string, EditRecord>,
  parts: PasteParts = PASTE_ALL,
): PlannedEdit[] {
  const plan: PlannedEdit[] = [];
  for (const imageId of ids) {
    const before = toRequest(edits.get(imageId));
    const after = { ...before };
    if (parts.preset) after.presetId = look.presetId;
    // Giữ khoá lạ của ảnh đích: có thể do bản app mới hơn ghi.
    if (parts.adjustments) after.overrides = { ...before.overrides, ...look.adjustments };

    // Bản ghi chưa có `amount` nghĩa là "theo màu của buổi chụp", KHÁC với
    // "đã chọn Gốc" dù mọi giá trị đọc ra như nhau. Bỏ qua ở đây là ảnh đích giữ
    // nguyên màu cũ thay vì nhận look vừa dán.
    const explicit = typeof before.overrides?.amount === 'number' || !parts.adjustments;
    const bAdj = sanitize(before.overrides);
    const aAdj = sanitize(after.overrides);
    const sameColor = explicit && bAdj.amount === aAdj.amount && sameAdjustments(bAdj, aAdj);
    if (after.presetId === before.presetId && sameColor) continue;
    plan.push({ imageId, before, after });
  }
  return plan;
}
