import { t } from '../i18n';
/**
 * Chỉnh màu cơ bản: phơi sáng, tương phản, cân bằng trắng, bão hoà, vùng sáng/tối
 * và bộ pha màu HSL theo 8 dải.
 *
 * Công thức và lý do: docs/adjustments.md. Bản phía server:
 * backend/internal/imaging/adjust/. Hai bên phải cho cùng kết quả, nếu không ảnh
 * trên máy và file xuất ra sẽ khác màu — preview/adjust-test.ts ép buộc điều đó
 * cho cả bản CPU lẫn bản SkSL dưới đây.
 *
 * File này cố ý KHÔNG import Skia để chạy được trong Node và trên web.
 */

import {
  TONE_CURVE_FUNCS_SKSL,
  TONE_CURVE_KEYS,
  TONE_CURVE_UNIFORMS_SKSL,
  buildCurveSpec,
  evalCurveSpec,
  flatToneCurveUniforms,
  isIdentityCurve,
  sameCurve,
  sanitizeCurve,
  toneCurveUniforms,
  type CurvePoint,
  type ToneCurveKey,
  type ToneCurveUniforms,
} from './toneCurve';
import {
  VIGNETTE_GRAIN_KEYS,
  ZERO_VIGNETTE_GRAIN,
  vignetteGrainKeyInactive,
} from './vignetteGrain';
import type { VignetteGrainAdjustments } from './vignetteGrain';

export type HslBand = 'Red' | 'Orange' | 'Yellow' | 'Green' | 'Aqua' | 'Blue' | 'Purple' | 'Magenta';
export type HslChannel = 'hue' | 'sat' | 'lum';
export type HslKey = `hsl${HslBand}${'Hue' | 'Sat' | 'Lum'}`;

/** Các giá trị nằm trong `Edit.overrides`. */
export interface Adjustments extends VignetteGrainAdjustments {
  /** Cường độ LUT, 0..1. Không tham gia vào công thức chỉnh màu. */
  amount: number;
  /** EV, -3..3. */
  exposure: number;
  contrast: number;
  temperature: number;
  tint: number;
  saturation: number;
  highlights: number;
  shadows: number;

  // Bộ pha màu HSL: 8 dải, mỗi dải ba thanh tông màu / độ đậm / độ sáng.
  hslRedHue: number;
  hslRedSat: number;
  hslRedLum: number;
  hslOrangeHue: number;
  hslOrangeSat: number;
  hslOrangeLum: number;
  hslYellowHue: number;
  hslYellowSat: number;
  hslYellowLum: number;
  hslGreenHue: number;
  hslGreenSat: number;
  hslGreenLum: number;
  hslAquaHue: number;
  hslAquaSat: number;
  hslAquaLum: number;
  hslBlueHue: number;
  hslBlueSat: number;
  hslBlueLum: number;
  hslPurpleHue: number;
  hslPurpleSat: number;
  hslPurpleLum: number;
  hslMagentaHue: number;
  hslMagentaSat: number;
  hslMagentaLum: number;

  // Đường cong tông màu: tổng rồi R, G, B. Mảng rỗng là đường thẳng y = x.
  toneCurve: CurvePoint[];
  toneCurveRed: CurvePoint[];
  toneCurveGreen: CurvePoint[];
  toneCurveBlue: CurvePoint[];
}

export type { ToneCurveKey };
export type AdjustKey = Exclude<keyof Adjustments, 'amount' | ToneCurveKey>;

export interface AdjustKeyInfo {
  key: AdjustKey;
  label: string;
  min: number;
  max: number;
  step: number;
}

export const HSL_CHANNELS: readonly { channel: HslChannel; label: string }[] = [
  { channel: 'hue', get label() { return t('hue'); } },
  { channel: 'sat', get label() { return t('saturation'); } },
  { channel: 'lum', get label() { return t('luminance'); } },
];

export interface HslBandInfo {
  id: HslBand;
  /** Tên hiển thị tiếng Việt. */
  name: string;
  /** Màu của chấm chọn dải. */
  colour: string;
  /** Tâm dải theo góc màu, độ. PHẢI khớp hslBands trong adjust.go. */
  centre: number;
  keys: { hue: HslKey; sat: HslKey; lum: HslKey };
}

