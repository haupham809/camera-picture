/**
 * Cắt và xoay thẳng ảnh (crop & straighten) — hình học thuần, không đụng Skia.
 *
 * Đây là bản song sinh của backend/internal/imaging/geometry. Hai bên phải cho
 * cùng một phép biến đổi: ảnh xuất từ server và ảnh trên máy phải cắt cùng một
 * chỗ, xoay cùng một chiều. Chung một bộ số vàng
 * (backend/internal/imaging/geometry/testdata/crop-golden.json), preview/crop-test.ts
 * kiểm cả bản CPU lẫn đường vẽ Skia thật bằng CanvasKit.
 *
 * Toạ độ trong Edit.overrides:
 *
 *   "crop": {"x": 0.1, "y": 0.1, "w": 0.8, "h": 0.8, "angle": 2.5}
 *
 * x, y, w, h chuẩn hoá 0..1 trên ảnh ĐÃ XOAY ĐÚNG CHIỀU THEO EXIF (không phải
 * theo cảm biến); x,y là góc trên trái. angle tính bằng độ, dương = nội dung ảnh
 * xoay theo chiều kim đồng hồ như người xem thấy; khung cắt đứng yên và ảnh tự
 * phóng to vừa đủ để không hở góc nào trong khung.
 *
 * Quy ước toạ độ cho ma trận Skia/CSS: gốc tại góc trên trái ảnh, pixel thứ i
 * chiếm [i, i+1) (toạ độ MÉP). Đây cũng là hệ của image shader trong Skia.
 */

export interface Crop {
  x: number;
  y: number;
  w: number;
  h: number;
  angle: number;
}

export const CROP_KEY = 'crop';
/** Biên góc xoay, độ. Phải khớp MaxAngle phía Go. */
export const MAX_ANGLE = 45;
/** Cạnh nhỏ nhất của khung cắt, tỉ lệ ảnh. Phải khớp MinSide phía Go. */
export const MIN_SIDE = 0.01;

export const NEUTRAL_CROP: Readonly<Crop> = Object.freeze({ x: 0, y: 0, w: 1, h: 1, angle: 0 });

/** Ma trận affine 2D: x' = a·x + b·y + c; y' = d·x + e·y + f. */
export interface Affine {
  a: number;
  b: number;
  c: number;
  d: number;
  e: number;
  f: number;
}

export const AFFINE_IDENTITY: Readonly<Affine> = Object.freeze({ a: 1, b: 0, c: 0, d: 0, e: 1, f: 0 });

export function applyAffine(m: Affine, x: number, y: number): [number, number] {
  return [m.a * x + m.b * y + m.c, m.d * x + m.e * y + m.f];
}

/** m2 ∘ m1: áp m1 trước rồi mới tới m2. */
export function composeAffine(m2: Affine, m1: Affine): Affine {
  return {
    a: m2.a * m1.a + m2.b * m1.d,
    b: m2.a * m1.b + m2.b * m1.e,
    c: m2.a * m1.c + m2.b * m1.f + m2.c,
    d: m2.d * m1.a + m2.e * m1.d,
    e: m2.d * m1.b + m2.e * m1.e,
    f: m2.d * m1.c + m2.e * m1.f + m2.f,
  };
}

export function invertAffine(m: Affine): Affine {
  const det = m.a * m.e - m.b * m.d;
  if (!Number.isFinite(det) || det === 0) return { ...AFFINE_IDENTITY };
  return {
    a: m.e / det,
    b: -m.b / det,
    c: (m.b * m.f - m.e * m.c) / det,
    d: -m.d / det,
    e: m.a / det,
    f: (m.d * m.c - m.a * m.f) / det,
  };
}

/** Dạng 3×3 hàng-trước của Skia: x' = m0·x + m1·y + m2... */
export function skiaMatrix(m: Affine): readonly [number, number, number, number, number, number, number, number, number] {
  return [m.a, m.b, m.c, m.d, m.e, m.f, 0, 0, 1];
}

