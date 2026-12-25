import { useMemo } from 'react';
import { StyleSheet, View, type StyleProp, type ViewStyle } from 'react-native';
import {
  Canvas,
  Fill,
  Shader,
  ImageShader,
  FilterMode,
  MipmapMode,
  useImage,
  type SkImage,
} from '@shopify/react-native-skia';
import { gradeUniforms } from './gradeShader';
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
 */
export function GradedImage({
  uri,
  preset,
  amount = 1,
  adjustments,
  width,
  height,
  style,
}: GradedImageProps) {
  const display = useDisplayUri(uri);
  const image = useImage(display.uri);
  const lut = useLutImage(preset?.lutUri ?? null);
  const effect = getLutEffect();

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

  return (
    <View style={[{ width, height }, style]}>
      <Canvas style={StyleSheet.absoluteFill}>
        <Fill>
          <Shader source={effect} uniforms={gradeUniforms(adjustments, amount, !!lut)}>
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
      </Canvas>
    </View>
  );
}

export type { GradedImageProps, StyleProp, ViewStyle };
