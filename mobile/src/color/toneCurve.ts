/**
 * Đường cong tông màu: công thức thuần, không import Skia.
 *
 * Cùng thuật toán với backend/internal/imaging/adjust/curve.go và đoạn SkSL sinh ra
 * ở cuối file. Nội suy monotone cubic Hermite kiểu Fritsch–Carlson (PCHIP): đường
 * cong không vọt quá giữa hai điểm điều khiển nên không làm gãy tông. Lý do chọn
 * và thứ tự áp dụng: docs/adjustments.md.
 */

export type CurvePoint = [number, number];
export type ToneCurveKey = 'toneCurve' | 'toneCurveRed' | 'toneCurveGreen' | 'toneCurveBlue';
export type ToneCurveChannel = 'master' | 'red' | 'green' | 'blue';

export const TONE_CURVE_KEYS: readonly ToneCurveKey[] = [
  'toneCurve',
  'toneCurveRed',
  'toneCurveGreen',
  'toneCurveBlue',
];

export const TONE_CURVE_KEY_BY_CHANNEL: Readonly<Record<ToneCurveChannel, ToneCurveKey>> = {
  master: 'toneCurve',
  red: 'toneCurveRed',
  green: 'toneCurveGreen',
  blue: 'toneCurveBlue',
};

/** Bốn trường đường cong dạng tuỳ chọn, dùng cho preset và bản ghi API. */
export type ToneCurveFields = Partial<Record<ToneCurveKey, readonly CurvePoint[]>>;

export const MAX_TONE_CURVE_POINTS = 8;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));

/** Đường cong đã chuẩn hoá: điểm tăng dần theo x, ít nhất 2 điểm. Rỗng = y = x. */
export function sanitizeCurve(raw: unknown): CurvePoint[] {
  if (!Array.isArray(raw)) return [];
  const parsed: { x: number; y: number; order: number }[] = [];
  raw.forEach((entry, order) => {
    if (!Array.isArray(entry) || entry.length !== 2) return;
    const [x, y] = entry as unknown[];
    if (typeof x !== 'number' || typeof y !== 'number' || !Number.isFinite(x) || !Number.isFinite(y)) {
      return;
    }
    parsed.push({ x: clamp01(x), y: clamp01(y), order });
  });
  // Sắp xếp theo x; điểm trùng x được xử lý ổn định như Go (sort.SliceStable).
  parsed.sort((a, b) => a.x - b.x || a.order - b.order);
  const out: CurvePoint[] = [];
  for (const p of parsed) {
    const last = out[out.length - 1];
    if (last && last[0] === p.x) {
      out[out.length - 1] = [p.x, p.y];
      continue;
    }
    out.push([p.x, p.y]);
  }
  if (out.length < 2) return [];
  if (out.length > MAX_TONE_CURVE_POINTS) {
    // Giữ các điểm đầu và luôn giữ điểm cuối để đường cong phủ hết miền.
    const trimmed = out.slice(0, MAX_TONE_CURVE_POINTS - 1);
    trimmed.push(out[out.length - 1]!);
    out.length = 0;
    out.push(...trimmed);
  }
  const first = out[0]!;
  const last = out[out.length - 1]!;
  if (first[0] === 0 && first[1] === 0 && last[0] === 1 && last[1] === 1 && out.every(p => p[0] === p[1])) {
    return [];
  }
  return out;
}

/** Đường thẳng y = x (rỗng, hai điểm đầu mút hoặc các điểm nằm trên chéo). */
export function isIdentityCurve(points: readonly CurvePoint[] | null | undefined): boolean {
  return sanitizeCurve(points).length === 0;
}

export function sameCurve(a: readonly CurvePoint[] | null | undefined, b: readonly CurvePoint[] | null | undefined): boolean {
  const ca = sanitizeCurve(a);
  const cb = sanitizeCurve(b);
  return ca.length === cb.length && ca.every((p, i) => p[0] === cb[i]![0] && p[1] === cb[i]![1]);
}

export interface CurveSpec {
  n: number;
  x: readonly number[];
  y: readonly number[];
  m: readonly number[];
}

