import { Skia, TileMode, FilterMode, MipmapMode } from '@shopify/react-native-skia';
import type { SkImage, SkRuntimeEffect, SkShader } from '@shopify/react-native-skia';
import type { Adjustments } from './adjust';
import { flatUniforms, GRADE_SKSL, gradeUniforms, HALD_DIM } from './gradeShader';
import type { VignetteGrainUniforms } from './vignetteGrain';

export { HALD_DIM, HALD_SIZE, HALD_TILES } from './gradeShader';

/**
 * Áp LUT màu trên GPU bằng Skia runtime effect.
 *
 * Quy ước layout và lý do đằng sau từng dòng công thức: docs/hald-lut-format.md.
 * Bản đối ứng phía server: backend/internal/imaging/lut/. Hai bên phải cho cùng
 * kết quả — backend/internal/imaging/lut/lut_test.go ép buộc điều đó.
 *
 * Vì sao chạy trên GPU chứ không gọi server: người dùng kéo slider 60 lần mỗi
 * giây. Mỗi lần round-trip mạng là một trải nghiệm chết.
 */

let cachedEffect: SkRuntimeEffect | null = null;

/**
 * Biên dịch runtime effect, cache lại cho các lần sau.
 *
 * Biên dịch shader tốn vài mili giây và kết quả không đổi, nên biên dịch lại ở
 * mỗi lần render sẽ làm giật khi kéo slider — đúng thứ cần tránh nhất.
 */
export function getLutEffect(): SkRuntimeEffect {
  if (cachedEffect) return cachedEffect;

  const effect = Skia.RuntimeEffect.Make(GRADE_SKSL);
  if (!effect) {
    // Không nuốt lỗi này: shader hỏng thì ảnh sẽ hiện sai màu hoặc trong suốt,
    // và triệu chứng không chỉ về nguyên nhân.
    throw new Error('haldLut: biên dịch SkSL thất bại');
  }
  cachedEffect = effect;
  return effect;
}

/**
 * Giải mã ảnh nằm trong data URI; `null` nếu đây không phải data URI.
 *
 * LUT của người dùng về dưới dạng data URI, mà bộ nạp của Skia trên Android chuyển URI
 * cho `java.net.URL` — lớp này không biết scheme `data:`, và lỗi đó im lặng.
 */
export function decodeInlineImage(uri: string | null): SkImage | null {
  if (!uri || !/^data:[^,]*;base64,/.test(uri)) return null;
  return Skia.Image.MakeImageFromEncoded(Skia.Data.fromBase64(uri.slice(uri.indexOf(',') + 1)));
}

/**
 * Tạo shader cho ảnh LUT.
 *
 * Ba tham số dưới đây không phải mặc định tuỳ tiện:
 * - FilterMode.Linear là BẮT BUỘC. Nội suy trên trục red/green được giao cho
 *   phần cứng làm; dùng Nearest sẽ khiến LUT chỉ còn 64 mức mỗi trục và ảnh bị
 *   posterization.
 * - MipmapMode.None: LUT không bao giờ được thu nhỏ, mipmap chỉ làm nhoè dữ liệu.
 * - TileMode.Clamp: công thức đã giữ sample trong biên, clamp chỉ là lưới an toàn.
 */
export function makeLutShader(lutImage: SkImage): SkShader {
  if (lutImage.width() !== HALD_DIM || lutImage.height() !== HALD_DIM) {
    throw new Error(
      `haldLut: ảnh LUT phải là ${HALD_DIM}x${HALD_DIM}, ` +
        `nhận được ${lutImage.width()}x${lutImage.height()}`,
    );
  }
  return lutImage.makeShaderOptions(
    TileMode.Clamp,
    TileMode.Clamp,
    FilterMode.Linear,
    MipmapMode.None,
  );
}

/**
 * Ghép ảnh nguồn + LUT + cường độ thành một shader duy nhất để vẽ.
 *
 * `amount` trong [0,1] khớp với tham số cùng tên của lut.Apply phía Go, nên
 * slider trên app và bản render của server cho cùng kết quả.
 */
export function makeGradedShader(
  source: SkShader,
  lut: SkShader,
  amount: number,
  adjustments?: Adjustments,
  vignetteGrain?: VignetteGrainUniforms,
): SkShader {
  // Thứ tự children phải khớp với SkSL: [image, lut] khớp với thứ tự `uniform shader`
  // trong SkSL. Đảo hai cái này sẽ cho ra ảnh là LUT và LUT là ảnh.
  return getLutEffect().makeShaderWithChildren(
    flatUniforms(gradeUniforms(adjustments, amount, true, vignetteGrain)),
    [source, lut],
  );
}