/** Theo góc màu tăng dần; dải cuối nối vòng về dải đầu qua 360°. */
export const HSL_BANDS: readonly HslBandInfo[] = [
  { id: 'Red', get name() { return t('red'); }, colour: '#e5484d', centre: 0, keys: { hue: 'hslRedHue', sat: 'hslRedSat', lum: 'hslRedLum' } },
  { id: 'Orange', get name() { return t('orange_color'); }, colour: '#f08c2e', centre: 30, keys: { hue: 'hslOrangeHue', sat: 'hslOrangeSat', lum: 'hslOrangeLum' } },
  { id: 'Yellow', get name() { return t('yellow'); }, colour: '#e5c43b', centre: 60, keys: { hue: 'hslYellowHue', sat: 'hslYellowSat', lum: 'hslYellowLum' } },
  { id: 'Green', get name() { return t('green'); }, colour: '#46a758', centre: 120, keys: { hue: 'hslGreenHue', sat: 'hslGreenSat', lum: 'hslGreenLum' } },
  { id: 'Aqua', get name() { return t('aqua'); }, colour: '#3bb7b0', centre: 180, keys: { hue: 'hslAquaHue', sat: 'hslAquaSat', lum: 'hslAquaLum' } },
  { id: 'Blue', get name() { return t('blue'); }, colour: '#3b82f6', centre: 240, keys: { hue: 'hslBlueHue', sat: 'hslBlueSat', lum: 'hslBlueLum' } },
  { id: 'Purple', get name() { return t('purple'); }, colour: '#8b5cf6', centre: 280, keys: { hue: 'hslPurpleHue', sat: 'hslPurpleSat', lum: 'hslPurpleLum' } },
  { id: 'Magenta', get name() { return t('magenta'); }, colour: '#d6409f', centre: 320, keys: { hue: 'hslMagentaHue', sat: 'hslMagentaSat', lum: 'hslMagentaLum' } },
];

const ZERO_HSL = Object.fromEntries(
  HSL_BANDS.flatMap(b => [b.keys.hue, b.keys.sat, b.keys.lum].map(k => [k, 0])),
) as Record<HslKey, number>;

const EMPTY_CURVE = Object.freeze([]) as unknown as CurvePoint[];

export const NEUTRAL: Readonly<Adjustments> = Object.freeze({
  amount: 1,
  exposure: 0,
  contrast: 0,
  temperature: 0,
  tint: 0,
  saturation: 0,
  highlights: 0,
  shadows: 0,
  ...ZERO_HSL,
  ...ZERO_VIGNETTE_GRAIN,
  toneCurve: EMPTY_CURVE,
  toneCurveRed: EMPTY_CURVE,
  toneCurveGreen: EMPTY_CURVE,
  toneCurveBlue: EMPTY_CURVE,
});

/** Bảy thanh trượt chính, theo thứ tự nên hiển thị trên bảng chỉnh. */
export const BASIC_ADJUST_KEYS: readonly AdjustKeyInfo[] = [
  { key: 'exposure', get label() { return t('exposure'); }, min: -3, max: 3, step: 0.05 },
  { key: 'contrast', get label() { return t('contrast'); }, min: -1, max: 1, step: 0.01 },
  { key: 'highlights', get label() { return t('highlights'); }, min: -1, max: 1, step: 0.01 },
  { key: 'shadows', get label() { return t('shadows'); }, min: -1, max: 1, step: 0.01 },
  { key: 'temperature', get label() { return t('temperature'); }, min: -1, max: 1, step: 0.01 },
  { key: 'tint', get label() { return t('tint'); }, min: -1, max: 1, step: 0.01 },
  { key: 'saturation', get label() { return t('saturation_2'); }, min: -1, max: 1, step: 0.01 },
];

/** 24 thanh của bộ HSL; giao diện gom chúng vào mục HSL thay vì liệt kê phẳng. */
export const HSL_ADJUST_KEYS: readonly AdjustKeyInfo[] = HSL_BANDS.flatMap(b =>
  HSL_CHANNELS.map(c => ({
    key: b.keys[c.channel],
    get label() { return `${b.name} · ${c.label}`; },
    min: -1,
    max: 1,
    step: 0.01,
  })),
);

