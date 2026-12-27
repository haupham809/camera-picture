import { useEffect, useMemo } from 'react';
import { StyleSheet, View, type StyleProp, type ViewStyle } from 'react-native';
import {
  Canvas,
  Fill,
  Rect,
  Shader,
  ImageShader,
  FilterMode,
  MipmapMode,
  useImage,
  type SkImage,
} from '@shopify/react-native-skia';
import { gradeUniforms } from './gradeShader';
import {
  isNeutralCrop,
  layoutFrame,
  layoutResult,
  skiaMatrix,
  type Affine,
  type CropView,
} from './crop';
import {
  coverOutputMap,
  cropOutputMap,
  seedFromImageId,
  vignetteGrainUniforms,
} from './vignetteGrain';
import { decodeInlineImage, getLutEffect } from './haldLut';
import type { GradedImageProps } from './GradedImageProps';
import { ImagePlaceholder } from './ImagePlaceholder';
import { useDisplayUri } from './previewSource';

/** Nạp ảnh LUT từ URI thường hoặc data URI (xem `decodeInlineImage`). */
function useLutImage(uri: string | null): SkImage | null {
  const inline = useMemo(() => decodeInlineImage(uri), [uri]);
  const loaded = useImage(uri?.startsWith('data:') ? null : uri);
  return inline ?? loaded;
}

/**
 * Hiển thị ảnh đã áp LUT, xử lý hoàn toàn trên GPU.
 *
 * Bản chạy trên máy thật. Bản `.web.tsx` bên cạnh dùng cho bản xem trước trên
 * trình duyệt và KHÔNG cho cùng kết quả màu.
 *
 * Hai bản dùng CHUNG một bộ props (xem GradedImageProps) để màn hình gọi chúng
 * không cần biết mình đang chạy ở đâu. Nếu để chữ ký khác nhau, mọi màn hình sẽ
 * phải rẽ nhánh theo nền tảng — và đó là thứ lan ra rất nhanh.
 *
 * Cắt/xoay đi bằng ma trận đặt lên chính runtime shader: toạ độ cục bộ của shader
 * là pixel ảnh nguồn (SkImage đã xoay theo EXIF khi giải mã), nên ảnh con
 * ImageShader để mặc định (không fit/rect) và phần chỉnh màu + LUT giữ nguyên.
 * Cùng công thức với export/render.ts và bản Go — xem color/crop.ts.
 */
export function GradedImage({
  uri,
  preset,
  amount = 1,
  adjustments,
  crop,
  imageId,
  cropFrame = false,
  onImageSize,
  width,
  height,
  style,
}: GradedImageProps) {
  const display = useDisplayUri(uri);
  const image = useImage(display.uri);
  const lut = useLutImage(preset?.lutUri ?? null);
  const effect = getLutEffect();

  const natW = image?.width() ?? 0;
  const natH = image?.height() ?? 0;
  useEffect(() => {
    if (natW > 0 && natH > 0) onImageSize?.(natW, natH);
  }, [natW, natH, onImageSize]);

  // useImage trả null trong lúc đang tải. Vẽ ô trống thay vì để Canvas nhận
  // image null — nếu không, khung hình sẽ nháy đen mỗi lần đổi ảnh.
  if (!image) {
    return (
      <ImagePlaceholder
        width={width}
        height={height}
        style={style}
        missing={display.missing}
        unlinked={display.unlinked}
      />
    );
  }

  const cropActive = !!crop && !isNeutralCrop(crop) && width > 0 && height > 0;
  let frameRect: { x: number; y: number; width: number; height: number } = { x: 0, y: 0, width, height };
  let matrix: Affine | null = null;
  let cropView: CropView | null = null;
  if (cropActive) {
    if (cropFrame) {
      const fr = layoutFrame(crop, natW, natH, width, height);
      cropView = fr.view;
      matrix = fr.sourceToBox;
      frameRect = { x: 0, y: 0, width, height };
    } else {
      const res = layoutResult(crop, natW, natH, width, height);
      cropView = res.view;
      matrix = res.sourceToBox;
      frameRect = { x: res.display.x, y: res.display.y, width: res.display.w, height: res.display.h };
    }
  }

  // Toạ độ shader là pixel ảnh đã xoay theo EXIF; tối góc/hạt bám khung sau cắt
  // (hoặc ảnh đầy đủ khi không cắt), không theo hộp hiển thị.
  const vgFrame =
    width > 0 && height > 0 && natW > 0 && natH > 0
      ? cropView
        ? {
            map: cropOutputMap(cropView),
            width: cropView.outW,
            height: cropView.outH,
            seed: seedFromImageId(imageId),
          }
        : {
            map: coverOutputMap(natW, natH, width, height),
            width: natW,
            height: natH,
            seed: seedFromImageId(imageId),
          }
      : null;
  const uniforms = gradeUniforms(
    adjustments,
    amount,
    !!lut,
    vignetteGrainUniforms(adjustments, vgFrame),
  );

  return (
    <View style={[{ width, height }, style]}>
      <Canvas style={StyleSheet.absoluteFill}>
        {matrix ? (
          <Rect x={frameRect.x} y={frameRect.y} width={frameRect.width} height={frameRect.height}>
            <Shader source={effect} uniforms={uniforms} matrix={skiaMatrix(matrix)}>
              {/* Toạ độ cục bộ của shader là pixel ảnh nguồn: không fit, không rect. */}
              <ImageShader
                image={image}
                tx="clamp"
                ty="clamp"
                sampling={{ filter: FilterMode.Linear, mipmap: MipmapMode.None }}
              />
              <ImageShader
                image={lut ?? image}
                tx="clamp"
                ty="clamp"
                sampling={{ filter: FilterMode.Linear, mipmap: MipmapMode.None }}
              />
            </Shader>
          </Rect>
        ) : (
          <Fill>
            <Shader source={effect} uniforms={uniforms}>
              <ImageShader image={image} fit="cover" rect={{ x: 0, y: 0, width, height }} />
              {/* Khi chưa có LUT vẫn phải truyền một ảnh vào con thứ hai: shader
                  khai hai `uniform shader`, thiếu một cái là biên dịch lỗi. Truyền
                  lại chính ảnh nguồn; gradeUniforms đặt amount = 0 để nó không
                  có tác dụng, còn phần chỉnh màu vẫn chạy. */}
              <ImageShader
                image={lut ?? image}
                tx="clamp"
                ty="clamp"
                sampling={{ filter: FilterMode.Linear, mipmap: MipmapMode.None }}
              />
            </Shader>
          </Fill>
        )}
      </Canvas>
    </View>
  );
}

export type { GradedImageProps, StyleProp, ViewStyle };
