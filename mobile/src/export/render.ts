import { FilterMode, ImageFormat, MipmapMode, Skia, TileMode, type SkImage } from '@shopify/react-native-skia';
import type { Adjustments } from '../color/adjust';
import {
  cleanCrop,
  isNeutralCrop,
  makeCropView,
  orientedToOutput,
  skiaMatrix,
  type Crop,
} from '../color/crop';
import { decodeInlineImage, makeGradedShader, makeLutShader } from '../color/haldLut';
import {
  cropOutputMap,
  outputNormalizedMap,
  seedFromImageId,
  vignetteGrainUniforms,
} from '../color/vignetteGrain';
import type { RenderedImage } from './deviceExport';

const QUALITY = 92;

async function load(uri: string): Promise<SkImage | null> {
  return decodeInlineImage(uri) ?? Skia.Image.MakeImageFromEncoded(await Skia.Data.fromURI(uri));
}

/**
 * Dựng JPEG đã áp màu trên GPU của máy, bằng ĐÚNG shader mà màn hình đang dùng.
 *
 * Kích thước bằng ảnh nguồn (hoặc vùng đã cắt), tức JPEG xem trước nhúng trong
 * RAW: đủ gửi khách xem, không phải bản in. Vì vậy chuỗi base64 qua cầu JavaScript
 * chỉ cỡ 1-2MB; đừng dùng đường này cho ảnh cỡ đầy đủ.
 *
 * Cắt/xoay: SkImage đã ở chiều đúng theo EXIF khi giải mã. Canvas nhận ma trận
 * ảnh-nguồn -> đầu-ra (cùng công thức với color/crop.ts và server), còn shader
 * chạy trên toạ độ pixel nguồn nên màu và LUT không đổi.
 */
export async function renderGraded(
  uri: string,
  lutUri: string | null,
  amount: number,
  adjustments: Adjustments,
  crop?: Crop | null,
  imageId?: string,
): Promise<RenderedImage> {
  const image = await load(uri);
  if (!image) throw new Error('không đọc được ảnh nguồn');
  const lut = lutUri ? await load(lutUri) : null;
  if (lutUri && !lut) throw new Error('không đọc được màu của preset');

  const natW = image.width();
  const natH = image.height();
  const cropped = !!crop && !isNeutralCrop(crop);
  const view = cropped ? makeCropView(cleanCrop(crop), natW, natH, 1) : null;
  const width = view ? view.outW : natW;
  const height = view ? view.outH : natH;
  const surface = Skia.Surface.MakeOffscreen(width, height);
  if (!surface) throw new Error('không đủ bộ nhớ đồ hoạ');

  const source = image.makeShaderOptions(TileMode.Clamp, TileMode.Clamp, FilterMode.Linear, MipmapMode.None);
  const paint = Skia.Paint();
  // Tối góc/hạt tính theo khung đầu ra (sau cắt); không cắt thì toạ độ shader
  // chính là toạ độ pixel đầu ra.
  const vg = vignetteGrainUniforms(adjustments, {
    map: view ? cropOutputMap(view) : outputNormalizedMap(width, height),
    width,
    height,
    seed: seedFromImageId(imageId),
  });
  // Shader luôn đòi hai ảnh con; không có LUT thì truyền lại ảnh nguồn với cường độ 0.
  paint.setShader(
    makeGradedShader(source, lut ? makeLutShader(lut) : source, lut ? amount : 0, adjustments, vg),
  );
  const canvas = surface.getCanvas();
  if (view) {
    canvas.save();
    canvas.concat([...skiaMatrix(orientedToOutput(view))]);
  }
  canvas.drawPaint(paint);
  if (view) canvas.restore();
  surface.flush();

  const base64 = surface.makeImageSnapshot().encodeToBase64(ImageFormat.JPEG, QUALITY);
  const padding = base64.endsWith('==') ? 2 : base64.endsWith('=') ? 1 : 0;
  return { base64, width, height, byteSize: (base64.length / 4) * 3 - padding };
}