/** Độ dốc PCHIP (Fritsch–Carlson) tại từng điểm điều khiển. */
function pchipSlopes(x: readonly number[], y: readonly number[]): number[] {
  const n = x.length;
  const h: number[] = [];
  const d: number[] = [];
  for (let i = 0; i < n - 1; i++) {
    h.push(x[i + 1]! - x[i]!);
    d.push((y[i + 1]! - y[i]!) / h[i]!);
  }
  const m = new Array<number>(n).fill(0);
  if (n === 2) {
    m[0] = d[0]!;
    m[1] = d[0]!;
    return m;
  }
  for (let i = 1; i < n - 1; i++) {
    const d0 = d[i - 1]!;
    const d1 = d[i]!;
    if (d0 === 0 || d1 === 0 || (d0 > 0) !== (d1 > 0)) {
      m[i] = 0;
      continue;
    }
    const w1 = 2 * h[i]! + h[i - 1]!;
    const w2 = h[i]! + 2 * h[i - 1]!;
    m[i] = (w1 + w2) / (w1 / d0 + w2 / d1);
  }
  const endSlope = (h0: number, h1: number, d0: number, d1: number): number => {
    if (d0 === 0) return 0;
    let s = ((2 * h0 + h1) * d0 - h0 * d1) / (h0 + h1);
    if ((s > 0) !== (d0 > 0)) return 0;
    const sign = (v: number) => (v > 0 ? 1 : v < 0 ? -1 : 0);
    if (sign(d0) !== sign(d1) && Math.abs(s) > 3 * Math.abs(d0)) s = 3 * d0;
    return s;
  };
  m[0] = endSlope(h[0]!, h[1]!, d[0]!, d[1]!);
  m[n - 1] = endSlope(h[n - 2]!, h[n - 3]!, d[n - 2]!, d[n - 3]!);
  return m;
}

/** Dựng spec đã chuẩn hoá; trả null nếu đường là y = x (bỏ qua hoàn toàn). */
export function buildCurveSpec(raw: unknown): CurveSpec | null {
  const pts = sanitizeCurve(raw);
  if (pts.length < 2) return null;
  const x = pts.map(p => p[0]);
  const y = pts.map(p => p[1]);
  return { n: pts.length, x, y, m: pchipSlopes(x, y) };
}

/** Cùng thứ tự phép tính với hermite() trong curve.go và tcSeg trong SkSL. */
function hermite(t: number, h: number, y0: number, y1: number, m0: number, m1: number): number {
  const t2 = t * t;
  const t3 = t2 * t;
  return (
    (2 * t3 - 3 * t2 + 1) * y0 +
    (t3 - 2 * t2 + t) * h * m0 +
    (-2 * t3 + 3 * t2) * y1 +
    (t3 - t2) * h * m1
  );
}

export function evalCurveSpec(spec: CurveSpec | null, x: number): number {
  if (!spec || spec.n < 2) return x;
  const n = spec.n;
  if (x <= spec.x[0]!) return spec.y[0]!;
  if (x >= spec.x[n - 1]!) return spec.y[n - 1]!;
  let i = 0;
  while (i < n - 2 && x > spec.x[i + 1]!) i++;
  const h = spec.x[i + 1]! - spec.x[i]!;
  const t = (x - spec.x[i]!) / h;
  return hermite(t, h, spec.y[i]!, spec.y[i + 1]!, spec.m[i]!, spec.m[i + 1]!);
}

export function evalCurve(raw: unknown, x: number): number {
  return evalCurveSpec(buildCurveSpec(raw), x);
}

// ---------------------------------------------------------------------------
// Uniform cho shader. Tối đa 8 điểm/kênh: 4 điểm đầu trong float4 thứ nhất, 4
// điểm sau trong float4 thứ hai; x, y và độ dốc m tách riêng. Không dùng mảng
// uniform có index động để khỏi phụ thuộc cách Skia hạ mảng xuống GPU.
// ---------------------------------------------------------------------------

type Vec4 = [number, number, number, number];

export type ToneCurveUniforms = {
  tcMeta: Vec4;
  tcMX0: Vec4; tcMX1: Vec4; tcMY0: Vec4; tcMY1: Vec4; tcMM0: Vec4; tcMM1: Vec4;
  tcRX0: Vec4; tcRX1: Vec4; tcRY0: Vec4; tcRY1: Vec4; tcRM0: Vec4; tcRM1: Vec4;
  tcGX0: Vec4; tcGX1: Vec4; tcGY0: Vec4; tcGY1: Vec4; tcGM0: Vec4; tcGM1: Vec4;
  tcBX0: Vec4; tcBX1: Vec4; tcBY0: Vec4; tcBY1: Vec4; tcBM0: Vec4; tcBM1: Vec4;
};

const CURVE_UNIFORM_PREFIX: readonly { channel: ToneCurveChannel; code: string }[] = [
  { channel: 'master', code: 'M' },
  { channel: 'red', code: 'R' },
  { channel: 'green', code: 'G' },
  { channel: 'blue', code: 'B' },
];

