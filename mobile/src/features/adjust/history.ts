/**
 * Hoàn tác / làm lại cho chỉnh sửa màu.
 *
 * Điểm mấu chốt là GỘP: một lần kéo slider bắn ~60 giá trị mỗi giây. Ghi từng giá
 * trị thì bấm hoàn tác một lần chỉ lùi được 1/60 giây — nút đó coi như hỏng. Một
 * cử chỉ kéo phải là đúng một bước.
 *
 * Gộp theo CỬ CHỈ (có mở, có đóng) chứ không theo thời gian: người dùng kéo rồi
 * giữ yên ngón tay hai giây để ngắm màu vẫn đang ở trong cùng một thao tác.
 *
 * Mọi hàm đều thuần và trả đối tượng mới, nên đặt thẳng vào useState được.
 */

export interface History<T> {
  readonly past: readonly T[];
  readonly present: T;
  readonly future: readonly T[];
  /** Cử chỉ đang mở, hoặc null. */
  readonly gesture: string | null;
}

export type Equals<T> = (a: T, b: T) => boolean;

/** Đủ cho cả buổi chỉnh một ảnh mà không giữ mãi mọi thứ trong bộ nhớ. */
export const HISTORY_LIMIT = 100;

export function createHistory<T>(present: T): History<T> {
  return { past: [], present, future: [], gesture: null };
}

/**
 * Ghi giá trị mới. Cùng `gesture` với lần trước thì gộp vào bước đang mở; bỏ
 * trống `gesture` là một bước riêng (bấm nút, dán look).
 */
export function change<T>(
  h: History<T>,
  next: T,
  gesture: string | null = null,
  equals: Equals<T> = shallowEqual,
): History<T> {
  if (gesture !== null && gesture === h.gesture) {
    return { ...h, present: next };
  }
  // Không ghi bước rỗng: hoàn tác mà màn hình không đổi khiến người dùng tưởng
  // nút bị liệt.
  if (equals(h.present, next)) return h.gesture === null ? h : { ...h, gesture: null };
  return {
    past: [...h.past, h.present].slice(-HISTORY_LIMIT),
    present: next,
    future: [],
    gesture,
  };
}

/** Đóng cử chỉ. Kéo đi rồi kéo về đúng chỗ cũ thì không để lại bước nào. */
export function endGesture<T>(h: History<T>, equals: Equals<T> = shallowEqual): History<T> {
  if (h.gesture === null) return h;
  const last = h.past[h.past.length - 1];
  if (h.past.length > 0 && equals(last as T, h.present)) {
    return { ...h, past: h.past.slice(0, -1), gesture: null };
  }
  return { ...h, gesture: null };
}

export function undo<T>(h: History<T>): History<T> {
  if (h.past.length === 0) return h;
  return {
    past: h.past.slice(0, -1),
    present: h.past[h.past.length - 1] as T,
    future: [h.present, ...h.future],
    gesture: null,
  };
}

export function redo<T>(h: History<T>): History<T> {
  if (h.future.length === 0) return h;
  return {
    past: [...h.past, h.present],
    present: h.future[0] as T,
    future: h.future.slice(1),
    gesture: null,
  };
}

export const canUndo = (h: History<unknown>): boolean => h.past.length > 0;
export const canRedo = (h: History<unknown>): boolean => h.future.length > 0;

export function shallowEqual<T>(a: T, b: T): boolean {
  if (Object.is(a, b)) return true;
  if (typeof a !== 'object' || typeof b !== 'object' || !a || !b) return false;
  const x = a as Record<string, unknown>;
  const y = b as Record<string, unknown>;
  const keys = Object.keys(x);
  return keys.length === Object.keys(y).length && keys.every(k => Object.is(x[k], y[k]));
}
