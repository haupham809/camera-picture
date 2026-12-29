import { t } from '../i18n';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Image, StyleSheet, Text, View } from 'react-native';
import type { GradedImageProps } from './GradedImageProps';
import { ImagePlaceholder } from './ImagePlaceholder';
import { useDisplayUri } from './previewSource';
import { cssAdjustFilter } from './webFilter';
import {
  composeAffine,
  cssMatrix,
  isNeutralCrop,
  layoutFrame,
  layoutResult,
  type Affine,
  type Rect,
} from './crop';

/**
 * Bản dùng cho BẢN XEM TRƯỚC TRÊN TRÌNH DUYỆT.
 *
 * Màu ở đây là XẤP XỈ bằng CSS filter và KHÔNG khớp với bản chạy trên máy thật,
 * vốn dùng LUT hald 3D trong shader Skia. Khác biệt là có chủ ý và không có kế
 * hoạch làm cho khớp: bản xem trước để kiểm tra bố cục và luồng thao tác, không
 * phải để đánh giá màu.
 *
 * Cắt/xoay thì dùng đúng ma trận hình học của color/crop.ts (cùng công thức với
 * máy thật và server), đặt bằng CSS transform + clip — CSS làm phép affine chính
 * xác nên bố cục và tay nắm khớp với máy thật.
 *
 * Nhãn trên ảnh tồn tại để không ai nhìn màn hình này rồi kết luận về màu.
 */
