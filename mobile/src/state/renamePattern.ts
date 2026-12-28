import { t } from '../i18n';
/**
 * Xem trước mẫu đổi tên hàng loạt phía máy.
 *
 * Đây là bản nhân bản CỐ Ý của backend/internal/rename/rename.go: server mới là
 * nơi quyết định tên thật, còn module này chỉ để giao diện cho người dùng thấy
 * trước kết quả và bắt lỗi sớm. Không có codegen giữa hai bên — sửa một bên thì
 * phải sửa cả bên kia và chạy preview/rename-test.ts.
 *
 * Quy tắc giống hệt server:
 *   - {ten}  tên buổi chụp đã slug hoá: bỏ dấu, chữ thường, chỉ [a-z0-9] + '-'
 *   - {ngay} YYYYMMDD theo UTC của CapturedAt
 *   - {so}   số thứ tự bắt đầu từ `start` (mặc định 1), ít nhất 4 chữ số
 *   - {goc}  tên gốc của file HIỆN TẠI, bỏ phần mở rộng
 *   - {{ và }} là chữ { và }; { lạ hoặc } lẻ là lỗi
 *   - luôn giữ phần mở rộng gốc của file
 */

export const PLACEHOLDERS = ['ten', 'ngay', 'so', 'goc'] as const;
export type Placeholder = (typeof PLACEHOLDERS)[number];

export const DEFAULT_START = 1;
export const MAX_START = 1_000_000_000;
export const MIN_SEQ_DIGITS = 4;
export const MAX_NAME_LENGTH = 200;

export const PLACEHOLDER_HINTS: readonly { token: string; label: string }[] = [
  { token: '{ten}', get label() { return t('session_name_no_accents'); } },
  { token: '{ngay}', get label() { return t('shooting_date_yyyymmdd_utc'); } },
  { token: '{so}', get label() { return t('sequence_number_at_least_4_digits'); } },
  { token: '{goc}', get label() { return t('original_file_name'); } },
];

export interface RenameCandidate {
  id: string;
  filename: string;
  /** ISO 8601. */
  capturedAt: string;
}

export interface RenamedName {
  id: string;
  oldFilename: string;
  newFilename: string;
}

export type PatternResult =
  | { ok: true; names: RenamedName[] }
  | { ok: false; error: string };

/** Cùng quy tắc với rename.Fold / store.FoldText: NFD, bỏ dấu, đ/Đ -> d, chữ thường. */
function fold(s: string): string {
  return s
    .normalize('NFD')
    .replace(/\p{Mn}/gu, '')
    .replace(/[đĐ]/g, 'd')
    .toLowerCase();
}

/** Cùng quy tắc với rename.Slug. */
export function slugifySessionName(sessionName: string): string {
  let out = '';
  let pendingDash = false;
  for (const ch of fold(sessionName)) {
    if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
      if (pendingDash && out.length > 0) out += '-';
      pendingDash = false;
      out += ch;
    } else {
      pendingDash = true;
    }
  }
  return out;
}

/** Cùng quy tắc với rename.SplitFilename: dấu chấm cuối cùng, không ở đầu/cuối tên. */
export function splitFilename(filename: string): { base: string; ext: string } {
  const i = filename.lastIndexOf('.');
  if (i <= 0 || i === filename.length - 1) return { base: filename, ext: '' };
  return { base: filename.slice(0, i), ext: filename.slice(i) };
}

type Token = { kind: 'lit'; text: string } | { kind: Placeholder };

function isControl(ch: string): boolean {
  return /^[\u0000-\u001f\u007f-\u009f]$/.test(ch);
}

function isForbiddenChar(ch: string): boolean {
  return ch === '/' || ch === '\\' || isControl(ch);
}

/** So theo code point để khớp thứ tự byte UTF-8 của Go (UTF-16 của JS lệch với emoji). */
function compareCodePoints(a: string, b: string): number {
  const ai = a[Symbol.iterator]();
  const bi = b[Symbol.iterator]();
  for (;;) {
    const an = ai.next();
    const bn = bi.next();
    if (an.done && bn.done) return 0;
    if (an.done) return -1;
    if (bn.done) return 1;
    const ac = an.value.codePointAt(0)!;
    const bc = bn.value.codePointAt(0)!;
    if (ac !== bc) return ac < bc ? -1 : 1;
  }
}