/** Mọi khoá chỉnh màu (trừ `amount`): dùng để đọc, kẹp và so sánh look. */
export const ADJUST_KEYS: readonly AdjustKeyInfo[] = [
  ...BASIC_ADJUST_KEYS,
  ...HSL_ADJUST_KEYS,
  ...VIGNETTE_GRAIN_KEYS,
];

// PHẢI khớp với các hằng cùng tên trong backend/internal/imaging/adjust/adjust.go.
const TEMP_STOPS = 0.5;
const TINT_STOPS = 0.35;
const TONE_STRENGTH = 0.75;
const CONTRAST_STRENGTH = 0.9;
const LUMA_R = 0.2126;
const LUMA_G = 0.7152;
const LUMA_B = 0.0722;
const HSL_HUE_RANGE = 30;
const HSL_GREY_FLOOR = 0.05;
const HSL_GREY_FULL = 0.15;

/**
 * Đọc `Edit.overrides`, vốn là JSON tự do và có thể do bản app khác ghi: thiếu hoặc
 * hỏng thì lấy mặc định, ngoài khoảng thì kẹp. Quy tắc phải giống FromOverrides
 * phía Go — cùng một bản ghi mà hai bên đọc khác nhau là ra hai màu.
 */
export function sanitize(input: unknown): Adjustments {
  const src: Record<string, unknown> =
    typeof input === 'object' && input !== null ? (input as Record<string, unknown>) : {};
  const get = (key: string, min: number, max: number, def: number): number => {
    const v = src[key];
    if (typeof v !== 'number' || !Number.isFinite(v)) return def;
    return Math.min(max, Math.max(min, v));
  };
  const out: Adjustments = { ...NEUTRAL, amount: get('amount', 0, 1, 1) };
  for (const { key, min, max } of ADJUST_KEYS) out[key] = get(key, min, max, 0);
  for (const key of TONE_CURVE_KEYS) out[key] = sanitizeCurve(src[key]);
  return out;
}

/** Không xét `amount`: cường độ LUT không khiến ảnh thành "đã chỉnh màu". */
export function isNeutral(a: Adjustments): boolean {
  return (
    ADJUST_KEYS.every(({ key }) => a[key] === 0 || vignetteGrainKeyInactive(a, key)) &&
    TONE_CURVE_KEYS.every(key => isIdentityCurve(a[key]))
  );
}

/** So sánh phần chỉnh màu kể cả đường cong (mảng nên shallowEqual không đủ).
 *  Không xét `amount`; bên gọi tự xét theo luật của nó. */
export function sameAdjustments(a: Adjustments, b: Adjustments): boolean {
  return (
    ADJUST_KEYS.every(({ key }) => a[key] === b[key]) &&
    TONE_CURVE_KEYS.every(key => sameCurve(a[key], b[key]))
  );
}

type RGB = [number, number, number];

/** Hệ số nhân từng kênh trong không gian tuyến tính: phơi sáng gộp cân bằng trắng. */
function gain(a: Adjustments): RGB {
  // Trả đúng 1 khi không chỉnh: phép chia bên dưới có thể lệch một ulp.
  if (a.exposure === 0 && a.temperature === 0 && a.tint === 0) return [1, 1, 1];
  const r = 2 ** (TEMP_STOPS * a.temperature);
  const g = 2 ** (-TINT_STOPS * a.tint);
  const b = 2 ** (-TEMP_STOPS * a.temperature);
  const k = 2 ** a.exposure / (LUMA_R * r + LUMA_G * g + LUMA_B * b);
  return [r * k, g * k, b * k];
}

/**
 * Uniform cho ADJUST_SKSL, dùng thẳng được với `<Shader uniforms={...}>`.
 *
 * Với API mệnh lệnh nhận mảng số phẳng, dùng `flatAdjustUniforms` để khỏi lệch
 * thứ tự khai báo trong SkSL.
 */
