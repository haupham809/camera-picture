/**
 * Kiểm thử mã QR cho link album: bộ mã hoá thuần TS, SVG, phiếu in A6 và
 * ShareQrController.
 *
 * Bộ giải mã ở đây được cài RIÊNG trong test theo ISO/IEC 18004 (đọc format/
 * version info, unmask, đọc codeword theo zigzag, tách khối, kiểm syndrome
 * Reed–Solomon, giải UTF-8) và chỉ nhận ma trận đầu ra — không gọi hàm nội bộ
 * nào của bộ sinh ngoài việc dựng mã.
 *
 * Chạy:
 *   cd preview && npx tsx share-qr-test.ts
 */

import {
  encodeQr,
  qrByteCapacity,
  utf8Encode,
  type QrCode,
  type QrEcc,
} from '@app/features/share/qr';
import { qrSvg, qrViewBoxSize, QR_QUIET_ZONE } from '@app/features/share/qrSvg';
import {
  A6_HEIGHT_MM,
  A6_WIDTH_MM,
  buildPrintSheet,
  escapeHtml,
  printSheetFileName,
  shortLinkText,
  slugifyName,
} from '@app/features/share/qrSheet';
import {
  ShareQrController,
  type PrintSheetActions,
  type ShareQrState,
  type ShareQrTarget,
} from '@app/state/shareQr';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

function throws(name: string, fn: () => unknown, includes: string) {
  let message = '';
  try {
    fn();
  } catch (e) {
    message = e instanceof Error ? e.message : String(e);
  }
  check(name, message.includes(includes), message ? `lỗi: ${message}` : 'không ném lỗi');
}

// ===========================================================================
// Bộ giải mã độc lập theo ISO/IEC 18004 (chỉ dùng cho test)
// ===========================================================================

/** Bảng ECC của chuẩn, khai báo riêng trong test. */
const SPEC_ECC: Record<QrEcc, readonly number[]> = {
  M: [
    0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
    26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  ],
  Q: [
    0, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30,
    28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
  ],
};

const SPEC_BLOCKS: Record<QrEcc, readonly number[]> = {
  M: [
    0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
    17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
  ],
  Q: [
    0, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20,
    23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68,
  ],
};

const SPEC_ALIGN: readonly (readonly number[])[] = [
  [],
  [],
  [6, 18],
  [6, 22],
  [6, 26],
  [6, 30],
  [6, 34],
  [6, 22, 38],
  [6, 24, 42],
  [6, 26, 46],
  [6, 28, 50],
  [6, 30, 54],
  [6, 32, 58],
  [6, 34, 62],
  [6, 26, 46, 66],
  [6, 26, 48, 70],
  [6, 26, 50, 74],
  [6, 30, 54, 78],
  [6, 30, 56, 82],
  [6, 30, 58, 86],
  [6, 34, 62, 90],
  [6, 28, 50, 72, 94],
  [6, 26, 50, 74, 98],
  [6, 30, 54, 78, 102],
  [6, 28, 54, 80, 106],
  [6, 32, 58, 84, 110],
  [6, 30, 58, 86, 114],
  [6, 34, 62, 90, 118],
  [6, 26, 50, 74, 98, 122],
  [6, 30, 54, 78, 102, 126],
  [6, 26, 52, 78, 104, 130],
  [6, 30, 56, 82, 108, 134],
  [6, 34, 60, 86, 112, 138],
  [6, 30, 58, 86, 114, 142],
  [6, 34, 62, 90, 118, 146],
  [6, 30, 54, 78, 102, 126, 150],
  [6, 24, 50, 76, 102, 128, 154],
  [6, 28, 54, 80, 106, 132, 158],
  [6, 32, 58, 84, 110, 136, 162],
  [6, 26, 54, 82, 110, 138, 166],
  [6, 30, 58, 86, 114, 142, 170],
];

function testRawModules(version: number): number {
  let result = (16 * version + 128) * version + 64;
  if (version >= 2) {
    const n = Math.floor(version / 7) + 2;
    result -= (25 * n - 10) * n - 55;
    if (version >= 7) result -= 36;
  }
  return result;
}

/** Chia đa thức trên GF(2) lấy phần dư. */
function polyRemainder(value: number, generator: number): number {
  let v = value;
  const genDeg = 31 - Math.clz32(generator);
  for (let bit = 31 - Math.clz32(v); bit >= genDeg; bit--) {
    if ((v >>> bit) & 1) v ^= generator << (bit - genDeg);
  }
  return v;
}

