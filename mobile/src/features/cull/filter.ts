/** Lọc và sắp xếp ảnh khi chọn lọc. Thuần logic, không biết gì về giao diện. */

export interface Cullable {
  id: string;
  filename: string;
  rating: number;
  flagged: boolean;
  rejected: boolean;
  /** Thẻ đã chuẩn hoá; vắng mặt là ảnh chưa có thẻ. */
  tags?: readonly string[];
  /** ISO 8601. Vắng thì coi thứ tự truyền vào là mới nhất trước, như store trả về. */
  capturedAt?: string;
}

export type ShowMode = 'all' | 'kept' | 'flagged' | 'unrated' | 'rejected';
export type SortMode = 'newest' | 'oldest' | 'rating' | 'filename';

export interface CullFilter {
  show: ShowMode;
  /** 0 là không lọc theo sao. */
  minRating: number;
  sort: SortMode;
  /** Thẻ cần có; vắng hoặc rỗng là không lọc theo thẻ. */
  tag?: string;
  /** Chỉ những ảnh này, ví dụ danh sách khách chốt. Dùng chung với `show` và `minRating`. */
  only?: { label: string; ids: ReadonlySet<string> };
}

export const DEFAULT_FILTER: CullFilter = { show: 'all', minRating: 0, sort: 'newest' };

export function isFiltering(f: CullFilter): boolean {
  return f.show !== 'all' || f.minRating > 0 || !!f.tag || !!f.only;
}

/**
 * Đổi một phần bộ lọc, gỡ các tổ hợp tự mâu thuẫn.
 *
 * "Chưa chấm" cùng "từ 3 sao" luôn ra rỗng. Người dùng thấy lưới trống sẽ tưởng
 * mất ảnh, nên lựa chọn vừa bấm thắng và lựa chọn cũ được gỡ.
 */
export function updateFilter(f: CullFilter, patch: Partial<CullFilter>): CullFilter {
  const next = { ...f, ...patch };
  if (next.show === 'unrated' && next.minRating > 0) {
    if (patch.show === 'unrated') next.minRating = 0;
    else next.show = 'all';
  }
  return next;
}

export function matches(item: Cullable, f: CullFilter): boolean {
  if (f.tag && !(item.tags ?? []).includes(f.tag)) return false;
  if (item.rating < f.minRating || (f.only && !f.only.ids.has(item.id))) return false;
  switch (f.show) {
    case 'all':
      return true;
    case 'kept':
      return !item.rejected;
    case 'flagged':
      return item.flagged;
    case 'rejected':
      return item.rejected;
    case 'unrated':
      // Ảnh đã loại là đã quyết định xong, không còn là việc phải làm.
      return item.rating === 0 && !item.rejected;
  }
}

export function applyFilter<T extends Cullable>(items: readonly T[], f: CullFilter): T[] {
  const kept = items.map((item, index) => ({ item, index })).filter(e => matches(e.item, f));
  const newestFirst = (a: Entry<T>, b: Entry<T>) => {
    const [x, y] = [a.item.capturedAt, b.item.capturedAt];
    // So bằng thời điểm chứ không so chuỗi: hai máy ảnh có thể ghi hai múi giờ.
    const d = x && y ? Date.parse(y) - Date.parse(x) : 0;
    return d || a.index - b.index;
  };
  kept.sort((a, b) => {
    switch (f.sort) {
      case 'newest':
        return newestFirst(a, b);
      case 'oldest':
        return newestFirst(b, a);
      case 'rating':
        return b.item.rating - a.item.rating || newestFirst(a, b);
      case 'filename':
        return compareNatural(a.item.filename, b.item.filename) || newestFirst(a, b);
    }
  });
  return kept.map(e => e.item);
}

interface Entry<T> {
  item: T;
  index: number;
}

/** Số ảnh của từng chế độ, đã tính cả mức sao và thẻ đang chọn — để con số trên nút
 *  đúng bằng số ảnh sẽ hiện ra khi bấm. */
export function countByShow(
  items: readonly Cullable[],
  minRating: number,
  { tag, only }: Pick<CullFilter, 'tag' | 'only'> = {},
): Record<ShowMode, number> {
  const out: Record<ShowMode, number> = { all: 0, kept: 0, flagged: 0, unrated: 0, rejected: 0 };
  for (const show of Object.keys(out) as ShowMode[]) {
    // Bấm "chưa chấm" sẽ gỡ mức sao, nên đếm cũng phải gỡ.
    const f: CullFilter = { show, minRating: show === 'unrated' ? 0 : minRating, sort: 'newest', tag, only };
    for (const item of items) if (matches(item, f)) out[show]++;
  }
  return out;
}

/** Các thẻ có trong buổi chụp, nhiều ảnh trước rồi theo tên — làm lựa chọn cho thanh lọc. */
export function tagCounts(
  items: readonly Pick<Cullable, 'tags'>[],
): { tag: string; count: number }[] {
  const counts = new Map<string, number>();
  for (const item of items) {
    for (const tag of item.tags ?? []) counts.set(tag, (counts.get(tag) ?? 0) + 1);
  }
  return [...counts.entries()]
    .map(([tag, count]) => ({ tag, count }))
    .sort((a, b) => b.count - a.count || (a.tag < b.tag ? -1 : a.tag > b.tag ? 1 : 0));
}

/** DSC_999 đứng trước DSC_1000. Tự viết vì tuỳ chọn `numeric` của localeCompare
 *  không đồng nhất giữa Hermes và trình duyệt. */
export function compareNatural(a: string, b: string): number {
  const x = a.match(/\d+|\D+/g) ?? [];
  const y = b.match(/\d+|\D+/g) ?? [];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const [p, q] = [x[i]!, y[i]!];
    const [n, m] = [Number(p), Number(q)];
    const d = Number.isNaN(n) || Number.isNaN(m) ? (p < q ? -1 : p > q ? 1 : 0) : n - m;
    if (d !== 0) return d;
  }
  return x.length - y.length;
}
