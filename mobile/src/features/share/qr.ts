/**
 * Sinh mã QR theo ISO/IEC 18004 — chế độ byte, mã hoá UTF-8, mức sửa lỗi M hoặc Q.
 *
 * Tự viết thay vì thêm thư viện: app đóng không cần thêm một gói nữa chỉ để vẽ một
 * ma trận tĩnh, và bộ mã hoá này chạy được cả trong React Native lẫn Node (test).
 * Chỉ cài những phần thật sự dùng: byte mode, không Kanji/numeric/alphanumeric,
 * hai mức M/Q; mọi phiên bản 1–40.
 */

export type QrEcc = 'M' | 'Q';

export interface QrCode {
  text: string;
  ecc: QrEcc;
  /** 1–40; chọn phiên bản nhỏ nhất chứa đủ dữ liệu trừ khi người gọi ép. */
  version: number;
  /** Mask 0–7 đã chọn theo quy tắc điểm phạt. */
  mask: number;
  /** Số module một cạnh, không tính vùng yên. */
  size: number;
  /** `true` là ô đen; chỉ số `[hàng][cột]`. */
  modules: boolean[][];
}

export interface QrOptions {
  ecc?: QrEcc;
  /** Ép phiên bản (dùng cho test); vắng là phiên bản nhỏ nhất vừa. */
  version?: number;
  /** Ép mask (dùng cho test); vắng là mask điểm phạt thấp nhất. */
  mask?: number;
}

export const QR_MAX_VERSION = 40;

/** Vùng trắng tối thiểu quanh mã theo chuẩn, tính bằng module. */
export const QR_QUIET_ZONE = 4;

/** Số codeword sửa lỗi mỗi khối, theo [ecc][version] (index 0 để trống). */
const ECC_CODEWORDS_PER_BLOCK: Record<QrEcc, readonly number[]> = {
  M: [
    0, 10, 16, 26, 18, 24, 16, 18, 22, 22, 26, 30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
    26, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  ],
  Q: [
    0, 13, 22, 18, 26, 18, 24, 18, 22, 20, 24, 28, 26, 24, 20, 30, 24, 28, 28, 26, 30,
    28, 30, 30, 30, 30, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30,
  ],
};

/** Số khối sửa lỗi theo [ecc][version]. */
const NUM_EC_BLOCKS: Record<QrEcc, readonly number[]> = {
  M: [
    0, 1, 1, 1, 2, 2, 4, 4, 4, 5, 5, 5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
    17, 17, 18, 20, 21, 23, 25, 26, 28, 29, 31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
  ],
  Q: [
    0, 1, 1, 2, 2, 4, 4, 6, 6, 8, 8, 8, 10, 12, 16, 12, 17, 16, 18, 21, 20,
    23, 23, 25, 27, 29, 34, 34, 35, 38, 40, 43, 45, 48, 51, 53, 56, 59, 62, 65, 68,
  ],
};

/** Toạ độ tâm các mẫu căn chỉnh, theo phiên bản. */
const ALIGNMENT_POSITIONS: readonly (readonly number[])[] = [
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

/** Bit chỉ báo mức sửa lỗi trong format info. */
const ECC_FORMAT_BITS: Record<QrEcc, number> = { M: 0, Q: 3 };

/** UTF-8 theo chuẩn, thay surrogate lẻ bằng U+FFFD như TextEncoder. */
export function utf8Encode(text: string): number[] {
  const out: number[] = [];
  for (let i = 0; i < text.length; i++) {
    let cp = text.charCodeAt(i);
    if (cp >= 0xd800 && cp <= 0xdbff) {
      const low = i + 1 < text.length ? text.charCodeAt(i + 1) : 0;
      if (low >= 0xdc00 && low <= 0xdfff) {
        cp = 0x10000 + ((cp - 0xd800) << 10) + (low - 0xdc00);
        i++;
      } else {
        cp = 0xfffd;
      }
    } else if (cp >= 0xdc00 && cp <= 0xdfff) {
      cp = 0xfffd;
    }
    if (cp < 0x80) out.push(cp);
    else if (cp < 0x800) out.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f));
    else if (cp < 0x10000) {
      out.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
    } else {
      out.push(
        0xf0 | (cp >> 18),
        0x80 | ((cp >> 12) & 0x3f),
        0x80 | ((cp >> 6) & 0x3f),
        0x80 | (cp & 0x3f),
      );
    }
  }
  return out;
}

