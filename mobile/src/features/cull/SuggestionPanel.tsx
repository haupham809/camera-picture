import { t } from '../../i18n';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, Card, EmptyState, Notice, Pill, SectionLabel } from '../../ui/components';
import { colors, radius, spacing, typography } from '../../ui/theme';
import type { BurstGroup, CullingReport } from '../api';
import { ErrorText, PanelHeader, Thumb } from '../widgets';
import type { CullAction } from './selection';
import { flaggedImages, flagLabels, rejectable, type CullState } from './suggestions';

export interface SuggestionShot extends CullState {
  id: string;
  filename: string;
  uri: string;
}

/**
 * Gợi ý chọn ảnh.
 *
 * Hai điều không được phá: (1) không có gì tự áp dụng, mọi thay đổi đều qua một lần
 * chạm có ghi rõ sẽ làm gì với mấy ảnh; (2) không gọi đây là "AI" — nó đo độ nét và
 * độ sáng, không nhìn ra khuôn mặt hay biểu cảm. Nói quá lên thì người dùng sẽ tin
 * nó đã kiểm tra ai nhắm mắt, và giao nhầm ảnh.
 */
export function SuggestionPanel({
  report,
  shotOf,
  onAnalyze,
  analyzing,
  error,
  onAction,
}: {
  /** null khi chưa phân tích lần nào. */
  report: CullingReport | null;
  shotOf: (id: string) => SuggestionShot | undefined;
  onAnalyze: () => void;
  analyzing?: boolean;
  error?: string | null;
  onAction: (imageIds: string[], action: CullAction) => void;
}) {
  const st = report?.status;
  const groups = (report?.groups ?? []).filter(g => g.imageIds.length > 1);
  const flagged = flaggedImages(report?.images ?? []).filter(i => shotOf(i.imageId));
  const busy = analyzing || (st?.pending ?? 0) > 0;

  return (
    <ScrollView style={s.wrap} contentContainerStyle={s.content}>
      <PanelHeader
        title={t('culling_suggestions')}
        subtitle={st ? statusText(st) : t('compare_consecutive_photos_and_find_ones_that_ma')}
      >
        <Button
          label={busy ? t('analyzing') : report ? t('analyze_again') : t('analyze')}
          variant={report ? 'secondary' : 'primary'}
          disabled={busy}
          onPress={onAnalyze}
        />
      </PanelHeader>

      <Notice tone="info">
        {t('these_are_only_suggestions_based_on_measured_sha')}</Notice>
      {error ? <ErrorText>{error}</ErrorText> : null}

      {report && !busy && groups.length === 0 && flagged.length === 0 ? (
        <EmptyState
          icon="✓"
          title={t('no_suggestions')}
          body={t('no_similar_bursts_or_blurry_badly_exposed_photos')}
        />
      ) : null}

      {groups.length > 0 ? (
        <View style={s.section}>
          <SectionLabel>{t('similar_burst_p0', { p0: groups.length })}</SectionLabel>
          {groups.map(g => (
            <GroupCard key={g.id} group={g} shotOf={shotOf} onAction={onAction} />
          ))}
        </View>
      ) : null}

      {flagged.length > 0 ? (
        <View style={s.section}>
          <SectionLabel>{t('worth_reviewing_p0', { p0: flagged.length })}</SectionLabel>
          {flagged.map(i => {
            const shot = shotOf(i.imageId)!;
            return (
              <View key={i.imageId} style={s.row}>
                <Thumb uri={shot.uri} size={56} />
                <View style={s.rowMain}>
                  <Text style={s.name}>{shot.filename}</Text>
                  <View style={s.pills}>
                    {flagLabels(i.flags).map(l => (
                      <Pill key={l} label={l} tone="warning" />
                    ))}
                  </View>
                </View>
                <Button
                  label={shot.rejected ? t('unreject') : t('reject')}
                  variant={shot.rejected ? 'secondary' : 'danger'}
                  onPress={() => onAction([i.imageId], { type: 'reject', value: !shot.rejected })}
                />
              </View>
            );
          })}
        </View>
      ) : null}
    </ScrollView>
  );
}

