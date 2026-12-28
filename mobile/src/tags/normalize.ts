import { t } from '../i18n';
/**
 * Chuẩn hoá thẻ ảnh — bản TypeScript của `backend/internal/tags`.
 *
 * Hai bên phải cho CÙNG kết quả: app kiểm tra trước để báo lỗi ngay khi gõ, còn
 * server là nơi quyết định thật (và `PUT edit` trả 400 nếu lệch). Cùng một bộ ca
 * `backend/internal/tags/testdata/golden.json` chạy qua cả Go lẫn TS.
 *
 * Luật:
 *  1. Chuẩn hoá Unicode về NFC.
 *  2. Chữ thường hoá (thẻ không phân biệt hoa thường).
 *  3. Từ chối ký tự điều khiển và mọi ký tự không phải chữ, chữ số, '-' hoặc '_'.
 *     Khoảng trắng Unicode ở giữa gộp thành một dấu cách; hai đầu bị bỏ.
 *  4. Thẻ rỗng hoặc dài quá MAX_TAG_LENGTH rune bị từ chối.
 *  5. Gộp trùng sau chuẩn hoá; quá MAX_TAGS thẻ khác nhau bị từ chối.
 *  6. Sắp xếp theo điểm mã Unicode để cùng một tập thẻ luôn ra cùng một mảng.
 */

export const MAX_TAGS = 16;
export const MAX_TAG_LENGTH = 32;

/** Câu báo lỗi thân thiện; không cần khớp chữ của server, chỉ cần đúng luật. */
export const TAG_MESSAGES = {
  get empty() { return t('tag_must_not_be_empty'); },
  get invalid() { return t('tag_may_only_contain_letters_digits_and'); },
  get tooLong() { return t('tag_is_longer_than_p0_characters', { p0: MAX_TAG_LENGTH }); },
  get tooMany() { return t('each_photo_may_have_at_most_p0_tags', { p0: MAX_TAGS }); },
  get duplicate() { return t('this_tag_already_exists'); },
} as const;

const LETTER = /^\p{L}$/u;
const DIGIT = /^\p{Nd}$/u;
const CONTROL = /^\p{Cc}$/u;
const SPACE = /^\p{White_Space}$/u;

export type TagResult = { ok: true; tag: string } | { ok: false; error: string };
export type TagsResult = { ok: true; tags: string[] } | { ok: false; error: string };

/** So theo điểm mã Unicode, khớp `sort.Strings` của Go (thứ tự byte UTF-8). */
export function compareCodePoints(a: string, b: string): number {
  const x = [...a];
  const y = [...b];
  for (let i = 0; i < Math.min(x.length, y.length); i++) {
    const p = x[i]!.codePointAt(0)!;
    const q = y[i]!.codePointAt(0)!;
    if (p !== q) return p - q;
  }
  return x.length - y.length;
}

/** Chuẩn hoá một thẻ. Không ném lỗi: trả `{ ok: false, error }` để giao diện nói được. */
export function normalizeTag(raw: string): TagResult {
  const s = raw.normalize('NFC');
  let out = '';
  let pendingSpace = false;
  for (const ch of s) {
    if (CONTROL.test(ch)) return { ok: false, error: TAG_MESSAGES.invalid };
    if (SPACE.test(ch)) {
      pendingSpace = true;
      continue;
    }
    if (LETTER.test(ch) || DIGIT.test(ch) || ch === '-' || ch === '_') {
      if (pendingSpace && out.length > 0) out += ' ';
      pendingSpace = false;
      out += ch.toLowerCase();
    } else {
      return { ok: false, error: TAG_MESSAGES.invalid };
    }
  }
  if (out === '') return { ok: false, error: TAG_MESSAGES.empty };
  if ([...out].length > MAX_TAG_LENGTH) return { ok: false, error: TAG_MESSAGES.tooLong };
  return { ok: true, tag: out };
}

/** Chuẩn hoá cả danh sách thẻ (đối ứng `tags.Normalize` phía Go). */
export function normalizeTags(raw: readonly string[]): TagsResult {
  if (raw.length === 0) return { ok: true, tags: [] };
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw) {
    const res = normalizeTag(item);
    if (!res.ok) return { ok: false, error: res.error };
    if (seen.has(res.tag)) continue;
    seen.add(res.tag);
    out.push(res.tag);
  }
  if (out.length > MAX_TAGS) return { ok: false, error: TAG_MESSAGES.tooMany };
  out.sort(compareCodePoints);
  return { ok: true, tags: out };
}

export interface AddTagResult {
  tags: string[];
  added: boolean;
  error: string | null;
}

/**
 * Thêm một thẻ vào danh sách hiện có, chuẩn hoá và giữ thứ tự chuẩn.
 *
 * Gộp mọi lỗi vào một chỗ để ô nhập chỉ cần một dòng thông báo: rỗng, ký tự lạ,
 * quá dài, trùng, hoặc đã đủ MAX_TAGS.
 */
export function addTag(existing: readonly string[], raw: string): AddTagResult {
  const res = normalizeTag(raw);
  if (!res.ok) return { tags: [...existing], added: false, error: res.error };
  if (existing.includes(res.tag)) {
    return { tags: [...existing], added: false, error: TAG_MESSAGES.duplicate };
  }
  if (existing.length >= MAX_TAGS) {
    return { tags: [...existing], added: false, error: TAG_MESSAGES.tooMany };
  }
  const tags = [...existing, res.tag].sort(compareCodePoints);
  return { tags, added: true, error: null };
}

export function removeTag(tags: readonly string[], tag: string): string[] {
  return tags.filter(t => t !== tag);
}

/** So hai tập thẻ, không phụ thuộc thứ tự hay `undefined` (đối ứng `tags.Equal`). */
export function sameTags(
  a: readonly string[] | undefined,
  b: readonly string[] | undefined,
): boolean {
  const x = a ?? [];
  const y = b ?? [];
  if (x.length !== y.length) return false;
  if (x.length === 0) return true;
  const sx = [...x].sort(compareCodePoints);
  const sy = [...y].sort(compareCodePoints);
  return sx.every((t, i) => t === sy[i]);
}
