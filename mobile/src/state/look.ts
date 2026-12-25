import type { EditRecord } from '../api/client';
import { sanitize, type Adjustments } from '../color/adjust';
import type { EditPatch } from './sessionSync';

/** Màu của một tấm ảnh: preset nào, mạnh bao nhiêu. */
export interface Look {
  presetId: string;
  amount: number;
}

/** "Gốc" là việc KHÔNG áp preset; server biểu diễn nó bằng chuỗi rỗng. */
export const ORIGINAL_PRESET_ID = '';

export const DEFAULT_LOOK: Look = { presetId: ORIGINAL_PRESET_ID, amount: 0.85 };

/**
 * Màu đã lưu của ảnh, hoặc `null` nếu người dùng chưa chọn gì cho tấm này.
 *
 * Phải phân biệt "chưa chọn" với "chọn Gốc": tấm chưa chọn thì dùng màu chung của
 * buổi chụp, tấm đã chủ ý chọn Gốc thì không. Cả hai đều có presetId rỗng, nên
 * dấu hiệu là `amount` — app luôn ghi nó cùng lúc với preset.
 */
export function savedLook(edit: EditRecord | undefined): Look | null {
  if (!edit) return null;
  const raw = edit.overrides?.amount;
  const amount =
    typeof raw === 'number' && Number.isFinite(raw) ? Math.min(1, Math.max(0, raw)) : null;
  if (!edit.presetId && amount === null) return null;
  return { presetId: edit.presetId ?? ORIGINAL_PRESET_ID, amount: amount ?? 1 };
}

export function lookPatch(look: Look): EditPatch {
  return { presetId: look.presetId, overrides: { amount: look.amount } };
}

/**
 * Toàn bộ màu của một tấm ảnh, dạng PHẲNG để so sánh nông và gộp vào lịch sử
 * hoàn tác được: chọn preset và kéo phơi sáng là hai bước trên cùng một dòng.
 */
export type PhotoLook = Adjustments & { presetId: string };

/**
 * Màu ĐANG HIỂN THỊ của ảnh: màu riêng nếu có, không thì màu chung của buổi chụp.
 *
 * Màu chung chỉ gồm preset và cường độ. Phơi sáng, cân bằng trắng là chuyện của
 * từng tấm nên luôn đọc từ bản ghi của chính nó.
 */
export function effectiveLook(edit: EditRecord | undefined, session: Look): PhotoLook {
  const { presetId, amount } = savedLook(edit) ?? session;
  return { ...sanitize(edit?.overrides), presetId, amount };
}

/** Ghi đủ mọi khoá đã biết; khoá lạ trong `overrides` được giữ vì SessionSync gộp
 *  theo khoá. */
export function photoLookPatch({ presetId, ...adjustments }: PhotoLook): EditPatch {
  return { presetId, overrides: { ...adjustments } };
}

/**
 * Ảnh cần được GHI RÕ màu chung trước khi xuất.
 *
 * Máy chủ chỉ biết bản ghi của từng ảnh, không biết màu chung của buổi chụp. Xuất
 * thẳng thì ảnh đang hiện "Phim" trên màn hình lại ra file màu gốc.
 */
export function unpinnedIds(
  ids: Iterable<string>,
  edits: ReadonlyMap<string, EditRecord>,
  session: Look,
): string[] {
  if (session.presetId === ORIGINAL_PRESET_ID) return [];
  return [...ids].filter(id => savedLook(edits.get(id)) === null);
}
