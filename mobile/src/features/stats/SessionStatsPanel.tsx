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
            <Button label="Thử lại" variant="secondary" onPress={onRetry} />
          </View>
        ) : (
          <Text style={s.muted}>{loading || !loaded ? 'Đang tải thống kê…' : 'Chưa có thống kê.'}</Text>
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
          <Button label="Thử lại" variant="secondary" onPress={onRetry} />
        </View>
      ) : null}

      <Card style={s.gap}>
        <Text style={s.title}>Tổng quan</Text>
        {stats.total === 0 ? (
          <Text style={s.muted}>Buổi chụp chưa có ảnh nào.</Text>
        ) : (
          <>
            <View style={s.keepRow}>
              <Text style={s.keepRate}>{formatKeepRate(stats.keepRate)}</Text>
              <View style={s.keepMain}>
                <Text style={s.keepTitle}>{`Giữ ${stats.kept}/${stats.total} ảnh`}</Text>
                <Text style={s.muted}>{`Đã loại ${stats.rejected} · Gắn cờ ${stats.flagged}`}</Text>
              </View>
            </View>
            <Text style={s.hint}>
              Giữ = ảnh chưa xoá và không bị đánh dấu loại. Số sao và cờ không làm ảnh bị loại.
            </Text>
          </>
        )}
      </Card>

      <BarSection title="Theo số sao" buckets={stats.byRating} labelOf={ratingLabel} emptyText="Chưa có ảnh." />
      <BarSection title="Theo giờ chụp (UTC)" buckets={hourRows} labelOf={hourLabel} emptyText="Chưa có ảnh." />
      <BarSection title="Theo ống kính" buckets={stats.byLens} emptyText="Chưa có ảnh nào báo ống kính." />
      <BarSection title="Theo tiêu cự" buckets={stats.byFocal} emptyText="Chưa có ảnh nào báo tiêu cự." />
      <BarSection title="Theo ISO" buckets={stats.byISO} emptyText="Chưa có ảnh nào báo ISO." />
      <BarSection
        title="Theo tốc độ màn trập"
        buckets={stats.byShutter}
        emptyText="Chưa có ảnh nào báo tốc độ."
      />

      <Card style={[s.gap, missingAny ? s.missingCard : null]}>
        <Text style={s.sectionTitle}>Ảnh thiếu EXIF / thông số</Text>
        {missing.map(r => (
          <View key={r.key} style={s.row}>
            <Text style={s.label}>{r.label}</Text>
            <Text style={[s.count, r.count > 0 && s.countWarn]}>{`${r.count} ảnh`}</Text>
          </View>
        ))}
        <Text style={s.hint}>
          Các dòng đếm độc lập: một ảnh có thể thiếu nhiều thông số. Ảnh thiếu không được đoán giá trị.
        </Text>
      </Card>

      {loading ? <Text style={s.muted}>Đang làm mới…</Text> : null}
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
