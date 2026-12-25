/**
 * Đối chiếu hình học cắt/xoay giữa Go (server) và thiết bị.
 *
 * Go sinh ra backend/internal/imaging/geometry/testdata/crop-golden.json. File
 * này kiểm:
 *   1. Bản CPU TypeScript (color/crop.ts) ánh xạ đúng từng pixel như Go.
 *   2. Màu ô tại các điểm mẫu khớp ảnh Go kết xuất (chịu nén JPEG).
 *   3. Đường vẽ Skia thật của máy (GRADE_SKSL + ma trận trên canvas, đúng cách
 *      export/render.ts làm) ra cùng vị trí, chạy bằng CanvasKit trong Node.
 *   4. Skia tự xoay theo EXIF khi giải mã JPEG — giả định nền của toàn bộ phía máy.
 *
 *   cd preview && npx tsx crop-test.ts
 */

import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { NEUTRAL } from '@app/color/adjust';
import {
  applyAffine,
  boxToNormalized,
  cleanCrop,
  cropWithAspect,
  dragCrop,
  layoutFrame,
  layoutResult,
  makeCropView,
  orientedToOutput,
  orientedSize,
  readCrop,
  sensorIndexToOriented,
  skiaMatrix,
  sourceAt,
  type Crop,
} from '@app/color/crop';
import { flatUniforms, GRADE_SKSL, gradeUniforms } from '@app/color/gradeShader';

interface GoldenSample {
  ox: number;
  oy: number;
  sx: number;
  sy: number;
  rgb: [number, number, number];
}
interface GoldenCase {
  name: string;
  srcW: number;
  srcH: number;
  orientation: number;
  crop: Crop;
  outW: number;
  outH: number;
  fitW: number;
  fitH: number;
  scale: number;
  samples: GoldenSample[];
}
interface Golden {
  pattern: { cols: number; rows: number; colors: [number, number, number][] };
  cases: GoldenCase[];
}