export type AdjustUniforms = {
  adjGain: RGB;
  adjTone: [contrast: number, saturation: number, highlights: number, shadows: number];
  hslRed: RGB;
  hslOrange: RGB;
  hslYellow: RGB;
  hslGreen: RGB;
  hslAqua: RGB;
  hslBlue: RGB;
  hslPurple: RGB;
  hslMagenta: RGB;
} & ToneCurveUniforms;

export function toUniforms(a: Adjustments): AdjustUniforms {
  return {
    adjGain: gain(a),
    adjTone: [a.contrast, a.saturation, a.highlights, a.shadows],
    hslRed: [a.hslRedHue, a.hslRedSat, a.hslRedLum],
    hslOrange: [a.hslOrangeHue, a.hslOrangeSat, a.hslOrangeLum],
    hslYellow: [a.hslYellowHue, a.hslYellowSat, a.hslYellowLum],
    hslGreen: [a.hslGreenHue, a.hslGreenSat, a.hslGreenLum],
    hslAqua: [a.hslAquaHue, a.hslAquaSat, a.hslAquaLum],
    hslBlue: [a.hslBlueHue, a.hslBlueSat, a.hslBlueLum],
    hslPurple: [a.hslPurpleHue, a.hslPurpleSat, a.hslPurpleLum],
    hslMagenta: [a.hslMagentaHue, a.hslMagentaSat, a.hslMagentaLum],
    ...toneCurveUniforms({
      master: a.toneCurve,
      red: a.toneCurveRed,
      green: a.toneCurveGreen,
      blue: a.toneCurveBlue,
    }),
  };
}

/**
 * Mảng số phẳng theo ĐÚNG thứ tự khai báo uniform trong ADJUST_SKSL. API mệnh
 * lệnh của Skia không kiểm tra thứ tự giúp.
 */
export function flatAdjustUniforms(u: AdjustUniforms): number[] {
  return [
    ...u.adjGain,
    ...u.adjTone,
    ...u.hslRed,
    ...u.hslOrange,
    ...u.hslYellow,
    ...u.hslGreen,
    ...u.hslAqua,
    ...u.hslBlue,
    ...u.hslPurple,
    ...u.hslMagenta,
    ...flatToneCurveUniforms(u),
  ];
}

/**
 * Khai báo uniform và hàm `float3 adjustColor(float3 c)` để ghép vào shader khác.
 *
 * Đầu vào và đầu ra là màu sRGB KHÔNG nhân alpha, trong [0,1]. Gọi trước khi tra LUT.
 *
 * Dùng `float` chứ không phải `half`: phần tuyến tính ở vùng tối cần độ chính xác
 * mà half 16-bit không có, và biểu hiện là banding trong bóng đổ.
 *
 * Bộ HSL cố ý không dùng mảng: tám dải là tám uniform float3 riêng và chuỗi `if`
 * cố định, để không phụ thuộc cách Skia hạ mảng index động xuống GPU và để thứ
 * tự uniform khớp thẳng với flatAdjustUniforms.
 */
