/**
 * Đối chiếu công thức chỉnh màu giữa ba nơi: Go (server), TypeScript (CPU tham
 * chiếu) và SkSL (GPU trên máy).
 *
 * Go sinh ra backend/internal/imaging/adjust/testdata/golden.json; file này kiểm
 * hai bản còn lại theo đúng số đó. SkSL được BIÊN DỊCH VÀ CHẠY THẬT bằng CanvasKit
 * (bản Skia mà react-native-skia đã kéo theo), vì chép lại công thức trong shader
 * rồi chỉ test bản TypeScript thì chỗ người dùng nhìn thấy lại là chỗ không ai kiểm.
 *
 * Chạy (cần `npm ci` trong mobile/):
 *   cd preview && npx tsx adjust-test.ts
 */

import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  ADJUST_KEYS,
  ADJUST_SKSL,
  flatAdjustUniforms,
  HSL_BANDS,
  NEUTRAL,
  applyToRgb,
  isNeutral,
  sanitize,
  toUniforms,
  type Adjustments,
} from '@app/color/adjust';
import { TONE_CURVE_KEYS } from '@app/color/toneCurve';
import { flatUniforms, GRADE_SKSL, gradeUniforms, HALD_DIM, HALD_SIZE, HALD_TILES } from '@app/color/gradeShader';
import { VIGNETTE_GRAIN_KEYS } from '@app/color/vignetteGrain';

type RGB = [number, number, number];
interface GoldenCase {
  name: string;
  overrides: Record<string, unknown>;
  sanitized: Adjustments;
  in: RGB[];
  out: RGB[];
}