function GroupCard({
  group,
  shotOf,
  onAction,
}: {
  group: BurstGroup;
  shotOf: (id: string) => SuggestionShot | undefined;
  onAction: (imageIds: string[], action: CullAction) => void;
}) {
  // Người dùng được đổi tấm giữ lại: máy chỉ biết tấm nào nét hơn, không biết tấm
  // nào cười đẹp hơn.
  const [picked, setPicked] = useState<string | null>(null);
  const keepId = picked ?? group.bestImageId;
  const keep = shotOf(keepId);
  const others = rejectable(group, keepId, shotOf);
  const spared = group.imageIds.filter(id => {
    const st = shotOf(id);
    return id !== keepId && st && !st.rejected && !others.includes(id);
  }).length;

  return (
    <Card style={s.card}>
      <View role="radiogroup" aria-label={t('choose_the_one_to_keep')} style={s.clip}>
        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.frames}>
          {group.imageIds.map(id => {
            const shot = shotOf(id);
            if (!shot) return null;
            const active = id === keepId;
            const best = id === group.bestImageId;
            return (
              <Pressable
                key={id}
                role="radio"
                aria-checked={active}
                aria-label={`${shot.filename}${best ? t('suggested_keep') : ''}${shot.rejected ? t('rejected_2') : ''}${shot.flagged ? t('flagged_3') : ''}`}
                onPress={() => setPicked(id)}
                style={s.frame}
              >
                <View style={[s.frameImg, active && s.frameOn, shot.rejected && s.dim]}>
                  <Thumb uri={shot.uri} size={84} />
                </View>
                <Text style={[s.frameLabel, best && s.frameBest]} numberOfLines={1}>
                  {shot.rejected ? t('rejected') : best ? t('suggested_keep_2') : shot.flagged ? t('flagged_2') : ' '}
                </Text>
              </Pressable>
            );
          })}
        </ScrollView>
      </View>

      {group.reasons.length > 0 ? (
        <Text style={s.reasons}>{t('why_suggested_p0', { p0: group.reasons.join(' · ') })}</Text>
      ) : null}
      {spared > 0 ? (
        <Text style={s.reasons}>{t('p0_photos_you_flagged_or_rated_will_be_kept_as_i', { p0: spared })}</Text>
      ) : null}

      <View style={s.actions}>
        <Button
          label={keep?.flagged ? t('flagged') : t('flag_this_photo')}
          variant="secondary"
          disabled={!keep || keep.flagged}
          onPress={() => onAction([keepId], { type: 'flag', value: true })}
          style={s.grow}
        />
        <Button
          label={others.length > 0 ? t('reject_the_other_p0', { p0: others.length }) : t('no_photos_left')}
          variant="danger"
          disabled={others.length === 0}
          onPress={() => onAction(others, { type: 'reject', value: true })}
          style={s.grow}
        />
      </View>
    </Card>
  );
}

function statusText(st: CullingReport['status']): string {
  const parts = [t('p0_photos_analyzed', { p0: st.done })];
  if (st.pending > 0) parts.push(t('p0_left', { p0: st.pending }));
  if (st.skipped > 0) parts.push(t('p0_photos_have_no_jpeg_to_measure', { p0: st.skipped }));
  if (st.failed > 0) parts.push(t('p0_photos_failed', { p0: st.failed }));
  return parts.join(' · ');
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  content: { padding: spacing.lg, gap: spacing.lg },
  section: { gap: spacing.sm },
  card: { gap: spacing.md, padding: spacing.md },
  clip: { overflow: 'hidden' },
  frames: { gap: spacing.sm },
  frame: { gap: spacing.xs, alignItems: 'center' },
  frameImg: {
    borderRadius: radius.sm,
    borderWidth: 2,
    borderColor: 'transparent',
    overflow: 'hidden',
  },
  frameOn: { borderColor: colors.accent },
  dim: { opacity: 0.4 },
  frameLabel: { ...typography.caption, fontSize: 11 },
  frameBest: { color: colors.success },
  reasons: { ...typography.caption, lineHeight: 18 },
  actions: { flexDirection: 'row', gap: spacing.sm },
  grow: { flex: 1, paddingHorizontal: spacing.sm },
  row: { flexDirection: 'row', alignItems: 'center', gap: spacing.md },
  rowMain: { flex: 1, gap: spacing.xs },
  name: { ...typography.body, fontSize: 14 },
  pills: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.xs },
});
