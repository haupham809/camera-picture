import { t } from '../i18n';
/**
 * Tối góc (vignette) và hạt phim (film grain) — công thức theo khung SAU khi cắt.
 *
 * Công thức, khoảng tham số và lý do: docs/adjustments.md (mục cuối). Bản phía
 * server: backend/internal/imaging/adjust/vignette_grain.go. Hai bên phải cho cùng
 * kết quả; preview/vignette-grain-test.ts đối chiếu cả bản CPU lẫn SkSL bên dưới
 * với số vàng do Go sinh (testdata/vignette_grain_golden.json).
 *
 * File này KHÔNG import Skia để chạy được trong Node và trên web. Chỉ mượn kiểu
 * và phép ghép ma trận của crop.ts (hình học thuần).
 */

import { composeAffine, orientedToOutput, type Affine, type CropView } from './crop';
import type { Adjustments } from './adjust';

export interface VignetteGrainAdjustments {
  vignetteAmount: number;
  vignetteMidpoint: number;
  vignetteRoundness: number;
  vignetteFeather: number;
  grainAmount: number;
  grainSize: number;
  grainRoughness: number;
}

export type VignetteGrainKey = keyof VignetteGrainAdjustments;

export interface VignetteGrainKeyInfo {
  key: VignetteGrainKey;
  label: string;
  min: number;
  max: number;
  step: number;
}

/** Bảy thanh trong bảng chỉnh; PHẢI khớp Range/Limit và FromOverrides trong Go. */
export const VIGNETTE_GRAIN_KEYS: readonly VignetteGrainKeyInfo[] = [
  { key: 'vignetteAmount', get label() { return t('vignette'); }, min: -1, max: 1, step: 0.01 },
  { key: 'vignetteMidpoint', get label() { return t('vignette_center'); }, min: -1, max: 1, step: 0.01 },
  { key: 'vignetteRoundness', get label() { return t('roundness'); }, min: -1, max: 1, step: 0.01 },
  { key: 'vignetteFeather', get label() { return t('feather'); }, min: -1, max: 1, step: 0.01 },
  { key: 'grainAmount', get label() { return t('film_grain'); }, min: 0, max: 1, step: 0.01 },
  { key: 'grainSize', get label() { return t('grain_size'); }, min: -1, max: 1, step: 0.01 },
  { key: 'grainRoughness', get label() { return t('grain_roughness'); }, min: -1, max: 1, step: 0.01 },
];

export const ZERO_VIGNETTE_GRAIN: Readonly<VignetteGrainAdjustments> = Object.freeze({
  vignetteAmount: 0,
  vignetteMidpoint: 0,
  vignetteRoundness: 0,
  vignetteFeather: 0,
  grainAmount: 0,
  grainSize: 0,
  grainRoughness: 0,
});

// PHẢI khớp các hằng cùng tên trong backend/internal/imaging/adjust/vignette_grain.go.
const VIGNETTE_MIDPOINT_BASE = 0.75;
const VIGNETTE_MIDPOINT_SPAN = 0.35;
const VIGNETTE_FEATHER_BASE = 0.5;
const VIGNETTE_FEATHER_SPAN = 0.3;
const GRAIN_BASE_FREQ = 280;
const GRAIN_SIZE_STOPS = 1;
const GRAIN_STRENGTH = 0.25;
// Hàm băm lưới ô: tích nhỏ hơn 2^24 để float32 của GPU khớp từng bit với Go/JS.
const HASH_MOD_X = 251;
const HASH_MOD_Y = 241;
const HASH_MOD_P = 8191;
const HASH_SALT_K = 53;
const HASH_KEY_ONE = 131;
const HASH_KEY_TWO = 197;

/** Tham số phụ không có tác dụng khi cường độ của hiệu ứng bằng 0. */
export function vignetteGrainKeyInactive(a: VignetteGrainAdjustments, key: string): boolean {
  if (
    a.vignetteAmount === 0 &&
    (key === 'vignetteMidpoint' || key === 'vignetteRoundness' || key === 'vignetteFeather')
  ) {
    return true;
  }
  return a.grainAmount === 0 && (key === 'grainSize' || key === 'grainRoughness');
}