const T_EXP: number[] = new Array<number>(512).fill(0);
const T_LOG: number[] = new Array<number>(256).fill(0);
{
  let x = 1;
  for (let i = 0; i < 255; i++) {
    T_EXP[i] = x;
    T_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) T_EXP[i] = T_EXP[i - 255]!;
}

function tMul(a: number, b: number): number {
  return a === 0 || b === 0 ? 0 : T_EXP[T_LOG[a]! + T_LOG[b]!]!;
}

function evalPoly(block: readonly number[], x: number): number {
  let y = 0;
  for (const c of block) y = tMul(y, x) ^ c;
  return y;
}

function readRawFormat(m: boolean[][], copy: 1 | 2): number {
  const size = m.length;
  const at = (r: number, c: number) => (m[r]![c] ? 1 : 0);
  let v = 0;
  const put = (i: number, bit: number) => {
    v |= bit << i;
  };
  if (copy === 1) {
    for (let i = 0; i <= 5; i++) put(i, at(i, 8));
    put(6, at(7, 8));
    put(7, at(8, 8));
    put(8, at(8, 7));
    for (let i = 9; i < 15; i++) put(i, at(8, 14 - i));
  } else {
    for (let i = 0; i < 8; i++) put(i, at(8, size - 1 - i));
    for (let i = 8; i < 15; i++) put(i, at(size - 15 + i, 8));
  }
  return v;
}

function readRawVersion(m: boolean[][], copy: 'tr' | 'bl'): number {
  const size = m.length;
  let v = 0;
  for (let i = 0; i < 18; i++) {
    const a = size - 11 + (i % 3);
    const b = Math.floor(i / 3);
    const bit = copy === 'tr' ? (m[b]![a] ? 1 : 0) : (m[a]![b] ? 1 : 0);
    v |= bit << i;
  }
  return v;
}

function decodeFormat(m: boolean[][]) {
  const raw1 = readRawFormat(m, 1);
  const raw2 = readRawFormat(m, 2);
  if (raw1 !== raw2) throw new Error('hai bản format info khác nhau');
  const unmasked = raw1 ^ 0x5412;
  if (polyRemainder(unmasked, 0x537) !== 0) throw new Error('format info sai BCH');
  const data = (unmasked >>> 10) & 0x1f;
  const eccBits = data >>> 3;
  const name: Record<number, string> = { 0: 'M', 1: 'L', 2: 'H', 3: 'Q' };
  const ecc = name[eccBits];
  if (!ecc) throw new Error(`mã mức sửa lỗi lạ: ${eccBits}`);
  return { ecc: ecc as QrEcc | 'L' | 'H', mask: data & 7, raw: raw1 };
}

function testMaskCondition(mask: number, row: number, col: number): boolean {
  switch (mask) {
    case 0:
      return (row + col) % 2 === 0;
    case 1:
      return row % 2 === 0;
    case 2:
      return col % 3 === 0;
    case 3:
      return (row + col) % 3 === 0;
    case 4:
      return (Math.floor(row / 2) + Math.floor(col / 3)) % 2 === 0;
    case 5:
      return ((row * col) % 2) + ((row * col) % 3) === 0;
    case 6:
      return (((row * col) % 2) + ((row * col) % 3)) % 2 === 0;
    case 7:
      return (((row + col) % 2) + ((row * col) % 3)) % 2 === 0;
    default:
      throw new Error(`mask lạ: ${mask}`);
  }
}

function testFunctionMask(version: number): boolean[][] {
  const size = version * 4 + 17;
  const f = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
  const mark = (r: number, c: number) => {
    if (r >= 0 && r < size && c >= 0 && c < size) f[r]![c] = true;
  };
  for (const [cr, cc] of [[3, 3], [3, size - 4], [size - 4, 3]] as const) {
    for (let dr = -4; dr <= 4; dr++) for (let dc = -4; dc <= 4; dc++) mark(cr + dr, cc + dc);
  }
  for (let i = 0; i < size; i++) {
    mark(6, i);
    mark(i, 6);
  }
  const pos = SPEC_ALIGN[version] ?? [];
  const first = pos[0];
  const last = pos[pos.length - 1];
  for (const r of pos) {
    for (const c of pos) {
      if ((r === first && c === first) || (r === first && c === last) || (r === last && c === first)) continue;
      for (let dr = -2; dr <= 2; dr++) for (let dc = -2; dc <= 2; dc++) mark(r + dr, c + dc);
    }
  }
  for (let i = 0; i <= 5; i++) mark(i, 8);
  mark(7, 8);
  mark(8, 7);
  mark(8, 8);
  for (let i = 9; i < 15; i++) mark(8, 14 - i);
  for (let i = 0; i < 8; i++) mark(8, size - 1 - i);
  for (let i = 8; i < 15; i++) mark(size - 15 + i, 8);
  mark(size - 8, 8);
  if (version >= 7) {
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      mark(b, a);
      mark(a, b);
    }
  }
  return f;
}