/** CSS transform matrix(a,b,c,d,e,f) với y hướng xuống. */
export function cssMatrix(m: Affine): string {
  return `matrix(${m.a}, ${m.d}, ${m.b}, ${m.e}, ${m.c}, ${m.f})`;
}

// clamp giống Go: Math.min(hi, Math.max(lo, v)).
function clamp(v: number, lo: number, hi: number): number {
  return Math.min(hi, Math.max(lo, v));
}

function cleanZero(v: number): number {
  return v === 0 ? 0 : v;
}

function finiteOr(v: unknown, def: number): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : def;
}

/**
 * Kẹp khung cắt về khoảng hợp lệ. Giống hệt Crop.Clean phía Go: x,y trong
 * [0, 1−MIN_SIDE]; w,h ít nhất MIN_SIDE và không tràn khỏi ảnh; góc trong ±MAX_ANGLE.
 */
export function cleanCrop(input: unknown): Crop {
  const src: Record<string, unknown> =
    typeof input === 'object' && input !== null && !Array.isArray(input)
      ? (input as Record<string, unknown>)
      : {};
  const x = clamp(finiteOr(src.x, 0), 0, 1 - MIN_SIDE);
  const y = clamp(finiteOr(src.y, 0), 0, 1 - MIN_SIDE);
  return {
    x: cleanZero(x),
    y: cleanZero(y),
    w: cleanZero(clamp(finiteOr(src.w, 1), MIN_SIDE, 1 - x)),
    h: cleanZero(clamp(finiteOr(src.h, 1), MIN_SIDE, 1 - y)),
    angle: cleanZero(clamp(finiteOr(src.angle, 0), -MAX_ANGLE, MAX_ANGLE)),
  };
}

/** Đọc overrides["crop"]. Thiếu hoặc hỏng thì trả khung trung tính. */
export function readCrop(overrides: unknown): Crop {
  if (typeof overrides !== 'object' || overrides === null) return { ...NEUTRAL_CROP };
  const raw = (overrides as Record<string, unknown>)[CROP_KEY];
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return { ...NEUTRAL_CROP };
  return cleanCrop(raw);
}

export function isNeutralCrop(c: Crop | null | undefined): boolean {
  if (!c) return true;
  const x = cleanCrop(c);
  return x.x === 0 && x.y === 0 && x.w === 1 && x.h === 1 && x.angle === 0;
}

/** Thu theo cạnh dài, không phóng to. Phải khớp geometry.FitLongEdge. */
export function fitLongEdge(w: number, h: number, longEdge: number): [number, number] {
  const long = Math.max(w, h);
  if (longEdge <= 0 || longEdge >= long) return [w, h];
  const scale = longEdge / long;
  const fit = (v: number) => Math.max(1, Math.round(v * scale));
  return [fit(w), fit(h)];
}

// Hướng EXIF: mỗi giá trị là một phép lật theo trục ảnh gốc, rồi đổi trục.
export interface OrientationFlags {
  flipX: boolean;
  flipY: boolean;
  swap: boolean;
}

export function orientationFlags(orientation: number): OrientationFlags {
  const o = orientation >= 1 && orientation <= 8 ? Math.floor(orientation) : 1;
  return {
    flipX: o === 2 || o === 3 || o === 7 || o === 8,
    flipY: o === 3 || o === 4 || o === 6 || o === 7,
    swap: o >= 5,
  };
}

/** Kích thước ảnh đã xoay đúng chiều theo EXIF. */
export function orientedSize(srcW: number, srcH: number, orientation: number): [number, number] {
  return orientationFlags(orientation).swap ? [srcH, srcW] : [srcW, srcH];
}

/**
 * Phép biến đổi của một lần vẽ. Cùng ý nghĩa với geometry.View phía Go:
 * đầu ra (toạ độ mép) -> chỉ số pixel nguồn (tâm pixel tại số nguyên):
 *
 *   sx = a·x + b·y + c ; sy = d·x + e·y + f
 */
