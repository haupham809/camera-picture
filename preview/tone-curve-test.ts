/**
 * Đường cong tông màu: đối chiếu Go ↔ TypeScript ↔ SkSL bằng golden riêng, kiểm
 * đường thẳng không đổi một bit, và kiểm logic giao diện/state không cần React.
 *
 * Golden do Go sinh:
 *   cd backend && go test ./internal/imaging/adjust -run TestToneCurveGolden -update-curve
 * Chạy:
 *   cd preview && npx tsx tone-curve-test.ts
 */

import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { ApiClient, PresetRecord } from '@app/api/client';
import {
  ADJUST_SKSL,
  NEUTRAL,
  applyToRgb,
  flatAdjustUniforms,
  isNeutral,
  sameAdjustments,
  sanitize,
  toUniforms,
  type Adjustments,
} from '@app/color/adjust';
import { copyLook, planPaste } from '@app/features/adjust/clipboard';
import * as H from '@app/features/adjust/history';
import {
  addCurvePoint,
  addCurvePointAtMidpoint,
  displayCurve,
  formatCurvePoint,
  moveCurvePoint,
  removeCurvePoint,
  resetCurve,
} from '@app/features/adjust/toneCurveEditor';
import { summarizeVersion } from '@app/features/history/summary';
import { flatUniforms, GRADE_SKSL, gradeUniforms, HALD_DIM, HALD_TILES } from '@app/color/gradeShader';
import {
  MAX_TONE_CURVE_POINTS,
  TONE_CURVE_KEYS,
  buildCurveSpec,
  evalCurveSpec,
  isIdentityCurve,
  sanitizeCurve,
  type CurvePoint,
} from '@app/color/toneCurve';
import {
  DEFAULT_LOOK,
  effectiveLook,
  hasColor,
  photoLookPatch,
  sameLook,
  sameLookState,
  toSessionLook,
  type PhotoLook,
} from '@app/state/look';
import { LookEditor } from '@app/state/lookEditor';
import { PresetStore, basicAdjustments, matchesBasic, toBasic, toToneCurveFields } from '@app/state/presets';

type RGB = [number, number, number];
interface GoldenCase {
  name: string;
  overrides: Record<string, unknown>;
  sanitized: Record<string, CurvePoint[]>;
  in: RGB[];
  out: RGB[];
}

const here = dirname(fileURLToPath(import.meta.url));
const golden: { cases: GoldenCase[] } = JSON.parse(
  readFileSync(resolve(here, '../backend/internal/imaging/adjust/testdata/tone_curve_golden.json'), 'utf8'),
);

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

const samePoints = (a: readonly CurvePoint[], b: readonly CurvePoint[]) =>
  a.length === b.length && a.every((p, i) => p[0] === b[i]![0] && p[1] === b[i]![1]);

function worst(want: RGB[], got: RGB[], inputs: RGB[]) {
  let max = got.length === want.length ? 0 : Infinity;
  let at = '';
  want.forEach((w, i) => {
    for (let ch = 0; ch < 3; ch++) {
      const d = Math.abs((w[ch] ?? NaN) - (got[i]?.[ch] ?? NaN));
      if (!(d <= max)) {
        max = Number.isNaN(d) ? Infinity : d;
        at = `vào ${inputs[i]} cần ${w} nhận ${got[i]}`;
      }
    }
  });
  return { max, at };
}