interface DecodedQr {
  text: string;
  version: number;
  ecc: QrEcc;
  mask: number;
}

/** Giải một ma trận QR (không có vùng yên) trả lại chuỗi gốc. */
function decodeQr(m: boolean[][]): DecodedQr {
  const size = m.length;
  if (m.some(row => row.length !== size)) throw new Error('ma trận không vuông');
  if (size < 21 || (size - 17) % 4 !== 0) throw new Error('cạnh ma trận không hợp lệ');
  const version = (size - 17) / 4;
  if (version < 1 || version > 40) throw new Error('phiên bản ngoài 1..40');
  const fmt = decodeFormat(m);
  if (fmt.ecc !== 'M' && fmt.ecc !== 'Q') throw new Error(`bộ giải mã chỉ hỗ trợ M/Q, gặp ${fmt.ecc}`);
  if (version >= 7) {
    const tr = readRawVersion(m, 'tr');
    const bl = readRawVersion(m, 'bl');
    if (tr !== bl) throw new Error('hai bản version info khác nhau');
    if (polyRemainder(tr, 0x1f25) !== 0) throw new Error('version info sai BCH');
    if (tr >>> 12 !== version) throw new Error('version info không khớp kích thước');
  }

  const modules = m.map(row => [...row]);
  const func = testFunctionMask(version);
  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      if (!func[r]![c] && testMaskCondition(fmt.mask, r, c)) modules[r]![c] = !modules[r]![c];
    }
  }

  const bits: number[] = [];
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const col = right - j;
        const upward = ((right + 1) & 2) === 0;
        const row = upward ? size - 1 - vert : vert;
        if (!func[row]![col]) bits.push(modules[row]![col] ? 1 : 0);
      }
    }
  }

  const totalCodewords = Math.floor(testRawModules(version) / 8);
  if (bits.length < totalCodewords * 8) throw new Error('thiếu bit dữ liệu');
  const stream: number[] = [];
  for (let i = 0; i < totalCodewords; i++) {
    let b = 0;
    for (let j = 0; j < 8; j++) b = (b << 1) | bits[i * 8 + j]!;
    stream.push(b);
  }

  const ecLen = SPEC_ECC[fmt.ecc][version]!;
  const blockCount = SPEC_BLOCKS[fmt.ecc][version]!;
  const dataTotal = totalCodewords - ecLen * blockCount;
  const shortDataLen = Math.floor(dataTotal / blockCount);
  const extra = dataTotal % blockCount;
  const shortCount = blockCount - extra;
  const dataBlocks = Array.from(
    { length: blockCount },
    (_, i) => new Array<number>(shortDataLen + (i < shortCount ? 0 : 1)).fill(0),
  );
  const eccBlocks = Array.from({ length: blockCount }, () => new Array<number>(ecLen).fill(0));
  let k = 0;
  const maxDataLen = shortDataLen + (extra > 0 ? 1 : 0);
  for (let i = 0; i < maxDataLen; i++) {
    for (let b = 0; b < blockCount; b++) {
      if (i < dataBlocks[b]!.length) dataBlocks[b]![i] = stream[k++]!;
    }
  }
  for (let i = 0; i < ecLen; i++) {
    for (let b = 0; b < blockCount; b++) eccBlocks[b]![i] = stream[k++]!;
  }
  if (k !== totalCodewords) throw new Error('số codeword sau tách khối lệch');

  const dataBytes: number[] = [];
  for (let b = 0; b < blockCount; b++) {
    const block = [...dataBlocks[b]!, ...eccBlocks[b]!];
    for (let i = 0; i < ecLen; i++) {
      if (evalPoly(block, T_EXP[i]!) !== 0) throw new Error(`Reed–Solomon sai ở khối ${b}, syndrome ${i}`);
    }
    dataBytes.push(...dataBlocks[b]!);
  }

  const dbits: number[] = [];
  for (const b of dataBytes) for (let i = 7; i >= 0; i--) dbits.push((b >>> i) & 1);
  let pos = 0;
  const read = (n: number): number => {
    if (pos + n > dbits.length) throw new Error('hết bit khi đọc dữ liệu');
    let v = 0;
    for (let i = 0; i < n; i++) v = (v << 1) | dbits[pos++]!;
    return v;
  };
  const mode = read(4);
  if (mode !== 4) throw new Error(`chế độ không phải byte (${mode})`);
  const count = read(version <= 9 ? 8 : 16);
  if (pos + count * 8 > dbits.length) throw new Error('số byte khai báo vượt dữ liệu');
  const payload = new Uint8Array(count);
  for (let i = 0; i < count; i++) payload[i] = read(8);
  const text = new TextDecoder('utf-8', { fatal: true }).decode(payload);

  const remaining = dbits.length - pos;
  const termLen = Math.min(4, remaining);
  for (let i = 0; i < termLen; i++) if (read(1) !== 0) throw new Error('terminator khác 0');
  while (pos % 8 !== 0) if (read(1) !== 0) throw new Error('đệm tới biên byte khác 0');
  let padIndex = 0;
  while (pos < dbits.length) {
    const pad = read(8);
    const want = padIndex % 2 === 0 ? 0xec : 0x11;
    if (pad !== want) throw new Error(`pad byte sai: 0x${pad.toString(16)}`);
    padIndex++;
  }
  return { text, version, ecc: fmt.ecc, mask: fmt.mask };
}