export interface CropView {
  srcW: number;
  srcH: number;
  orientation: number;
  rawW: number;
  rawH: number;
  /** Kích thước ảnh đã xoay đúng chiều (trước khi cắt). */
  fitW: number;
  fitH: number;
  outW: number;
  outH: number;
  scale: number;
  centerX: number;
  centerY: number;
  a: number;
  b: number;
  c: number;
  d: number;
  e: number;
  f: number;
  width: number;
}

export function makeCropView(
  cropInput: Crop | null | undefined,
  srcW: number,
  srcH: number,
  orientation = 1,
): CropView {
  const o = orientation >= 1 && orientation <= 8 ? Math.floor(orientation) : 1;
  const flags = orientationFlags(o);
  const c = cropInput ? cleanCrop(cropInput) : { ...NEUTRAL_CROP };
  const [rawW, rawH] = fitLongEdge(srcW, srcH, 0);
  const [fitW, fitH] = flags.swap ? [rawH, rawW] : [rawW, rawH];
  const outW = Math.max(1, Math.round(c.w * fitW));
  const outH = Math.max(1, Math.round(c.h * fitH));
  const centerX = (c.x + c.w / 2) * fitW;
  const centerY = (c.y + c.h / 2) * fitH;
  const rad = (c.angle * Math.PI) / 180;
  const cos = Math.cos(rad);
  const sin = Math.sin(rad);
  let scale = 1;
  if (c.angle !== 0) {
    const a = (c.w * fitW) / 2;
    const b = (c.h * fitH) / 2;
    scale = Math.abs(cos) + Math.max(a / b, b / a) * Math.abs(sin);
  }
  // Ánh xạ toạ độ MÉP đầu ra sang chỉ số pixel nguồn. Công thức phải khớp từng
  // bước với geometry.NewView; đừng "gọn hoá" thứ tự phép tính.
  const mapEdge = (x: number, y: number): [number, number] => {
    const ox = c.x * fitW + (x * fitW * c.w) / outW;
    const oy = c.y * fitH + (y * fitH * c.h) / outH;
    const dx = ox - centerX;
    const dy = oy - centerY;
    const qx = centerX + (cos * dx + sin * dy) / scale;
    const qy = centerY + (-sin * dx + cos * dy) / scale;
    const nx = qx / fitW;
    const ny = qy / fitH;
    let au = nx;
    let bu = ny;
    if (flags.swap) {
      au = ny;
      bu = nx;
    }
    if (flags.flipX) au = 1 - au;
    if (flags.flipY) bu = 1 - bu;
    return [au * srcW - 0.5, bu * srcH - 0.5];
  };
  const [x0, y0] = mapEdge(0, 0);
  const [x1, y1] = mapEdge(1, 0);
  const [x2, y2] = mapEdge(0, 1);
  const a = x1 - x0;
  const b = x2 - x0;
  const d = y1 - y0;
  const e = y2 - y0;
  return {
    srcW,
    srcH,
    orientation: o,
    rawW,
    rawH,
    fitW,
    fitH,
    outW,
    outH,
    scale,
    centerX,
    centerY,
    a,
    b,
    c: x0,
    d,
    e,
    f: y0,
    width: Math.max(1, Math.max(Math.hypot(a, d), Math.hypot(b, e))),
  };
}

/** Toạ độ chỉ số pixel nguồn cho toạ độ MÉP đầu ra (x, y). */
export function sourceAt(v: CropView, x: number, y: number): [number, number] {
  return [v.a * x + v.b * y + v.c, v.d * x + v.e * y + v.f];
}

/** Đổi toạ độ chỉ số pixel trên cảm biến sang ảnh đã xoay đúng chiều theo EXIF. */
export function sensorIndexToOriented(
  sx: number,
  sy: number,
  srcW: number,
  srcH: number,
  orientation: number,
): [number, number] {
  const flags = orientationFlags(orientation);
  const su = (sx + 0.5) / srcW;
  const sv = (sy + 0.5) / srcH;
  let au = flags.flipX ? 1 - su : su;
  let bu = flags.flipY ? 1 - sv : sv;
  if (flags.swap) [au, bu] = [bu, au];
  const [w, h] = orientedSize(srcW, srcH, orientation);
  return [au * w - 0.5, bu * h - 0.5];
}