export const ADJUST_SKSL = `
uniform float3 adjGain;
uniform float4 adjTone; // contrast, saturation, highlights, shadows
uniform float3 hslRed;     // hue, sat, lum
uniform float3 hslOrange;
uniform float3 hslYellow;
uniform float3 hslGreen;
uniform float3 hslAqua;
uniform float3 hslBlue;
uniform float3 hslPurple;
uniform float3 hslMagenta;
${TONE_CURVE_UNIFORMS_SKSL}

const float3 ADJ_LUMA = float3(${LUMA_R}, ${LUMA_G}, ${LUMA_B});
const float ADJ_HSL_HUE_RANGE = ${HSL_HUE_RANGE};
const float ADJ_HSL_GREY_FLOOR = ${HSL_GREY_FLOOR};
const float ADJ_HSL_GREY_FULL = ${HSL_GREY_FULL};

float adjDecode(float v) {
    return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4);
}

float adjEncode(float v) {
    return v <= 0.0031308 ? v * 12.92 : 1.055 * pow(v, 1.0 / 2.4) - 0.055;
}

float3 adjRgbToHsl(float3 c) {
    float mx = max(c.r, max(c.g, c.b));
    float mn = min(c.r, min(c.g, c.b));
    float l = (mx + mn) / 2.0;
    float d = mx - mn;
    if (d == 0.0) {
        return float3(0.0, 0.0, l);
    }
    float denom = 1.0 - abs(2.0 * l - 1.0);
    float s = denom != 0.0 ? d / denom : 0.0;
    float hh;
    if (mx == c.r) {
        hh = (c.g - c.b) / d;
        if (hh < 0.0) {
            hh += 6.0;
        }
    } else if (mx == c.g) {
        hh = (c.b - c.r) / d + 2.0;
    } else {
        hh = (c.r - c.g) / d + 4.0;
    }
    float h = hh * 60.0;
    if (h >= 360.0) {
        h -= 360.0;
    }
    return float3(h, s, l);
}

float adjHue2Rgb(float p, float q, float t) {
    t -= floor(t);
    if (t < 1.0 / 6.0) {
        return p + (q - p) * 6.0 * t;
    }
    if (t < 0.5) {
        return q;
    }
    if (t < 2.0 / 3.0) {
        return p + (q - p) * (2.0 / 3.0 - t) * 6.0;
    }
    return p;
}

float3 adjHslToRgb(float h, float s, float l) {
    if (s == 0.0) {
        return float3(l);
    }
    float q = l >= 0.5 ? l + s - l * s : l * (1.0 + s);
    float p = 2.0 * l - q;
    float hk = h / 360.0;
    return float3(
        adjHue2Rgb(p, q, hk + 1.0 / 3.0),
        adjHue2Rgb(p, q, hk),
        adjHue2Rgb(p, q, hk - 1.0 / 3.0));
}

// Trọng số hai dải kề cộng lại bằng 1: nội suy tuyến tính giữa tâm chúng.
float3 adjHslShift(float h) {
    if (h < 30.0) return mix(hslRed, hslOrange, h / 30.0);
    if (h < 60.0) return mix(hslOrange, hslYellow, (h - 30.0) / 30.0);
    if (h < 120.0) return mix(hslYellow, hslGreen, (h - 60.0) / 60.0);
    if (h < 180.0) return mix(hslGreen, hslAqua, (h - 120.0) / 60.0);
    if (h < 240.0) return mix(hslAqua, hslBlue, (h - 180.0) / 60.0);
    if (h < 280.0) return mix(hslBlue, hslPurple, (h - 240.0) / 40.0);
    if (h < 320.0) return mix(hslPurple, hslMagenta, (h - 280.0) / 40.0);
    return mix(hslMagenta, hslRed, (h - 320.0) / 40.0);
}

float3 adjApplyHsl(float3 c) {
    float3 hsl = adjRgbToHsl(c);
    float h = hsl.x;
    float s = hsl.y;
    float l = hsl.z;
    float gate = clamp((s - ADJ_HSL_GREY_FLOOR) / (ADJ_HSL_GREY_FULL - ADJ_HSL_GREY_FLOOR), 0.0, 1.0);
    if (gate == 0.0) {
        return c;
    }
    float3 sh = adjHslShift(h) * gate;
    if (sh.x == 0.0 && sh.y == 0.0 && sh.z == 0.0) {
        return c;
    }
    h = h + ADJ_HSL_HUE_RANGE * sh.x;
    h = h - 360.0 * floor(h / 360.0);
    s = clamp(s * (1.0 + sh.y), 0.0, 1.0);
    if (sh.z >= 0.0) {
        l = l + (1.0 - l) * sh.z;
    } else {
        l = l * (1.0 + sh.z);
    }
    return clamp(adjHslToRgb(h, s, l), 0.0, 1.0);
}
${TONE_CURVE_FUNCS_SKSL}

float3 adjustColor(float3 c) {
    c = clamp(c, 0.0, 1.0);

    // Bỏ qua vòng giải mã/mã hoá khi không cần: vòng đó không khứ hồi tuyệt đối.
    if (adjGain.r != 1.0 || adjGain.g != 1.0 || adjGain.b != 1.0) {
        c = float3(adjEncode(adjDecode(c.r) * adjGain.r),
                   adjEncode(adjDecode(c.g) * adjGain.g),
                   adjEncode(adjDecode(c.b) * adjGain.b));
    }

    float y = clamp(dot(c, ADJ_LUMA), 0.0, 1.0);
    c *= 1.0 + ${TONE_STRENGTH} * (adjTone.w * (1.0 - y) * (1.0 - y) + adjTone.z * y * (1.0 - y));

    float3 t = clamp(c, 0.0, 1.0);
    c += adjTone.x * ${CONTRAST_STRENGTH} * t * (1.0 - t) * (2.0 * t - 1.0);

    c += (c - dot(c, ADJ_LUMA)) * adjTone.y;
    c = clamp(c, 0.0, 1.0);

    // Bỏ qua khi không có thanh HSL nào: bộ chuyển đổi màu không khứ hồi tuyệt đối.
    float3 hslSum = abs(hslRed) + abs(hslOrange) + abs(hslYellow) + abs(hslGreen)
                  + abs(hslAqua) + abs(hslBlue) + abs(hslPurple) + abs(hslMagenta);
    if (hslSum.r + hslSum.g + hslSum.b > 0.0) {
        c = adjApplyHsl(c);
    }
    // Đường cong tông màu đứng sau HSL và trước LUT — xem docs/adjustments.md.
    if (tcMeta.x >= 2.0) {
        c = float3(tcEvalM(c.r), tcEvalM(c.g), tcEvalM(c.b));
    }
    if (tcMeta.y >= 2.0) { c.r = tcEvalR(c.r); }
    if (tcMeta.z >= 2.0) { c.g = tcEvalG(c.g); }
    if (tcMeta.w >= 2.0) { c.b = tcEvalB(c.b); }
    return clamp(c, 0.0, 1.0);
}
`;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));
const decode = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const encode = (v: number) => (v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055);
const luma = (r: number, g: number, b: number) => LUMA_R * r + LUMA_G * g + LUMA_B * b;