console.log('\nĐọc đường cong từ overrides');
check('golden đường cong có dữ liệu', golden.cases.length >= 12 && golden.cases.every(c => c.in.length > 50));
for (const c of golden.cases) {
  const got = sanitize(c.overrides);
  const same = TONE_CURVE_KEYS.every(key => samePoints(got[key], c.sanitized[key] ?? []));
  check(`chuẩn hoá: ${c.name}`, same, JSON.stringify(TONE_CURVE_KEYS.map(k => [k, got[k]])));
}
{
  const bad = sanitize({
    toneCurve: [[0, 0], 'hỏng', [0.5, 0.6, 0.7], [1], [0.5, 0.7], ['0.5', 0.4], [1, 1]],
    toneCurveRed: 'x',
    toneCurveGreen: { a: 1 },
    toneCurveBlue: null,
  });
  check(
    'điểm sai kiểu bị bỏ, cả đường sai kiểu thành rỗng',
    samePoints(bad.toneCurve, [[0, 0], [0.5, 0.7], [1, 1]]) &&
      bad.toneCurveRed.length === 0 && bad.toneCurveGreen.length === 0 && bad.toneCurveBlue.length === 0,
    JSON.stringify(bad),
  );
  const nan = sanitize({
    toneCurve: [[0, 0], [NaN, 0.3], [0.4, Infinity], [0.5, 0.7], [1, 1]],
  });
  check(
    'NaN và vô cực bị bỏ nhưng giữ điểm còn lại',
    samePoints(nan.toneCurve, [[0, 0], [0.5, 0.7], [1, 1]]),
    JSON.stringify(nan.toneCurve),
  );
  const clamped = sanitize({ toneCurve: [[-0.5, -0.2], [0.5, 1.4], [1.2, 0.8]] });
  check(
    'điểm ngoài [0,1] bị kẹp',
    samePoints(clamped.toneCurve, [[0, 0], [0.5, 1], [1, 0.8]]),
    JSON.stringify(clamped.toneCurve),
  );
  const sorted = sanitize({ toneCurve: [[1, 0.9], [0.4, 0.6], [0.4, 0.2], [0, 0.1]] });
  check(
    'sắp xếp theo x, trùng x giữ điểm sau',
    samePoints(sorted.toneCurve, [[0, 0.1], [0.4, 0.2], [1, 0.9]]),
    JSON.stringify(sorted.toneCurve),
  );
  const many: CurvePoint[] = [[0, 0], [0.1, 0.05], [0.2, 0.1], [0.3, 0.2], [0.4, 0.25], [0.5, 0.4], [0.6, 0.55], [0.7, 0.7], [0.8, 0.85], [1, 1]];
  const trimmed = sanitize({ toneCurve: many });
  check(
    'quá 8 điểm: giữ 7 điểm đầu và điểm cuối',
    trimmed.toneCurve.length === MAX_TONE_CURVE_POINTS &&
      samePoints(trimmed.toneCurve.slice(-2), [[0.6, 0.55], [1, 1]]),
    JSON.stringify(trimmed.toneCurve),
  );
  check(
    'một điểm hoặc sai kiểu là đường thẳng',
    [null, 'x', 1, [[0.5, 0.8]], [[0, 0]]].every(v => sanitize({ toneCurve: v }).toneCurve.length === 0),
  );
  check('rỗng, hai điểm đầu mút, ba điểm chéo đều là đường thẳng', [
    [],
    [[0, 0], [1, 1]],
    [[0, 0], [0.5, 0.5], [1, 1]],
  ].every(v => sanitizeCurve(v).length === 0 && isIdentityCurve(v as CurvePoint[])));
}

console.log('\nBản CPU so với Go');
for (const c of golden.cases) {
  const got = c.in.map(rgb => applyToRgb(sanitize(c.overrides), rgb));
  const w = worst(c.out, got, c.in);
  check(c.name, w.max < 1e-6, w.at);
}