/** Điểm phạt theo ISO/IEC 18004, viết riêng trong test để đối chiếu chọn mask. */
function penaltyTest(m: boolean[][]): number {
  const n = m.length;
  let score = 0;
  const line = (get: (i: number) => boolean) => {
    const arr: boolean[] = [];
    for (let i = 0; i < n; i++) arr.push(get(i));
    let run = 1;
    for (let i = 1; i <= n; i++) {
      if (i < n && arr[i] === arr[i - 1]) run++;
      else {
        if (run >= 5) score += 3 + (run - 5);
        run = 1;
      }
    }
    // N3: thêm 4 ô trắng mỗi đầu (như vùng yên) rồi tìm cụm 1:1:3:1:1 có ≥4 trắng một bên.
    const ext = [false, false, false, false, ...arr, false, false, false, false];
    const runs: { dark: boolean; len: number }[] = [];
    for (const b of ext) {
      const last = runs[runs.length - 1];
      if (last && last.dark === b) last.len++;
      else runs.push({ dark: b, len: 1 });
    }
    for (let i = 1; i + 5 < runs.length; i += 2) {
      const d1 = runs[i]!;
      const l1 = runs[i + 1]!;
      const d3 = runs[i + 2]!;
      const l2 = runs[i + 3]!;
      const d2 = runs[i + 4]!;
      const k = d1.len;
      if (!d1.dark || l1.dark || !d3.dark || l2.dark || !d2.dark) continue;
      if (l1.len !== k || d3.len !== 3 * k || l2.len !== k || d2.len !== k) continue;
      const left = runs[i - 1]!;
      const right = runs[i + 5]!;
      if (right.len >= 4 * k && left.len >= k) score += 40;
      if (left.len >= 4 * k && right.len >= k) score += 40;
    }
  };
  for (let r = 0; r < n; r++) line(c => m[r]![c]!);
  for (let c = 0; c < n; c++) line(r => m[r]![c]!);
  for (let r = 0; r < n - 1; r++) {
    for (let c = 0; c < n - 1; c++) {
      const v = m[r]![c]!;
      if (m[r]![c + 1] === v && m[r + 1]![c] === v && m[r + 1]![c + 1] === v) score += 3;
    }
  }
  let dark = 0;
  for (const row of m) for (const b of row) if (b) dark++;
  const total = n * n;
  const k = Math.ceil(Math.abs(dark * 20 - total * 10) / total) - 1;
  score += k * 10;
  return score;
}

/** Tách ma trận từ chuỗi SVG do qrSvg/phiếu in tạo ra (đọc viewBox và path). */
function parseSvgMatrix(svg: string): { matrix: boolean[][]; box: number } {
  const vb = /viewBox="0 0 (\d+) (\d+)"/.exec(svg);
  const pathMatch = /<path d="([^"]*)"/.exec(svg);
  if (!vb || !pathMatch) throw new Error('thiếu viewBox hoặc path trong SVG');
  const box = Number(vb[1]);
  if (Number(vb[2]) !== box) throw new Error('viewBox không vuông');
  const matrix = Array.from({ length: box }, () => new Array<boolean>(box).fill(false));
  const path = pathMatch[1]!;
  const re = /M(\d+) (\d+)h1v1h-1z/g;
  let match: RegExpExecArray | null;
  let consumed = 0;
  let boxes = 0;
  while ((match = re.exec(path))) {
    const x = Number(match[1]);
    const y = Number(match[2]);
    if (x < 0 || y < 0 || x >= box || y >= box) throw new Error('toạ độ path ngoài viewBox');
    matrix[y]![x] = true;
    consumed += match[0].length;
    boxes++;
  }
  if (boxes === 0 || consumed !== path.length) throw new Error('path có lệnh lạ');
  return { matrix, box };
}