const here = dirname(fileURLToPath(import.meta.url));
const golden: { cases: GoldenCase[] } = JSON.parse(
  readFileSync(resolve(here, '../backend/internal/imaging/adjust/testdata/golden.json'), 'utf8'),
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

/** Sai lệch lớn nhất trên mọi kênh, kèm màu gây ra nó. */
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

console.log('\nĐọc overrides');
check('golden có dữ liệu', golden.cases.length > 10 && golden.cases.every((c) => c.in.length > 50));
for (const c of golden.cases) {
  const got = sanitize(c.overrides);
  // golden.json của bộ chỉnh màu cũ chưa có khoá tối góc/hạt phim: vắng = 0.
  const same =
    got.amount === c.sanitized.amount &&
    ADJUST_KEYS.every(({ key }) => got[key] === (c.sanitized[key] ?? 0));
  check(`sanitize: ${c.name}`, same, JSON.stringify(got));
}
check('sanitize nhận null, chuỗi, NaN', [null, 'x', undefined, { exposure: NaN, tint: Infinity }].every(
  (v) => isNeutral(sanitize(v)) && sanitize(v).amount === 1,
));
check(
  'mọi khoá trừ amount đều có slider hoặc là đường cong',
  ADJUST_KEYS.length + TONE_CURVE_KEYS.length === Object.keys(NEUTRAL).length - 1,
);
check('chỉ đổi amount vẫn trung tính', isNeutral({ ...NEUTRAL, amount: 0 }));

console.log('\nBản CPU so với Go');
for (const c of golden.cases) {
  const got = c.in.map((rgb) => applyToRgb(sanitize(c.overrides), rgb));
  const w = worst(c.out, got, c.in);
  check(c.name, w.max < 1e-6, w.at);
}

console.log('\nBộ pha màu HSL (bản CPU)');
{
  check('8 dải, mỗi dải 3 thanh', HSL_BANDS.length === 8 && ADJUST_KEYS.length === 7 + 24 + VIGNETTE_GRAIN_KEYS.length);
  const allZero = sanitize(Object.fromEntries(HSL_BANDS.flatMap(b => [b.keys.hue, b.keys.sat, b.keys.lum].map(k => [k, 0]))));
  const sample: RGB = [0.83, 0.37, 0.19];
  check('HSL bằng 0 là không đổi một bit',
    applyToRgb(allZero, sample).every((v, i) => v === sample[i]) && isNeutral(allZero));
  const redBand = sanitize({ hslRedHue: 1, hslRedSat: 1, hslRedLum: 1 });
  check('dải đỏ đổi đỏ thuần', applyToRgb(redBand, [1, 0, 0]).some((v, i) => v !== [1, 0, 0][i]));
  const green: RGB = [0, 0.7, 0];
  check('dải đỏ không đụng màu lục', applyToRgb(redBand, green).every((v, i) => v === green[i]));
  const grey: RGB = [0.5, 0.5, 0.5];
  const allMax = sanitize(Object.fromEntries(HSL_BANDS.flatMap(b => [b.keys.hue, b.keys.sat, b.keys.lum].map((k, i) => [k, i === 1 ? -1 : 1]))));
  check('xám không đổi dù kéo mọi thanh HSL', applyToRgb(allMax, grey).every((v, i) => v === grey[i]));
  let prev = -1;
  let monotonic = true;
  for (let i = 0; i <= 20; i++) {
    const v = i / 10 - 1;
    const [r, g, b] = applyToRgb(sanitize({ hslOrangeLum: v }), [0.9, 0.5, 0.2]);
    const l = (Math.max(r, g, b) + Math.min(r, g, b)) / 2;
    if (l < prev - 1e-9) monotonic = false;
    prev = l;
  }
  check('độ sáng đơn điệu theo thanh luminance', monotonic);
  // Hue 350 nằm giữa hồng tím 320 và đỏ 360 (trọng số đỏ 0.75): +30° × 0.75 → 12.5°.
  const [wr, wg, wb] = applyToRgb(sanitize({ hslRedHue: 1 }), [1, 0, 0.16666666666666666]);
  const mx = Math.max(wr, wg, wb), mn = Math.min(wr, wg, wb);
  const hue = mx === wr ? ((wg - wb) / (mx - mn)) * 60 + (wg < wb ? 360 : 0) : NaN;
  check('tông màu quay vòng qua 360°', Math.abs(hue - 12.5) < 1e-6, String(hue));
}

console.log('\nBản SkSL so với Go');
const requireMobile = createRequire(resolve(here, '../mobile/package.json'));
// CanvasKit nằm dưới react-native-skia; đi qua nó để đúng phiên bản app đang dùng.
const requireSkia = createRequire(requireMobile.resolve('@shopify/react-native-skia/package.json'));
const ckPath = requireSkia.resolve('canvaskit-wasm/bin/canvaskit.js');
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const init = requireSkia(ckPath) as (o: object) => Promise<any>;
const CK = await init({ locateFile: (f: string) => resolve(dirname(ckPath), f) });

// Màu vào đi qua uniform chứ không qua texture 8-bit, để phép so chỉ đo công thức.
let compileError = '';
const effect = CK.RuntimeEffect.Make(
  `${ADJUST_SKSL}\nuniform float3 src;\nhalf4 main(float2 xy) { return half4(half3(adjustColor(src)), 1.0); }`,
  (e: string) => {
    compileError = e;
  },
);
check('SkSL biên dịch được', !!effect, compileError);

if (effect) {
  const info = {
    width: 1,
    height: 1,
    colorType: CK.ColorType.RGBA_F32,
    alphaType: CK.AlphaType.Unpremul,
    colorSpace: CK.ColorSpace.SRGB,
  };
  // Surface float: đọc ra 8-bit thì phép so chỉ còn độ phân giải nửa mức.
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

  // 0,25 mức 8-bit: pow trong float32 lệch tới ~0,04 mức, và bộ HSL khuếch đại
  // chút ít ở màu gần trắng có chroma nhỏ (ca "hsl tổng hợp" tới ~0,13 mức).
  // Vẫn dưới một phần tư bước 8-bit nên mắt không thấy được.
  const limit = 0.25 / 255;
  for (const c of golden.cases) {
    const a = sanitize(c.overrides);
    const w = worst(c.out, c.in.map((rgb) => run(a, rgb)), c.in);
    check(c.name, w.max < limit, `${(w.max * 255).toFixed(4)} mức; ${w.at}`);
  }
}

console.log('\nShader thật của GradedImage (chỉnh màu + LUT)');
{
  let error = '';
  const grade = CK.RuntimeEffect.Make(GRADE_SKSL, (e: string) => {
    error = e;
  });
  check('biên dịch được', !!grade, error);

  if (grade) {
    const N = 256;
    const info8 = (w: number, h: number, alphaType: unknown) => ({
      width: w, height: h, colorType: CK.ColorType.RGBA_8888, alphaType, colorSpace: CK.ColorSpace.SRGB,
    });
    // Mỗi pixel một màu, alpha đổi theo hàng: lỗi quên chia/nhân alpha chỉ lộ ra ở
    // pixel không đục.
    const px = new Uint8Array(N * 4 * 4);
    for (let row = 0; row < 4; row++) {
      for (let x = 0; x < N; x++) {
        px.set([x, (x * 7) % 256, 255 - x, [255, 255, 128, 0][row]!], (row * N + x) * 4);
      }
    }
    const image = CK.MakeImage(info8(N, 4, CK.AlphaType.Unpremul), px, N * 4);

    // LUT đảo màu: đủ khác identity để thấy ngay nếu LUT chạy TRƯỚC chỉnh màu.
    const lutPx = new Uint8Array(HALD_DIM * HALD_DIM * 4);
    for (let b = 0; b < HALD_SIZE; b++) for (let g = 0; g < HALD_SIZE; g++) for (let r = 0; r < HALD_SIZE; r++) {
      const x = (b % HALD_TILES) * HALD_SIZE + r;
      const y = Math.floor(b / HALD_TILES) * HALD_SIZE + g;
      const c = (v: number) => Math.round(255 * (1 - v / (HALD_SIZE - 1)));
      lutPx.set([c(r), c(g), c(b), 255], (y * HALD_DIM + x) * 4);
    }
    const lut = CK.MakeImage(info8(HALD_DIM, HALD_DIM, CK.AlphaType.Unpremul), lutPx, HALD_DIM * 4);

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
    /** Sai lệch lớn nhất, tính bằng mức 8-bit, so với công thức trên CPU. */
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

    const edited: Adjustments = {
      ...NEUTRAL, exposure: 0.7, contrast: 0.3, temperature: 0.4, saturation: -0.2, shadows: 0.5,
      hslRedHue: 0.6, hslOrangeSat: -0.4, hslGreenLum: 0.5, hslBlueHue: -0.5, hslMagentaSat: 0.3,
    };
    const invert = (c: RGB): RGB => [1 - c[0], 1 - c[1], 1 - c[2]];
    const mix = (c: RGB, d: RGB, k: number) => c.map((v, i) => v + (d[i]! - v) * k) as RGB;

    let d = off(draw(null, 1, false), c => c);
    check('không chỉnh, không LUT: ảnh giữ nguyên', d < 0.01, `${d} mức`);
    d = off(draw({ ...NEUTRAL, amount: 0.3 }, 1, false), c => c);
    check('chỉnh trung tính: ảnh giữ nguyên', d < 0.01, `${d} mức`);
    d = off(draw(edited, 1, false), c => applyToRgb(edited, c));
    check('KHÔNG có LUT vẫn chỉnh màu, khớp bản CPU, cả pixel trong suốt', d < 0.6, `${d} mức`);
    d = off(draw(NEUTRAL, 1, true), invert);
    check('chỉ LUT: khớp', d < 0.6, `${d} mức`);
    d = off(draw(edited, 0.5, true), c => {
      const x = applyToRgb(edited, c);
      return mix(x, invert(x), 0.5);
    });
    check('cả hai: chỉnh màu TRƯỚC, LUT sau, trộn theo cường độ', d < 0.6, `${d} mức`);
  }
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
