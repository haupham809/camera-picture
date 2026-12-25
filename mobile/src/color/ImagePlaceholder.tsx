import { StyleSheet, Text, View, type StyleProp, type ViewStyle } from 'react-native';
import { colors } from '../ui/theme';

/** Ô trống khi ảnh chưa tải xong, hoặc khi không có gì để xem trên máy này. */
export function ImagePlaceholder({
  width,
  height,
  missing,
  style,
}: {
  width: number;
  height: number;
  /** Biết chắc là không có, khác với "đang tải". */
  missing: boolean;
  style?: StyleProp<ViewStyle>;
}) {
  return (
    <View style={[s.box, { width, height }, style]}>
      {missing ? (
        <>
          <Text style={s.icon}>◌</Text>
          {/* Ô nhỏ không đủ chỗ cho chữ; biểu tượng là đủ. */}
          {width >= 200 ? <Text style={s.text}>Chưa có bản xem trước trên máy này</Text> : null}
        </>
      ) : null}
    </View>
  );
}

const s = StyleSheet.create({
  box: { backgroundColor: colors.surface, alignItems: 'center', justifyContent: 'center', gap: 6 },
  icon: { fontSize: 20, color: colors.textFaint },
  text: { fontSize: 12, color: colors.textFaint },
});