/** Bỏ vùng yên, đồng thời khẳng định vùng đó hoàn toàn trắng. */
function cropQuiet(matrix: boolean[][], quiet = QR_QUIET_ZONE): boolean[][] {
  const n = matrix.length;
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      const border = r < quiet || c < quiet || r >= n - quiet || c >= n - quiet;
      if (border && matrix[r]![c]) throw new Error('có ô đen trong vùng yên');
    }
  }
  const inner: boolean[][] = [];
  for (let r = quiet; r < n - quiet; r++) inner.push(matrix[r]!.slice(quiet, n - quiet));
  return inner;
}

function originalSvgFromSheet(html: string): string {
  const m = /<svg\b[\s\S]*?<\/svg>/.exec(html);
  if (!m) throw new Error('phiếu in không có SVG');
  return m[0];
}

// ===========================================================================
// Hằng số & neo theo chuẩn
// ===========================================================================

console.log('\nHằng số và neo theo ISO/IEC 18004');
{
  eq(
    'dung lượng byte M: v1/v2/v10/v40',
    [qrByteCapacity(1, 'M'), qrByteCapacity(2, 'M'), qrByteCapacity(10, 'M'), qrByteCapacity(40, 'M')],
    [14, 26, 213, 2331],
  );
  eq(
    'dung lượng byte Q: v1/v2/v10/v40',
    [qrByteCapacity(1, 'Q'), qrByteCapacity(2, 'Q'), qrByteCapacity(10, 'Q'), qrByteCapacity(40, 'Q')],
    [11, 20, 151, 1663],
  );
  const c0 = encodeQr('https://hfoto.vn/g/abc', { mask: 0 });
  eq('format info M/mask 0 = 0x5412 ở cả hai bản', [readRawFormat(c0.modules, 1), readRawFormat(c0.modules, 2)], [0x5412, 0x5412]);
  const v7 = encodeQr('https://hfoto.vn/g/abc', { version: 7, mask: 0 });
  eq('version info v7 = 0x07C94 ở cả hai bản', [readRawVersion(v7.modules, 'tr'), readRawVersion(v7.modules, 'bl')], [0x07c94, 0x07c94]);
  eq(
    'utf8Encode khớp Buffer cho tiếng Việt, emoji và surrogate lẻ',
    ['', 'abc', 'Tiếng Việt có dấu', '🎉📷', 'a\uD800b', '\uDC00'].map(s =>
      JSON.stringify(utf8Encode(s)) === JSON.stringify(Array.from(Buffer.from(s, 'utf8'))),
    ),
    [true, true, true, true, true, true],
  );
}

// ===========================================================================
// Giải mã độc lập nhiều URL
// ===========================================================================

function roundTrip(label: string, url: string, ecc: QrEcc = 'M'): QrCode {
  const code = encodeQr(url, { ecc });
  let dec: DecodedQr | null = null;
  try {
    dec = decodeQr(code.modules);
  } catch (e) {
    check(`${label}: giải mã được`, false, e instanceof Error ? e.message : String(e));
    return code;
  }
  check(`${label}: giải lại đúng chuỗi`, dec.text === url, `nhận ${JSON.stringify(dec.text)}`);
  eq(`${label}: phiên bản/mức/mask khớp`, [dec.version, dec.ecc, dec.mask], [code.version, ecc, code.mask]);
  const bytes = Buffer.byteLength(url, 'utf8');
  check(`${label}: vừa sức chứa v${code.version}`, bytes <= qrByteCapacity(code.version, ecc));
  check(
    `${label}: là phiên bản nhỏ nhất`,
    code.version === 1 || bytes > qrByteCapacity(code.version - 1, ecc),
    `${bytes} byte, v${code.version}`,
  );
  return code;
}