function utf8Bytes(s: string): number[] {
  const out: number[] = [];
  for (let i = 0; i < s.length; i++) {
    let cp = s.charCodeAt(i);
    if (cp >= 0xd800 && cp <= 0xdbff && i + 1 < s.length) {
      const lo = s.charCodeAt(i + 1);
      if (lo >= 0xdc00 && lo <= 0xdfff) {
        cp = 0x10000 + ((cp - 0xd800) << 10) + (lo - 0xdc00);
        i++;
      }
    }
    if (cp < 0x80) out.push(cp);
    else if (cp < 0x800) out.push(0xc0 | (cp >> 6), 0x80 | (cp & 63));
    else if (cp < 0x10000) out.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 63), 0x80 | (cp & 63));
    else
      out.push(
        0xf0 | (cp >> 18),
        0x80 | ((cp >> 12) & 63),
        0x80 | ((cp >> 6) & 63),
        0x80 | (cp & 63),
      );
  }
  return out;
}

/**
 * Băm id ảnh (FNV-1a 32-bit trên UTF-8) thành seed hạt cố định; giống SeedFromImageID
 * phía Go. Không dùng thời gian hay ngẫu nhiên: xuất lại phải ra đúng mẫu hạt cũ,
 * và bản xem trước trên máy với bản xuất server dùng chung id ảnh.
 */
export function seedFromImageId(imageId: string | null | undefined): number {
  let h = 2166136261 >>> 0;
  for (const byte of utf8Bytes(imageId ?? '')) {
    h = (h ^ byte) >>> 0;
    h = Math.imul(h, 16777619) >>> 0;
  }
  return h >>> 0;
}

/** Tách seed thành ba số < 8191 truyền vào shader dạng float. Giống SeedParts (Go). */
export function seedParts(seed: number): [number, number, number] {
  let a = seed >>> 0;
  const s1 = a % 8191;
  a = Math.floor(a / 8191);
  const s2 = a % 8191;
  a = Math.floor(a / 8191);
  const s3 = a % 8191;
  return [s1, s2, s3];
}

const vgMod = (x: number, y: number) => x - y * Math.floor(x / y);

/** Hàm băm một điểm lưới, [0,1). Mọi tích < 2^24 nên float32 của GPU khớp hệt. */
function vgHash(ix: number, iy: number, salt: number, s1: number, s2: number, s3: number): number {
  const x = vgMod(ix, HASH_MOD_X);
  const y = vgMod(iy, HASH_MOD_Y);
  let v = vgMod(x * HASH_KEY_ONE + y * HASH_KEY_TWO + s1 + salt * HASH_SALT_K, HASH_MOD_P);
  v = vgMod(v * 97 + s2, HASH_MOD_P);
  v = vgMod(v * 67 + 13 + s3, HASH_MOD_P);
  return v / HASH_MOD_P;
}

function vgValueNoise(
  cx: number,
  cy: number,
  salt: number,
  s1: number,
  s2: number,
  s3: number,
): number {
  const ix = Math.floor(cx);
  const iy = Math.floor(cy);
  const fx = cx - ix;
  const fy = cy - iy;
  const sx = fx * fx * (3 - 2 * fx);
  const sy = fy * fy * (3 - 2 * fy);
  const n00 = vgHash(ix, iy, salt, s1, s2, s3);
  const n10 = vgHash(ix + 1, iy, salt, s1, s2, s3);
  const n01 = vgHash(ix, iy + 1, salt, s1, s2, s3);
  const n11 = vgHash(ix + 1, iy + 1, salt, s1, s2, s3);
  const a = n00 + (n10 - n00) * sx;
  const b = n01 + (n11 - n01) * sx;
  return (a + (b - a) * sy) * 2 - 1;
}

