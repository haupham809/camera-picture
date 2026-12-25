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
        title="Gợi ý chọn ảnh"
        subtitle={st ? statusText(st) : 'So các ảnh chụp liên tiếp và tìm ảnh có thể mờ, sai sáng.'}
      >
        <Button
          label={busy ? 'Đang phân tích' : report ? 'Phân tích lại' : 'Phân tích'}
          variant={report ? 'secondary' : 'primary'}
          disabled={busy}
          onPress={onAnalyze}
        />
      </PanelHeader>

      <Notice tone="info">
        Đây chỉ là gợi ý, dựa trên độ nét và độ sáng đo được. Ứng dụng không nhận ra khuôn mặt hay ai
        đang nhắm mắt, và không tự thay đổi ảnh nào khi bạn chưa bấm.
      </Notice>
      {error ? <ErrorText>{error}</ErrorText> : null}

      {report && !busy && groups.length === 0 && flagged.length === 0 ? (
        <EmptyState
          icon="✓"
          title="Không có gợi ý nào"
          body="Không tìm thấy loạt ảnh giống nhau hay ảnh có dấu hiệu mờ, sai sáng."
        />
      ) : null}

      {groups.length > 0 ? (
        <View style={s.section}>
          <SectionLabel>{`Loạt ảnh giống nhau (${groups.length})`}</SectionLabel>
          {groups.map(g => (
            <GroupCard key={g.id} group={g} shotOf={shotOf} onAction={onAction} />
          ))}
        </View>
      ) : null}

      {flagged.length > 0 ? (
        <View style={s.section}>
          <SectionLabel>{`Nên xem lại (${flagged.length})`}</SectionLabel>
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
                  label={shot.rejected ? 'Bỏ loại' : 'Loại'}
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
      <View role="radiogroup" aria-label="Chọn tấm giữ lại" style={s.clip}>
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
                aria-label={`${shot.filename}${best ? ', gợi ý giữ' : ''}${shot.rejected ? ', đã loại' : ''}${shot.flagged ? ', có cờ' : ''}`}
                onPress={() => setPicked(id)}
                style={s.frame}
              >
                <View style={[s.frameImg, active && s.frameOn, shot.rejected && s.dim]}>
                  <Thumb uri={shot.uri} size={84} />
                </View>
                <Text style={[s.frameLabel, best && s.frameBest]} numberOfLines={1}>
                  {shot.rejected ? 'Đã loại' : best ? 'Gợi ý giữ' : shot.flagged ? 'Có cờ' : ' '}
                </Text>
              </Pressable>
            );
          })}
        </ScrollView>
      </View>

      {group.reasons.length > 0 ? (
        <Text style={s.reasons}>{`Vì sao gợi ý: ${group.reasons.join(' · ')}`}</Text>
      ) : null}
      {spared > 0 ? (
        <Text style={s.reasons}>{`${spared} tấm bạn đã gắn cờ hoặc chấm sao sẽ được giữ nguyên.`}</Text>
      ) : null}

      <View style={s.actions}>
        <Button
          label={keep?.flagged ? 'Đã gắn cờ' : 'Gắn cờ tấm này'}
          variant="secondary"
          disabled={!keep || keep.flagged}
          onPress={() => onAction([keepId], { type: 'flag', value: true })}
          style={s.grow}
        />
        <Button
          label={others.length > 0 ? `Loại ${others.length} tấm kia` : 'Không còn tấm nào'}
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
  const parts = [`${st.done} ảnh đã phân tích`];
  if (st.pending > 0) parts.push(`còn ${st.pending}`);
  if (st.skipped > 0) parts.push(`${st.skipped} ảnh chưa có bản JPEG để đo`);
  if (st.failed > 0) parts.push(`${st.failed} ảnh lỗi`);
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