console.log('\nGiải mã độc lập: URL ngắn, dài, tiếng Việt, ký tự đặc biệt');
{
  eq('rỗng 1 ký tự dùng v1', roundTrip('URL 1 ký tự', 'x').version, 1);
  eq('URL 25 byte M dùng v2', roundTrip('URL ngắn', 'https://hfoto.vn/g/abc123').version, 2);
  eq('URL 25 byte Q dùng v3', roundTrip('URL ngắn mức Q', 'https://hfoto.vn/g/abc123', 'Q').version, 3);
  roundTrip('URL tạo link demo', 'https://example.test/g/9mPq2vT7xK4cN8sW1zR5');

  const prefix = 'https://hfoto.vn/g/';
  eq('180 byte M đúng v9 (8 bit đếm)', roundTrip('biên v9', prefix + 'B'.repeat(180 - prefix.length)).version, 9);
  const v10 = roundTrip('biên v10 (16 bit đếm)', prefix + 'A'.repeat(199 - prefix.length));
  eq('199 byte M dùng v10', v10.version, 10);
  roundTrip('URL dài ~200 ký tự', prefix + 'aB3-_'.repeat(40));
  roundTrip('URL dài mức Q', prefix + 'aB3-_'.repeat(40), 'Q');
  roundTrip('tiếng Việt có dấu (UTF-8)', 'https://hfoto.vn/g/album?t=Đám cưới Minh & Lan — ảnh chọn');
  roundTrip(
    'URL percent-encoded tiếng Việt',
    'https://hfoto.vn/g/abc?ten=' + encodeURIComponent('Tiệc cưới của Minh và Lan tại Đà Lạt — album ảnh chọn lọc'),
  );
  roundTrip('ký tự đặc biệt', `https://hfoto.vn/g/a?b=1&c=2#/x?y="z"<script>&q='1'&r=%25`);
  roundTrip('emoji (surrogate pair)', 'https://hfoto.vn/g/🎉?ten=Nguyễn%20Văn%20A&emoji=📷');
  roundTrip('tiếng Việt mức Q', 'https://hfoto.vn/g/album?t=Ảnh cưới — Đà Lạt', 'Q');

  const max = roundTrip('đầy sức chứa v40 M', 'z'.repeat(qrByteCapacity(40, 'M')));
  eq('2331 byte dùng v40', max.version, 40);
  throws('vượt sức chứa M báo lỗi rõ', () => encodeQr('z'.repeat(2332)), 'quá dài');
  throws('vượt sức chứa Q báo lỗi rõ', () => encodeQr('z'.repeat(1664), { ecc: 'Q' }), 'quá dài');
  throws('ép phiên bản quá nhỏ báo lỗi', () => encodeQr('https://hfoto.vn/g/abc123', { version: 1 }), 'không vừa');
  throws('phiên bản ngoài 1..40', () => encodeQr('x', { version: 41 }), '1 đến 40');
  throws('mask ngoài 0..7', () => encodeQr('x', { mask: 8 }), '0 đến 7');
}

console.log('\nMask 0..7 và chọn mask tối ưu theo điểm phạt');
{
  const url = 'https://hfoto.vn/g/mask?ten=Đám cưới';
  for (let mask = 0; mask < 8; mask++) {
    const code = encodeQr(url, { mask });
    const dec = decodeQr(code.modules);
    check(`ép mask ${mask} giải lại đúng`, dec.text === url && dec.mask === mask && dec.version === code.version);
  }
  const chosen = encodeQr(url);
  const scores: number[] = [];
  for (let mask = 0; mask < 8; mask++) {
    scores.push(penaltyTest(encodeQr(url, { mask }).modules));
  }
  const minScore = Math.min(...scores);
  const expectedMask = scores.findIndex(s => s === minScore);
  eq('mask mặc định là mask điểm phạt thấp nhất', [chosen.mask, scores[chosen.mask!]], [expectedMask, minScore]);
  eq('mã tất định qua hai lần sinh', encodeQr(url).modules, encodeQr(url).modules);
}

console.log('\nXuất SVG');
{
  const url = 'https://hfoto.vn/g/svg?t=Tiệc cưới & <script>';
  const code = encodeQr(url);
  const svg = qrSvg(code);
  const parsed = parseSvgMatrix(svg);
  eq('viewBox cộng vùng yên 4 module mỗi bên', [parsed.box, qrViewBoxSize(code)], [code.size + 8, code.size + 8]);
  let quietOk = true;
  let decText = '';
  try {
    decText = decodeQr(cropQuiet(parsed.matrix)).text;
  } catch {
    quietOk = false;
  }
  check('SVG có vùng yên trắng và giải lại đúng URL', quietOk && decText === url);
  check('SVG có nền trắng và path đen', svg.includes('fill="#ffffff"') && svg.includes('fill="#000000"'));
  check('SVG không chứa chữ người dùng chưa thoát', !svg.includes('<script'));
  const withSize = qrSvg(code, { width: '78mm', height: '78mm' });
  check('SVG nhận kích thước mm', withSize.includes('width="78mm"') && withSize.includes('height="78mm"'));
}

