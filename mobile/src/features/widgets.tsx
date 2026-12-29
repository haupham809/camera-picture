import { t } from '../i18n';
import type { ReactNode } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { GradedImage } from '../color/GradedImage';
import { Field, Input } from '../ui/components';
import { colors, HIT_SIZE, radius, spacing, typography } from '../ui/theme';

/** Các mảnh giao diện nhỏ dùng chung giữa các bảng tính năng. */

export interface ChipOption<T> {
  value: T;
  label: string;
  /** Đọc bởi trình đọc màn hình khi nhãn hiển thị là ký hiệu. */
  a11y?: string;
}

/**
 * Chọn một trong nhiều. Vai trò radio để trình đọc màn hình nói "đã chọn, 2 trên
 * 5" — chỉ đổi màu viền thì người không nhìn thấy màu không biết đang chọn gì.
 */
export function ChipGroup<T extends string | number>({
  label,
  options,
  value,
  onChange,
  scroll,
}: {
  label: string;
  options: readonly ChipOption<T>[];
  value: T;
  onChange: (v: T) => void;
  /** Cuộn ngang thay vì xuống dòng. */
  scroll?: boolean;
}) {
  const chips = options.map(o => {
    const active = o.value === value;
    return (
      <Pressable
        key={String(o.value)}
        role="radio"
        aria-checked={active}
        aria-label={o.a11y ?? o.label}
        onPress={() => onChange(o.value)}
        style={({ pressed }) => [s.chip, active && s.chipOn, pressed && s.pressed]}
      >
        <Text style={[s.chipText, active && s.chipTextOn]}>{o.label}</Text>
      </Pressable>
    );
  });
  return (
    <View role="radiogroup" aria-label={label} style={s.clip}>
      {scroll ? (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.row}>
          {chips}
        </ScrollView>
      ) : (
        <View style={[s.row, s.wrap]}>{chips}</View>
      )}
    </View>
  );
}

/** Công tắc bật/tắt có nhãn. Cả hàng bấm được, không chỉ cái nút nhỏ. */
export function ToggleRow({
  label,
  hint,
  value,
  onChange,
  disabled,
}: {
  label: string;
  hint?: string;
  value: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <Pressable
      role="switch"
      aria-checked={value}
      aria-label={label}
      aria-disabled={disabled}
      disabled={disabled}
      onPress={() => onChange(!value)}
      style={({ pressed }) => [s.toggle, pressed && !disabled && s.pressed, disabled && s.disabled]}
    >
      <View style={s.toggleText}>
        <Text style={s.toggleLabel}>{label}</Text>
        {hint ? <Text style={s.hint}>{hint}</Text> : null}
      </View>
      <View style={[s.track, value && s.trackOn]}>
        <View style={[s.knob, value && s.knobOn]} />
      </View>
    </Pressable>
  );
}

/** PHẢI khớp với MaxRunes trong backend/internal/imaging/watermark. */
const MAX_WATERMARK = 60;

/** Ô chữ đóng dấu, dùng chung cho xuất ảnh và chia sẻ để hai nơi nói cùng một điều. */
export function WatermarkField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <Field label={t('text_watermark_optional')} hint={t('shown_faintly_in_the_bottom_right_corner_of_each')}>
      <Input
        value={value}
        onChangeText={onChange}
        placeholder={t('studio_name')}
        aria-label={t('text_watermark_optional_2')}
        maxLength={MAX_WATERMARK}
      />
    </Field>
  );
}

export function IconButton({
  icon,
  label,
  onPress,
  disabled,
  active,
  tint = colors.accent,
}: {
  icon: string;
  /** Bắt buộc: một ký hiệu trần không đọc lên thành gì cả. */
  label: string;
  onPress: () => void;
  disabled?: boolean;
  active?: boolean;
  tint?: string;
}) {
  return (
    <Pressable
      role="button"
      aria-label={label}
      aria-disabled={disabled}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        s.icon,
        active && { borderColor: tint, backgroundColor: tint + '1a' },
        pressed && s.pressed,
        disabled && s.disabled,
      ]}
    >
      <Text style={[s.iconText, active && { color: tint }]}>{icon}</Text>
    </Pressable>
  );
}

/**
 * Ảnh nhỏ, màu gốc.
 *
 * Đi qua GradedImage chứ không dùng thẳng Image: `uri` có thể rỗng hoặc là
 * `asset://`, và chỉ GradedImage biết xử lý hai dạng đó.
 */
export function Thumb({ uri, size }: { uri: string; size: number }) {
  return <GradedImage uri={uri} width={size} height={size} showApproximationBadge={false} />;
}

export function PanelHeader({
  title,
  subtitle,
  children,
}: {
  title: string;
  subtitle?: string;
  children?: ReactNode;
}) {
  return (
    <View style={s.header}>
      <View style={s.headerText}>
        <Text role="heading" style={s.title}>
          {title}
        </Text>
        {subtitle ? <Text style={s.hint}>{subtitle}</Text> : null}
      </View>
      {children}
    </View>
  );
}

export function ErrorText({ children }: { children: string }) {
  return (
    <Text role="alert" style={s.error}>
      {children}
    </Text>
  );
}

const s = StyleSheet.create({
  clip: { overflow: 'hidden' },
  row: { flexDirection: 'row', gap: spacing.sm },
  wrap: { flexWrap: 'wrap' },
  chip: {
    minHeight: HIT_SIZE,
    minWidth: HIT_SIZE,
    paddingHorizontal: spacing.md,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
    alignItems: 'center',
    justifyContent: 'center',
  },
  chipOn: { borderColor: colors.accent, backgroundColor: colors.accent + '22' },
  chipText: { ...typography.label },
  chipTextOn: { color: colors.text },
  pressed: { opacity: 0.7 },
  disabled: { opacity: 0.35 },

  toggle: { minHeight: HIT_SIZE, flexDirection: 'row', alignItems: 'center', gap: spacing.md },
  toggleText: { flex: 1, gap: 2 },
  toggleLabel: { ...typography.body },
  hint: { ...typography.caption, lineHeight: 17 },
  track: {
    width: 46,
    height: 28,
    borderRadius: radius.pill,
    backgroundColor: colors.surfaceRaised,
    borderWidth: 1,
    borderColor: colors.border,
    padding: 2,
  },
  trackOn: { backgroundColor: colors.accent, borderColor: colors.accent },
  knob: { width: 22, height: 22, borderRadius: 11, backgroundColor: colors.textMuted },
  knobOn: { transform: [{ translateX: 18 }], backgroundColor: colors.accentText },

  icon: {
    width: HIT_SIZE,
    height: HIT_SIZE,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    alignItems: 'center',
    justifyContent: 'center',
  },
  iconText: { fontSize: 18, color: colors.text },

  header: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  headerText: { flex: 1, gap: 2 },
  title: { ...typography.heading },
  error: { ...typography.caption, color: colors.danger, lineHeight: 18 },
});
