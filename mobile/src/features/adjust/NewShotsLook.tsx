import { Pressable, StyleSheet, Text, View } from 'react-native';
import type { PresetVisual } from '../../color/GradedImageProps';
import type { LookRecord } from '../../api/client';
import { describeLook, isOriginal, sameLook, toSessionLook, type PhotoLook } from '../../state/look';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';

/** null là tắt. Ném lỗi khi máy chủ không nhận. */
export type SetNewShotsLook = (look: LookRecord | null) => Promise<void>;

/**
 * Ở màn hình một ảnh: dùng màu đang thấy cho ảnh chụp tiếp.
 *
 * Luôn chiếm đúng một hàng, kể cả khi chưa có gì để đặt: hàng này hiện ra rồi biến mất
 * thì tấm ảnh bên trên nhảy cỡ mỗi lần chọn preset.
 */
export function UseForNewShots({
  look,
  active,
  presets,
  onSet,
}: {
  look: PhotoLook;
  /** Màu đang đặt, null khi không đặt. */
  active: PhotoLook | null;
  presets: readonly PresetVisual[];
  onSet: SetNewShotsLook;
}) {
  const { busy, error, run } = useAction();
  const inUse = active !== null && sameLook(look, active);
  const nothing = active === null && isOriginal(look);
  const label = inUse
    ? '✓ Ảnh chụp tiếp dùng màu này'
    : isOriginal(look) && active
      ? 'Để ảnh chụp tiếp giữ màu gốc'
      : 'Dùng màu này cho ảnh chụp tiếp';
  return (
    <View>
      <View style={s.row}>
        {inUse ? (
          <Text style={[s.on, s.grow]}>{label}</Text>
        ) : (
          <TextButton
            label={busy ? 'Đang lưu…' : label}
            disabled={busy || nothing}
            onPress={() => void run(async () => onSet(toSessionLook(look, presets)))}
          />
        )}
        {inUse ? (
          <TextButton
            label={busy ? 'Đang tắt…' : 'Tắt'}
            a11y="Tắt màu cho ảnh chụp tiếp"
            disabled={busy}
            onPress={() => void run(() => onSet(null))}
          />
        ) : null}
      </View>
      {error ? (
        <Text style={s.error} aria-live="polite">
          {error}
        </Text>
      ) : null}
    </View>
  );
}

/** Ở màn hình tether: ảnh sắp chụp sẽ mang màu nào. */
export function NewShotsBar({
  look,
  presetMissing,
  presets,
  onSet,
}: {
  look: PhotoLook;
  presetMissing: boolean;
  presets: readonly PresetVisual[];
  onSet?: SetNewShotsLook;
}) {
  const { busy, error, run } = useAction();
  return (
    <View style={s.bar}>
      <View style={s.row}>
        <View style={s.grow}>
          <Text style={s.on} numberOfLines={1}>
            {`Ảnh chụp tiếp: ${presetMissing ? 'preset đã bị xoá' : describeLook(look, presets)}`}
          </Text>
          <Text style={[typography.caption, presetMissing && { color: colors.warning }]}>
            {presetMissing
              ? 'Ảnh mới sẽ không xuất được. Hãy tắt, hoặc mở một ảnh và đặt màu khác.'
              : 'Ảnh đã chụp giữ nguyên màu của chúng.'}
          </Text>
        </View>
        {onSet ? (
          <TextButton
            label={busy ? 'Đang tắt…' : 'Tắt'}
            a11y="Tắt màu cho ảnh chụp tiếp"
            disabled={busy}
            onPress={() => void run(() => onSet(null))}
          />
        ) : null}
      </View>
      {error ? (
        <Text style={s.error} aria-live="polite">
          {error}
        </Text>
      ) : null}
    </View>
  );
}

function TextButton({
  label,
  a11y,
  disabled,
  onPress,
}: {
  label: string;
  a11y?: string;
  disabled: boolean;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      disabled={disabled}
      role="button"
      aria-label={a11y ?? label}
      aria-disabled={disabled}
      style={({ pressed }) => [s.btn, pressed && { opacity: 0.6 }]}
    >
      <Text style={[s.btnLabel, disabled && { color: colors.textFaint }]}>{label}</Text>
    </Pressable>
  );
}

const s = StyleSheet.create({
  bar: {
    marginHorizontal: spacing.lg,
    marginBottom: spacing.md,
    paddingLeft: spacing.md,
    paddingVertical: spacing.xs,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
  },
  row: { flexDirection: 'row', alignItems: 'center', minHeight: HIT_SIZE },
  grow: { flex: 1 },
  on: { ...typography.label, color: colors.text },
  btn: { minHeight: HIT_SIZE, minWidth: HIT_SIZE, justifyContent: 'center', paddingRight: spacing.md },
  btnLabel: { ...typography.label, color: colors.accent },
  error: { ...typography.caption, color: colors.danger, paddingBottom: spacing.sm },
});
