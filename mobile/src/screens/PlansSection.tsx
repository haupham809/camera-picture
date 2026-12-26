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
  active: 'Đã đổi sang gói mới. Dung lượng dùng được ngay.',
  scheduled: 'Đã ghi nhận. Gói mới bắt đầu khi hết kỳ đang trả tiền; tới lúc đó bạn vẫn dùng gói hiện tại.',
  inactive: 'Giao dịch này đã hết hạn hoặc đã được hoàn tiền nên không cộng thêm dung lượng.',
  pending: 'Đang chờ duyệt thanh toán. Dung lượng tự được cộng khi App Store xác nhận.',
  cancelled: null,
};

const dateOf = (iso: string) => new Date(iso).toLocaleDateString('vi-VN');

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
        Máy chủ này chưa bật bán gói dung lượng.
        {hasDrive ? ' Bạn vẫn có thể dùng Google Drive của mình.' : ''}
      </Notice>
    );
  }

  const period = offers?.[0]?.period;

  return (
    <Card style={s.card}>
      <SectionLabel>GÓI DUNG LƯỢNG</SectionLabel>

      {plans.current.map(p => (
        <View key={p.platform} style={s.gap}>
          <Text style={s.title}>Đang dùng gói {p.name}</Text>
          {p.inGrace ? (
            <Notice tone="warning">
              App Store chưa trừ được tiền kỳ mới. Hãy cập nhật cách thanh toán trước{' '}
              {dateOf(p.expiresAt)} để giữ gói.
            </Notice>
          ) : (
            <Text style={s.sub}>Kỳ hiện tại tới {dateOf(p.expiresAt)}.</Text>
          )}
        </View>
      ))}

      {plans.problem ? <Notice tone="warning">{plans.problem}</Notice> : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {done ? <Notice tone="info">{done}</Notice> : null}

      {loading.error ? (
        <>
          <Notice tone="danger">{loading.error}</Notice>
          <Button label="Thử lại" variant="secondary" onPress={load} />
        </>
      ) : offers === null ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : offers.length === 0 ? (
        <Notice tone="info">App Store chưa trả về gói nào. Hãy thử lại sau.</Notice>
      ) : (
        offers.map(o => {
          const active = plans.current.some(p => p.productId === o.id);
          return (
            <View key={o.id} style={[s.offer, active && s.offerActive]}>
              <View style={s.row}>
                <Text style={s.title}>hfoto {o.name}</Text>
                {active ? <Pill label="ĐANG DÙNG" tone="accent" /> : null}
              </View>
              <Text style={s.price}>
                {o.priceLabel}
                <Text style={s.sub}> / {periodLabel(o.period)}</Text>
              </Text>
              <Text style={s.sub}>
                Thêm {o.name} lưu ảnh trên máy chủ hfoto, ngoài {formatBytes(plans.freeBytes)} miễn
                phí. Gói {periodLabel(o.period)}, tự gia hạn.
              </Text>
              {active ? null : (
                <Button
                  label={plans.current.length > 0 ? `Chuyển sang ${o.name}` : `Mua gói ${o.name}`}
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
          Tiền được trừ vào tài khoản Apple của bạn khi xác nhận mua. Gói tự gia hạn mỗi{' '}
          {periodLabel(period)} với giá ở trên cho tới khi bạn huỷ. Huỷ ít nhất 24 giờ trước ngày gia
          hạn để không bị trừ kỳ tiếp theo, trong Quản lý gói hoặc phần Đăng ký của Apple. Mỗi tài
          khoản dùng một gói: gói mới thay gói cũ, không cộng dồn.
        </Text>
      ) : null}
      <Text style={s.sub}>
        Khi gói kết thúc, ảnh đã lưu không bị xoá: bạn vẫn xem và tải về được. Nếu đang dùng quá mức
        miễn phí thì chỉ không tải thêm ảnh mới lên.
      </Text>

      <View style={s.links}>
        <Button label="Điều khoản sử dụng" variant="ghost" onPress={() => act(() => plans.openLegal('terms').then(() => null))} />
        <Button label="Quyền riêng tư" variant="ghost" onPress={() => act(() => plans.openLegal('privacy').then(() => null))} />
      </View>
      <Button label="Quản lý gói" variant="secondary" disabled={busy} onPress={() => act(() => plans.manage().then(() => null))} />
      <Button
        label="Khôi phục giao dịch"
        variant="ghost"
        disabled={busy}
        onPress={() =>
          act(async () => {
            const { cancelled, active } = await plans.restore();
            if (cancelled) return null;
            return active > 0
              ? 'Đã khôi phục gói của bạn.'
              : 'Apple ID này không có gói nào đang có hiệu lực.';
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
