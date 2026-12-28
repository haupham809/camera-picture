import { t } from '../../i18n';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import type { BatchState } from '../../state/batchEditor';
import { colors, HIT_SIZE, spacing, typography } from '../../ui/theme';

/** Kết quả của lô vừa rồi: đã làm gì, ảnh nào hỏng, và đường lui. */
export function BatchNotice({
  batch: { message, progress, failed, undo },
  onUndo,
  onRetry,
  onDismiss,
}: {
  batch: BatchState;
  onUndo: () => void;
  onRetry: () => void;
  onDismiss: () => void;
}) {
  if (!progress && !message) return null;
  return (
    <View style={s.wrap}>
      <Text style={[s.text, failed.length > 0 && { color: colors.danger }]} aria-live="polite">
        {progress ? t('saving_p0_p1', { p0: progress.finished, p1: progress.total }) : message}
      </Text>
      {!progress && failed.length > 0 ? <TextButton label={t('try_again')} onPress={onRetry} /> : null}
      {!progress && undo.length > 0 ? <TextButton label={t('undo')} onPress={onUndo} /> : null}
      {!progress ? <TextButton label="✕" a11y={t('dismiss_notice')} onPress={onDismiss} /> : null}
    </View>
  );
}

function TextButton({ label, a11y, onPress }: { label: string; a11y?: string; onPress: () => void }) {
  return (
    <Pressable onPress={onPress} style={s.btn} role="button" aria-label={a11y ?? label}>
      <Text style={s.btnLabel}>{label}</Text>
    </Pressable>
  );
}

const s = StyleSheet.create({
  wrap: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingLeft: spacing.lg,
    paddingRight: spacing.sm,
    backgroundColor: colors.surfaceRaised,
  },
  text: { ...typography.label, flex: 1, color: colors.text, paddingVertical: spacing.sm },
  btn: { minHeight: HIT_SIZE, minWidth: 32, paddingHorizontal: spacing.sm, alignItems: 'center', justifyContent: 'center' },
  btnLabel: { ...typography.label, color: colors.accent },
});