/**
 * Ma trận ảnh ĐÃ XOAY ĐÚNG CHIỀU (toạ độ mép pixel) -> đầu ra (toạ độ mép).
 * Dùng cho Skia trong render.ts: canvas CTM hoặc local matrix của runtime shader
 * chính là ma trận này; con ImageShader để mặc định (toạ độ cục bộ = texel).
 * Chỉ đúng khi ảnh nguồn đã ở chiều đúng (orientation = 1), như SkImage trên máy.
 */
export function orientedToOutput(v: CropView): Affine {
  // Nguồn (ảnh đúng chiều) -> đầu ra là nghịch đảo của đầu ra -> chỉ số nguồn,
  // sau khi đổi chỉ số nguồn thành toạ độ mép (+0.5).
  const det = v.a * v.e - v.b * v.d;
  if (!Number.isFinite(det) || det === 0) return { ...AFFINE_IDENTITY };
  const cu = v.c + 0.5;
  const cv = v.f + 0.5;
  return {
    a: v.e / det,
    b: -v.b / det,
    c: (v.b * cv - v.e * cu) / det,
    d: -v.d / det,
    e: v.a / det,
    f: (v.d * cu - v.a * cv) / det,
  };
}

export interface Rect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface ResultLayout {
  view: CropView;
  /** Khung chứa ảnh đầu ra trong hộp hiển thị (contain, giữ tỉ lệ). */
  display: Rect;
  /** Toạ độ mép ảnh đã xoay đúng chiều -> toạ độ hộp hiển thị. */
  sourceToBox: Affine;
}

/**
 * Bố cục khi XEM kết quả: đầu ra (đã cắt) nằm giữa hộp, vừa khít theo chiều
 * hẹp hơn. Ảnh gốc không cắt thì GradedImage vẫn dùng đường "cover" cũ.
 */
export function layoutResult(
  crop: Crop,
  natW: number,
  natH: number,
  boxW: number,
  boxH: number,
): ResultLayout {
  const c = cleanCrop(crop);
  const view = makeCropView(c, natW, natH, 1);
  const outToBox = orientedToOutput(view);
  const k = Math.min(boxW / view.outW, boxH / view.outH);
  const dx = (boxW - view.outW * k) / 2;
  const dy = (boxH - view.outH * k) / 2;
  const toBox: Affine = { a: k, b: 0, c: dx, d: 0, e: k, f: dy };
  return {
    view,
    display: { x: dx, y: dy, w: view.outW * k, h: view.outH * k },
    sourceToBox: composeAffine(toBox, outToBox),
  };
}

export interface FrameLayout {
  view: CropView;
  /** Khung cắt vẽ lên hộp hiển thị (toạ độ hộp). */
  frame: Rect;
  /** Ảnh đã xoay+phóng to theo khung cắt, vừa khít hộp (contain): nguồn -> hộp. */
  sourceToBox: Affine;
  /** Tỉ lệ thu ảnh đầy đủ vào hộp và lề trái/trên của nó. */
  scale: number;
  offsetX: number;
  offsetY: number;
}

/**
 * Bố cục khi ĐANG SỬA khung cắt: toàn bộ ảnh vừa khít hộp (contain) để mọi tay
 * nắm luôn với tới được, nội dung xoay và tự phóng to ngay dưới khung cắt nên
 * thứ thấy trong khung đúng bằng kết quả.
 */