/** Hệ số nhân tối góc tại (u, v) của khung sau cắt. Giống VignetteFactor (Go). */
export function vignetteFactor(
  a: VignetteGrainAdjustments,
  u: number,
  v: number,
  aspectX: number,
  aspectY: number,
): number {
  if (a.vignetteAmount === 0) return 1;
  const ux = (u - 0.5) * 2;
  const vy = (v - 0.5) * 2;
  const dRect = Math.sqrt(ux * ux + vy * vy);
  const maxAspect = Math.max(aspectX, aspectY);
  const cx = (ux * aspectX) / maxAspect;
  const cy = (vy * aspectY) / maxAspect;
  const dCircle = Math.sqrt(cx * cx + cy * cy);
  const w = 0.5 * (a.vignetteRoundness + 1);
  const d = dRect * (1 - w) + dCircle * w;
  const mid = VIGNETTE_MIDPOINT_BASE + VIGNETTE_MIDPOINT_SPAN * a.vignetteMidpoint;
  const fw = VIGNETTE_FEATHER_BASE + VIGNETTE_FEATHER_SPAN * a.vignetteFeather;
  const t = Math.min(1, Math.max(0, (d - (mid - 0.5 * fw)) / fw));
  const s = t * t * (3 - 2 * t);
  return 1 - a.vignetteAmount * s;
}

/** Hệ số nhân hạt phim tại (u, v) của khung sau cắt. Giống GrainFactor (Go). */
export function grainFactor(
  a: VignetteGrainAdjustments,
  seed: number,
  u: number,
  v: number,
  aspectX: number,
  aspectY: number,
): number {
  if (a.grainAmount === 0) return 1;
  const [s1, s2, s3] = seedParts(seed);
  const freq = GRAIN_BASE_FREQ * 2 ** (GRAIN_SIZE_STOPS * a.grainSize);
  const cx = (u - 0.5) * aspectX * freq;
  const cy = (v - 0.5) * aspectY * freq;
  const rw = 0.5 * (a.grainRoughness + 1);
  const n1 = vgValueNoise(cx, cy, 1, s1, s2, s3);
  const n2 = vgValueNoise(cx * 2 + 17, cy * 2 + 31, 2, s1, s2, s3);
  const n = (n1 + rw * n2) / (1 + rw);
  return 1 + GRAIN_STRENGTH * a.grainAmount * n;
}

export type RGB = [number, number, number];

/**
 * Bản CPU tham chiếu: tối góc rồi hạt phim lên màu sRGB đã mã hoá tại (u, v) của
 * khung sau cắt, kẹp về [0,1]. Giống ApplyVignetteGrain (Go).
 */
export function applyVignetteGrainRgb(
  a: VignetteGrainAdjustments,
  rgb: Readonly<RGB>,
  seed: number,
  u: number,
  v: number,
  aspectX: number,
  aspectY: number,
): RGB {
  if (a.vignetteAmount === 0 && a.grainAmount === 0) return [rgb[0], rgb[1], rgb[2]];
  const k =
    vignetteFactor(a, u, v, aspectX, aspectY) * grainFactor(a, seed, u, v, aspectX, aspectY);
  const c = (x: number) => Math.min(1, Math.max(0, x * k));
  return [c(rgb[0]), c(rgb[1]), c(rgb[2])];
}

/** Toạ độ chuẩn hoá tại TÂM pixel (x, y) trong khung w×h sau cắt. */
export function pixelFrameUV(
  x: number,
  y: number,
  w: number,
  h: number,
): { u: number; v: number; aspectX: number; aspectY: number } {
  const short = Math.min(w, h);
  return {
    u: (x + 0.5) / w,
    v: (y + 0.5) / h,
    aspectX: w / short,
    aspectY: h / short,
  };
}

// --- Uniform và SkSL cho GRADE_SKSL ---

/** `type` chứ không phải `interface` để truyền thẳng được vào `<Shader uniforms>` (như AdjustUniforms). */
export type VignetteGrainUniforms = {
  vgVignette: [number, number, number, number]; // amount, midpoint, roundness, feather
  vgGrain: [number, number, number, number]; // amount, size, roughness, 0
  vgSeed: [number, number, number];
  vgAspect: [number, number];
  vgMapX: [number, number, number];
  vgMapY: [number, number, number];
};

