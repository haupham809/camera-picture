import { t } from '../i18n';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type { AuditEvent } from '../api/client';
import { auditDetail, auditLabel, formatAuditTime } from '../state/audit';
import { Button, Card, Notice, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';

/** Dữ liệu và thao tác phần "Nhật ký hoạt động". App nối vào state/audit.ts. */
export interface AuditActions {
  events: readonly AuditEvent[];
  loading: boolean;
  loadingMore: boolean;
  loaded: boolean;
  hasMore: boolean;
  /** false khi máy chủ chưa bật endpoint — ẩn cả phần. */
  available: boolean;
  /** Câu lỗi đã dịch cho người dùng; null khi không lỗi. */
  error?: string | null;
  onRetry: () => void;
  onLoadMore: () => void;
}

/**
 * Phần "Nhật ký hoạt động" trong Cài đặt.
 *
 * Chỉ hiện những gì máy chủ ghi: mã hoạt động, mục tiêu và metadata an toàn. Không
 * có mật khẩu, mã xác thực, token hay email — và giao diện không cố suy ra chúng.
 */
export function AuditSection({ audit }: { audit: AuditActions | null }) {
  if (!audit || !audit.available) return null;
  const { events, loading, loadingMore, loaded, hasMore, error } = audit;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('activity_log')}</SectionLabel>
      <Text style={s.body}>
        {t('important_account_actions_sign_in_two_factor_aut')}</Text>

      {error ? <Notice tone="danger">{error}</Notice> : null}
      {(loading || !loaded) && !error ? <ActivityIndicator color={colors.textMuted} /> : null}

      {!loading && loaded && events.length === 0 && !error ? (
        <Notice tone="info">{t('no_activity_recorded_yet')}</Notice>
      ) : null}

      {events.map(e => {
        const detail = auditDetail(e);
        return (
          <View key={e.id} style={s.row}>
            <View style={s.rowText}>
              <Text style={s.label}>{auditLabel(e.action)}</Text>
              {detail ? <Text style={s.detail}>{detail}</Text> : null}
            </View>
            <Text style={s.time}>{formatAuditTime(e.createdAt)}</Text>
          </View>
        );
      })}

      {error && events.length === 0 ? (
        <Button label={t('try_again')} variant="secondary" onPress={audit.onRetry} />
      ) : null}
      {hasMore ? (
        <Button
          label={t('load_more')}
          variant="secondary"
          loading={loadingMore}
          disabled={loading}
          onPress={audit.onLoadMore}
        />
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
  row: { flexDirection: 'row', alignItems: 'flex-start', gap: spacing.md },
  rowText: { flex: 1, gap: 2 },
  label: { ...typography.body, color: colors.text },
  detail: { ...typography.caption, color: colors.textMuted },
  time: { ...typography.mono, fontSize: 11, color: colors.textMuted, marginTop: 2 },
});