console.log('\nPCHIP: đơn điệu, không vọt, kẹp hai đầu');
{
  const a = sanitize({ toneCurve: [[0, 0], [0.2, 0.1], [0.4, 0.45], [0.6, 0.5], [0.8, 0.9], [1, 1]] });
  const spec = buildCurveSpec(a.toneCurve)!;
  let prev = -1;
  let monotonic = true;
  let inRange = true;
  for (let i = 0; i <= 2000; i++) {
    const y = evalCurveSpec(spec, i / 2000);
    if (y < prev - 1e-12) monotonic = false;
    if (y < 0 || y > 1) inRange = false;
    prev = y;
  }
  check('đơn điệu và nằm trong [0,1]', monotonic && inRange);
  const bump = buildCurveSpec([[0, 0.5], [0.5, 0.7], [1, 0.5]])!;
  let noOvershoot = true;
  for (let i = 0; i <= 1000; i++) {
    const y = evalCurveSpec(bump, i / 1000);
    if (y < 0.5 - 1e-12 || y > 0.7 + 1e-12) noOvershoot = false;
  }
  check('không vọt quá khoảng điểm điều khiển', noOvershoot);
  const partial = buildCurveSpec([[0.2, 0.3], [0.8, 0.7]])!;
  check(
    'ngoài điểm đầu/cuối kẹp về giá trị đầu/cuối',
    evalCurveSpec(partial, 0) === 0.3 && evalCurveSpec(partial, 0.2) === 0.3 &&
      evalCurveSpec(partial, 0.8) === 0.7 && evalCurveSpec(partial, 1) === 0.7,
  );
  const red = sanitize({ toneCurveRed: [[0, 0], [0.5, 0.8], [1, 1]] });
  const [r, g, b] = applyToRgb(red, [0.5, 0.4, 0.3]);
  check('chỉ kênh đỏ đổi', r !== 0.5 && g === 0.4 && b === 0.3);
  const master = sanitize({ toneCurve: [[0, 0], [0.5, 0.8], [1, 1]] });
  const [mr, mg, mb] = applyToRgb(master, [0.5, 0.5, 0.5]);
  check('master đổi cả ba kênh', mr === mg && mg === mb && mr > 0.5);
  const order = sanitize({
    exposure: 0.4, contrast: 0.2, saturation: 0.1,
    toneCurve: [[0, 0], [0.5, 0.7], [1, 1]],
    toneCurveRed: [[0, 0.1], [1, 0.9]],
    toneCurveGreen: [[0, 0], [0.5, 0.6], [1, 1]],
  });
  const base = sanitize({ exposure: 0.4, contrast: 0.2, saturation: 0.1 });
  const [br, bg, bb] = applyToRgb(base, [0.3, 0.2, 0.7]);
  const ms = buildCurveSpec(order.toneCurve)!;
  const rs = buildCurveSpec(order.toneCurveRed)!;
  const gs = buildCurveSpec(order.toneCurveGreen)!;
  const wantR = evalCurveSpec(rs, evalCurveSpec(ms, br));
  const wantG = evalCurveSpec(gs, evalCurveSpec(ms, bg));
  const wantB = evalCurveSpec(ms, bb);
  const got = applyToRgb(order, [0.3, 0.2, 0.7]);
  check(
    'thứ tự: master rồi tới R/G/B, sau các bước khác',
    Math.abs(got[0] - wantR) < 1e-12 && Math.abs(got[1] - wantG) < 1e-12 && Math.abs(got[2] - wantB) < 1e-12,
    `${got} so với ${[wantR, wantG, wantB]}`,
  );
}

console.log('\nĐường thẳng không đổi một bit (TS)');
{
  const identities: Record<string, unknown>[] = [
    {},
    { toneCurve: [] },
    { toneCurve: [[0, 0], [1, 1]] },
    { toneCurve: [[0, 0], [0.5, 0.5], [1, 1]] },
    { toneCurveRed: [[0, 0], [1, 1]], toneCurveBlue: [[0, 0], [0.3, 0.3], [1, 1]] },
  ];
  check('mọi đường thẳng đều là trung tính', identities.every(o => isNeutral(sanitize(o))));
  let exact = true;
  const base = sanitize({ exposure: 0.4, contrast: 0.3, saturation: -0.2 });
  for (const o of identities) {
    const a = sanitize({ ...o, exposure: 0.4, contrast: 0.3, saturation: -0.2 });
    if (!sameAdjustments(base, a)) exact = false;
    for (let i = 0; i < 256; i++) {
      const v = i / 255, w = (255 - i) / 255;
      const x = applyToRgb(base, [v, w, 0.5]);
      const y = applyToRgb(a, [v, w, 0.5]);
      if (!x.every((c, ch) => Object.is(c, y[ch]))) exact = false;
    }
  }
  check('thêm đường thẳng không đổi kết quả từng bit', exact);
  const neutralPlain = applyToRgb(neutralAdjustments(), [0.123, 0.456, 0.789]);
  const neutralCurve = applyToRgb(sanitize({ toneCurve: [[0, 0], [1, 1]] }), [0.123, 0.456, 0.789]);
  check('trung tính cộng đường thẳng giữ nguyên đầu vào', sameRgb(neutralPlain, [0.123, 0.456, 0.789]) && sameRgb(neutralCurve, neutralPlain));
}

function neutralAdjustments(): Adjustments {
  return sanitize({});
}
function sameRgb(a: RGB, b: RGB): boolean {
  return a.length === b.length && a.every((v, i) => Object.is(v, b[i]));
}