/** Không bật hiệu ứng: shader bỏ qua hoàn toàn phần này. */
export const NEUTRAL_VIGNETTE_GRAIN_UNIFORMS: VignetteGrainUniforms = Object.freeze({
  vgVignette: [0, 0, 0, 0],
  vgGrain: [0, 0, 0, 0],
  vgSeed: [0, 0, 0],
  vgAspect: [1, 1],
  vgMapX: [1, 0, 0],
  vgMapY: [0, 1, 0],
}) as VignetteGrainUniforms;

export function flatVignetteGrainUniforms(u: VignetteGrainUniforms): number[] {
  return [
    ...u.vgVignette,
    ...u.vgGrain,
    ...u.vgSeed,
    ...u.vgAspect,
    ...u.vgMapX,
    ...u.vgMapY,
  ];
}

/**
 * Khung để sinh uniform: ma trận đưa toạ độ cục bộ của shader (pixel ảnh đã xoay
 * theo EXIF) về toạ độ chuẩn hoá [0,1] của ảnh ĐẦU RA sau khi cắt; kích thước ảnh
 * đầu ra và seed của ảnh.
 */
export interface VignetteGrainFrame {
  map: Affine;
  width: number;
  height: number;
  seed: number;
}

/** Ma trận pixel ảnh đúng chiều → toạ độ chuẩn hoá của khung đã cắt (u = ox/outW). */
export function cropOutputMap(view: CropView): Affine {
  return composeAffine(
    { a: 1 / view.outW, b: 0, c: 0, d: 0, e: 1 / view.outH, f: 0 },
    orientedToOutput(view),
  );
}

/**
 * Ảnh vẽ kiểu cover trong hộp boxW×boxH (chưa cắt): toạ độ hộp → chuẩn hoá của
 * ảnh đầy đủ. Nhờ vậy tối góc/hạt trên màn hình bám đúng ảnh xuất chứ không theo
 * phần ảnh đang bị hộp cắt mất khi tỉ lệ hộp khác ảnh.
 */
export function coverOutputMap(natW: number, natH: number, boxW: number, boxH: number): Affine {
  const k = Math.max(boxW / natW, boxH / natH);
  const ox = (boxW - natW * k) / 2;
  const oy = (boxH - natH * k) / 2;
  const sx = 1 / (natW * k);
  const sy = 1 / (natH * k);
  return { a: sx, b: 0, c: -ox * sx, d: 0, e: sy, f: -oy * sy };
}

/** Ma trận khi ảnh đầu ra chiếm đúng toạ độ cục bộ của shader (đường xuất ảnh). */
export function outputNormalizedMap(width: number, height: number): Affine {
  return { a: 1 / width, b: 0, c: 0, d: 0, e: 1 / height, f: 0 };
}

/**
 * Uniform cho GRADE_SKSL. Thiếu `frame` thì trả bộ trung tính (shader không áp
 * gì): mọi chỗ hiển thị/xuất thật đều phải truyền frame để tối góc/hạt bám khung.
 */
export function vignetteGrainUniforms(
  a: Adjustments | null | undefined,
  frame: VignetteGrainFrame | null | undefined,
): VignetteGrainUniforms {
  if (!a || !frame || (a.vignetteAmount === 0 && a.grainAmount === 0)) {
    return NEUTRAL_VIGNETTE_GRAIN_UNIFORMS;
  }
  if (!(frame.width > 0) || !(frame.height > 0)) return NEUTRAL_VIGNETTE_GRAIN_UNIFORMS;
  const short = Math.min(frame.width, frame.height);
  const [s1, s2, s3] = seedParts(frame.seed);
  return {
    vgVignette: [a.vignetteAmount, a.vignetteMidpoint, a.vignetteRoundness, a.vignetteFeather],
    vgGrain: [a.grainAmount, a.grainSize, a.grainRoughness, 0],
    vgSeed: [s1, s2, s3],
    vgAspect: [frame.width / short, frame.height / short],
    vgMapX: [frame.map.a, frame.map.b, frame.map.c],
    vgMapY: [frame.map.d, frame.map.e, frame.map.f],
  };
}

/**
 * Uniform + hàm `half3 vignetteGrainColor(half3 c, float2 xy)` ghép sau `amount`
 * trong GRADE_SKSL. Dùng float (không phải half) cho phép băm: half 16-bit không
 * giữ chính xác số nguyên tới 2^24 mà hàm băm dựa vào để khớp Go/JS từng bit.
 */