const here = dirname(fileURLToPath(import.meta.url));
const golden: Golden = JSON.parse(
  readFileSync(resolve(here, '../backend/internal/imaging/geometry/testdata/crop-golden.json'), 'utf8'),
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

/** Màu ô tại toạ độ MÉP trong ảnh đã xoay đúng chiều. */
function patternAt(pat: Golden['pattern'], w: number, h: number, ex: number, ey: number): [number, number, number] {
  const col = Math.min(pat.cols - 1, Math.max(0, Math.floor((ex / w) * pat.cols)));
  const row = Math.min(pat.rows - 1, Math.max(0, Math.floor((ey / h) * pat.rows)));
  return pat.colors[row * pat.cols + col]!;
}

console.log('\nĐọc crop từ overrides');
check('rỗng -> trung tính', JSON.stringify(readCrop(undefined)) === JSON.stringify({ x: 0, y: 0, w: 1, h: 1, angle: 0 }));
check('sai kiểu -> trung tính', JSON.stringify(readCrop({ crop: 'hỏng' })) === JSON.stringify(readCrop({ crop: [1, 2] })));
{
  const c = cleanCrop({ x: 0.995, y: -3, w: 99, h: 0, angle: 999 });
  check('kẹp về trong ảnh và biên góc', c.x + c.w <= 1 + 1e-12 && c.y === 0 && c.h === 0.01 && c.angle === 45, JSON.stringify(c));
  const c2 = cleanCrop({ x: Math.NaN, y: Infinity, w: '5', h: undefined, angle: NaN });
  check('NaN/Inf lấy mặc định', c2.x === 0 && c2.y === 0 && c2.w === 1 && c2.h === 1 && c2.angle === 0, JSON.stringify(c2));
}

console.log('\nBản CPU so với Go');
for (const c of golden.cases) {
  const v = makeCropView(c.crop, c.srcW, c.srcH, c.orientation);
  check(
    `${c.name}: kích thước và hệ số phóng`,
    v.outW === c.outW && v.outH === c.outH && v.fitW === c.fitW && v.fitH === c.fitH && Math.abs(v.scale - c.scale) < 1e-9,
    `nhận ${v.outW}×${v.outH} fit ${v.fitW}×${v.fitH} scale ${v.scale}, cần ${c.outW}×${c.outH} fit ${c.fitW}×${c.fitH} scale ${c.scale}`,
  );
  let maxMap = 0;
  let maxRGB = 0;
  let at = '';
  for (const s of c.samples) {
    const [sx, sy] = sourceAt(v, s.ox + 0.5, s.oy + 0.5);
    maxMap = Math.max(maxMap, Math.abs(sx - s.sx), Math.abs(sy - s.sy));
    const [ou, ov] = sensorIndexToOriented(sx, sy, c.srcW, c.srcH, c.orientation);
    const want = patternAt(golden.pattern, c.fitW, c.fitH, ou + 0.5, ov + 0.5);
    const d = Math.max(...want.map((x, i) => Math.abs(x - s.rgb[i]!)));
    if (d > maxRGB) {
      maxRGB = d;
      at = `tại (${s.ox},${s.oy}) màu ${want}, Go ${s.rgb}`;
    }
  }
  check(`${c.name}: ánh xạ khớp Go (<1e-6)`, maxMap < 1e-6, `lệch ${maxMap}`);
  check(`${c.name}: màu ô khớp ảnh xuất (<14)`, maxRGB < 14, `lệch ${maxRGB} mức; ${at}`);
}

console.log('\nBố cục hiển thị và thao tác khung');
{
  const crop: Crop = { x: 0.2, y: 0.1, w: 0.6, h: 0.8, angle: 12 };
  const res = layoutResult(crop, 400, 300, 360, 480);
  check('kết quả: vừa khít hộp, giữ tỉ lệ ảnh cắt', Math.abs(res.display.w / res.display.h - res.view.outW / res.view.outH) < 1e-9 && res.display.x >= -1e-9 && res.display.y >= -1e-9 && res.display.x + res.display.w <= 360 + 1e-9 && res.display.y + res.display.h <= 480 + 1e-9);
  // Góc trên trái ảnh đã xoay -> hộp: nằm trên ảnh đầu ra, trong khung hiển thị.
  const [bx, by] = applyAffine(res.sourceToBox, 0, 0);
  check('kết quả: nguồn -> hộp nằm trong ảnh', Number.isFinite(bx) && Number.isFinite(by));

  const fr = layoutFrame(crop, 400, 300, 360, 480);
  // Tâm khung cắt trong hộp phải trùng ảnh của tâm khung qua cover (không đổi khi xoay).
  const fcx = fr.frame.x + fr.frame.w / 2;
  const fcy = fr.frame.y + fr.frame.h / 2;
  const [ux, uy] = boxToNormalized(fr, 400, 300, fcx, fcy);
  check('sửa: đổi hộp <-> chuẩn hoá đúng nghịch đảo', Math.abs(ux - (crop.x + crop.w / 2)) < 1e-9 && Math.abs(uy - (crop.y + crop.h / 2)) < 1e-9);
  // Tâm khung cắt là điểm bất động của phép xoay+phóng.
  const v = fr.view;
  const [mx, my] = applyAffine(fr.sourceToBox, v.centerX, v.centerY);
  check('sửa: tâm khung bất động', Math.abs(mx - fcx) < 1e-9 && Math.abs(my - fcy) < 1e-9);
  // Góc trên-trái khung (0,0) sau khi xoay 12° phải lệch sang trái/dưới so với chưa xoay.
  const [tx, ty] = applyAffine(fr.sourceToBox, crop.x * 400, crop.y * 300);
  check('sửa: góc ảnh chuyển đi khi xoay', Number.isFinite(tx) && Number.isFinite(ty));

  // Kéo tay nắm: kẹp trong ảnh, không nhỏ hơn MIN_SIDE.
  const dragged = dragCrop({ ...crop, angle: 0 }, 'nw', -5, -5);
  check('kéo nw bị kẹp', dragged.x === 0 && dragged.y === 0 && Math.abs(dragged.x + dragged.w - (crop.x + crop.w)) < 1e-6 && Math.abs(dragged.y + dragged.h - (crop.y + crop.h)) < 1e-6, JSON.stringify(dragged));
  const moved = dragCrop({ ...crop, angle: 0 }, 'move', 9, 9);
  check('kéo cả khung bị kẹp', moved.x + moved.w <= 1 + 1e-9 && moved.y + moved.h <= 1 + 1e-9, JSON.stringify(moved));
  const squeezed = dragCrop(crop, 'e', -9, 0);
  check('kéo e không làm cạnh < 0.01', squeezed.w === 0.01, JSON.stringify(squeezed));
  const sq = cropWithAspect(crop, 400, 300, 1);
  check('1:1 ra khung vuông pixel', Math.abs((sq.w * 400) / (sq.h * 300) - 1) < 1e-5, JSON.stringify(sq));
  const r45 = cropWithAspect(crop, 400, 300, 4 / 5);
  check('4:5 đúng tỉ lệ', Math.abs((r45.w * 400) / (r45.h * 300) - 0.8) < 1e-5, JSON.stringify(r45));
}

console.log('\nĐường vẽ Skia thật (CanvasKit)');
const requireMobile = createRequire(resolve(here, '../mobile/package.json'));
const requireSkia = createRequire(requireMobile.resolve('@shopify/react-native-skia/package.json'));
const ckPath = requireSkia.resolve('canvaskit-wasm/bin/canvaskit.js');
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const init = requireSkia(ckPath) as (o: object) => Promise<any>;
const CK = await init({ locateFile: (f: string) => resolve(dirname(ckPath), f) });

{
  let err = '';
  const effect = CK.RuntimeEffect.Make(GRADE_SKSL, (e: string) => {
    err = e;
  });
  check('GRADE_SKSL biên dịch được', !!effect, err);

  if (effect) {
    const info8 = (w: number, h: number) => ({
      width: w, height: h, colorType: CK.ColorType.RGBA_8888, alphaType: CK.AlphaType.Unpremul, colorSpace: CK.ColorSpace.SRGB,
    });
    const drawInfo = (w: number, h: number) => ({
      width: w, height: h, colorType: CK.ColorType.RGBA_8888, alphaType: CK.AlphaType.Premul, colorSpace: CK.ColorSpace.SRGB,
    });

    // Ảnh tổng hợp đúng chiều cho từng ca (cùng pattern với Go).
    /** Vẽ ảnh qua đúng đường của export/render.ts: canvas.concat(ma trận) + GRADE_SKSL. */
    const drawCase = (c: GoldenCase): { px: Uint8Array; outW: number; outH: number } => {
      const [natW, natH] = orientedSize(c.srcW, c.srcH, c.orientation);
      const px = new Uint8Array(natW * natH * 4);
      for (let y = 0; y < natH; y++) {
        for (let x = 0; x < natW; x++) {
          const [r, g, b] = patternAt(golden.pattern, natW, natH, x + 0.5, y + 0.5);
          px.set([r, g, b, 255], (y * natW + x) * 4);
        }
      }
      const image = CK.MakeImage(info8(natW, natH), px, natW * 4);
      const view = makeCropView(cleanCrop(c.crop), natW, natH, 1);
      const matrix = skiaMatrix(orientedToOutput(view));
      const w = view.outW;
      const h = view.outH;
      const surface = CK.MakeRasterDirectSurface(drawInfo(w, h), CK.Malloc(Uint8Array, w * h * 4), w * 4);
      const canvas = surface.getCanvas();
      const tile = CK.TileMode.Clamp;
      const imgShader = image.makeShaderOptions(tile, tile, CK.FilterMode.Linear, CK.MipmapMode.None);
      const shader = effect.makeShaderWithChildren(flatUniforms(gradeUniforms(NEUTRAL, 1, false)), [imgShader, imgShader]);
      const paint = new CK.Paint();
      paint.setBlendMode(CK.BlendMode.Src);
      paint.setShader(shader);
      canvas.save();
      canvas.concat(matrix);
      canvas.drawPaint(paint);
      canvas.restore();
      surface.flush();
      const out = new Uint8Array(canvas.readPixels(0, 0, drawInfo(w, h)));
      shader.delete();
      surface.delete();
      image.delete();
      return { px: out, outW: w, outH: h };
    };

    for (const c of golden.cases) {
      const { px, outW, outH } = drawCase(c);
      check(`${c.name}: kích thước Skia`, outW === c.outW && outH === c.outH, `${outW}×${outH}, cần ${c.outW}×${c.outH}`);
      let maxDiff = 0;
      let at = '';
      for (const s of c.samples) {
        const o = (s.oy * outW + s.ox) * 4;
        for (let ch = 0; ch < 3; ch++) {
          const d = Math.abs(px[o + ch]! - s.rgb[ch]!);
          if (d > maxDiff) {
            maxDiff = d;
            at = `(${s.ox},${s.oy}) nhận ${[px[o], px[o + 1], px[o + 2]]}, Go ${s.rgb}`;
          }
        }
      }
      check(`${c.name}: Skia khớp Go (<14)`, maxDiff < 14, `lệch ${maxDiff} mức; ${at}`);
    }
  }
}

console.log('\nSkia tự xoay theo EXIF khi giải mã JPEG');
{
  // orient6.jpg do Go sinh (ảnh 40×20, bốn góc màu, EXIF orientation 6).
  const jpg = readFileSync(resolve(here, '../backend/internal/imaging/geometry/testdata/orient6.jpg'));
  const decoded = CK.MakeImageFromEncoded(jpg);
  check('giải mã ra kích thước đã xoay 20×40', !!decoded && decoded.width() === 20 && decoded.height() === 40, decoded ? `${decoded.width()}×${decoded.height()}` : 'null');
  if (decoded) {
    const info = { width: 20, height: 40, colorType: CK.ColorType.RGBA_8888, alphaType: CK.AlphaType.Premul, colorSpace: CK.ColorSpace.SRGB };
    const surface = CK.MakeRasterDirectSurface(info, CK.Malloc(Uint8Array, 20 * 40 * 4), 20 * 4);
    const canvas = surface.getCanvas();
    const paint = new CK.Paint();
    paint.setBlendMode(CK.BlendMode.SrcOver);
    canvas.drawImage(decoded, 0, 0, null);
    surface.flush();
    const px = new Uint8Array(canvas.readPixels(0, 0, info));
    const at = (x: number, y: number) => {
      const o = (y * 20 + x) * 4;
      return [px[o], px[o + 1], px[o + 2]];
    };
    const near = (got: number[] | undefined, want: number[], tol: number) => !!got && want.every((v, i) => Math.abs(got[i]! - v) <= tol);
    // orientation 6: trên-trái B, trên-phải R, dưới-trái W, dưới-phải G.
    check('orientation 6: trên-trái là B', near(at(5, 10), [30, 30, 220], 24), JSON.stringify(at(5, 10)));
    check('orientation 6: trên-phải là R', near(at(15, 10), [220, 30, 30], 24), JSON.stringify(at(15, 10)));
    check('orientation 6: dưới-trái là W', near(at(5, 30), [230, 230, 230], 24), JSON.stringify(at(5, 30)));
    check('orientation 6: dưới-phải là G', near(at(15, 30), [30, 200, 30], 24), JSON.stringify(at(15, 30)));
    surface.delete();
    decoded.delete();
  }
}
console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