export function GradedImage({
  uri,
  preset,
  amount = 1,
  adjustments,
  crop,
  cropFrame = false,
  onImageSize,
  width,
  height,
  style,
  showApproximationBadge = true,
}: GradedImageProps) {
  const display = useDisplayUri(uri);
  const clamped = Math.min(1, Math.max(0, amount));
  const filter = preset?.webFilter ?? 'none';
  const graded = filter !== 'none' && clamped > 0;
  const adjust = cssAdjustFilter(adjustments);

  // Kích thước ảnh thật: khung cắt chuẩn hoá theo ảnh nên cần nó để đổi ra pixel.
  const [nat, setNat] = useState<{ w: number; h: number } | null>(null);
  useEffect(() => {
    if (!display.uri) {
      setNat(null);
      return;
    }
    let alive = true;
    const probe = new window.Image();
    probe.onload = () => {
      if (!alive) return;
      const w = probe.naturalWidth;
      const h = probe.naturalHeight;
      if (w > 0 && h > 0) {
        setNat({ w, h });
        onImageSize?.(w, h);
      }
    };
    probe.onerror = () => {
      if (alive) setNat(null);
    };
    probe.src = display.uri;
    return () => {
      alive = false;
    };
  }, [display.uri, onImageSize]);

  // <Image source={{uri: ''}}> khiến trình duyệt tải lại chính trang hiện tại.
  if (!display.uri) {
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

  // Preset từ máy chủ chỉ có LUT, không có webFilter. Nói thẳng là màu chưa được
  // áp, kẻo người xem tưởng preset của họ không có tác dụng.
  const badge =
    preset?.lutUri && !preset.webFilter
      ? t('preview_without_lut_applied')
      : t('approximate_color_preview');

  const cropActive = !!crop && !isNeutralCrop(crop) && !!nat && width > 0 && height > 0;

  if (cropActive && crop && nat) {
    let clip: Rect;
    let sourceToBox: Affine;
    if (cropFrame) {
      const fr = layoutFrame(crop, nat.w, nat.h, width, height);
      sourceToBox = fr.sourceToBox;
      clip = { x: 0, y: 0, w: width, h: height };
    } else {
      const res = layoutResult(crop, nat.w, nat.h, width, height);
      sourceToBox = res.sourceToBox;
      clip = { x: res.display.x, y: res.display.y, w: res.display.w, h: res.display.h };
    }
    // CSS transform-origin ở góc trên trái của phần tử ảnh coords -> phải bớt gốc clip.
    const mat = composeAffine({ a: 1, b: 0, c: -clip.x, d: 0, e: 1, f: -clip.y }, sourceToBox);
    return (
      <View style={[{ width, height, overflow: 'hidden' }, style]}>
        <CropLayer uri={display.uri} natW={nat.w} natH={nat.h} clip={clip} mat={mat} filter={adjust} />
        {graded ? (
          <CropLayer
            uri={display.uri}
            natW={nat.w}
            natH={nat.h}
            clip={clip}
            mat={mat}
            filter={adjust ? `${adjust} ${filter}` : filter}
            opacity={clamped}
          />
        ) : null}
        {showApproximationBadge ? (
          <View style={s.badge} pointerEvents="none">
            <Text style={s.badgeText}>{badge}</Text>
          </View>
        ) : null}
      </View>
    );
  }

  return (
    <View style={[{ width, height, overflow: 'hidden' }, style]}>
      <Filtered uri={display.uri} width={width} height={height} filter={adjust} />
      {graded ? (
        <Filtered
          uri={display.uri}
          width={width}
          height={height}
          filter={adjust ? `${adjust} ${filter}` : filter}
          opacity={clamped}
        />
      ) : null}
      {showApproximationBadge ? (
        <View style={s.badge} pointerEvents="none">
          <Text style={s.badgeText}>{badge}</Text>
        </View>
      ) : null}
    </View>
  );
}

/** Một lớp ảnh đã cắt: khung clip trong hộp hiển thị + ảnh đặt bằng CSS matrix. */
function CropLayer({
  uri,
  natW,
  natH,
  clip,
  mat,
  filter,
  opacity = 1,
}: {
  uri: string;
  natW: number;
  natH: number;
  clip: Rect;
  mat: Affine;
  filter: string;
  opacity?: number;
}) {
  return (
    <View
      style={[
        {
          position: 'absolute',
          left: clip.x,
          top: clip.y,
          width: clip.w,
          height: clip.h,
          overflow: 'hidden',
          opacity,
        },
        filter ? { filter } : null,
      ]}
    >
      <MatrixImage uri={uri} natW={natW} natH={natH} mat={mat} />
    </View>
  );
}

/**
 * Ảnh ở kích thước gốc, dịch/xoay/phóng bằng CSS matrix. RNW không nhận chuỗi
 * `matrix(...)` qua style prop, nên gán thẳng lên DOM node sau khi gắn.
 */
function MatrixImage({ uri, natW, natH, mat }: { uri: string; natW: number; natH: number; mat: Affine }) {
  const ref = useRef<View>(null);
  useLayoutEffect(() => {
    const node = ref.current as unknown as { style?: CSSStyleDeclaration } | null;
    if (node?.style) {
      node.style.transformOrigin = '0 0';
      node.style.transform = cssMatrix(mat);
    }
  }, [mat.a, mat.b, mat.c, mat.d, mat.e, mat.f]);
  return (
    <View ref={ref} style={{ position: 'absolute', left: 0, top: 0, width: natW, height: natH }}>
      <Image source={{ uri }} style={{ width: natW, height: natH }} />
    </View>
  );
}

/**
 * Bộ lọc nằm ở View bọc ngoài, KHÔNG đặt lên <Image>: react-native-web chép `filter`
 * của Image vào cả khung lẫn lớp ảnh bên trong, nên màu bị áp hai lần (+1.7 EV thành
 * trắng xoá).
 */
function Filtered({
  uri,
  width,
  height,
  filter,
  opacity = 1,
}: {
  uri: string;
  width: number;
  height: number;
  filter: string;
  opacity?: number;
}) {
  return (
    <View
      style={[
        StyleSheet.absoluteFillObject,
        { width, height, opacity },
        filter ? { filter } : null,
      ]}
    >
      <Image source={{ uri }} style={{ width, height }} />
    </View>
  );
}

const s = StyleSheet.create({
  badge: {
    position: 'absolute',
    // Góc phải dưới: góc trái dưới là chỗ app đặt nhãn trạng thái ảnh, và nhãn
    // của bản xem trước không được che nội dung thật.
    right: 8,
    bottom: 8,
    backgroundColor: 'rgba(0,0,0,0.55)',
    paddingHorizontal: 8,
    paddingVertical: 3,
    borderRadius: 999,
  },
  badgeText: { fontSize: 10, color: 'rgba(255,255,255,0.75)' },
});