type HSL = [number, number, number];

/** sRGB đã mã hoá [0,1] → (hue độ [0,360), saturation, lightness). Giống rgbToHSL phía Go. */
function rgbToHsl(r: number, g: number, b: number): HSL {
  const mx = Math.max(r, Math.max(g, b));
  const mn = Math.min(r, Math.min(g, b));
  const l = (mx + mn) / 2;
  const d = mx - mn;
  if (d === 0) return [0, 0, l];
  const denom = 1 - Math.abs(2 * l - 1);
  const s = denom !== 0 ? d / denom : 0;
  let hh: number;
  if (mx === r) {
    hh = (g - b) / d;
    if (hh < 0) hh += 6;
  } else if (mx === g) {
    hh = (b - r) / d + 2;
  } else {
    hh = (r - g) / d + 4;
  }
  let h = hh * 60;
  if (h >= 360) h -= 360;
  return [h, s, l];
}

function hue2rgb(p: number, q: number, t: number): number {
  t -= Math.floor(t);
  if (t < 1 / 6) return p + (q - p) * 6 * t;
  if (t < 0.5) return q;
  if (t < 2 / 3) return p + (q - p) * (2 / 3 - t) * 6;
  return p;
}

function hslToRgb(h: number, s: number, l: number): RGB {
  if (s === 0) return [clamp01(l), clamp01(l), clamp01(l)];
  const q = l >= 0.5 ? l + s - l * s : l * (1 + s);
  const p = 2 * l - q;
  const hk = h / 360;
  return [
    clamp01(hue2rgb(p, q, hk + 1 / 3)),
    clamp01(hue2rgb(p, q, hk)),
    clamp01(hue2rgb(p, q, hk - 1 / 3)),
  ];
}

/**
 * Trọng số tam giác giữa hai tâm dải kề nhau: dải bên trái có trọng số 1-t, dải
 * bên phải t, cộng lại bằng 1. Tại đúng tâm một dải thì mọi dải khác có trọng số 0.
 */
