/**
 * Chỉnh màu cơ bản: phơi sáng, tương phản, cân bằng trắng, bão hoà, vùng sáng/tối.
 *
 * Công thức và lý do: docs/adjustments.md. Bản phía server:
 * backend/internal/imaging/adjust/. Hai bên phải cho cùng kết quả, nếu không ảnh
 * trên máy và file xuất ra sẽ khác màu — preview/adjust-test.ts ép buộc điều đó
 * cho cả bản CPU lẫn bản SkSL dưới đây.
 *
 * File này cố ý KHÔNG import Skia để chạy được trong Node và trên web.
 */

/** Các giá trị nằm trong `Edit.overrides`. */
export interface Adjustments {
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
}

export type AdjustKey = Exclude<keyof Adjustments, 'amount'>;

export interface AdjustKeyInfo {
  key: AdjustKey;
  label: string;
  min: number;
  max: number;
  step: number;
}

export const NEUTRAL: Readonly<Adjustments> = Object.freeze({
  amount: 1,
  exposure: 0,
  contrast: 0,
  temperature: 0,
  tint: 0,
  saturation: 0,
  highlights: 0,
  shadows: 0,
});

/** Theo thứ tự nên hiển thị. `amount` không có ở đây: nó thuộc về preset. */
export const ADJUST_KEYS: readonly AdjustKeyInfo[] = [
  { key: 'exposure', label: 'Phơi sáng', min: -3, max: 3, step: 0.05 },
  { key: 'contrast', label: 'Tương phản', min: -1, max: 1, step: 0.01 },
  { key: 'highlights', label: 'Vùng sáng', min: -1, max: 1, step: 0.01 },
  { key: 'shadows', label: 'Vùng tối', min: -1, max: 1, step: 0.01 },
  { key: 'temperature', label: 'Nhiệt độ màu', min: -1, max: 1, step: 0.01 },
  { key: 'tint', label: 'Sắc xanh–hồng', min: -1, max: 1, step: 0.01 },
  { key: 'saturation', label: 'Bão hoà', min: -1, max: 1, step: 0.01 },
];

// PHẢI khớp với các hằng cùng tên trong backend/internal/imaging/adjust/adjust.go.
const TEMP_STOPS = 0.5;
const TINT_STOPS = 0.35;
const TONE_STRENGTH = 0.75;
const CONTRAST_STRENGTH = 0.9;
const LUMA_R = 0.2126;
const LUMA_G = 0.7152;
const LUMA_B = 0.0722;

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
  return out;
}

/** Không xét `amount`: cường độ LUT không khiến ảnh thành "đã chỉnh màu". */
export function isNeutral(a: Adjustments): boolean {
  return ADJUST_KEYS.every(({ key }) => a[key] === 0);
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
 * Với API mệnh lệnh nhận mảng số phẳng, thứ tự là `[...adjGain, ...adjTone]` theo
 * đúng thứ tự khai báo trong SkSL.
 */
export type AdjustUniforms = {
  adjGain: RGB;
  adjTone: [contrast: number, saturation: number, highlights: number, shadows: number];
};

export function toUniforms(a: Adjustments): AdjustUniforms {
  return { adjGain: gain(a), adjTone: [a.contrast, a.saturation, a.highlights, a.shadows] };
}

/**
 * Khai báo uniform và hàm `float3 adjustColor(float3 c)` để ghép vào shader khác.
 *
 * Đầu vào và đầu ra là màu sRGB KHÔNG nhân alpha, trong [0,1]. Gọi trước khi tra LUT.
 *
 * Dùng `float` chứ không phải `half`: phần tuyến tính ở vùng tối cần độ chính xác
 * mà half 16-bit không có, và biểu hiện là banding trong bóng đổ.
 */
export const ADJUST_SKSL = `
uniform float3 adjGain;
uniform float4 adjTone; // contrast, saturation, highlights, shadows

const float3 ADJ_LUMA = float3(${LUMA_R}, ${LUMA_G}, ${LUMA_B});

float adjDecode(float v) {
    return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4);
}

float adjEncode(float v) {
    return v <= 0.0031308 ? v * 12.92 : 1.055 * pow(v, 1.0 / 2.4) - 0.055;
}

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
    return clamp(c, 0.0, 1.0);
}
`;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));
const decode = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
const encode = (v: number) => (v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055);
const luma = (r: number, g: number, b: number) => LUMA_R * r + LUMA_G * g + LUMA_B * b;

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
  return [sat(r), sat(g), sat(b)];
}
