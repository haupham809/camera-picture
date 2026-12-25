/**
 * Đi tới / đi lui giữa các ảnh, và tự sang ảnh kế sau khi quyết định.
 *
 * Bẫy ở đây là bộ lọc: đang xem "chưa loại" mà bấm loại thì ảnh hiện tại biến mất
 * khỏi danh sách. Tính ảnh kế từ danh sách MỚI là không tìm thấy vị trí hiện tại,
 * và người dùng bị ném về ảnh đầu tiên giữa lúc đang lướt. Vì vậy ảnh kế luôn
 * tính từ thứ tự TRƯỚC thao tác.
 */

import type { CullAction } from './selection';

export function nextId(order: readonly string[], current: string): string | null {
  const i = order.indexOf(current);
  return i < 0 ? null : (order[i + 1] ?? null);
}

export function previousId(order: readonly string[], current: string): string | null {
  const i = order.indexOf(current);
  return i <= 0 ? null : (order[i - 1] ?? null);
}

/** "3 / 120" trên màn hình xem ảnh. `index` đếm từ 1, bằng 0 nếu không có mặt. */
export function position(order: readonly string[], current: string): { index: number; total: number } {
  return { index: order.indexOf(current) + 1, total: order.length };
}

/**
 * Thao tác này có phải là một QUYẾT ĐỊNH không.
 *
 * Bỏ cờ, bỏ loại, xoá sao là đang sửa lại quyết định cũ; nhảy sang ảnh khác lúc
 * đó là giật mất tấm ảnh người dùng còn đang nhìn.
 */
export function isDecision(action: CullAction): boolean {
  return action.type === 'rate' ? action.rating > 0 : action.value;
}

/**
 * Ảnh cần hiện sau một thao tác cull.
 *
 * @param before thứ tự đang hiển thị TRƯỚC thao tác
 * @param after  thứ tự SAU thao tác (đã qua bộ lọc)
 * @returns id ảnh, hoặc null khi không còn ảnh nào để hiện
 */
export function afterCull(
  before: readonly string[],
  after: readonly string[],
  current: string,
  action: CullAction,
  autoAdvance: boolean,
): string | null {
  const visible = new Set(after);
  if (visible.has(current) && !(autoAdvance && isDecision(action))) return current;

  const i = before.indexOf(current);
  if (i < 0) return after[0] ?? null;
  for (let k = i + 1; k < before.length; k++) if (visible.has(before[k]!)) return before[k]!;
  // Hết danh sách: ở lại nếu còn, không thì lùi. Không vòng về đầu — vòng lại
  // khiến người dùng tưởng còn ảnh chưa xem.
  if (visible.has(current)) return current;
  for (let k = i - 1; k >= 0; k--) if (visible.has(before[k]!)) return before[k]!;
  return after[0] ?? null;
}