// ===========================================================================
// Phiếu in A6
// ===========================================================================

console.log('\nPhiếu in A6: khổ giấy, thoát ký tự, mã giải đúng URL');
{
  const title =
    'Minh & Lan — Tiệc cưới </title><script>alert(1)</script> "nhà" \'một\' <img src=x onerror=alert(1)>';
  const shareTitle = 'Album khách </style><b>đậm</b>';
  const url = 'https://hfoto.vn/g/abc123?ten=Đám cưới & <tiệc> "nhà" \'x\'';
  const sheet = buildPrintSheet({ sessionName: title, shareTitle, url });
  const html = sheet.html;

  eq('hằng số A6 105×148 mm', [A6_WIDTH_MM, A6_HEIGHT_MM], [105, 148]);
  check('có @page A6 và kích thước mm trong CSS', html.includes('@page { size: A6 portrait; margin: 0; }') && html.includes('width: 105mm') && html.includes('height: 148mm'));
  check('có charset UTF-8 và lang vi', html.includes('<meta charset="utf-8">') && html.includes('<html lang="vi">'));
  check('có CSP chặn script', html.includes("default-src 'none'") && html.includes("style-src 'unsafe-inline'"));
  check('toàn tài liệu không có thẻ script', !/<\s*script/i.test(html));
  check('không chèn thẻ img từ tên buổi', !/<\s*img/i.test(html));
  check('tên buổi được thoát đúng', html.includes(escapeHtml(title)));
  check('tiêu đề link được thoát đúng', html.includes(escapeHtml(shareTitle)));
  check('không còn chuỗi đóng thẻ/mở script thô', !html.includes('</title><script') && !html.includes('</style><b>') && !html.includes('<img src=x'));

  const svg = originalSvgFromSheet(html);
  check('SVG trong phiếu rộng/cao 78mm', svg.includes('width="78mm"') && svg.includes('height="78mm"'));
  const parsed = parseSvgMatrix(svg);
  eq('viewBox phiếu = mã + vùng yên', parsed.box, sheet.code.size + 2 * QR_QUIET_ZONE);
  let dec: DecodedQr | null = null;
  let quietOk = true;
  try {
    dec = decodeQr(cropQuiet(parsed.matrix));
  } catch {
    quietOk = false;
  }
  check('vùng yên phiếu đủ 4 module trắng', quietOk);
  check('mã trong phiếu giải ra đúng URL (UTF-8)', dec?.text === url, dec ? JSON.stringify(dec.text) : 'không giải được');
  eq('phiếu giữ đúng phiên bản/mức của mã', [dec?.version, dec?.ecc], [sheet.code.version, sheet.code.ecc]);

  const expectedShort = 'hfoto.vn/g/abc123?ten=Đám cưới & <tiệc> "nhà" \'x\'';
  eq('link in dạng ngắn (bỏ https://)', sheet.shortLink, expectedShort);
  check('link ngắn được thoát trong HTML', html.includes(escapeHtml(expectedShort)));
  check('không in URL đầy đủ ra chữ', !html.includes('https://hfoto.vn'));
  check('có lời hướng dẫn quét mã', html.includes('Quét mã để mở album'));
  check('tên file an toàn, không dấu, không đường dẫn', /^phieu-qr-[a-z0-9-]+\.html$/.test(sheet.filename) && !sheet.filename.includes('/'));
}
{
  const sheet = buildPrintSheet({ sessionName: '   ', url: 'https://example.test/g/x' });
  check('tên buổi trống dùng mặc định', sheet.sessionName === 'Buổi chụp' && sheet.html.includes('<h1 class="title">Buổi chụp</h1>'));
  eq('slug tiếng Việt', [slugifyName('Minh & Lan — Tiệc cưới'), slugifyName('Đám cưới Đà Lạt')], ['minh-lan-tiec-cuoi', 'dam-cuoi-da-lat']);
  eq('slug không còn đường dẫn', slugifyName('../../etc/passwd'), 'etc-passwd');
  eq('tên file mặc định', printSheetFileName(''), 'phieu-qr-album.html');
  throws('link trống báo lỗi rõ', () => buildPrintSheet({ sessionName: 'A', url: '   ' }), 'chưa có địa chỉ');
  eq('link ngắn bỏ www', shortLinkText('http://www.hfoto.vn/g/abc?x=1#y'), 'hfoto.vn/g/abc?x=1#y');
  eq('link không có scheme giữ nguyên', shortLinkText('hfoto.vn/g/abc'), 'hfoto.vn/g/abc');
}

