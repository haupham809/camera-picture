import { t } from '../../i18n';
import { useState } from 'react';
import { StyleSheet, Text, View } from 'react-native';
import type { ReferenceLookState } from '../../state/referenceLook';
import { Button, Card, Notice, SectionLabel } from '../../ui/components';
import { Slider } from '../../ui/Slider';
import { colors, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';

/** Dữ liệu và thao tác phần "Khớp màu theo ảnh mẫu" trong màn hình preset. */
export interface ReferenceLookActions {
  state: ReferenceLookState;
  /** Bản này có hộp chọn ảnh không (iOS: ImageExport.pickImage). */
  canPick: boolean;
  /** Có ảnh đang mở để áp preset vừa tạo không. */
  canApply?: boolean;
  onPickSource: () => void;
  onPickReference: () => void;
  onStrengthChange: (v: number) => void;
  onSubmit: (name: string) => void;
  onReset: () => void;
  onApply?: () => Promise<void> | void;
  onUseForNewShots?: () => Promise<void> | void;
}

/** Tên preset gợi ý theo giờ máy, vì không bắt người dùng gõ tên ở bước này. */
function defaultName(): string {
  const now = new Date();
  const hh = String(now.getHours()).padStart(2, '0');
  const mm = String(now.getMinutes()).padStart(2, '0');
  return t('reference_look_default_name', { p0: `${hh}:${mm}` });
}

export function ReferenceLookSection({ look }: { look?: ReferenceLookActions }) {
  const { busy: applying, error: applyError, run } = useAction();
  const [applied, setApplied] = useState<'photo' | 'new' | null>(null);
  if (!look || !look.state.available) return null;
  const { source, reference, strength, busy, result, error } = look.state;
  const apply = (kind: 'photo' | 'new', fn: () => Promise<void> | void) =>
    void run(async () => {
      await fn();
      setApplied(kind);
    });

  return (
    <Card style={s.card}>
      <SectionLabel>{t('reference_look_title')}</SectionLabel>
      <Text style={s.body}>{t('reference_look_help')}</Text>

      {result ? (
        <View style={s.result}>
          <Text style={s.resultTitle}>{t('reference_look_result', { p0: result.preset.name })}</Text>
          <Text style={s.meta}>
            {t('reference_look_distance', {
              p0: result.metrics.before.toFixed(3),
              p1: result.metrics.after.toFixed(3),
            })}
          </Text>
          {look.onApply && look.canApply ? (
            <Button
              label={t('reference_look_apply_now')}
              loading={applying}
              onPress={() => apply('photo', () => look.onApply!())}
            />
          ) : null}
          {look.onUseForNewShots ? (
            <Button
              label={t('reference_look_use_new')}
              variant="secondary"
              disabled={applying}
              onPress={() => apply('new', () => look.onUseForNewShots!())}
            />
          ) : null}
          {applyError ? <Notice tone="danger">{applyError}</Notice> : null}
          {applied ? (
            <Notice tone="info">
              {applied === 'photo' ? t('reference_look_applied') : t('reference_look_new_shots_set')}
            </Notice>
          ) : null}
          <Button
            label={t('reference_look_again')}
            variant="ghost"
            disabled={busy || applying}
            onPress={() => {
              setApplied(null);
              look.onReset();
            }}
          />
        </View>
      ) : !look.canPick ? (
        <Text style={s.caption}>{t('this_build_cannot_pick_photos_from_the_library_o')}</Text>
      ) : (
        <>
          <View style={s.pickRow}>
            <Text style={s.pickLabel}>
              {`${t('reference_look_source')}: ${source ? t('reference_look_chosen') : t('reference_look_not_chosen')}`}
            </Text>
            <Button
              label={source ? t('reference_look_change_source') : t('reference_look_choose_source')}
              variant="secondary"
              disabled={busy}
              onPress={look.onPickSource}
            />
          </View>
          <View style={s.pickRow}>
            <Text style={s.pickLabel}>
              {`${t('reference_look_reference')}: ${reference ? t('reference_look_chosen') : t('reference_look_not_chosen')}`}
            </Text>
            <Button
              label={reference ? t('reference_look_change_reference') : t('reference_look_choose_reference')}
              variant="secondary"
              disabled={busy}
              onPress={look.onPickReference}
            />
          </View>
          <Slider label={t('reference_look_strength')} value={strength} onChange={look.onStrengthChange} />
          {error ? <Notice tone="danger">{error}</Notice> : null}
          <Button
            label={busy ? t('reference_look_creating') : t('reference_look_create')}
            loading={busy}
            onPress={() => look.onSubmit(defaultName())}
          />
        </>
      )}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
  caption: { ...typography.caption, lineHeight: 17 },
  pickRow: { gap: spacing.sm },
  pickLabel: { ...typography.caption, color: colors.text },
  result: { gap: spacing.sm },
  resultTitle: { ...typography.body, fontWeight: '600', color: colors.text },
  meta: { ...typography.caption, color: colors.textMuted },
});