export function layoutFrame(
  crop: Crop,
  natW: number,
  natH: number,
  boxW: number,
  boxH: number,
): FrameLayout {
  const c = cleanCrop(crop);
  const view = makeCropView(c, natW, natH, 1);
  const k = Math.min(boxW / natW, boxH / natH);
  const ox = (boxW - natW * k) / 2;
  const oy = (boxH - natH * k) / 2;
  const rad = (c.angle * Math.PI) / 180;
  const cos = Math.cos(rad);
  const sin = Math.sin(rad);
  const s = view.scale;
  const cx = view.centerX;
  const cy = view.centerY;
  // H(q) = tâm + s·R(angle)·(q − tâm): nội dung xoay theo chiều kim đồng hồ.
  const h: Affine = {
    a: s * cos,
    b: -s * sin,
    c: cx - s * cos * cx + s * sin * cy,
    d: s * sin,
    e: s * cos,
    f: cy - s * sin * cx - s * cos * cy,
  };
  const cover: Affine = { a: k, b: 0, c: ox, d: 0, e: k, f: oy };
  return {
    view,
    frame: {
      x: ox + c.x * natW * k,
      y: oy + c.y * natH * k,
      w: c.w * natW * k,
      h: c.h * natH * k,
    },
    sourceToBox: composeAffine(cover, h),
    scale: k,
    offsetX: ox,
    offsetY: oy,
  };
}

export function boxToNormalized(layout: FrameLayout, natW: number, natH: number, bx: number, by: number): [number, number] {
  return [(bx - layout.offsetX) / (natW * layout.scale), (by - layout.offsetY) / (natH * layout.scale)];
}

export type CropHandle = 'nw' | 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w' | 'move';

function round6(v: number): number {
  return Math.round(v * 1e6) / 1e6;
}

/**
 * Kéo một tay nắm hoặc cả khung. du/dv là quãng kéo theo toạ độ chuẩn hoá của
 * ảnh đã xoay (dương = sang phải / xuống dưới). Khung luôn nằm trong ảnh và
 * không nhỏ hơn MIN_SIDE.
 */
export function dragCrop(crop: Crop, handle: CropHandle, du: number, dv: number): Crop {
  const c = cleanCrop(crop);
  const right = c.x + c.w;
  const bottom = c.y + c.h;
  let x = c.x;
  let y = c.y;
  let w = c.w;
  let h = c.h;
  if (handle === 'move') {
    x = clamp(c.x + du, 0, 1 - c.w);
    y = clamp(c.y + dv, 0, 1 - c.h);
  } else {
    if (handle.includes('w')) {
      const nx = clamp(c.x + du, 0, right - MIN_SIDE);
      x = nx;
      w = right - nx;
    } else if (handle.includes('e')) {
      w = clamp(right + du, c.x + MIN_SIDE, 1) - c.x;
    }
    if (handle.includes('n')) {
      const ny = clamp(c.y + dv, 0, bottom - MIN_SIDE);
      y = ny;
      h = bottom - ny;
    } else if (handle.includes('s')) {
      h = clamp(bottom + dv, c.y + MIN_SIDE, 1) - c.y;
    }
  }
  return {
    x: round6(x),
    y: round6(y),
    w: round6(w),
    h: round6(h),
    angle: c.angle,
  };
}

/**
 * Khung cắt lớn nhất có tỉ lệ pixel `ratio` (= rộng/cao), giữ tâm khung hiện tại
 * nếu nhét vừa ảnh.
 */
export function cropWithAspect(crop: Crop, natW: number, natH: number, ratio: number): Crop {
  const c = cleanCrop(crop);
  // w·natW / (h·natH) = ratio  =>  w/h = ratio·natH/natW
  const rn = ratio * (natH / natW);
  let w: number;
  let h: number;
  if (rn <= 1) {
    h = 1;
    w = rn;
  } else {
    w = 1;
    h = 1 / rn;
  }
  w = clamp(w, MIN_SIDE, 1);
  h = clamp(h, MIN_SIDE, 1);
  const cx = c.x + c.w / 2;
  const cy = c.y + c.h / 2;
  const x = clamp(cx - w / 2, 0, 1 - w);
  const y = clamp(cy - h / 2, 0, 1 - h);
  return { x: round6(x), y: round6(y), w: round6(w), h: round6(h), angle: c.angle };
}