console.log('\nBản SkSL so với Go');
const requireMobile = createRequire(resolve(here, '../mobile/package.json'));
const requireSkia = createRequire(requireMobile.resolve('@shopify/react-native-skia/package.json'));
const ckPath = requireSkia.resolve('canvaskit-wasm/bin/canvaskit.js');
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const init = requireSkia(ckPath) as (o: object) => Promise<any>;
const CK = await init({ locateFile: (f: string) => resolve(dirname(ckPath), f) });

let compileError = '';
const effect = CK.RuntimeEffect.Make(
  `${ADJUST_SKSL}\nuniform float3 src;\nhalf4 main(float2 xy) { return half4(half3(adjustColor(src)), 1.0); }`,
  (e: string) => {
    compileError = e;
  },
);
check('SkSL đường cong biên dịch được', !!effect, compileError);

if (effect) {
  const info = {
    width: 1,
    height: 1,
    colorType: CK.ColorType.RGBA_F32,
    alphaType: CK.AlphaType.Unpremul,
    colorSpace: CK.ColorSpace.SRGB,
  };
  const target = CK.MakeRasterDirectSurface(info, CK.Malloc(Float32Array, 4), 16);
  const canvas = target.getCanvas();
  const paint = new CK.Paint();
  paint.setBlendMode(CK.BlendMode.Src);

  const run = (a: Adjustments, rgb: RGB): RGB => {
    const u = toUniforms(a);
    const shader = effect.makeShader([...flatAdjustUniforms(u), ...rgb]);
    paint.setShader(shader);
    canvas.drawPaint(paint);
    target.flush();
    shader.delete();
    const px = canvas.readPixels(0, 0, info) as Float32Array;
    return [px[0]!, px[1]!, px[2]!];
  };

  const limit = 0.25 / 255;
  for (const c of golden.cases) {
    const a = sanitize(c.overrides);
    const w = worst(c.out, c.in.map(rgb => run(a, rgb)), c.in);
    check(c.name, w.max < limit, `${(w.max * 255).toFixed(4)} mức; ${w.at}`);
  }

  // Đường thẳng trong SkSL: cùng đầu vào cho ra đúng cùng bit với khi không có
  // đường cong (float32 nên so sánh được chính xác).
  let identityExact = true;
  for (const identity of [
    {},
    { toneCurve: [] },
    { toneCurve: [[0, 0], [1, 1]] },
    { toneCurve: [[0, 0], [0.5, 0.5], [1, 1]] },
    { toneCurveRed: [[0, 0], [1, 1]], toneCurveBlue: [[0, 0], [0.3, 0.3], [1, 1]] },
  ]) {
    const plain = sanitize({ exposure: 0.4, contrast: 0.3, saturation: -0.2, hslRedHue: 0.4 });
    const withCurve = sanitize({ ...identity, exposure: 0.4, contrast: 0.3, saturation: -0.2, hslRedHue: 0.4 });
    for (const rgb of [[0, 0, 0], [0.123, 0.456, 0.789], [1, 1, 1], [0.5, 0.2, 0.9]] as RGB[]) {
      const x = run(plain, rgb);
      const y = run(withCurve, rgb);
      if (!x.every((v, i) => Object.is(v, y[i]))) identityExact = false;
    }
  }
  check('đường thẳng SkSL không đổi một bit so với vắng mặt', identityExact);
  const neutralInput: RGB = [0.25, 0.5, 0.75];
  const neutralOut = run(sanitize({ toneCurve: [[0, 0], [1, 1]] }), neutralInput);
  check('trung tính SkSL + đường thẳng giữ đúng đầu vào', neutralOut.every((v, i) => Object.is(v, neutralInput[i])));
}