function parsePattern(pattern: string): { ok: true; tokens: Token[] } | { ok: false; error: string } {
  const tokens: Token[] = [];
  let lit = '';
  const flush = () => {
    if (lit) {
      tokens.push({ kind: 'lit', text: lit });
      lit = '';
    }
  };
  for (let i = 0; i < pattern.length; ) {
    const ch = pattern[i]!;
    if (ch === '{') {
      if (pattern[i + 1] === '{') {
        lit += '{';
        i += 2;
        continue;
      }
      flush();
      const end = pattern.indexOf('}', i + 1);
      if (end < 0) return { ok: false, error: t('missing_closing_for_placeholder') };
      const name = pattern.slice(i + 1, end);
      if (name === '') return { ok: false, error: t('empty_placeholder') };
      if (!(PLACEHOLDERS as readonly string[]).includes(name)) {
        return { ok: false, error: t('invalid_placeholder_p0', { p0: name }) };
      }
      tokens.push({ kind: name as Placeholder });
      i = end + 1;
    } else if (ch === '}') {
      if (pattern[i + 1] === '}') {
        lit += '}';
        i += 2;
        continue;
      }
      return { ok: false, error: t('stray_use_for_a_literal') };
    } else {
      lit += ch;
      i++;
    }
  }
  flush();
  for (const tok of tokens) {
    if (tok.kind !== 'lit') continue;
    for (const ch of tok.text) {
      if (isForbiddenChar(ch)) {
        return { ok: false, error: t('pattern_contains_disallowed_characters_p0', { p0: JSON.stringify(ch) }) };
      }
    }
  }
  return { ok: true, tokens };
}

function utcDate(capturedAt: string): string {
  const d = new Date(capturedAt);
  if (Number.isNaN(d.getTime())) return '19700101';
  const p2 = (n: number) => String(n).padStart(2, '0');
  return `${String(d.getUTCFullYear()).padStart(4, '0')}${p2(d.getUTCMonth() + 1)}${p2(d.getUTCDate())}`;
}

function validateName(name: string): string | null {
  const len = [...name].length;
  if (len > MAX_NAME_LENGTH) return t('name_is_p0_characters_long_exceeding_p1', { p0: len, p1: MAX_NAME_LENGTH });
  for (const ch of name) {
    if (isForbiddenChar(ch)) return t('name_contains_disallowed_characters_p0', { p0: JSON.stringify(ch) });
  }
  if (name === '.' || name === '..') return t('invalid_name');
  return null;
}

function compareCandidates(a: RenameCandidate, b: RenameCandidate): number {
  const ta = Date.parse(a.capturedAt);
  const tb = Date.parse(b.capturedAt);
  const ma = Number.isFinite(ta) ? ta : 0;
  const mb = Number.isFinite(tb) ? tb : 0;
  if (ma !== mb) return ma - mb;
  const byName = compareCodePoints(a.filename, b.filename);
  if (byName !== 0) return byName;
  return compareCodePoints(a.id, b.id);
}

/**
 * Tính tên mới cho ảnh, đúng như server sẽ làm.
 *
 * Ảnh được sắp theo thứ tự xác định (CapturedAt, rồi Filename, rồi ID) trước
 * khi đánh số, nên thứ tự gửi lên không ảnh hưởng kết quả. Không kiểm tra trùng
 * với ảnh KHÁC trong buổi chụp — việc đó server làm lúc áp dụng.
 */
export function evaluatePattern(
  pattern: string,
  sessionName: string,
  images: readonly RenameCandidate[],
  start: number = DEFAULT_START,
): PatternResult {
  if (pattern.trim() === '') return { ok: false, error: t('pattern_must_not_be_empty') };
  if (!Number.isInteger(start) || start < 1 || start > MAX_START) {
    return { ok: false, error: t('start_must_be_in_range_1_p0', { p0: MAX_START }) };
  }
  const parsed = parsePattern(pattern);
  if (!parsed.ok) return parsed;

  const ordered = [...images].sort(compareCandidates);
  const slug = slugifySessionName(sessionName);
  const names: RenamedName[] = [];
  const seen = new Map<string, number>();

  for (let i = 0; i < ordered.length; i++) {
    const img = ordered[i]!;
    const { base, ext } = splitFilename(img.filename);
    let expanded = '';
    for (const t of parsed.tokens) {
      switch (t.kind) {
        case 'lit':
          expanded += t.text;
          break;
        case 'ten':
          expanded += slug;
          break;
        case 'ngay':
          expanded += utcDate(img.capturedAt);
          break;
        case 'so':
          expanded += String(start + i).padStart(MIN_SEQ_DIGITS, '0');
          break;
        case 'goc':
          expanded += base;
          break;
      }
    }
    if (expanded.trim() === '') return { ok: false, error: t('pattern_produces_an_empty_name') };
    const name = expanded + ext;
    const bad = validateName(name);
    if (bad) return { ok: false, error: bad };
    const dupAt = seen.get(name);
    if (dupAt !== undefined) {
      return { ok: false, error: t('name_p0_is_duplicated_photo_p1_and_p2', { p0: name, p1: dupAt + 1, p2: i + 1 }) };
    }
    seen.set(name, i);
    names.push({ id: img.id, oldFilename: img.filename, newFilename: name });
  }
  return { ok: true, names };
}
