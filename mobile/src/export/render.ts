import { FilterMode, ImageFormat, MipmapMode, Skia, TileMode, type SkImage } from '@shopify/react-native-skia';
import type { Adjustments } from '../color/adjust';
import { decodeInlineImage, makeGradedShader, makeLutShader } from '../color/haldLut';
import type { RenderedImage } from './deviceExport';

const QUALITY = 92;

async function load(uri: string): Promise<SkImage | null> {
  return decodeInlineImage(uri) ?? Skia.Image.MakeImageFromEncoded(await Skia.Data.fromURI(uri));
}

/**
 * Dựng JPEG đã áp màu trên GPU của máy, bằng ĐÚNG shader mà màn hình đang dùng.
 *
 * Kích thước bằng ảnh nguồn, tức JPEG xem trước nhúng trong RAW: đủ gửi khách xem,
 * không phải bản in. Vì vậy chuỗi base64 qua cầu JavaScript chỉ cỡ 1-2MB; đừng dùng
 * đường này cho ảnh cỡ đầy đủ.
 */
export async function renderGraded(
  uri: string,
  lutUri: string | null,
  amount: number,
  adjustments: Adjustments,
): Promise<RenderedImage> {
  const image = await load(uri);
  if (!image) throw new Error('không đọc được ảnh nguồn');
  const lut = lutUri ? await load(lutUri) : null;
  if (lutUri && !lut) throw new Error('không đọc được màu của preset');

  const width = image.width();
  const height = image.height();
  const surface = Skia.Surface.MakeOffscreen(width, height);
  if (!surface) throw new Error('không đủ bộ nhớ đồ hoạ');

  const source = image.makeShaderOptions(TileMode.Clamp, TileMode.Clamp, FilterMode.Linear, MipmapMode.None);
  const paint = Skia.Paint();
  // Shader luôn đòi hai ảnh con; không có LUT thì truyền lại ảnh nguồn với cường độ 0.
  paint.setShader(makeGradedShader(source, lut ? makeLutShader(lut) : source, lut ? amount : 0, adjustments));
  surface.getCanvas().drawPaint(paint);
  surface.flush();

  const base64 = surface.makeImageSnapshot().encodeToBase64(ImageFormat.JPEG, QUALITY);
  const padding = base64.endsWith('==') ? 2 : base64.endsWith('=') ? 1 : 0;
  return { base64, width, height, byteSize: (base64.length / 4) * 3 - padding };
}
