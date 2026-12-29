import { t } from '../../i18n';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { Button } from '../../ui/components';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { IconButton } from '../widgets';
import type { CullAction } from './selection';

/**
 * Thanh thao tác hàng loạt, nằm ở cạnh dưới trong tầm ngón cái.
 *
 * Không hỏi "bạn có chắc không" trước khi loại: cull không xoá file nào và có nút
 * hoàn tác, còn một hộp thoại cho mỗi thao tác sẽ bị bấm qua theo phản xạ.
 */
export function SelectionBar({
  count,
  total,
  allFlagged,
  allRejected,
  progress,
  onAction,
  onSelectAll,
  onDone,
  onPasteLook,
  onExport,
  onUndo,
}: {
  count: number;
  total: number;
  /** Từ `selectionState`. */
  allFlagged: boolean;
  allRejected: boolean;
  /** Đang gửi một lô; các nút khoá lại để hai lô không chồng lên nhau. */
  progress?: { finished: number; total: number } | null;
  onAction: (action: CullAction) => void;
  onSelectAll: () => void;
  onDone: () => void;
  /** Bỏ trống khi chưa sao chép look nào. */
  onPasteLook?: () => void;
  onExport?: () => void;
  /** Có mặt khi lô vừa rồi hoàn tác được. */
  onUndo?: () => void;
}) {
  const locked = count === 0 || !!progress;

  return (
    <View style={s.wrap}>
      <View style={s.head}>
        <Text style={s.count} aria-live="polite">
          {progress ? t('saving_p0_p1', { p0: progress.finished, p1: progress.total }) : t('selected_p0_p1', { p0: count, p1: total })}
        </Text>
        {onUndo && !progress ? <TextButton label={t('undo')} onPress={onUndo} /> : null}
        <TextButton label={t('select_all')} onPress={onSelectAll} disabled={count === total} />
        <TextButton label={t('done')} onPress={onDone} />
      </View>

      <View style={s.row}>
        <View style={s.stars}>
          {[0, 1, 2, 3, 4, 5].map(n => (
            <Pressable
              key={n}
              role="button"
              aria-label={n === 0 ? t('clear_rating_of_selected_photos') : t('rate_selected_photos_p0_stars', { p0: n })}
              aria-disabled={locked}
              disabled={locked}
              onPress={() => onAction({ type: 'rate', rating: n })}
              style={({ pressed }) => [s.star, pressed && s.pressed, locked && s.locked]}
            >
              {n === 0 ? (
                <Text style={s.clear}>☆</Text>
              ) : (
                <>
                  <Text style={s.starNumber}>{n}</Text>
                  <Text style={s.starIcon}>★</Text>
                </>
              )}
            </Pressable>
          ))}
        </View>
        <IconButton
          icon="⚑"
          label={allFlagged ? t('unflag_selected_photos') : t('flag_selected_photos')}
          active={allFlagged}
          tint={colors.flagged}
          disabled={locked}
          onPress={() => onAction({ type: 'flag', value: !allFlagged })}
        />
        <IconButton
          icon="✕"
          label={allRejected ? t('unreject_selected_photos') : t('reject_selected_photos')}
          active={allRejected}
          tint={colors.rejected}
          disabled={locked}
          onPress={() => onAction({ type: 'reject', value: !allRejected })}
        />
      </View>

      <View style={s.row}>
        <Button
          label={t('paste_look')}
          variant="secondary"
          disabled={locked || !onPasteLook}
          onPress={onPasteLook}
          style={s.grow}
        />
        {onExport ? (
          <Button label={t('export_photos')} variant="secondary" disabled={locked} onPress={onExport} style={s.grow} />
        ) : null}
      </View>
    </View>
  );
}

function TextButton({
  label,
  onPress,
  disabled,
}: {
  label: string;
  onPress: () => void;
  disabled?: boolean;
}) {
  return (
    <Pressable
      role="button"
      aria-disabled={disabled}
      disabled={disabled}
      onPress={onPress}
      style={[s.textBtn, disabled && s.locked]}
    >
      <Text style={s.textBtnLabel}>{label}</Text>
    </Pressable>
  );
}

const s = StyleSheet.create({
  wrap: {
    backgroundColor: colors.surface,
    borderTopWidth: 1,
    borderTopColor: colors.border,
    paddingHorizontal: spacing.md,
    paddingBottom: spacing.md,
    gap: spacing.sm,
  },
  head: { flexDirection: 'row', alignItems: 'center' },
  count: { ...typography.label, color: colors.text, flex: 1 },
  textBtn: { minHeight: HIT_SIZE, paddingHorizontal: spacing.sm, justifyContent: 'center' },
  textBtnLabel: { ...typography.label, color: colors.accent },

  row: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs },
  grow: { flex: 1 },
  stars: { flex: 1, flexDirection: 'row' },
  star: {
    flex: 1,
    height: HIT_SIZE,
    flexDirection: 'row',
    gap: 1,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: radius.sm,
  },
  starNumber: { ...typography.label, color: colors.text },
  starIcon: { fontSize: 14, color: colors.warning },
  clear: { fontSize: 20, color: colors.textMuted },
  pressed: { opacity: 0.6, backgroundColor: colors.surfaceRaised },
  locked: { opacity: 0.35 },
});