export const VIGNETTE_GRAIN_SKSL = `
uniform float4 vgVignette; // amount, midpoint, roundness, feather
uniform float4 vgGrain;    // amount, size, roughness, 0
uniform float3 vgSeed;
uniform float2 vgAspect;
uniform float3 vgMapX;
uniform float3 vgMapY;

float vgMod(float x, float y) {
    return x - y * floor(x / y);
}

float vgHash(float ix, float iy, float salt) {
    float x = vgMod(ix, ${HASH_MOD_X}.0);
    float y = vgMod(iy, ${HASH_MOD_Y}.0);
    float v = vgMod(x * ${HASH_KEY_ONE}.0 + y * ${HASH_KEY_TWO}.0 + vgSeed.x + salt * ${HASH_SALT_K}.0, ${HASH_MOD_P}.0);
    v = vgMod(v * 97.0 + vgSeed.y, ${HASH_MOD_P}.0);
    v = vgMod(v * 67.0 + 13.0 + vgSeed.z, ${HASH_MOD_P}.0);
    return v / ${HASH_MOD_P}.0;
}

float vgValueNoise(float cx, float cy, float salt) {
    float ix = floor(cx);
    float iy = floor(cy);
    float fx = cx - ix;
    float fy = cy - iy;
    float sx = fx * fx * (3.0 - 2.0 * fx);
    float sy = fy * fy * (3.0 - 2.0 * fy);
    float n00 = vgHash(ix, iy, salt);
    float n10 = vgHash(ix + 1.0, iy, salt);
    float n01 = vgHash(ix, iy + 1.0, salt);
    float n11 = vgHash(ix + 1.0, iy + 1.0, salt);
    float a = n00 + (n10 - n00) * sx;
    float b = n01 + (n11 - n01) * sx;
    return (a + (b - a) * sy) * 2.0 - 1.0;
}

half3 vignetteGrainColor(half3 c, float2 xy) {
    if (vgVignette.x == 0.0 && vgGrain.x == 0.0) {
        return c;
    }
    float u = vgMapX.x * xy.x + vgMapX.y * xy.y + vgMapX.z;
    float v = vgMapY.x * xy.x + vgMapY.y * xy.y + vgMapY.z;
    float3 col = float3(c);
    if (vgVignette.x != 0.0) {
        float ux = (u - 0.5) * 2.0;
        float vy = (v - 0.5) * 2.0;
        float dRect = sqrt(ux * ux + vy * vy);
        float maxAspect = max(vgAspect.x, vgAspect.y);
        float cxp = ux * vgAspect.x / maxAspect;
        float cyp = vy * vgAspect.y / maxAspect;
        float dCircle = sqrt(cxp * cxp + cyp * cyp);
        float w = 0.5 * (vgVignette.z + 1.0);
        float d = dRect * (1.0 - w) + dCircle * w;
        float mid = ${VIGNETTE_MIDPOINT_BASE} + ${VIGNETTE_MIDPOINT_SPAN} * vgVignette.y;
        float fw = ${VIGNETTE_FEATHER_BASE} + ${VIGNETTE_FEATHER_SPAN} * vgVignette.w;
        float t = clamp((d - (mid - 0.5 * fw)) / fw, 0.0, 1.0);
        float s = t * t * (3.0 - 2.0 * t);
        col *= 1.0 - vgVignette.x * s;
    }
    if (vgGrain.x != 0.0) {
        float freq = ${GRAIN_BASE_FREQ} * exp2(vgGrain.y);
        float gx = (u - 0.5) * vgAspect.x * freq;
        float gy = (v - 0.5) * vgAspect.y * freq;
        float rw = 0.5 * (vgGrain.z + 1.0);
        float n1 = vgValueNoise(gx, gy, 1.0);
        float n2 = vgValueNoise(gx * 2.0 + 17.0, gy * 2.0 + 31.0, 2.0);
        float n = (n1 + rw * n2) / (1.0 + rw);
        col *= 1.0 + ${GRAIN_STRENGTH} * vgGrain.x * n;
    }
    return half3(clamp(col, 0.0, 1.0));
}
`;
