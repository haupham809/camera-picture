import {
  ADJUST_SKSL,
  flatAdjustUniforms,
  NEUTRAL,
  toUniforms,
  type Adjustments,
  type AdjustUniforms,
} from './adjust';
import {
  flatVignetteGrainUniforms,
  NEUTRAL_VIGNETTE_GRAIN_UNIFORMS,
  VIGNETTE_GRAIN_SKSL,
  type VignetteGrainUniforms,
} from './vignetteGrain';

/**
 * Mã nguồn shader chỉnh màu + LUT, và cách dựng uniform cho nó.
 *
 * Tách khỏi haldLut.ts để KHÔNG kéo theo Skia: preview/adjust-test.ts biên dịch và
 * chạy đúng chuỗi này bằng CanvasKit trong Node.
 */

/** PHẢI khớp với HaldSize/HaldTiles/HaldDim trong backend/internal/imaging/lut/hald.go. */
export const HALD_SIZE = 64;
export const HALD_TILES = 8;
export const HALD_DIM = HALD_SIZE * HALD_TILES; // 512

/**
 * Công thức tra cứu đã được kiểm chứng bằng mô phỏng bilinear của GPU: LUT
 * identity round-trip với sai số 5.6e-16 trên 2010 mẫu màu. Ba chỗ dưới đây là
 * nơi các implementation tự viết hay sai — đừng "đơn giản hoá" chúng:
 *
 *  1. Trục blue phải nội suy thủ công. Blue chọn tile, nên texture filtering
 *     không giúp được. Bỏ bước này gây banding rõ ở trời và da.
 *  2. rx/gy phải là `0.5 + v*(N-1)`, không phải `v*N`. Tâm texel i nằm ở i+0.5;
 *     công thức này giữ mọi sample nằm hẳn trong tile. Sai thì bilinear sẽ rò
 *     màu từ tile bên cạnh — vốn là một mức blue hoàn toàn khác.
 *  3. Phải unpremultiply trước khi tra LUT rồi premultiply lại. Skia làm việc ở
 *     alpha nhân sẵn; áp LUT thẳng lên màu đã nhân alpha sẽ sai ở mọi pixel
 *     không đục hoàn toàn.
 */
export const GRADE_SKSL = `
${ADJUST_SKSL}
uniform shader image;
uniform shader lut;
uniform float amount;
${VIGNETTE_GRAIN_SKSL}

const float N = ${HALD_SIZE}.0;
const float T = ${HALD_TILES}.0;

half3 lutLookup(half3 c) {
    c = clamp(c, 0.0, 1.0);

    // Blue chọn tile — phải tự nội suy giữa hai tile kề nhau.
    float blue = float(c.b) * (N - 1.0);
    float b0 = floor(blue);
    float b1 = min(b0 + 1.0, N - 1.0);
    half  f  = half(blue - b0);

    // Red/green nằm giữa tâm texel đầu và tâm texel cuối của tile: [0.5, N-0.5].
    float2 uv = float2(0.5 + float(c.r) * (N - 1.0),
                       0.5 + float(c.g) * (N - 1.0));

    float2 o0 = float2(mod(b0, T) * N, floor(b0 / T) * N);
    float2 o1 = float2(mod(b1, T) * N, floor(b1 / T) * N);

    half3 s0 = lut.eval(o0 + uv).rgb;
    half3 s1 = lut.eval(o1 + uv).rgb;
    return mix(s0, s1, f);
}

half4 main(float2 xy) {
    half4 src = image.eval(xy);

    half a = src.a;
    // Chỉnh màu TRƯỚC rồi mới tra LUT: LUT được dựng cho ảnh đã phơi sáng đúng.
    // Thứ tự này phải khớp với export/render.go.
    half3 c = a > 0.0 ? half3(adjustColor(float3(src.rgb) / float(a))) : half3(0.0);

    half3 graded = mix(c, lutLookup(c), half(clamp(amount, 0.0, 1.0)));
    // Tối góc rồi hạt phim: sau màu và LUT, theo toạ độ khung sau cắt. Phải khớp
    // thứ tự với export/render.go và export/vignette_grain.go.
    graded = vignetteGrainColor(graded, xy);

    return half4(graded * a, a);
}
`;

/** Kiểu `type` chứ không phải `interface` để truyền thẳng được vào `<Shader uniforms>`. */
export type GradeUniforms = AdjustUniforms & VignetteGrainUniforms & { amount: number };

/**
 * Uniform cho GRADE_SKSL.
 *
 * `amount` thuộc về LUT nên bằng 0 khi chưa có LUT. Chỉnh màu thì KHÔNG phụ thuộc
 * vào đó: ảnh không chọn preset vẫn phải tăng sáng được.
 */
export function gradeUniforms(
  adjustments: Adjustments | null | undefined,
  amount: number,
  hasLut: boolean,
  vignetteGrain: VignetteGrainUniforms = NEUTRAL_VIGNETTE_GRAIN_UNIFORMS,
): GradeUniforms {
  return {
    ...toUniforms(adjustments ?? NEUTRAL),
    ...vignetteGrain,
    amount: hasLut ? Math.min(1, Math.max(0, amount)) : 0,
  };
}

/** Dạng mảng phẳng cho API mệnh lệnh. Thứ tự PHẢI theo thứ tự khai báo trong SkSL,
 *  và trình biên dịch không kiểm tra giúp: các uniform chỉnh màu (kể cả bộ HSL)
 *  đứng trước, `amount` khai sau hai `uniform shader`, rồi tới bộ tối góc/hạt. */
export function flatUniforms(u: GradeUniforms): number[] {
  return [...flatAdjustUniforms(u), u.amount, ...flatVignetteGrainUniforms(u)];
}
