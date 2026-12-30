import { t } from '../i18n';
import { useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type {
  PaymentAwaitingOrder,
  PaymentImportResult,
  PaymentListFilter,
  PaymentMatchStatus,
  PaymentTransaction,
} from '../features/api';
import {
  importableCount, PAYMENT_FILTERS, paymentFilterText, paymentMatchText, paymentOutcomeText,
  paymentRowText, paymentSourceText, paymentTimeText,
} from '../state/photoPayments';
import { formatVnd } from '../state/photoOrders';
import { Button, Card, Field, Input, Notice, Pill, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';

export interface PhotoPaymentsSectionActions {
  transactions: readonly PaymentTransaction[];
  filter: PaymentListFilter;
  loading: boolean;
  loaded: boolean;
  loadError: string | null;
  csv: string;
  preview: PaymentImportResult | null;
  previewing: boolean;
  applying: boolean;
  error: string | null;
  lastApplied: PaymentImportResult | null;
  awaitingOrders: readonly PaymentAwaitingOrder[];
  awaitingLoading: boolean;
  awaitingLoaded: boolean;
  awaitingError: string | null;
  busyPaymentId: string | null;
  matchError: { paymentId: string; message: string } | null;
  onReload: () => void;
  onSetFilter: (filter: PaymentListFilter) => void;
  onSetCsv: (csv: string) => void;
  onPreview: () => void;
  onApply: () => void;
  onLoadAwaitingOrders: () => void;
  onMatch: (paymentId: string, orderId: string) => void;
}

const matchTone = (s: PaymentMatchStatus): 'success' | 'accent' | 'neutral' | 'warning' => {
  if (s === 'matched') return 'success';
  if (s === 'underpaid' || s === 'ambiguous') return 'warning';
  if (s === 'duplicate') return 'neutral';
  return 'accent';
};

function SummaryCounts({ result }: { result: PaymentImportResult }) {
  return (
    <View style={s.counts}>
      <Text style={s.caption}>{t('payment_total_rows', { p0: result.total })}</Text>
      <Text style={s.caption}>{t('payment_count_matched', { p0: result.matched })}</Text>
      <Text style={s.caption}>{t('payment_count_underpaid', { p0: result.underpaid })}</Text>
      <Text style={s.caption}>{t('payment_count_ambiguous', { p0: result.ambiguous })}</Text>
      <Text style={s.caption}>{t('payment_count_not_found', { p0: result.notFound })}</Text>
      <Text style={s.caption}>{t('payment_count_duplicate', { p0: result.duplicate })}</Text>
      <Text style={s.caption}>{t('payment_count_invalid', { p0: result.invalid })}</Text>
      {result.dryRun
        ? <Text style={s.caption}>{t('payment_importable', { p0: importableCount(result) })}</Text>
        : null}
    </View>
  );
}

function ResultRows({ result }: { result: PaymentImportResult }) {
  return (
    <View style={s.rows}>
      {result.rows.map(row => (
        <View key={`${row.line}-${row.externalId ?? ''}`} style={s.row}>
          <Text style={s.rowTitle}>
            {t('payment_row_title', { p0: row.line, p1: paymentOutcomeText(row.status) })}
          </Text>
          {row.externalId ? <Text style={s.caption}>{row.externalId}</Text> : null}
          {row.amount ? <Text style={s.caption}>{t('payment_row_amount', { p0: formatVnd(row.amount) })}</Text> : null}
          {row.orderCode ? (
            <Text style={s.caption}>{t('payment_row_order', { p0: row.orderCode, p1: formatVnd(row.orderTotal ?? 0) })}</Text>
          ) : null}
          {row.status !== 'matched' ? <Text style={s.hint}>{paymentRowText(row)}</Text> : null}
        </View>
      ))}
    </View>
  );
}

/**
 * Khu "Đối soát chuyển khoản" trong Cài đặt: dán sao kê CSV, xem trước, xác nhận
 * áp dụng, xem giao dịch đã nhập và gắn thủ công giao dịch chưa khớp vào đơn chờ.
 * Ứng dụng không tự kết nối ngân hàng; máy chủ quyết định khớp/lệch/trùng.
 */
export function PhotoPaymentsSection({ payments }: { payments: PhotoPaymentsSectionActions }) {
  const [matchFor, setMatchFor] = useState<string | null>(null);
  const shown = payments.preview ?? payments.lastApplied;
  const canApply = !!payments.preview && !payments.previewing && !payments.applying &&
    importableCount(payments.preview) > 0;

  const startMatch = (paymentId: string) => {
    setMatchFor(paymentId);
    payments.onLoadAwaitingOrders();
  };

  return (
    <Card style={s.card}>
      <SectionLabel>{t('payment_section')}</SectionLabel>
      <Notice tone="info">{t('payment_intro')}</Notice>

      <Field label={t('payment_csv_label')} hint={t('payment_csv_hint')}>
        <Input
          value={payments.csv}
          onChangeText={payments.onSetCsv}
          placeholder={t('payment_csv_placeholder')}
          multiline
          autoCapitalize="none"
          autoCorrect={false}
          style={s.multiline}
        />
      </Field>
      <View style={s.actions}>
        <Button
          label={t('payment_preview')}
          variant="secondary"
          loading={payments.previewing}
          disabled={payments.applying || payments.csv.trim() === ''}
          onPress={payments.onPreview}
          style={s.grow}
        />
        <Button
          label={t('payment_apply')}
          loading={payments.applying}
          disabled={!canApply}
          onPress={payments.onApply}
          style={s.grow}
        />
      </View>
      {payments.csv ? (
        <Button label={t('payment_clear')} variant="ghost" disabled={payments.previewing || payments.applying} onPress={() => payments.onSetCsv('')} />
      ) : null}
      {payments.error ? <Notice tone="danger">{payments.error}</Notice> : null}
      {payments.lastApplied && !payments.preview ? (
        <Notice tone="info">
          {t('payment_applied_summary', { p0: payments.lastApplied.imported, p1: payments.lastApplied.skipped })}
        </Notice>
      ) : null}
      {shown ? (
        <>
          <SummaryCounts result={shown} />
          <ResultRows result={shown} />
        </>
      ) : null}

      <View style={s.head}>
        <SectionLabel>{t('payment_list_section')}</SectionLabel>
        <Button label={t('refresh')} variant="secondary" loading={payments.loading} onPress={payments.onReload} />
      </View>
      <View style={s.filters}>
        {PAYMENT_FILTERS.map(f => (
          <Button
            key={f}
            label={paymentFilterText(f)}
            variant={payments.filter === f ? 'primary' : 'secondary'}
            onPress={() => payments.onSetFilter(f)}
          />
        ))}
      </View>
      {payments.loadError ? <Notice tone="danger">{payments.loadError}</Notice> : null}
      {payments.loading && !payments.loaded ? <ActivityIndicator color={colors.textMuted} /> : null}
      {payments.loaded && payments.transactions.length === 0 ? (
        <Text style={s.caption}>{t('payment_list_empty')}</Text>
      ) : null}
      {payments.transactions.map(tx => {
        const busy = payments.busyPaymentId === tx.id;
        const canMatch = tx.matchStatus === 'unmatched' || tx.matchStatus === 'underpaid' || tx.matchStatus === 'ambiguous';
        return (
          <View key={tx.id} style={s.tx}>
            <View style={s.head}>
              <Text style={[s.code, s.grow]}>{tx.externalId}</Text>
              <Pill label={paymentMatchText(tx.matchStatus)} tone={matchTone(tx.matchStatus)} />
            </View>
            <Text style={s.caption}>
              {paymentSourceText(tx.source)} · {t('payment_tx_time', { p0: paymentTimeText(tx.occurredAt) })}
            </Text>
            <Text style={s.amount}>{t('payment_amount_vnd', { p0: formatVnd(tx.amount) })}</Text>
            {tx.content ? <Text style={s.caption}>{tx.content}</Text> : null}
            {tx.orderCode ? (
              <Text style={s.caption}>
                {t('payment_tx_matched_order', { p0: tx.orderCode, p1: paymentTimeText(tx.matchedAt ?? tx.occurredAt) })}
              </Text>
            ) : null}
            {canMatch && matchFor !== tx.id ? (
              <Button
                label={t('payment_match_to_order')}
                variant="secondary"
                loading={busy}
                disabled={payments.busyPaymentId !== null}
                onPress={() => startMatch(tx.id)}
              />
            ) : null}
            {matchFor === tx.id ? (
              <View style={s.choose}>
                <Text style={s.label}>{t('payment_choose_order')}</Text>
                {payments.awaitingLoading ? <ActivityIndicator color={colors.textMuted} /> : null}
                {payments.awaitingError ? <Notice tone="danger">{payments.awaitingError}</Notice> : null}
                {payments.awaitingLoaded && payments.awaitingOrders.length === 0 ? (
                  <Text style={s.caption}>{t('payment_no_awaiting')}</Text>
                ) : null}
                {payments.awaitingOrders.map(o => (
                  <Button
                    key={o.id}
                    label={t('payment_order_option', { p0: o.code, p1: o.customerName, p2: formatVnd(o.total) })}
                    variant="secondary"
                    loading={busy}
                    disabled={payments.busyPaymentId !== null}
                    onPress={() => {
                      setMatchFor(null);
                      payments.onMatch(tx.id, o.id);
                    }}
                  />
                ))}
                <Button
                  label={t('cancel')}
                  variant="ghost"
                  disabled={payments.busyPaymentId !== null}
                  onPress={() => setMatchFor(null)}
                />
              </View>
            ) : null}
            {payments.matchError?.paymentId === tx.id ? (
              <Text style={s.error}>{payments.matchError.message}</Text>
            ) : null}
          </View>
        );
      })}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  head: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  grow: { flex: 1 },
  multiline: { minHeight: 120, textAlignVertical: 'top' },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  filters: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  counts: { gap: 2 },
  rows: { gap: spacing.xs },
  row: { gap: 2, paddingVertical: spacing.xs, borderBottomWidth: 1, borderBottomColor: colors.border },
  rowTitle: { ...typography.body, fontWeight: '600' },
  caption: { ...typography.caption, lineHeight: 17 },
  hint: { ...typography.caption, color: colors.textMuted },
  label: { ...typography.label },
  amount: { ...typography.body, fontWeight: '600' },
  code: { ...typography.mono, ...typography.body, fontWeight: '600' },
  tx: {
    gap: spacing.xs, padding: spacing.md, borderRadius: 12,
    borderWidth: 1, borderColor: colors.border, backgroundColor: colors.surfaceRaised,
  },
  choose: { gap: spacing.xs, paddingTop: spacing.xs },
  error: { ...typography.caption, color: colors.danger },
});
