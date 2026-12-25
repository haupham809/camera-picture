import { Image, StyleSheet, Text, View } from 'react-native';
import type { GradedImageProps } from './GradedImageProps';
import { ImagePlaceholder } from './ImagePlaceholder';
import { useDisplayUri } from './previewSource';
import { cssAdjustFilter } from './webFilter';

/**
 * Bản dùng cho BẢN XEM TRƯỚC TRÊN TRÌNH DUYỆT.
 *
 * Màu ở đây là XẤP XỈ bằng CSS filter và KHÔNG khớp với bản chạy trên máy thật,
 * vốn dùng LUT hald 3D trong shader Skia. Khác biệt là có chủ ý và không có kế
 * hoạch làm cho khớp: bản xem trước để kiểm tra bố cục và luồng thao tác, không
 * phải để đánh giá màu.
 *
 * Nhãn trên ảnh tồn tại để không ai nhìn màn hình này rồi kết luận về màu.
 */
export function GradedImage({
  uri,
  preset,
  amount = 1,
  adjustments,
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
      ? 'bản xem trước không áp LUT'
      : 'màu xấp xỉ · bản xem trước';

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
