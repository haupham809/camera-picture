/**
 * Chọn nhiều ảnh và thao tác hàng loạt.
 *
 * Phần này chỉ LẬP KẾ HOẠCH: trả ra danh sách bản ghi cần gửi, không tự gọi mạng.
 * Bản ghi cũ đi kèm từng mục để hoàn tác được — loại nhầm 200 ảnh mà không có
 * đường lui là mất cả buổi ngồi chọn lại.
 */

import type { EditRecord, PutEditRequest } from '../../api/client';
import type { EditPatch } from '../../state/sessionSync';
import { sameTags } from '../../tags/normalize';

// --- tập đang chọn ---

export interface Selection {
  readonly ids: ReadonlySet<string>;
  /** Ảnh chạm gần nhất, làm mốc khi chọn một dải. */
  readonly anchor: string | null;
}

export const EMPTY_SELECTION: Selection = { ids: new Set(), anchor: null };

export function toggle(sel: Selection, id: string): Selection {
  const ids = new Set(sel.ids);
  if (!ids.delete(id)) ids.add(id);
  return { ids, anchor: id };
}

/** Chọn thêm cả dải từ mốc tới `id`, theo thứ tự đang hiển thị. */
export function selectRange(sel: Selection, order: readonly string[], id: string): Selection {
  const from = sel.anchor === null ? -1 : order.indexOf(sel.anchor);
  const to = order.indexOf(id);
  if (to < 0) return sel;
  if (from < 0) return { ids: new Set(sel.ids).add(id), anchor: id };
  const range = order.slice(Math.min(from, to), Math.max(from, to) + 1);
  return { ids: new Set([...sel.ids, ...range]), anchor: id };
}

export function selectAll(order: readonly string[]): Selection {
  return { ids: new Set(order), anchor: null };
}

/**
 * Bỏ khỏi tập chọn những ảnh không còn hiển thị.
 *
 * Bắt buộc gọi khi đổi bộ lọc: nếu không, "Loại 12 ảnh" sẽ tác động lên cả ảnh
 * người dùng không còn nhìn thấy trên màn hình.
 */
export function prune(sel: Selection, order: readonly string[]): Selection {
  const visible = new Set(order);
  const ids = [...sel.ids].filter(id => visible.has(id));
  const anchor = sel.anchor !== null && visible.has(sel.anchor) ? sel.anchor : null;
  if (ids.length === sel.ids.size && anchor === sel.anchor) return sel;
  return { ids: new Set(ids), anchor };
}

// --- thao tác ---

export type CullAction =
  | { type: 'rate'; rating: number }
  | { type: 'flag'; value: boolean }
  | { type: 'reject'; value: boolean };

export interface PlannedEdit {
  imageId: string;
  before: PutEditRequest;
  after: PutEditRequest;
}

/**
 * Bản ghi đầy đủ từ bản ghi có thể còn thiếu.
 *
 * PUT edit ghi đè NGUYÊN bản ghi, nên phải gửi lại cả phần không đổi; bỏ sót
 * `overrides` khi chấm sao là xoá sạch chỉnh màu của ảnh đó.
 */
export function toRequest(edit: EditRecord | undefined): PutEditRequest {
  return {
    presetId: edit?.presetId ?? '',
    overrides: edit?.overrides ?? {},
    rating: edit?.rating ?? 0,
    flagged: edit?.flagged ?? false,
    rejected: edit?.rejected ?? false,
    tags: edit?.tags ?? [],
  };
}

/** Cờ và loại loại trừ nhau, giống hệt PhotoScreen. */
export function applyCull(edit: PutEditRequest, action: CullAction): PutEditRequest {
  switch (action.type) {
    case 'rate':
      return { ...edit, rating: Math.min(5, Math.max(0, Math.round(action.rating))) };
    case 'flag':
      return { ...edit, flagged: action.value, rejected: action.value ? false : edit.rejected };
    case 'reject':
      return { ...edit, rejected: action.value, flagged: action.value ? false : edit.flagged };
  }
}

/** Ảnh vốn đã đúng trạng thái thì bỏ qua: đỡ request, và khỏi tăng revision vô ích. */
export function planCull(
  ids: Iterable<string>,
  edits: ReadonlyMap<string, EditRecord>,
  action: CullAction,
): PlannedEdit[] {
  const plan: PlannedEdit[] = [];
  for (const imageId of ids) {
    const before = toRequest(edits.get(imageId));
    const after = applyCull(before, action);
    if (
      after.rating !== before.rating ||
      after.flagged !== before.flagged ||
      after.rejected !== before.rejected
    ) {
      plan.push({ imageId, before, after });
    }
  }
  return plan;
}

/** Kế hoạch ngược, để hoàn tác cả lô. */
export function invertPlan(plan: readonly PlannedEdit[]): PlannedEdit[] {
  return plan.map(p => ({ imageId: p.imageId, before: p.after, after: p.before }));
}

/** Cả tập đang chọn đã gắn cờ / đã loại chưa — quyết định nút sẽ bật hay gỡ. */
export function selectionState(
  ids: Iterable<string>,
  edits: ReadonlyMap<string, Pick<EditRecord, 'flagged' | 'rejected'>>,
): { allFlagged: boolean; allRejected: boolean } {
  const list = [...ids];
  return {
    allFlagged: list.length > 0 && list.every(id => edits.get(id)?.flagged),
    allRejected: list.length > 0 && list.every(id => edits.get(id)?.rejected),
  };
}

/**
 * Phần thay đổi của một mục, ở dạng `SessionSync.putEdit` nhận.
 *
 * Chỉ gồm trường THẬT SỰ đổi: gửi cả bản ghi thì thao tác "gắn cờ 80 ảnh" sẽ ghi đè
 * luôn số sao mà máy khác vừa chấm.
 *
 * `overrides` bên nhận gộp theo khoá, nên khoá cần XOÁ phải có mặt với giá trị
 * undefined (JSON tự bỏ khoá đó). Thiếu bước này, hoàn tác việc dán look sẽ âm thầm
 * không làm gì với ảnh vốn chưa chỉnh màu.
 */
export function toPatch(p: PlannedEdit): EditPatch {
  const { before, after } = p;
  const patch: EditPatch = {};
  if (after.rating !== before.rating) patch.rating = after.rating;
  if (after.flagged !== before.flagged) patch.flagged = after.flagged;
  if (after.rejected !== before.rejected) patch.rejected = after.rejected;
  if (after.presetId !== before.presetId) patch.presetId = after.presetId;
  if (!sameTags(before.tags, after.tags)) patch.tags = [...(after.tags ?? [])];

  const [a, b] = [after.overrides ?? {}, before.overrides ?? {}];
  const overrides: Record<string, unknown> = {};
  for (const k of new Set([...Object.keys(a), ...Object.keys(b)])) {
    if (!Object.is(a[k], b[k])) overrides[k] = a[k];
  }
  if (Object.keys(overrides).length > 0) patch.overrides = overrides;
  return patch;
}
