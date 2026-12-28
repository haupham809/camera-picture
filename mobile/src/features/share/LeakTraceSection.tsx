import { t } from '../../i18n';
import { StyleSheet, Text, View } from 'react-native';
import type { LeakTraceShare } from '../api';
import { leakTraceStatusLabel, type LeakTraceState } from '../../state/leakTrace';
import { Button, Card, Notice, SectionLabel } from '../../ui/components';
import { colors, spacing, typography } from '../../ui/theme';

/** Dữ liệu và thao tác phần "Truy vết ảnh rò rỉ". ShareScreen nối vào state/leakTrace.ts. */
export interface LeakTraceActions {
  state: LeakTraceState;
  canPick: boolean;
  onRun: () => void;
}

function FoundShare({ share }: { share: LeakTraceShare }) {
  return (
    <View style={s.result}>
      <Text style={s.resultTitle}>{t('matching_link_found')}</Text>
      <Text style={s.row}>
        <Text style={s.key}>{t('title')}</Text>
        {share.title.trim() || t('no_title')}
      </Text>
      <Text style={s.row}>
        <Text style={s.key}>{t('status')}</Text>
        {leakTraceStatusLabel(share.status)}
      </Text>
      <Text style={s.row} selectable>
        <Text style={s.key}>Link: </Text>
        {share.id}
      </Text>
      <Text style={s.row} selectable>
        <Text style={s.key}>{t('session')}</Text>
        {share.sessionId}
      </Text>
    </View>
  );
}

/**
 * Phần "Truy vết ảnh rò rỉ" trong màn hình chia sẻ.
 *
 * Chỉ gửi ảnh lên để máy chủ đọc dấu chìm vô hình; không hiện mã chìm, không lưu
 * ảnh. Kết quả nói rõ tìm thấy link nào (kể cả link đã thu hồi/hết hạn) hoặc
 * không tìm thấy dấu.
 */
export function LeakTraceSection({ trace }: { trace?: LeakTraceActions }) {
  if (!trace || !trace.state.available) return null;
  const { busy, found, notFound, error } = trace.state;
  return (
    <Card style={s.card}>
      <SectionLabel>{t('photo_leak_trace')}</SectionLabel>
      <Text style={s.body}>
        {t('choose_a_photo_a_client_sent_or_one_that_leaked')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {found ? <FoundShare share={found} /> : null}
      {notFound ? <Notice tone="info">{t('no_trace_marker_found_in_this_photo')}</Notice> : null}
      {!found && !notFound ? (
        trace.canPick ? (
          <Button
            label={busy ? t('checking') : t('choose_a_suspected_leak_photo')}
            variant="secondary"
            loading={busy}
            onPress={trace.onRun}
          />
        ) : (
          <Text style={s.caption}>
            {t('this_build_cannot_pick_photos_from_the_library_o')}</Text>
        )
      ) : trace.canPick ? (
        <Button
          label={t('check_another_photo')}
          variant="secondary"
          loading={busy}
          onPress={trace.onRun}
        />
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
  caption: { ...typography.caption, lineHeight: 17 },
  result: {
    gap: spacing.xs,
    backgroundColor: colors.surfaceRaised,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: 10,
    padding: spacing.md,
  },
  resultTitle: { ...typography.body, fontWeight: '600', color: colors.text },
  row: { ...typography.caption, color: colors.text, lineHeight: 18 },
  key: { color: colors.textMuted },
});
