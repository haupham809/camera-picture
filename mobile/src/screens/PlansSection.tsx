import { getLocale, t } from '../i18n';
import { useCallback, useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type { CurrentPlan, PurchaseOffer } from '../account/types';
import { periodLabel, type BuyOutcome, type RestoreOutcome } from '../state/purchases';
import { Button, Card, Notice, Pill, SectionLabel } from '../ui/components';
import { formatBytes } from '../ui/format';
import { colors, radius, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface PlanActions {
  /** `false` khi máy chủ chưa bật bán gói. */
  enabled: boolean;
  current: readonly CurrentPlan[];
  freeBytes: number;
  /** Giao dịch đã trả tiền mà chưa xong. */
  problem: string | null;
  offers: () => Promise<readonly PurchaseOffer[]>;
  buy: (productId: string) => Promise<BuyOutcome>;
  restore: () => Promise<RestoreOutcome>;
  /** Mở trang quản lý thuê bao của App Store. */
  manage: () => Promise<void>;
  openLegal: (page: 'terms' | 'privacy') => Promise<unknown>;
}

const OUTCOME: Record<BuyOutcome, string | null> = {
  get active() { return t('switched_to_the_new_plan_storage_is_available_im'); },
  get scheduled() { return t('recorded_the_new_plan_starts_when_the_current_pa'); },
  get inactive() { return t('this_transaction_has_expired_or_was_refunded_so'); },
  get pending() { return t('waiting_for_payment_approval_storage_is_added_au'); },
  cancelled: null,
};

const dateOf = (iso: string) =>
  new Date(iso).toLocaleDateString(getLocale() === 'en' ? 'en-US' : 'vi-VN');

/**
 * Bảng gói. Guideline 3.1.2 buộc nói đủ TRƯỚC khi bấm mua: tên gói, thời hạn, giá mỗi
 * kỳ, nhận được gì, việc tự gia hạn, cùng link điều khoản và quyền riêng tư.
 */
export function PlansSection({ plans, hasDrive }: { plans: PlanActions; hasDrive: boolean }) {
  const [offers, setOffers] = useState<readonly PurchaseOffer[] | null>(null);
  const [done, setDone] = useState<string | null>(null);
  const loading = useAction();
  const { busy, error, run } = useAction();

  const { offers: fetchOffers } = plans;
  const { run: runLoad } = loading;
  const load = useCallback(
    () => void runLoad(async () => setOffers(await fetchOffers())),
    [runLoad, fetchOffers],
  );
  useEffect(load, [load]);

  const act = (work: () => Promise<string | null>) => {
    setDone(null);
    void run(async () => setDone(await work()));
  };

  if (!plans.enabled) {
    return (
      <Notice tone="info">
        {t('plan_sales_not_enabled_on_this_server')}
        {hasDrive ? t('you_can_still_use_your_own_google_drive') : ''}
      </Notice>
    );
  }

  const period = offers?.[0]?.period;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('storage_plans_section')}</SectionLabel>

      {plans.current.map(p => (
        <View key={p.platform} style={s.gap}>
          <Text style={s.title}>{t('current_plan_p0', { p0: p.name })}</Text>
          {p.inGrace ? (
            <Notice tone="warning">
              {t('app_store_could_not_charge_the_new_period_update_payment_method_before_p0_to_keep_the_plan', { p0: dateOf(p.expiresAt) })}
            </Notice>
          ) : (
            <Text style={s.sub}>{t('current_period_ends_p0', { p0: dateOf(p.expiresAt) })}</Text>
          )}
        </View>
      ))}

      {plans.problem ? <Notice tone="warning">{plans.problem}</Notice> : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {done ? <Notice tone="info">{done}</Notice> : null}

      {loading.error ? (
        <>
          <Notice tone="danger">{loading.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={load} />
        </>
      ) : offers === null ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : offers.length === 0 ? (
        <Notice tone="info">{t('the_app_store_returned_no_plans_try_again_later')}</Notice>
      ) : (
        offers.map(o => {
          const active = plans.current.some(p => p.productId === o.id);
          return (
            <View key={o.id} style={[s.offer, active && s.offerActive]}>
              <View style={s.row}>
                <Text style={s.title}>hfoto {o.name}</Text>
                {active ? <Pill label={t('active')} tone="accent" /> : null}
              </View>
              <Text style={s.price}>
                {o.priceLabel}
                <Text style={s.sub}> / {periodLabel(o.period)}</Text>
              </Text>
              <Text style={s.sub}>
                {t('adds_p0_of_photo_storage_on_the_hfoto_server_on_top_of_p1_free_plan_p2_auto_renews', {
                  p0: o.name,
                  p1: formatBytes(plans.freeBytes),
                  p2: periodLabel(o.period),
                })}
              </Text>
              {active ? null : (
                <Button
                  label={plans.current.length > 0 ? t('switch_to_p0', { p0: o.name }) : t('buy_p0', { p0: o.name })}
                  disabled={busy}
                  onPress={() => act(async () => OUTCOME[await plans.buy(o.id)])}
                />
              )}
            </View>
          );
        })
      )}

      {period ? (
        <Text style={s.sub}>
          {t('payment_is_charged_to_your_apple_account_on_confirmation_the_plan_auto_renews_every_p0_at_the_price_above_until_you_cancel_cancel_at_least_24_hours_before_renewal_to_avoid_the_next_charge_in_manage_plan_or_your_apple_subscriptions_each_account_has_one_plan_a_new_plan_replaces_the_old_one_it_does_not_stack', { p0: periodLabel(period) })}
        </Text>
      ) : null}
      <Text style={s.sub}>
        {t('when_the_plan_ends_stored_photos_are_not_deleted')}</Text>

      <View style={s.links}>
        <Button label={t('terms_of_use')} variant="ghost" onPress={() => act(() => plans.openLegal('terms').then(() => null))} />
        <Button label={t('privacy')} variant="ghost" onPress={() => act(() => plans.openLegal('privacy').then(() => null))} />
      </View>
      <Button label={t('manage_plan')} variant="secondary" disabled={busy} onPress={() => act(() => plans.manage().then(() => null))} />
      <Button
        label={t('restore_purchases')}
        variant="ghost"
        disabled={busy}
        onPress={() =>
          act(async () => {
            const { cancelled, active } = await plans.restore();
            if (cancelled) return null;
            return active > 0
              ? t('your_plan_has_been_restored')
              : t('this_apple_id_has_no_active_plan');
          })
        }
      />
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  gap: { gap: spacing.xs },
  row: { flexDirection: 'row', justifyContent: 'space-between', alignItems: 'center' },
  title: { ...typography.heading, fontSize: 15 },
  sub: { ...typography.caption, lineHeight: 17 },
  price: { ...typography.title, fontSize: 20 },
  offer: {
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
    padding: spacing.md,
    gap: spacing.sm,
  },
  offerActive: { borderColor: colors.accent },
  links: { flexDirection: 'row', flexWrap: 'wrap', justifyContent: 'center' },
});