/** Số module dữ liệu thô (tính cả bit dư) của một phiên bản. */
function rawDataModules(version: number): number {
  let result = (16 * version + 128) * version + 64;
  if (version >= 2) {
    const numAlign = Math.floor(version / 7) + 2;
    result -= (25 * numAlign - 10) * numAlign - 55;
    if (version >= 7) result -= 36;
  }
  return result;
}

function eccPerBlock(version: number, ecc: QrEcc): number {
  return ECC_CODEWORDS_PER_BLOCK[ecc][version]!;
}

function numBlocks(version: number, ecc: QrEcc): number {
  return NUM_EC_BLOCKS[ecc][version]!;
}

function dataCodewordCount(version: number, ecc: QrEcc): number {
  return Math.floor(rawDataModules(version) / 8) - eccPerBlock(version, ecc) * numBlocks(version, ecc);
}

function countBits(version: number): number {
  // Chế độ byte: 8 bit đếm cho v1–9, 16 bit cho v10–40.
  return version <= 9 ? 8 : 16;
}

function fits(bytes: number, version: number, ecc: QrEcc): boolean {
  if (bytes >= 1 << countBits(version)) return false;
  return 4 + countBits(version) + bytes * 8 <= dataCodewordCount(version, ecc) * 8;
}

/** Số byte UTF-8 tối đa chứa được ở một phiên bản/mức. */
export function qrByteCapacity(version: number, ecc: QrEcc): number {
  const bits = dataCodewordCount(version, ecc) * 8 - 4 - countBits(version);
  return Math.floor(bits / 8);
}

function generatorPoly(degree: number): number[] {
  // Hệ số bậc cao trước; chia hết cho (x - α^i), i = 0..degree-1.
  let poly = [1];
  for (let i = 0; i < degree; i++) {
    const root = GF_EXP[i]!;
    const next = new Array<number>(poly.length + 1).fill(0);
    for (let j = 0; j < poly.length; j++) {
      const c = poly[j]!;
      next[j] = next[j]! ^ c;
      next[j + 1] = next[j + 1]! ^ gfMul(c, root);
    }
    poly = next;
  }
  return poly;
}

const GF_EXP: number[] = new Array<number>(512).fill(0);
const GF_LOG: number[] = new Array<number>(256).fill(0);
{
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) GF_EXP[i] = GF_EXP[i - 255]!;
}

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a]! + GF_LOG[b]!]!;
}

function rsRemainder(data: readonly number[], gen: readonly number[]): number[] {
  const degree = gen.length - 1;
  const rem = new Array<number>(degree).fill(0);
  for (const b of data) {
    const factor = b ^ rem[0]!;
    for (let i = 0; i < degree - 1; i++) rem[i] = rem[i + 1]!;
    rem[degree - 1] = 0;
    if (factor !== 0) {
      for (let i = 0; i < degree; i++) rem[i] = rem[i]! ^ gfMul(gen[i + 1]!, factor);
    }
  }
  return rem;
}

function addEccAndInterleave(data: number[], version: number, ecc: QrEcc): number[] {
  const ecLen = eccPerBlock(version, ecc);
  const blocks = numBlocks(version, ecc);
  const total = Math.floor(rawDataModules(version) / 8);
  // Khối ngắn đứng trước, phần dư chia cho các khối cuối (đúng thứ tự ISO).
  const shortCount = blocks - (total % blocks);
  const shortTotalLen = Math.floor(total / blocks);
  const shortDataLen = shortTotalLen - ecLen;
  const gen = generatorPoly(ecLen);
  const parts: { data: number[]; ecc: number[] }[] = [];
  let offset = 0;
  for (let i = 0; i < blocks; i++) {
    const len = shortDataLen + (i < shortCount ? 0 : 1);
    const blockData = data.slice(offset, offset + len);
    offset += len;
    parts.push({ data: blockData, ecc: rsRemainder(blockData, gen) });
  }
  if (offset !== data.length) throw new Error('QR: số codeword dữ liệu không khớp phiên bản.');
  const out: number[] = [];
  const maxDataLen = shortDataLen + (blocks > shortCount ? 1 : 0);
  for (let i = 0; i < maxDataLen; i++) {
    for (const p of parts) {
      const v = p.data[i];
      if (v !== undefined) out.push(v);
    }
  }
  for (let i = 0; i < ecLen; i++) {
    for (const p of parts) out.push(p.ecc[i]!);
  }
  if (out.length !== total) throw new Error('QR: số codeword sau ghép không khớp.');
  return out;
}