console.log('\nShader thật của GradedImage có đường cong');
{
  let error = '';
  const grade = CK.RuntimeEffect.Make(GRADE_SKSL, (e: string) => {
    error = e;
  });
  check('GRADE_SKSL biên dịch được với đường cong', !!grade, error);
  if (grade) {
    const N = 128;
    const info8 = (w: number, h: number) => ({
      width: w, height: h, colorType: CK.ColorType.RGBA_8888, alphaType: CK.AlphaType.Unpremul, colorSpace: CK.ColorSpace.SRGB,
    });
    const px = new Uint8Array(N * 4 * 4);
    for (let row = 0; row < 4; row++) {
      for (let x = 0; x < N; x++) {
        px.set([x * 2, (x * 7) % 256, 255 - x * 2, [255, 255, 128, 0][row]!], (row * N + x) * 4);
      }
    }
    const image = CK.MakeImage(info8(N, 4), px, N * 4);
    const lutPx = new Uint8Array(HALD_DIM * HALD_DIM * 4);
    for (let b = 0; b < 64; b++) for (let g = 0; g < 64; g++) for (let r = 0; r < 64; r++) {
      const x = (b % HALD_TILES) * 64 + r;
      const y = Math.floor(b / HALD_TILES) * 64 + g;
      const c = (v: number) => Math.round(255 * (1 - v / 63));
      lutPx.set([c(r), c(g), c(b), 255], (y * HALD_DIM + x) * 4);
    }
    const lut = CK.MakeImage(info8(HALD_DIM, HALD_DIM), lutPx, HALD_DIM * 4);
    const tile = CK.TileMode.Clamp;
    const imageShader = image.makeShaderOptions(tile, tile, CK.FilterMode.Nearest, CK.MipmapMode.None);
    const lutShader = lut.makeShaderOptions(tile, tile, CK.FilterMode.Linear, CK.MipmapMode.None);
    const f32 = { width: N, height: 4, colorType: CK.ColorType.RGBA_F32, alphaType: CK.AlphaType.Premul, colorSpace: CK.ColorSpace.SRGB };
    const surface = CK.MakeRasterDirectSurface(f32, CK.Malloc(Float32Array, N * 4 * 4), N * 16);
    const paint = new CK.Paint();
    paint.setBlendMode(CK.BlendMode.Src);
    const draw = (a: Adjustments | null, amount: number, hasLut: boolean): Float32Array => {
      const shader = grade.makeShaderWithChildren(flatUniforms(gradeUniforms(a, amount, hasLut)), [
        imageShader,
        hasLut ? lutShader : imageShader,
      ]);
      paint.setShader(shader);
      surface.getCanvas().drawPaint(paint);
      surface.flush();
      shader.delete();
      return new Float32Array(surface.getCanvas().readPixels(0, 0, f32) as Float32Array);
    };
    const off = (got: Float32Array, want: (c: RGB) => RGB): number => {
      let max = 0;
      for (let i = 0; i < N * 4; i++) {
        const alpha = px[i * 4 + 3]! / 255;
        const c = want([px[i * 4]! / 255, px[i * 4 + 1]! / 255, px[i * 4 + 2]! / 255]);
        for (let ch = 0; ch < 3; ch++) max = Math.max(max, Math.abs(got[i * 4 + ch]! - (alpha > 0 ? c[ch]! * alpha : 0)));
        max = Math.max(max, Math.abs(got[i * 4 + 3]! - alpha));
      }
      return max * 255;
    };
    const invert = (c: RGB): RGB => [1 - c[0], 1 - c[1], 1 - c[2]];
    const mix = (c: RGB, d: RGB, k: number) => c.map((v, i) => v + (d[i]! - v) * k) as RGB;
    const edited = sanitize({
      exposure: 0.4, contrast: 0.2, saturation: 0.1,
      toneCurve: [[0, 0], [0.25, 0.2], [0.75, 0.84], [1, 1]],
      toneCurveRed: [[0, 0.04], [0.5, 0.58], [1, 0.98]],
      toneCurveGreen: [[0, 0], [0.5, 0.52], [1, 1]],
      toneCurveBlue: [[0, 0.06], [1, 0.96]],
    });
    let d = off(draw(edited, 1, false), c => applyToRgb(edited, c));
    check('chỉ đường cong + thanh chỉnh, khớp bản CPU, cả pixel trong suốt', d < 0.6, `${d} mức`);
    d = off(draw(edited, 0.5, true), c => {
      const x = applyToRgb(edited, c);
      return mix(x, invert(x), 0.5);
    });
    check('đường cong áp TRƯỚC LUT', d < 0.6, `${d} mức`);

    // Thêm đường thẳng vào một chỉnh màu có sẵn không được đổi byte nào.
    const plain = sanitize({ exposure: 0.5, contrast: 0.3, toneCurve: [[0, 0], [0.5, 0.65], [1, 1]] });
    const withIdentity = sanitize({
      exposure: 0.5, contrast: 0.3,
      toneCurve: [[0, 0], [0.5, 0.65], [1, 1]],
      toneCurveRed: [[0, 0], [1, 1]],
      toneCurveGreen: [[0, 0], [0.5, 0.5], [1, 1]],
    });
    const a = draw(plain, 1, true);
    const b = draw(withIdentity, 1, true);
    let sameBits = true;
    let firstDiff = -1;
    // Chỉ so phần pixel thật; readPixels của CanvasKit trả cả vùng đệm sau đó.
    for (let i = 0; sameBits && i < N * 4 * 4; i++) {
      if (!Object.is(a[i], b[i])) {
        sameBits = false;
        firstDiff = i;
      }
    }
    check('GRADE_SKSL: đường thẳng phụ không đổi một bit', sameBits, `khác tại ${firstDiff}: ${firstDiff >= 0 ? `${a[firstDiff]} vs ${b[firstDiff]}` : ''}`);
  }
}

