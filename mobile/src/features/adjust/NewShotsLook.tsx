import { t } from '../../i18n';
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
    ? t('new_photos_use_this_look')
    : isOriginal(look) && active
      ? t('keep_original_color_for_new_photos')
      : t('use_this_look_for_new_photos');
  return (
    <View>
      <View style={s.row}>
        {inUse ? (
          <Text style={[s.on, s.grow]}>{label}</Text>
        ) : (
          <TextButton
            label={busy ? t('saving') : label}
            disabled={busy || nothing}
            onPress={() => void run(async () => onSet(toSessionLook(look, presets)))}
          />
        )}
        {inUse ? (
          <TextButton
            label={busy ? t('turning_off') : t('turn_off')}
            a11y={t('turn_off_look_for_new_photos')}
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
            {t('new_photos_p0', { p0: presetMissing ? t('preset_deleted') : describeLook(look, presets) })}
          </Text>
          <Text style={[typography.caption, presetMissing && { color: colors.warning }]}>
            {presetMissing
              ? t('new_photos_cannot_be_exported_turn_it_off_or_ope')
              : t('photos_already_taken_keep_their_color')}
          </Text>
        </View>
        {onSet ? (
          <TextButton
            label={busy ? t('turning_off') : t('turn_off')}
            a11y={t('turn_off_look_for_new_photos')}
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