function packCurve(raw: unknown): { n: number; x: Vec4[]; y: Vec4[]; m: Vec4[] } {
  const spec = buildCurveSpec(raw);
  const pad = (values: readonly number[] | undefined) => {
    const v = [0, 0, 0, 0, 0, 0, 0, 0];
    for (let i = 0; i < MAX_TONE_CURVE_POINTS; i++) v[i] = values?.[i] ?? 0;
    return [
      [v[0], v[1], v[2], v[3]] as Vec4,
      [v[4], v[5], v[6], v[7]] as Vec4,
    ];
  };
  return { n: spec?.n ?? 0, x: pad(spec?.x), y: pad(spec?.y), m: pad(spec?.m) };
}

export function toneCurveUniforms(curves: Readonly<Record<ToneCurveChannel, readonly CurvePoint[]>>): ToneCurveUniforms {
  const packed = CURVE_UNIFORM_PREFIX.map(({ channel }) => packCurve(curves[channel]));
  const u = {
    tcMeta: packed.map(p => p.n),
  } as unknown as ToneCurveUniforms;
  CURVE_UNIFORM_PREFIX.forEach(({ code }, i) => {
    const p = packed[i]!;
    Object.assign(u, {
      [`tc${code}X0`]: p.x[0],
      [`tc${code}X1`]: p.x[1],
      [`tc${code}Y0`]: p.y[0],
      [`tc${code}Y1`]: p.y[1],
      [`tc${code}M0`]: p.m[0],
      [`tc${code}M1`]: p.m[1],
    });
  });
  return u;
}

/** Thứ tự PHẢI khớp khai báo trong TONE_CURVE_UNIFORMS_SKSL. */
export function flatToneCurveUniforms(u: ToneCurveUniforms): number[] {
  const out: number[] = [...u.tcMeta];
  for (const { code } of CURVE_UNIFORM_PREFIX) {
    for (const part of ['X', 'Y', 'M']) {
      out.push(...u[`tc${code}${part}0` as keyof ToneCurveUniforms], ...u[`tc${code}${part}1` as keyof ToneCurveUniforms]);
    }
  }
  return out;
}

export const TONE_CURVE_UNIFORMS_SKSL = `
uniform float4 tcMeta; // số điểm của master, đỏ, lục, lam
${CURVE_UNIFORM_PREFIX.map(({ code }) =>
  ['X', 'Y', 'M'].flatMap(part =>
    [0, 1].map(i => `uniform float4 tc${code}${part}${i};`),
  ).join('\n'),
).join('\n')}
`;

const SLOT = ['X0.x', 'X0.y', 'X0.z', 'X0.w', 'X1.x', 'X1.y', 'X1.z', 'X1.w'] as const;

function curveEvalSkSL(code: string, meta: 'x' | 'y' | 'z' | 'w'): string {
  const ref = (part: 'X' | 'Y' | 'M', i: number) => {
    const slot = SLOT[i]!;
    const [v, c] = slot.split('.') as [string, string];
    return `tc${code}${part}${v.slice(1)}.${c}`;
  };
  const seg = (i: number) =>
    `tcSeg(x, ${ref('X', i)}, ${ref('X', i + 1)}, ${ref('Y', i)}, ${ref('Y', i + 1)}, ${ref('M', i)}, ${ref('M', i + 1)})`;
  const lines: string[] = [
    `float tcEval${code}(float x) {`,
    `    float n = tcMeta.${meta};`,
    `    if (n < 2.0) { return x; }`,
    `    if (x <= ${ref('X', 0)}) { return ${ref('Y', 0)}; }`,
    `    if (x <= ${ref('X', 1)}) { return ${seg(0)}; }`,
  ];
  for (let i = 1; i <= MAX_TONE_CURVE_POINTS - 2; i++) {
    lines.push(`    if (n > ${i + 1}.0 && x <= ${ref('X', i + 1)}) { return ${seg(i)}; }`);
  }
  for (let i = MAX_TONE_CURVE_POINTS - 1; i >= 2; i--) {
    lines.push(`    if (n >= ${i + 1}.0) { return ${ref('Y', i)}; }`);
  }
  lines.push(`    return ${ref('Y', 1)};`);
  lines.push('}');
  return lines.join('\n');
}

export const TONE_CURVE_FUNCS_SKSL = `
float tcSeg(float x, float x0, float x1, float y0, float y1, float m0, float m1) {
    float h = x1 - x0;
    float t = (x - x0) / h;
    float t2 = t * t;
    float t3 = t2 * t;
    return (2.0 * t3 - 3.0 * t2 + 1.0) * y0
         + (t3 - 2.0 * t2 + t) * h * m0
         + (-2.0 * t3 + 3.0 * t2) * y1
         + (t3 - t2) * h * m1;
}
${CURVE_UNIFORM_PREFIX.map(({ code }, i) => curveEvalSkSL(code, (['x', 'y', 'z', 'w'] as const)[i]!)).join('\n')}
`;