class BitBuffer {
  private readonly bits: number[] = [];

  get length(): number {
    return this.bits.length;
  }

  push(value: number, length: number): void {
    for (let i = length - 1; i >= 0; i--) this.bits.push((value >>> i) & 1);
  }

  toBytes(): number[] {
    const out: number[] = [];
    for (let i = 0; i < this.bits.length; i += 8) {
      let b = 0;
      for (let j = 0; j < 8; j++) b = (b << 1) | (this.bits[i + j] ?? 0);
      out.push(b);
    }
    return out;
  }
}

function formatBits(ecc: QrEcc, mask: number): number {
  const data = (ECC_FORMAT_BITS[ecc] << 3) | mask;
  let rem = data;
  for (let i = 0; i < 10; i++) rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
  return ((data << 10) | rem) ^ 0x5412;
}

function versionBits(version: number): number {
  let rem = version;
  for (let i = 0; i < 12; i++) rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
  return (version << 12) | rem;
}

interface Grid {
  modules: boolean[][];
  func: boolean[][];
}

function emptyGrid(size: number, fill: boolean): boolean[][] {
  return Array.from({ length: size }, () => new Array<boolean>(size).fill(fill));
}

/** Đặt format info; dùng cho cả bản tạm (mask 0, chỉ để giữ chỗ) lẫn bản cuối. */
function writeFormat(
  set: (row: number, col: number, dark: boolean) => void,
  size: number,
  ecc: QrEcc,
  mask: number,
): void {
  const bits = formatBits(ecc, mask);
  const bit = (i: number) => ((bits >>> i) & 1) !== 0;
  for (let i = 0; i <= 5; i++) set(i, 8, bit(i));
  set(7, 8, bit(6));
  set(8, 8, bit(7));
  set(8, 7, bit(8));
  for (let i = 9; i < 15; i++) set(8, 14 - i, bit(i));
  for (let i = 0; i < 8; i++) set(8, size - 1 - i, bit(i));
  for (let i = 8; i < 15; i++) set(size - 15 + i, 8, bit(i));
  set(size - 8, 8, true);
}

/** Mẫu chức năng: finder, timing, căn chỉnh, version info, chừa chỗ format info. */
function drawFunctionPatterns(version: number, ecc: QrEcc): Grid {
  const size = version * 4 + 17;
  const modules = emptyGrid(size, false);
  const func = emptyGrid(size, false);
  const set = (row: number, col: number, dark: boolean) => {
    if (row < 0 || row >= size || col < 0 || col >= size) return;
    modules[row]![col] = dark;
    func[row]![col] = true;
  };

  // Timing vẽ trước để finder đè đúng phần chồng lấn.
  for (let i = 0; i < size; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }
  const finder = (cr: number, cc: number) => {
    for (let dr = -4; dr <= 4; dr++) {
      for (let dc = -4; dc <= 4; dc++) {
        const dist = Math.max(Math.abs(dr), Math.abs(dc));
        set(cr + dr, cc + dc, dist !== 2 && dist !== 4);
      }
    }
  };
  finder(3, 3);
  finder(3, size - 4);
  finder(size - 4, 3);

  const pos = ALIGNMENT_POSITIONS[version] ?? [];
  const n = pos.length;
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < n; j++) {
      if ((i === 0 && j === 0) || (i === 0 && j === n - 1) || (i === n - 1 && j === 0)) continue;
      const cr = pos[i]!;
      const cc = pos[j]!;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          set(cr + dr, cc + dc, Math.max(Math.abs(dr), Math.abs(dc)) !== 1);
        }
      }
    }
  }

  if (version >= 7) {
    const bits = versionBits(version);
    for (let i = 0; i < 18; i++) {
      const dark = ((bits >>> i) & 1) !== 0;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      set(b, a, dark);
      set(a, b, dark);
    }
  }

  // Giữ chỗ format info trước khi rải dữ liệu (bit thật ghi sau khi chọn mask).
  writeFormat(set, size, ecc, 0);
  return { modules, func };
}