console.log('\nThao tác giao diện đường cong (không cần React)');
{
  const display = displayCurve([]);
  check('rỗng hiển thị thành hai đầu mút', samePoints(display, [[0, 0], [1, 1]]));
  const added = addCurvePoint([], 0.5, 0.7);
  check('chạm đồ thị thêm điểm đúng thứ tự', samePoints(added, [[0, 0], [0.5, 0.7], [1, 1]]), JSON.stringify(added));
  check('bỏ qua điểm quá sát điểm có sẵn', addCurvePoint([], 0.005, 0.5).length === 2);
  check('bỏ qua khi đã đủ 8 điểm',
    addCurvePoint([[0, 0], [.1, .1], [.2, .2], [.3, .3], [.4, .4], [.5, .5], [.6, .6], [1, 1]], 0.8, 0.8).length === 8);
  const moved = moveCurvePoint(added, 1, 0.6, 1.5);
  check('kéo điểm kẹp y về [0,1]', moved[1]![1] === 1 && moved[1]![0] === 0.6, JSON.stringify(moved));
  const ordered = moveCurvePoint(added, 1, 2, 0.2);
  check('kéo điểm kẹp x trước điểm kế', ordered[1]![0] <= 1 - 0.01 && ordered[1]![0] >= 0.01, JSON.stringify(ordered));
  const firstMoved = moveCurvePoint(added, 0, 0.2, 0.1);
  check('kéo điểm đầu vẫn giữ thứ tự', firstMoved[0]![0] <= firstMoved[1]![0] - 0.01 && firstMoved[0]![1] === 0.1, JSON.stringify(firstMoved));
  check('xoá điểm giữa còn lại hai đầu mút y = x -> rỗng', removeCurvePoint(added, 1).length === 0);
  check('xoá điểm khi chỉ còn một điểm thành rỗng', removeCurvePoint(added, 0).length === 2 && removeCurvePoint([[0, 0], [1, 1]], 0).length === 0);
  const three = addCurvePoint([], 0.25, 0.1);
  check('xoá điểm giữa ba điểm chỉ còn hai đầu mút -> rỗng', removeCurvePoint(three, 1).length === 0);
  const nonId: CurvePoint[] = [[0, 0], [0.3, 0.5], [1, 1]];
  check('xoá phần giữa đường cong chéo chỉ còn hai đầu mút -> rỗng', removeCurvePoint(nonId, 1).length === 0);
  const nonId2: CurvePoint[] = [[0, 0.1], [0.3, 0.5], [1, 0.9]];
  check('xoá điểm giữa đường cong không phải chéo giữ hai điểm còn lại', removeCurvePoint(nonId2, 1).length === 2);
  const mid = addCurvePointAtMidpoint([[0, 0], [0.2, 0.1], [1, 1]]);
  check('thêm điểm giữa khoảng rộng nhất', mid.length === 4 && mid[2]![0] === 0.6, JSON.stringify(mid));
  check('đặt lại trả về rỗng', resetCurve().length === 0);
  check('định dạng toạ độ điểm', formatCurvePoint([0.25, 0.6]) === '0.25, 0.60');
}