function hslShift(h: number, a: Adjustments): HSL {
  let idx = HSL_BANDS.length - 1;
  for (let i = 0; i < HSL_BANDS.length - 1; i++) {
    if (h < HSL_BANDS[i + 1]!.centre) {
      idx = i;
      break;
    }
  }
  const cur = HSL_BANDS[idx]!;
  const next = HSL_BANDS[(idx + 1) % HSL_BANDS.length]!;
  const hi = idx + 1 < HSL_BANDS.length ? next.centre : 360;
  const t = (h - cur.centre) / (hi - cur.centre);
  const A: HSL = [a[cur.keys.hue], a[cur.keys.sat], a[cur.keys.lum]];
  const B: HSL = [a[next.keys.hue], a[next.keys.sat], a[next.keys.lum]];
  return [A[0] + (B[0] - A[0]) * t, A[1] + (B[1] - A[1]) * t, A[2] + (B[2] - A[2]) * t];
}

/** Bước pha màu HSL trên sRGB đã mã hoá; giống applyHSL phía Go từng phép tính. */
function applyHsl(a: Adjustments, r: number, g: number, b: number): RGB {
  const [h0, s0, l0] = rgbToHsl(r, g, b);
  const gate = clamp01((s0 - HSL_GREY_FLOOR) / (HSL_GREY_FULL - HSL_GREY_FLOOR));
  if (gate === 0) return [r, g, b];
  const raw = hslShift(h0, a);
  const sh: HSL = [raw[0] * gate, raw[1] * gate, raw[2] * gate];
  if (sh[0] === 0 && sh[1] === 0 && sh[2] === 0) return [r, g, b];
  let h = h0 + HSL_HUE_RANGE * sh[0];
  h -= 360 * Math.floor(h / 360);
  const s = clamp01(s0 * (1 + sh[1]));
  let l = l0;
  if (sh[2] >= 0) l += (1 - l) * sh[2];
  else l *= 1 + sh[2];
  return hslToRgb(h, s, l);
}

/**
 * Bản CPU tham chiếu, từng bước tương ứng với ADJUST_SKSL. Dùng cho test và cho các
 * phép tính lẻ; đừng chạy trên cả tấm ảnh.
 */
export function applyToRgb(a: Adjustments, rgb: readonly [number, number, number]): RGB {
  let [r, g, b] = rgb;
  const k = gain(a);
  if (k[0] !== 1 || k[1] !== 1 || k[2] !== 1) {
    r = encode(decode(r) * k[0]);
    g = encode(decode(g) * k[1]);
    b = encode(decode(b) * k[2]);
  }

  const y = clamp01(luma(r, g, b));
  const ratio = 1 + TONE_STRENGTH * (a.shadows * (1 - y) * (1 - y) + a.highlights * y * (1 - y));

  const contrast = (v: number) => {
    const t = clamp01(v);
    return v + a.contrast * CONTRAST_STRENGTH * t * (1 - t) * (2 * t - 1);
  };
  r = contrast(r * ratio);
  g = contrast(g * ratio);
  b = contrast(b * ratio);

  const y2 = luma(r, g, b);
  const sat = (v: number) => clamp01(v + (v - y2) * a.saturation);
  let out: RGB = [sat(r), sat(g), sat(b)];
  if (HSL_ADJUST_KEYS.some(({ key }) => a[key] !== 0)) {
    out = applyHsl(a, out[0], out[1], out[2]);
  }
  return applyToneCurves(a, out);
}

/** Bước 7: master trước, rồi từng kênh R, G, B; bỏ qua đường thẳng y = x. */
function applyToneCurves(a: Adjustments, rgb: RGB): RGB {
  let [r, g, b] = rgb;
  const master = buildCurveSpec(a.toneCurve);
  if (master) {
    r = evalCurveSpec(master, r);
    g = evalCurveSpec(master, g);
    b = evalCurveSpec(master, b);
  }
  const red = buildCurveSpec(a.toneCurveRed);
  if (red) r = evalCurveSpec(red, r);
  const green = buildCurveSpec(a.toneCurveGreen);
  if (green) g = evalCurveSpec(green, g);
  const blue = buildCurveSpec(a.toneCurveBlue);
  if (blue) b = evalCurveSpec(blue, b);
  return [clamp01(r), clamp01(g), clamp01(b)];
}