function drawCodewords(grid: Grid, codewords: readonly number[]): void {
  const { modules, func } = grid;
  const size = modules.length;
  const totalBits = codewords.length * 8;
  let bitIndex = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const col = right - j;
        const upward = ((right + 1) & 2) === 0;
        const row = upward ? size - 1 - vert : vert;
        if (!func[row]![col] && bitIndex < totalBits) {
          const byte = codewords[bitIndex >>> 3]!;
          const dark = ((byte >>> (7 - (bitIndex & 7))) & 1) !== 0;
          modules[row]![col] = dark;
          bitIndex++;
        }
      }
    }
  }
}

function maskCondition(mask: number, row: number, col: number): boolean {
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
      throw new Error(`QR: mask ${mask} không hợp lệ.`);
  }
}

function applyMask(modules: boolean[][], func: boolean[][], mask: number): void {
  const n = modules.length;
  for (let r = 0; r < n; r++) {
    for (let c = 0; c < n; c++) {
      if (!func[r]![c] && maskCondition(mask, r, c)) modules[r]![c] = !modules[r]![c];
    }
  }
}

const PENALTY_N1 = 3;
const PENALTY_N2 = 3;
const PENALTY_N3 = 40;
const PENALTY_N4 = 10;

function countFinderPatterns(history: readonly number[]): number {
  const n = history[1]!;
  const core =
    n > 0 && history[2] === n && history[3] === n * 3 && history[4] === n && history[5] === n;
  return (
    (core && history[0]! >= n * 4 && history[6]! >= n ? 1 : 0) +
    (core && history[6]! >= n * 4 && history[0]! >= n ? 1 : 0)
  );
}

function addHistory(len: number, history: number[], size: number): void {
  let run = len;
  // Run đầu/cuối sát biên được tính thêm vùng trắng biên (≥ 4 module).
  if (history[0] === 0) run += size;
  history.pop();
  history.unshift(run);
}

function linePenalty(get: (i: number) => boolean, size: number): number {
  let score = 0;
  let color = get(0);
  let run = 1;
  const history = [0, 0, 0, 0, 0, 0, 0];
  for (let i = 1; i < size; i++) {
    const c = get(i);
    if (c === color) {
      run++;
      if (run === 5) score += PENALTY_N1;
      else if (run > 5) score++;
    } else {
      addHistory(run, history, size);
      if (!color) score += countFinderPatterns(history) * PENALTY_N3;
      color = c;
      run = 1;
    }
  }
  if (color) {
    addHistory(run, history, size);
    run = 0;
  }
  addHistory(run + size, history, size);
  score += countFinderPatterns(history) * PENALTY_N3;
  return score;
}

function penaltyScore(modules: boolean[][]): number {
  const size = modules.length;
  let score = 0;
  for (let r = 0; r < size; r++) score += linePenalty(c => modules[r]![c]!, size);
  for (let c = 0; c < size; c++) score += linePenalty(r => modules[r]![c]!, size);
  for (let r = 0; r < size - 1; r++) {
    for (let c = 0; c < size - 1; c++) {
      const color = modules[r]![c]!;
      if (
        color === modules[r]![c + 1] &&
        color === modules[r + 1]![c] &&
        color === modules[r + 1]![c + 1]
      ) {
        score += PENALTY_N2;
      }
    }
  }
  let dark = 0;
  for (const row of modules) for (const cell of row) if (cell) dark++;
  const total = size * size;
  // total luôn lẻ nên tỉ lệ đen không thể đúng 50%; k = 0 ở vùng 45–55%.
  const k = Math.ceil((Math.abs(dark * 20 - total * 10)) / total) - 1;
  score += k * PENALTY_N4;
  return score;
}