console.log('\nState: look, lịch sử, chép/dán, preset');
{
  const curveLook: PhotoLook = {
    ...DEFAULT_LOOK,
    presetId: '',
    toneCurve: [[0, 0], [0.25, 0.2], [0.75, 0.84], [1, 1]],
    toneCurveRed: [[0, 0.05], [1, 0.95]],
  };
  check('đường cong cũng là màu riêng', hasColor({ imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', overrides: { toneCurve: [[0, 0], [0.5, 0.6], [1, 1]] } }));
  check('khoá đường cong sai kiểu không tính là màu', !hasColor({ imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', overrides: { toneCurve: 'x' } }));
  check('cùng look xét cả đường cong', sameLook(curveLook, { ...curveLook, toneCurve: curveLook.toneCurve.map(p => [p[0], p[1]] as CurvePoint) }) && !sameLook(curveLook, { ...curveLook, toneCurve: [[0, 0], [0.5, 0.7], [1, 1]] }));
  check('so sánh trạng thái look xét đường cong', sameLookState(curveLook, { ...curveLook }) && !sameLookState(curveLook, { ...curveLook, toneCurveRed: [[0, 0], [1, 1]] }));
  const patch = photoLookPatch(curveLook);
  check('lưu màu ghi đường cong phẳng vào overrides',
    Array.isArray(patch.overrides!.toneCurve) && Array.isArray(patch.overrides!.toneCurveRed) &&
      Array.isArray(patch.overrides!.toneCurveGreen) && (patch.overrides!.toneCurve as CurvePoint[]).length === 4);
  const fromRec = effectiveLook({ imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', overrides: patch.overrides });
  check('đọc lại từ overrides ra đúng đường cong',
    samePoints(fromRec.toneCurve, curveLook.toneCurve) && samePoints(fromRec.toneCurveRed, curveLook.toneCurveRed));
  const session = toSessionLook(curveLook, []);
  check('màu cho ảnh chụp tiếp mang đường cong',
    Array.isArray(session?.overrides?.toneCurve) && Array.isArray(session?.overrides?.toneCurveRed));

  const copied = copyLook({ presetId: '', overrides: patch.overrides });
  check('chép look mang đường cong', samePoints(copied.adjustments.toneCurve, curveLook.toneCurve));
  const before = { imageId: 'b', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', overrides: { amount: 1, crop: { x: 0, y: 0, w: 0.5, h: 0.5, angle: 0 } } };
  const [p] = planPaste(copied, ['b'], new Map([['b', before]]));
  check('dán look ghi đường cong, giữ crop ảnh đích',
    Array.isArray(p!.after.overrides.toneCurve) &&
      JSON.stringify(p!.after.overrides.crop) === JSON.stringify(before.overrides.crop));
  const identical = { ...before, overrides: { ...before.overrides, ...patch.overrides } };
  check('ảnh đã giống hệt kể cả đường cong thì bỏ qua', planPaste(copied, ['c'], new Map([['c', identical]])).length === 0);
  const different = { ...before, overrides: { ...before.overrides, ...patch.overrides, toneCurve: [[0, 0], [1, 1]] } };
  check('đường cong khác thì vẫn dán', planPaste(copied, ['d'], new Map([['d', different]])).length === 1);

  // Kéo một điểm đường cong là một bước hoàn tác, thả tay mới lưu.
  const saves: PhotoLook[] = [];
  const init: PhotoLook = { ...DEFAULT_LOOK, presetId: '' };
  const ed = new LookEditor(init, l => saves.push(l));
  let pts = addCurvePoint(init.toneCurve, 0.5, 0.7);
  for (const x of [0.5, 0.52, 0.55]) {
    ed.change({ toneCurve: moveCurvePoint(pts, 1, x, 0.7) }, 'curve-master-1');
  }
  check('kéo đường cong gộp một bước, chưa lưu', saves.length === 0 && ed.getSnapshot().past.length === 1);
  ed.commit();
  check('thả tay lưu đúng một lần', saves.length === 1 && saves[0]!.toneCurve[1]![0] === 0.55);
  ed.undo();
  check('hoàn tác đường cong về rỗng và lưu', saves.length === 2 && saves[1]!.toneCurve.length === 0);
  ed.redo();
  check('làm lại đường cong cũng lưu', saves.length === 3 && saves[2]!.toneCurve[1]![0] === 0.55);
  check('hoàn tác/làm lại không tạo bước khi không đổi', (() => {
    const h = H.createHistory(init);
    const a = H.change(h, { ...init, toneCurve: [[0, 0], [0.5, 0.7], [1, 1]] }, 'curve');
    const b = H.change(a, { ...init, toneCurve: [[0, 0], [0.5, 0.7], [1, 1]] }, 'curve');
    return b.past.length === 1 && b.present.toneCurve.length === 3;
  })());

  const summaryOld = { id: '1', imageId: 'a', revision: 1, rating: 0, flagged: false, rejected: false, recordedAt: '', overrides: { amount: 1 } };
  const summaryNew = { ...summaryOld, overrides: { ...patch.overrides } };
  check('lịch sử nêu thay đổi đường cong', summarizeVersion(summaryNew, summaryOld, []).changes.includes('Đường cong tông màu'));

  // Preset thanh chỉnh + đường cong.
  const basic = toBasic(curveLook);
  const curves = toToneCurveFields(curveLook);
  check('preset gửi đường cong, bỏ đường thẳng', curves.toneCurve?.length === 4 && curves.toneCurveRed?.length === 2 && !('toneCurveGreen' in curves));
  check('preset không có đường cong thì không gửi khoá nào', Object.keys(toToneCurveFields({ ...NEUTRAL })).length === 0);
  const restored = basicAdjustments(basic, curves);
  check('áp preset đặt lại đường cong', samePoints(restored.toneCurve, curveLook.toneCurve) && samePoints(restored.toneCurveRed, curveLook.toneCurveRed));
  check('matchesBasic xét cả đường cong',
    matchesBasic(curveLook, basic, curves) &&
      !matchesBasic({ ...curveLook, toneCurveRed: [] }, basic, curves) &&
      matchesBasic({ ...NEUTRAL, toneCurve: [[0, 0], [1, 1]] }, {}, {}));
  const curveOnly = basicAdjustments({}, { toneCurve: [[0, 0], [0.4, 0.6], [1, 1]] });
  check('preset chỉ có đường cong áp được', curveOnly.toneCurve.length === 3 && curveOnly.exposure === 0);

  // PresetStore: đọc preset có đường cong không đi hỏi LUT, map ra PresetVisual.
  const records: PresetRecord[] = [
    { id: 'p-curve', name: 'Cong', version: 1, basic: { exposure: 0.2 }, toneCurve: [[0, 0], [0.5, 0.65], [1, 1]], createdAt: '', updatedAt: '' },
    { id: 'p-only', name: 'Chi cong', version: 1, toneCurveRed: [[0, 0], [1, 0.9]], createdAt: '', updatedAt: '' },
    { id: 'p-lut', name: 'LUT', version: 1, createdAt: '', updatedAt: '' },
  ];
  let lutCalls = 0;
  const stub = {
    listPresets: async () => records,
    presetLutDataUri: async () => {
      lutCalls++;
      return 'data:image/png;base64,AA==';
    },
  } as unknown as ApiClient;
  const store = new PresetStore(stub);
  await store.reload();
  await new Promise(r => setTimeout(r, 10));
  const snap = store.getSnapshot();
  const mappedCurve = snap.presets.find(p => p.id === 'p-curve');
  const mappedOnly = snap.presets.find(p => p.id === 'p-only');
  check('PresetStore không hỏi LUT cho preset đường cong', lutCalls === 1 && snap.error === null, `lutCalls=${lutCalls}`);
  check('PresetStore giữ đường cong và đánh dấu preset chỉnh màu',
    mappedCurve?.basic?.exposure === 0.2 && samePoints(mappedCurve.toneCurve ?? [], [[0, 0], [0.5, 0.65], [1, 1]]) &&
      mappedOnly?.basic !== undefined && samePoints(mappedOnly.toneCurveRed ?? [], [[0, 0], [1, 0.9]]));
  const appliedCurve = { ...NEUTRAL, ...basicAdjustments(mappedCurve!.basic!, mappedCurve!) };
  check('áp preset từ PresetStore đặt đúng đường cong',
    matchesBasic(appliedCurve, mappedCurve!.basic!, mappedCurve!) &&
      samePoints(appliedCurve.toneCurve, [[0, 0], [0.5, 0.65], [1, 1]]) &&
      basicAdjustments({}, mappedOnly!).toneCurveRed[1]![1] === 0.9);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