// ===========================================================================
// ShareQrController (không cần React)
// ===========================================================================

console.log('\nShareQrController: xem trước, mở, tải, lỗi');
{
  const target: ShareQrTarget = {
    id: 'share-1',
    sessionName: 'Minh & Lan — Tiệc cưới',
    shareTitle: 'Album khách',
    url: 'https://hfoto.vn/g/abc123',
  };
  const calls: { kind: string; html: string; filename: string }[] = [];
  let release: (() => void) | null = null;
  const actions: PrintSheetActions = {
    open(html, filename) {
      calls.push({ kind: 'open', html, filename });
      return new Promise<void>(resolve => {
        release = resolve;
      });
    },
    download(html, filename) {
      calls.push({ kind: 'download', html, filename });
    },
  };
  const c = new ShareQrController(actions);
  const events: ShareQrState[] = [];
  c.subscribe(() => events.push(c.getSnapshot()));
  check('có hành động in', c.hasPrintActions());

  const pending = c.openSheet(target);
  await Promise.resolve();
  check('đang mở: bận đúng link', c.getSnapshot().busyId === 'share-1');
  // Bấm lần hai trong lúc bận không mở thêm tab.
  const again = c.openSheet(target);
  release!();
  await pending;
  await again;
  eq('mở phiếu gọi đúng 1 lần', [calls.length, calls[0]?.kind, calls[0]?.filename], [1, 'open', 'phieu-qr-minh-lan-tiec-cuoi.html']);
  eq('mở phiếu gửi đúng HTML của bộ dựng', calls[0]?.html, buildPrintSheet(target).html);
  eq('bận tắt sau khi xong', [c.getSnapshot().busyId, c.getSnapshot().error], [null, null]);
  check('có snapshot bận rồi rảnh', events.some(e => e.busyId === 'share-1') && events.at(-1)?.busyId === null);

  await c.downloadSheet(target);
  eq('tải phiếu gọi đúng', [calls[1]?.kind, calls[1]?.filename], ['download', 'phieu-qr-minh-lan-tiec-cuoi.html']);

  c.togglePreview(target);
  eq('xem trước mở theo id link', c.getSnapshot().previewId, 'share-1');
  c.togglePreview(target);
  eq('bấm lại thì đóng xem trước', c.getSnapshot().previewId, null);

  c.togglePreview({ ...target, url: '   ' });
  check(
    'link trống: báo lỗi, không mở xem trước',
    c.getSnapshot().previewId === null && (c.getSnapshot().error?.message ?? '').includes('chưa có địa chỉ'),
  );
  c.closePreview();
  eq('đóng xem trước xoá lỗi', c.getSnapshot(), { previewId: null, busyId: null, error: null });
}

{
  const target: ShareQrTarget = { id: 's2', sessionName: 'Buổi chụp', url: 'https://hfoto.vn/g/abc' };
  const bad = new ShareQrController({
    open() {
      throw new Error('Trình duyệt chặn cửa sổ mới. Hãy cho phép rồi thử lại.');
    },
    download() {
      throw new Error('Ổ đĩa đầy');
    },
  });
  await bad.openSheet(target);
  eq('lỗi mở phiếu giữ nguyên câu của trình duyệt', bad.getSnapshot().error, {
    id: 's2',
    message: 'Trình duyệt chặn cửa sổ mới. Hãy cho phép rồi thử lại.',
  });
  eq('lỗi mở phiếu không kẹt bận', bad.getSnapshot().busyId, null);
  await bad.downloadSheet(target);
  eq('lỗi tải phiếu hiện nguyên câu', bad.getSnapshot().error, { id: 's2', message: 'Ổ đĩa đầy' });
}

{
  const target: ShareQrTarget = { id: 's3', sessionName: 'Buổi chụp', url: 'https://hfoto.vn/g/abc' };
  const none = new ShareQrController(null);
  check('máy không có trình duyệt: không có hành động in', !none.hasPrintActions());
  await none.openSheet(target);
  check('không có trình duyệt: báo rõ chưa mở được', (none.getSnapshot().error?.message ?? '').includes('chưa mở được phiếu in'));
  eq('không có trình duyệt: không kẹt bận', none.getSnapshot().busyId, null);
  none.togglePreview(target);
  eq('không có trình duyệt vẫn xem trước tại chỗ', none.getSnapshot().previewId, 's3');
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
if (failed > 0) process.exit(1);
