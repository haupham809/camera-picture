import { t } from '../../i18n';
import { ScrollView, StyleSheet, Text, View } from 'react-native';
import type { SessionStats, StatBucket } from '../../api/client';
import { Button, Card, Notice } from '../../ui/components';
import { colors, spacing, typography } from '../../ui/theme';
import {
  activeHours,
  barWidth,
  formatKeepRate,
  hasMissing,
  hourLabel,
  maxBucketCount,
  missingRows,
  ratingLabel,
} from './model';

/**
 * Thống kê buổi chụp — thuần trình bày, nhận dữ liệu đã tổng hợp từ server.
 *
 * Biểu đồ là thanh ngang bằng View (không thêm thư viện biểu đồ): mục đích là so
 * tỉ lệ nhanh giữa ống kính/ISO/tốc/giờ, còn số chính xác luôn in ngay cạnh thanh.
 * Ảnh thiếu EXIF có khung riêng thay vì bị ẩn hay đoán thành một giá trị.
 */
export function SessionStatsPanel({
  stats,
  loading,
  loaded,
  error,
  onRetry,
}: {
  stats: SessionStats | null;
  loading: boolean;
  loaded: boolean;
  error: string | null;
  onRetry: () => void;
}) {
  if (!stats) {
    return (
      <View style={s.center}>
        {error ? (
          <View style={s.gap}>
            <Notice tone="danger">{error}</Notice>
            <Button label={t('try_again')} variant="secondary" onPress={onRetry} />
          </View>
        ) : (
          <Text style={s.muted}>{loading || !loaded ? t('loading_stats') : t('no_statistics_yet')}</Text>
        )}
      </View>
    );
  }

  const hourRows = activeHours(stats.byHour);
  const missing = missingRows(stats.missing);
  const missingAny = hasMissing(stats.missing);
  return (
    <ScrollView contentContainerStyle={s.content}>
      {error ? (
        <View style={s.gap}>
          <Notice tone="danger">{error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={onRetry} />
        </View>
      ) : null}

      <Card style={s.gap}>
        <Text style={s.title}>{t('overview')}</Text>
        {stats.total === 0 ? (
          <Text style={s.muted}>{t('this_session_has_no_photos_yet')}</Text>
        ) : (
          <>
            <View style={s.keepRow}>
              <Text style={s.keepRate}>{formatKeepRate(stats.keepRate)}</Text>
              <View style={s.keepMain}>
                <Text style={s.keepTitle}>{t('kept_p0_p1_photos', { p0: stats.kept, p1: stats.total })}</Text>
                <Text style={s.muted}>{t('rejected_p0_flagged_p1', { p0: stats.rejected, p1: stats.flagged })}</Text>
              </View>
            </View>
            <Text style={s.hint}>
              {t('kept_photos_not_deleted_and_not_marked_rejected')}</Text>
          </>
        )}
      </Card>

      <BarSection title={t('by_rating')} buckets={stats.byRating} labelOf={ratingLabel} emptyText={t('no_photos')} />
      <BarSection title={t('by_capture_hour_utc')} buckets={hourRows} labelOf={hourLabel} emptyText={t('no_photos')} />
      <BarSection title={t('by_lens')} buckets={stats.byLens} emptyText={t('no_photos_report_a_lens')} />
      <BarSection title={t('by_focal_length')} buckets={stats.byFocal} emptyText={t('no_photos_report_a_focal_length')} />
      <BarSection title="Theo ISO" buckets={stats.byISO} emptyText={t('no_photos_report_iso')} />
      <BarSection
        title={t('by_shutter_speed')}
        buckets={stats.byShutter}
        emptyText={t('no_photos_report_shutter_speed')}
      />

      <Card style={[s.gap, missingAny ? s.missingCard : null]}>
        <Text style={s.sectionTitle}>{t('photos_missing_exif_metadata')}</Text>
        {missing.map(r => (
          <View key={r.key} style={s.row}>
            <Text style={s.label}>{r.label}</Text>
            <Text style={[s.count, r.count > 0 && s.countWarn]}>{t('p0_photos', { p0: r.count })}</Text>
          </View>
        ))}
        <Text style={s.hint}>
          {t('rows_count_independently_one_photo_can_miss_seve')}</Text>
      </Card>

      {loading ? <Text style={s.muted}>{t('refreshing')}</Text> : null}
    </ScrollView>
  );
}

function BarSection({
  title,
  buckets,
  labelOf = v => v,
  emptyText,
}: {
  title: string;
  buckets: readonly StatBucket[];
  labelOf?: (value: string) => string;
  emptyText: string;
}) {
  const rows = buckets.filter(b => b.count > 0);
  const max = maxBucketCount(rows);
  return (
    <Card style={s.gap}>
      <Text style={s.sectionTitle}>{title}</Text>
      {rows.length === 0 ? (
        <Text style={s.muted}>{emptyText}</Text>
      ) : (
        rows.map(b => (
          <View key={b.value} style={s.barRow}>
            <View style={s.barHead}>
              <Text style={s.label} numberOfLines={1}>
                {labelOf(b.value)}
              </Text>
              <Text style={s.count}>{b.count}</Text>
            </View>
            <View style={s.barTrack}>
              <View style={[s.barFill, { width: barWidth(b.count, max) }]} />
            </View>
          </View>
        ))
      )}
    </Card>
  );
}

const s = StyleSheet.create({
  content: { padding: spacing.lg, gap: spacing.lg, paddingBottom: spacing.xxl },
  center: { flex: 1, alignItems: 'center', justifyContent: 'center', padding: spacing.lg },
  gap: { gap: spacing.sm },
  title: { ...typography.heading },
  sectionTitle: { ...typography.label, textTransform: 'uppercase', letterSpacing: 0.6 },
  keepRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.lg },
  keepRate: { fontSize: 32, fontWeight: '700', color: colors.success },
  keepMain: { flex: 1, gap: 2 },
  keepTitle: { ...typography.body, fontWeight: '600' },
  muted: { ...typography.caption, lineHeight: 18 },
  hint: { ...typography.caption, lineHeight: 18, color: colors.textFaint },
  barRow: { gap: spacing.xs },
  barHead: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  row: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: spacing.sm },
  label: { ...typography.body, flexShrink: 1 },
  count: { ...typography.mono },
  countWarn: { color: colors.warning },
  barTrack: { height: 8, borderRadius: 4, backgroundColor: colors.surfaceRaised, overflow: 'hidden' },
  barFill: { height: 8, borderRadius: 4, backgroundColor: colors.accent },
  missingCard: { borderColor: colors.warning + '55' },
});
