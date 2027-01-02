import { t } from '../i18n';
import { useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type { StudioReport, StudioReportGroupBy } from '../features/api';
import { formatVnd } from '../state/photoOrders';
import { bookingStatusKey } from '../state/booking';
import { errorText } from '../state/messages';
import {
  barPercent, bucketLabel, maxBucketRevenue, REPORT_RANGE_KINDS, reportRangeText,
  serviceKindText, type ReportRangeKind,
} from '../state/studioReports';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';

export interface StudioReportsActions {
  ownerId: string | null;
  rangeKind: ReportRangeKind;
  from: string;
  to: string;
  groupBy: StudioReportGroupBy;
  customFrom: string;
  customTo: string;
  loading: boolean;
  loaded: boolean;
  report: StudioReport | null;
  error: string | null;
  onSelectRange: (kind: ReportRangeKind) => void;
  onSetCustomFrom: (value: string) => void;
  onSetCustomTo: (value: string) => void;
  onApplyCustom: () => void;
  onReload: () => void;
  /** Vắng khi bản build không có module tải file → ẩn nút CSV. */
  onDownloadCsv?: () => Promise<void>;
}

function SummaryTile({ label, value, hint }: { label: string; value: string; hint: string }) {
  return (
    <View style={s.tile}>
      <Text style={s.tileLabel}>{label}</Text>
      <Text style={s.tileValue}>{value}</Text>
      <Text style={s.tileHint}>{hint}</Text>
    </View>
  );
}

function RevenueChart({ report }: { report: StudioReport }) {
  const max = maxBucketRevenue(report);
  if (max <= 0) return <Text style={s.caption}>{t('reports_chart_empty')}</Text>;
  return (
    <View>
      <View style={s.chart}>
        {report.series.map(b => {
          const pct = barPercent(b.revenue, max);
          return (
            <View
              key={b.bucket}
              style={s.barSlot}
              accessibilityLabel={t('reports_chart_bar', { p0: b.bucket, p1: formatVnd(b.revenue) })}
            >
              <View style={[s.bar, { height: pct > 0 ? Math.max(2, (pct / 100) * CHART_HEIGHT) : 0 }]} />
            </View>
          );
        })}
      </View>
      <View style={s.barLabels}>
        {report.series.map(b => (
          <Text key={b.bucket} style={s.barLabel} numberOfLines={1}>
            {bucketLabel(b.bucket, report.groupBy)}
          </Text>
        ))}
      </View>
    </View>
  );
}

const CHART_HEIGHT = 96;

/**
 * Khu "Báo cáo doanh thu" trong Cài đặt, chỉ hiện cho chủ studio: chọn khoảng
 * (tháng này/trước/quý/tuỳ chọn), tổng quan, biểu đồ cột bằng View, bảng theo
 * cỡ in/dịch vụ/gói và tải CSV. Số liệu theo UTC, không phải kế toán chính thức.
 */
export function StudioReportsSection({ reports }: { reports: StudioReportsActions }) {
  const [csvBusy, setCsvBusy] = useState(false);
  const [csvError, setCsvError] = useState<string | null>(null);
  const report = reports.report;
  const summary = report?.summary;

  const download = async () => {
    if (!reports.onDownloadCsv || csvBusy) return;
    setCsvBusy(true);
    setCsvError(null);
    try {
      await reports.onDownloadCsv();
    } catch (e) {
      setCsvError(errorText(e));
    } finally {
      setCsvBusy(false);
    }
  };

  return (
    <Card style={s.card}>
      <SectionLabel>{t('reports_section')}</SectionLabel>
      <Notice tone="info">{t('reports_intro')}</Notice>

      <View style={s.ranges}>
        {REPORT_RANGE_KINDS.map(kind => (
          <Button
            key={kind}
            label={reportRangeText(kind)}
            variant={reports.rangeKind === kind ? 'primary' : 'secondary'}
            onPress={() => reports.onSelectRange(kind)}
          />
        ))}
      </View>

      {reports.rangeKind === 'custom' ? (
        <View style={s.custom}>
          <Field label={t('reports_custom_from')}>
            <Input
              value={reports.customFrom}
              onChangeText={reports.onSetCustomFrom}
              placeholder="2026-12-01"
              autoCapitalize="none"
              autoCorrect={false}
              accessibilityLabel={t('reports_custom_from')}
            />
          </Field>
          <Field label={t('reports_custom_to')}>
            <Input
              value={reports.customTo}
              onChangeText={reports.onSetCustomTo}
              placeholder="2026-12-31"
              autoCapitalize="none"
              autoCorrect={false}
              accessibilityLabel={t('reports_custom_to')}
            />
          </Field>
          <Button label={t('reports_custom_apply')} variant="secondary" onPress={reports.onApplyCustom} />
        </View>
      ) : null}

      {reports.error ? <Notice tone="danger">{reports.error}</Notice> : null}

      <View style={s.head}>
        <Text style={s.caption}>{`${reports.from} → ${reports.to}`}</Text>
        <Button label={t('reports_refresh')} variant="secondary" loading={reports.loading} onPress={reports.onReload} />
      </View>

      {reports.loading && !report ? <ActivityIndicator color={colors.textMuted} /> : null}
      {!reports.loading && reports.loaded && !report ? <Text style={s.caption}>{t('reports_empty')}</Text> : null}

      {report && summary ? (
        <>
          <SectionLabel>{t('reports_summary_section')}</SectionLabel>
          <View style={s.grid}>
            <SummaryTile
              label={t('reports_revenue_received')}
              value={t('payment_amount_vnd', { p0: formatVnd(summary.revenueReceived) })}
              hint={t('reports_revenue_hint', { p0: summary.revenueOrders })}
            />
            <SummaryTile
              label={t('reports_amount_due')}
              value={t('payment_amount_vnd', { p0: formatVnd(summary.amountDue) })}
              hint={t('reports_amount_due_hint', { p0: summary.unpaidOrders })}
            />
            <SummaryTile
              label={t('reports_deposits_received')}
              value={t('payment_amount_vnd', { p0: formatVnd(summary.depositsReceived) })}
              hint={t('reports_deposits_hint', { p0: summary.depositsCount })}
            />
            <SummaryTile
              label={t('reports_new_orders')}
              value={String(summary.newOrders)}
              hint={t('reports_new_orders_hint', { p0: formatVnd(summary.newOrderValue) })}
            />
            <SummaryTile
              label={t('reports_avg_order')}
              value={t('payment_amount_vnd', { p0: formatVnd(summary.avgOrderValue) })}
              hint={t('reports_avg_order_hint')}
            />
            <SummaryTile
              label={t('reports_expected_remaining')}
              value={t('payment_amount_vnd', { p0: formatVnd(summary.bookingExpectedRemaining) })}
              hint={t('reports_expected_remaining_hint', { p0: summary.bookingRequests })}
            />
          </View>

          <SectionLabel>{t('reports_booking_status_section')}</SectionLabel>
          <View style={s.rows}>
            {(['pending', 'confirmed', 'completed', 'cancelled'] as const).map(st => (
              <Text key={st} style={s.caption}>
                {t('reports_booking_status_row', {
                  p0: t(bookingStatusKey(st)),
                  p1: report.bookings.byStatus[st],
                })}
              </Text>
            ))}
          </View>

          <SectionLabel>{t('reports_chart_section')}</SectionLabel>
          <RevenueChart report={report} />

          <SectionLabel>{t('reports_by_size_section')}</SectionLabel>
          {report.bySize.length === 0 ? (
            <Text style={s.caption}>{t('reports_by_size_empty')}</Text>
          ) : (
            <View style={s.rows}>
              {report.bySize.map(row => (
                <View key={`${row.key}|${row.label}|${row.widthMm}x${row.heightMm}`} style={s.tableRow}>
                  <Text style={s.rowName} numberOfLines={1}>{row.label || row.key}</Text>
                  <Text style={s.rowValue}>
                    {t('reports_size_qty', { p0: row.quantity, p1: formatVnd(row.amount) })}
                  </Text>
                </View>
              ))}
            </View>
          )}

          <SectionLabel>{t('reports_by_service_section')}</SectionLabel>
          <View style={s.rows}>
            {report.byService.map(row => (
              <View key={row.kind} style={s.tableRow}>
                <Text style={s.rowName}>{serviceKindText(row.kind)}</Text>
                <Text style={s.rowValue}>
                  {t('reports_service_qty', { p0: row.quantity, p1: formatVnd(row.amount) })}
                </Text>
              </View>
            ))}
          </View>

          <SectionLabel>{t('reports_by_package_section')}</SectionLabel>
          {report.byPackage.length === 0 ? (
            <Text style={s.caption}>{t('reports_by_package_empty')}</Text>
          ) : (
            <View style={s.rows}>
              {report.byPackage.map(row => (
                <View key={row.name} style={s.tableRow}>
                  <Text style={s.rowName} numberOfLines={1}>{row.name}</Text>
                  <Text style={s.rowValue}>
                    {t('reports_package_value', { p0: row.requests, p1: formatVnd(row.value) })}
                  </Text>
                </View>
              ))}
            </View>
          )}

          {reports.onDownloadCsv ? (
            <>
              <Button
                label={csvBusy ? t('reports_downloading_csv') : t('reports_download_csv')}
                variant="secondary"
                loading={csvBusy}
                onPress={() => void download()}
              />
              {csvError ? <Notice tone="danger">{csvError}</Notice> : null}
            </>
          ) : null}
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  ranges: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  custom: { gap: spacing.sm },
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: spacing.sm },
  caption: { ...typography.caption, lineHeight: 17 },
  grid: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  tile: {
    flexGrow: 1, flexBasis: '46%', gap: 2, padding: spacing.md, borderRadius: 10,
    borderWidth: 1, borderColor: colors.border, backgroundColor: colors.surfaceRaised,
  },
  tileLabel: { ...typography.label },
  tileValue: { ...typography.body, fontWeight: '700' },
  tileHint: { ...typography.caption },
  rows: { gap: spacing.xs },
  tableRow: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: spacing.sm },
  rowName: { ...typography.body, flex: 1 },
  rowValue: { ...typography.caption, color: colors.text },
  chart: { height: CHART_HEIGHT, flexDirection: 'row', alignItems: 'flex-end', gap: 2 },
  barSlot: { flex: 1, height: CHART_HEIGHT, justifyContent: 'flex-end', alignItems: 'stretch' },
  bar: { backgroundColor: colors.accent, borderRadius: 2 },
  barLabels: { flexDirection: 'row', gap: 2 },
  barLabel: { ...typography.caption, flex: 1, textAlign: 'center', fontSize: 9 },
});
