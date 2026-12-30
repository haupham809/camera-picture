import { t } from '../../i18n';
import { useEffect, useMemo } from 'react';
import { StyleSheet, Text, View } from 'react-native';
import type { PhotoOrder, PhotoOrderStatus } from '../api';
import type { PhotoOrderActions } from '../../state/photoOrders';
import {
  formatVnd, hasPrintItems, IDLE_PHOTO_ORDERS, nextOrderStatuses, orderActionKey, orderCustomerLine,
  orderItemText, orderStatusKey, PhotoOrdersController,
} from '../../state/photoOrders';
import { useObservable } from '../../state/store';
import { Button, Pill } from '../../ui/components';
import { colors, spacing, typography } from '../../ui/theme';

export interface PhotoOrderDownloads {
  /** Tải gói file cho lab (chỉ có khi đơn có ảnh in và bản build ghi được file). */
  labZip?: (order: PhotoOrder) => Promise<void>;
  /** Tải phiếu đơn CSV/PDF để gửi lab hoặc khách. */
  sheet?: (order: PhotoOrder, kind: 'csv' | 'pdf') => Promise<void>;
}

export interface PhotoOrderPanelActions {
  orders: PhotoOrderActions;
  downloads?: PhotoOrderDownloads;
}

const statusTone = (s: PhotoOrderStatus): 'success' | 'accent' | 'neutral' =>
  s === 'delivered' ? 'success' : s === 'confirmed' || s === 'preparing' ? 'accent' : 'neutral';

/** Danh sách đơn khách đã đặt trên một link, kèm nút đổi trạng thái và tải file. */
export function PhotoOrdersBlock({
  shareId,
  actions,
  downloads,
}: {
  shareId: string;
  actions: PhotoOrderPanelActions;
  downloads?: PhotoOrderDownloads;
}) {
  const ctrl = useMemo(() => new PhotoOrdersController(shareId, actions.orders), [shareId, actions.orders]);
  const state = useObservable(ctrl, IDLE_PHOTO_ORDERS);
  useEffect(() => {
    void ctrl.reload();
  }, [ctrl]);
  const dl = downloads ?? actions.downloads;

  return (
    <View style={s.section}>
      <View style={s.head}>
        <Text style={[s.label, s.grow]}>{t('order_section')}</Text>
        <Button label={t('refresh')} variant="secondary" loading={state.loading} onPress={() => void ctrl.reload()} />
      </View>
      {state.loadError ? <Text style={s.error}>{state.loadError}</Text> : null}
      {state.loaded && state.orders.length === 0 ? <Text style={s.caption}>{t('order_no_orders')}</Text> : null}
      {state.orders.map(order => {
        const busy = state.busyKey;
        const canPrint = order.status !== 'cancelled' && hasPrintItems(order);
        return (
          <View key={order.id} style={s.order}>
            <View style={s.head}>
              <Text style={[s.code, s.grow]}>{order.code}</Text>
              <Pill label={t(orderStatusKey(order.status))} tone={statusTone(order.status)} />
              <Pill label={t(order.paid ? 'order_paid' : 'order_unpaid')} tone={order.paid ? 'success' : 'neutral'} />
            </View>
            <Text style={s.caption}>{orderCustomerLine(order)}</Text>
            {order.customer.note ? <Text style={s.caption}>{order.customer.note}</Text> : null}
            {order.items.map((it, i) => (
              <Text key={`${order.id}-${i}`} style={s.caption}>
                {t('order_line_text', {
                  p0: orderItemText(it), p1: it.quantity,
                  p2: formatVnd(it.unitPrice), p3: formatVnd(it.lineTotal),
                })}
              </Text>
            ))}
            <Text style={s.total}>{t('order_total_text', { p0: formatVnd(order.total) })}</Text>
            {order.paidAmount !== undefined ? (
              <Text style={s.caption}>{t('order_received_text', { p0: formatVnd(order.paidAmount) })}</Text>
            ) : null}
            <View style={s.actions}>
              {nextOrderStatuses(order.status).map(to => (
                <Button
                  key={to}
                  label={t(orderActionKey(to))}
                  variant={to === 'cancelled' ? 'danger' : 'secondary'}
                  loading={busy === `${order.id}:status`}
                  disabled={busy !== null}
                  onPress={() => void ctrl.setStatus(order, to)}
                  style={s.grow}
                />
              ))}
              <Button
                label={t(order.paid ? 'order_unmark_paid' : 'order_mark_paid')}
                variant="secondary"
                loading={busy === `${order.id}:paid`}
                disabled={busy !== null}
                onPress={() => void ctrl.setPaid(order, !order.paid)}
                style={s.grow}
              />
            </View>
            {dl && (dl.labZip || dl.sheet) ? (
              <View style={s.actions}>
                {dl.labZip && canPrint ? (
                  <Button
                    label={t('order_download_lab_zip')}
                    variant="secondary"
                    onPress={() => void dl.labZip!(order)}
                    style={s.grow}
                  />
                ) : null}
                {dl.sheet ? (
                  <>
                    <Button
                      label={t('order_download_sheet_pdf')}
                      variant="secondary"
                      onPress={() => void dl.sheet!(order, 'pdf')}
                      style={s.grow}
                    />
                    <Button
                      label={t('order_download_sheet_csv')}
                      variant="secondary"
                      onPress={() => void dl.sheet!(order, 'csv')}
                      style={s.grow}
                    />
                  </>
                ) : null}
              </View>
            ) : null}
            {state.error?.orderId === order.id ? <Text style={s.error}>{state.error.message}</Text> : null}
          </View>
        );
      })}
    </View>
  );
}

const s = StyleSheet.create({
  section: { gap: spacing.sm },
  head: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  grow: { flex: 1 },
  label: { ...typography.label },
  caption: { ...typography.caption, lineHeight: 17 },
  code: { ...typography.mono, ...typography.body, fontWeight: '600' },
  total: { ...typography.body, fontWeight: '600' },
  order: {
    gap: spacing.xs, padding: spacing.md, borderRadius: 12,
    borderWidth: 1, borderColor: colors.border, backgroundColor: colors.surfaceRaised,
  },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  error: { ...typography.caption, color: colors.danger },
});
