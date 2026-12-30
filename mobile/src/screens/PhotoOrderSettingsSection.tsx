import { t } from '../i18n';
import { useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type { PhotoOrderSettings, PhotoOrderSettingsInput } from '../features/api';
import { orderSettingsProblem } from '../state/photoOrders';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { ToggleRow } from '../features/widgets';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface PhotoOrderSettingsActions {
  settings: PhotoOrderSettings;
  loading: boolean;
  loaded: boolean;
  error: string | null;
  saving: boolean;
  onRetry: () => void;
  /** Ném lỗi để form giữ nội dung người dùng vừa nhập. */
  save: (input: PhotoOrderSettingsInput) => Promise<void>;
}

interface SizeDraft {
  key: string;
  label: string;
  widthMm: string;
  heightMm: string;
  price: string;
}

interface FormDraft {
  enabled: boolean;
  sizes: SizeDraft[];
  digitalPrice: string;
  bankBin: string;
  bankAccount: string;
  bankAccountName: string;
  message: string;
}

function toDraft(s: PhotoOrderSettings): FormDraft {
  return {
    enabled: s.enabled,
    sizes: s.sizes.map(x => ({
      key: x.key, label: x.label, widthMm: String(x.widthMm), heightMm: String(x.heightMm), price: String(x.price),
    })),
    digitalPrice: s.digitalPrice ? String(s.digitalPrice) : '',
    bankBin: s.bankBin,
    bankAccount: s.bankAccount,
    bankAccountName: s.bankAccountName,
    message: s.message,
  };
}

const intOrNaN = (v: string): number => (/^\d+$/.test(v.trim()) ? Number.parseInt(v.trim(), 10) : Number.NaN);

function fromDraft(d: FormDraft): PhotoOrderSettingsInput {
  return {
    enabled: d.enabled,
    sizes: d.sizes.map(x => ({
      key: x.key.trim().toLowerCase(),
      label: x.label.trim(),
      widthMm: intOrNaN(x.widthMm),
      heightMm: intOrNaN(x.heightMm),
      price: intOrNaN(x.price),
    })),
    digitalPrice: d.digitalPrice.trim() === '' ? 0 : intOrNaN(d.digitalPrice),
    bankBin: d.bankBin.trim(),
    bankAccount: d.bankAccount.trim(),
    bankAccountName: d.bankAccountName.trim(),
    message: d.message,
  };
}

/**
 * Cấu hình bán hàng cho khách: bật/tắt nhận đơn, bảng giá cỡ in và bản số do studio
 * tự đặt (số nguyên VND), thông tin chuyển khoản và lời nhắn. Ứng dụng chỉ ghi nhận
 * đơn; studio tự chịu trách nhiệm thu tiền và giao hàng.
 */
export function PhotoOrderSettingsSection({ orders }: { orders: PhotoOrderSettingsActions }) {
  const [form, setForm] = useState<FormDraft>(() => toDraft(orders.settings));
  const [formError, setFormError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const { busy, error, run } = useAction();

  useEffect(() => {
    setForm(toDraft(orders.settings));
  }, [orders.settings]);

  const patch = (p: Partial<FormDraft>) => {
    setSaved(false);
    setFormError(null);
    setForm(f => ({ ...f, ...p }));
  };
  const patchSize = (i: number, p: Partial<SizeDraft>) => {
    setSaved(false);
    setFormError(null);
    setForm(f => ({ ...f, sizes: f.sizes.map((x, j) => (j === i ? { ...x, ...p } : x)) }));
  };
  const addSize = () => patch({
    sizes: [...form.sizes, { key: '', label: '', widthMm: '', heightMm: '', price: '' }],
  });
  const removeSize = (i: number) => patch({ sizes: form.sizes.filter((_, j) => j !== i) });

  const submit = () =>
    run(async () => {
      const input = fromDraft(form);
      const problem = orderSettingsProblem(input);
      if (problem) {
        setFormError(problem);
        return;
      }
      setFormError(null);
      try {
        await orders.save(input);
        setSaved(true);
      } catch (e) {
        setFormError(e instanceof Error ? e.message : t('order_settings_save_failed'));
      }
    });

  return (
    <Card style={s.card}>
      <SectionLabel>{t('sales_section')}</SectionLabel>
      <Notice tone="info">{t('sales_intro')}</Notice>
      {orders.error ? (
        <>
          <Notice tone="danger">{orders.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={orders.onRetry} />
        </>
      ) : orders.loading && !orders.loaded ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : orders.loaded ? (
        <>
          <ToggleRow label={t('sales_enabled')} hint={t('sales_enabled_hint')} value={form.enabled} onChange={v => patch({ enabled: v })} />

          <SectionLabel>{t('sales_sizes')}</SectionLabel>
          {form.sizes.length === 0 ? <Text style={s.caption}>{t('sales_no_sizes')}</Text> : null}
          {form.sizes.map((sz, i) => (
            <View key={i} style={s.sizeBox}>
              <Field label={t('sales_size_label')}>
                <Input value={sz.label} onChangeText={v => patchSize(i, { label: v })} maxLength={40} placeholder="10×15 cm" />
              </Field>
              <Field label={t('sales_size_key')} hint={t('sales_size_key_hint')}>
                <Input value={sz.key} onChangeText={v => patchSize(i, { key: v })} maxLength={16} autoCapitalize="none" autoCorrect={false} placeholder="10x15" />
              </Field>
              <View style={s.row}>
                <View style={s.grow}>
                  <Field label={t('sales_width_mm')}>
                    <Input value={sz.widthMm} onChangeText={v => patchSize(i, { widthMm: v })} inputMode="numeric" maxLength={4} />
                  </Field>
                </View>
                <View style={s.grow}>
                  <Field label={t('sales_height_mm')}>
                    <Input value={sz.heightMm} onChangeText={v => patchSize(i, { heightMm: v })} inputMode="numeric" maxLength={4} />
                  </Field>
                </View>
              </View>
              <Field label={t('sales_price_vnd')}>
                <Input value={sz.price} onChangeText={v => patchSize(i, { price: v })} inputMode="numeric" maxLength={9} />
              </Field>
              <Button label={t('sales_remove_size')} variant="ghost" onPress={() => removeSize(i)} />
            </View>
          ))}
          <Button label={t('sales_add_size')} variant="secondary" onPress={addSize} />

          <Field label={t('sales_digital_price')} hint={t('sales_digital_hint')}>
            <Input value={form.digitalPrice} onChangeText={v => patch({ digitalPrice: v })} inputMode="numeric" maxLength={9} />
          </Field>

          <SectionLabel>{t('sales_bank_section')}</SectionLabel>
          <Field label={t('sales_bank_bin')} hint={t('sales_bank_bin_hint')}>
            <Input value={form.bankBin} onChangeText={v => patch({ bankBin: v })} inputMode="numeric" maxLength={6} />
          </Field>
          <Field label={t('sales_bank_account')}>
            <Input value={form.bankAccount} onChangeText={v => patch({ bankAccount: v })} inputMode="numeric" maxLength={19} />
          </Field>
          <Field label={t('sales_bank_name')}>
            <Input value={form.bankAccountName} onChangeText={v => patch({ bankAccountName: v })} maxLength={50} autoCapitalize="characters" />
          </Field>
          <Field label={t('sales_message')} hint={t('sales_message_hint')}>
            <Input
              value={form.message}
              onChangeText={v => patch({ message: v })}
              maxLength={300}
              multiline
              style={s.multiline}
            />
          </Field>

          {formError ? <Notice tone="danger">{formError}</Notice> : null}
          {error ? <Notice tone="danger">{error}</Notice> : null}
          {saved ? <Notice tone="info">{t('sales_saved')}</Notice> : null}
          <Button label={t('sales_save')} loading={busy || orders.saving} onPress={() => void submit()} />
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  caption: { ...typography.caption, lineHeight: 17 },
  sizeBox: { gap: spacing.sm, padding: spacing.md, borderRadius: 12, borderWidth: 1, borderColor: colors.border },
  row: { flexDirection: 'row', gap: spacing.sm },
  grow: { flex: 1 },
  multiline: { minHeight: 72, textAlignVertical: 'top' },
});