function buildMatrix(
  version: number,
  ecc: QrEcc,
  codewords: readonly number[],
  forcedMask?: number,
): { modules: boolean[][]; mask: number } {
  const grid = drawFunctionPatterns(version, ecc);
  drawCodewords(grid, codewords);
  const masks = forcedMask === undefined ? [0, 1, 2, 3, 4, 5, 6, 7] : [forcedMask];
  let bestMask = 0;
  let bestScore = Infinity;
  let bestModules: boolean[][] | null = null;
  for (const mask of masks) {
    const candidate = grid.modules.map(row => [...row]);
    applyMask(candidate, grid.func, mask);
    const set = (row: number, col: number, dark: boolean) => {
      candidate[row]![col] = dark;
    };
    writeFormat(set, candidate.length, ecc, mask);
    const score = penaltyScore(candidate);
    if (score < bestScore) {
      bestScore = score;
      bestMask = mask;
      bestModules = candidate;
    }
  }
  return { modules: bestModules!, mask: bestMask };
}

/**
 * Sinh ma trận QR cho `text` (UTF-8, chế độ byte).
 *
 * Ném lỗi kèm câu tiếng Việt khi nội dung dài quá sức chứa phiên bản 40 — URL thật
 * của album (≤ ~200 ký tự) chỉ dùng tới khoảng phiên bản 10 (M) nên hiếm khi chạm.
 */
export function encodeQr(text: string, opts: QrOptions = {}): QrCode {
  const ecc = opts.ecc ?? 'M';
  if (ecc !== 'M' && ecc !== 'Q') throw new Error('QR: chỉ hỗ trợ mức sửa lỗi M hoặc Q.');
  const bytes = utf8Encode(text);
  if (opts.mask !== undefined && (!Number.isInteger(opts.mask) || opts.mask < 0 || opts.mask > 7)) {
    throw new Error('QR: mask phải từ 0 đến 7.');
  }
  let version: number;
  if (opts.version !== undefined) {
    if (!Number.isInteger(opts.version) || opts.version < 1 || opts.version > QR_MAX_VERSION) {
      throw new Error(`QR: phiên bản phải từ 1 đến ${QR_MAX_VERSION}.`);
    }
    if (!fits(bytes.length, opts.version, ecc)) {
      throw new Error(
        `Nội dung ${bytes.length} byte không vừa mã QR phiên bản ${opts.version} mức ${ecc} ` +
          `(tối đa ${qrByteCapacity(opts.version, ecc)} byte).`,
      );
    }
    version = opts.version;
  } else {
    version = 0;
    for (let v = 1; v <= QR_MAX_VERSION; v++) {
      if (fits(bytes.length, v, ecc)) {
        version = v;
        break;
      }
    }
    if (version === 0) {
      throw new Error(
        `Nội dung quá dài cho mã QR (${bytes.length} byte; mức ${ecc} tối đa ` +
          `${qrByteCapacity(QR_MAX_VERSION, ecc)} byte).`,
      );
    }
  }

  const bits = new BitBuffer();
  bits.push(0b0100, 4);
  bits.push(bytes.length, countBits(version));
  for (const b of bytes) bits.push(b, 8);
  const capacityBits = dataCodewordCount(version, ecc) * 8;
  bits.push(0, Math.min(4, capacityBits - bits.length));
  if (bits.length % 8 !== 0) bits.push(0, 8 - (bits.length % 8));
  const data = bits.toBytes();
  const dataLen = capacityBits / 8;
  const padStart = data.length;
  for (let i = padStart; i < dataLen; i++) {
    data.push((i - padStart) % 2 === 0 ? 0xec : 0x11);
  }
  const codewords = addEccAndInterleave(data, version, ecc);
  const built = buildMatrix(version, ecc, codewords, opts.mask);
  return {
    text,
    ecc,
    version,
    mask: built.mask,
    size: built.modules.length,
    modules: built.modules,
  };
}
