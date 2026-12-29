import { t } from '../i18n';
import { useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet } from 'react-native';
import type { DeliveryProfile, DeliveryTextField } from '../export/jpegMeta';
import { ToggleRow } from '../features/widgets';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { colors, spacing } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface DeliveryActions {
  profile: DeliveryProfile;
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  save: (p: DeliveryProfile) => Promise<DeliveryProfile>;
}

// Cùng giới hạn với backend/internal/delivery để người dùng thấy ngay khi gõ tới cuối ô.
const LIMITS: Record<DeliveryTextField, number> = {
  creator: 100,
  copyright: 200,
  credit: 100,
  email: 254,
  website: 300,
  usageTerms: 500,
  licenseUrl: 300,
  caption: 400,
};

/**
 * Hồ sơ giao ảnh: được nhúng vào mọi bản xuất JPEG (EXIF, XMP, IPTC), cả bản máy
 * chủ kết xuất lẫn bản xuất ngay trên máy. Không đặt gì thì ảnh xuất ra y như cũ.
 */
export function DeliverySection({ delivery }: { delivery: DeliveryActions }) {
  const [form, setForm] = useState<DeliveryProfile>(delivery.profile);
  const [saved, setSaved] = useState(false);
  const { busy, error, run } = useAction();

  // Hồ sơ trong state đổi (tải xong, vừa lưu) thì form theo bản mới; đang gõ mà
  // save hỏng thì profile không đổi nên chữ vẫn còn nguyên.
  useEffect(() => {
    setForm(delivery.profile);
  }, [delivery.profile]);

  const set = (key: DeliveryTextField, value: string) => {
    setSaved(false);
    setForm(f => ({ ...f, [key]: value }));
  };
  const setProvenance = (value: boolean) => {
    setSaved(false);
    setForm(f => ({ ...f, provenance: value }));
  };

  return (
    <Card style={s.card}>
      <SectionLabel>{t('delivery_info_section')}</SectionLabel>
      <Notice tone="info">
        {t('this_information_is_embedded_into_every_exported')}</Notice>
      {delivery.error ? (
        <>
          <Notice tone="danger">{delivery.error}</Notice>
          {delivery.onRetry ? (
            <Button label={t('try_again')} variant="secondary" onPress={delivery.onRetry} />
          ) : null}
        </>
      ) : delivery.loading ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : (
        <>
          <Field label={t('author')} hint={t('photographer_or_studio_name_written_to_exif_arti')}>
            <Input
              value={form.creator}
              onChangeText={v => set('creator', v)}
              maxLength={LIMITS.creator}
              placeholder={t('jane_doe_studio_name')}
            />
          </Field>
          <Field label={t('copyright')}>
            <Input
              value={form.copyright}
              onChangeText={v => set('copyright', v)}
              maxLength={LIMITS.copyright}
              placeholder={t('n_2026_jane_doe')}
            />
          </Field>
          <Field label="Credit">
            <Input
              value={form.credit}
              onChangeText={v => set('credit', v)}
              maxLength={LIMITS.credit}
              placeholder={t('photo_studio_name')}
            />
          </Field>
          <Field label={t('contact_email')} hint={t('the_email_is_in_files_sent_to_clients_only_fill')}>
            <Input
              value={form.email}
              onChangeText={v => set('email', v)}
              maxLength={LIMITS.email}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="email-address"
              placeholder={t('email_placeholder')}
            />
          </Field>
          <Field label="Website">
            <Input
              value={form.website}
              onChangeText={v => set('website', v)}
              maxLength={LIMITS.website}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="url"
              placeholder="https://studio.vn"
            />
          </Field>
          <Field label={t('terms_of_use')}>
            <Input
              value={form.usageTerms}
              onChangeText={v => set('usageTerms', v)}
              maxLength={LIMITS.usageTerms}
              placeholder={t('for_personal_use_only_no_edits')}
            />
          </Field>
          <Field label={t('license_url')}>
            <Input
              value={form.licenseUrl}
              onChangeText={v => set('licenseUrl', v)}
              maxLength={LIMITS.licenseUrl}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="url"
              placeholder="https://creativecommons.org/licenses/by-nc/4.0/"
            />
          </Field>
          <Field label={t('short_description')} hint={t('optional_one_general_description_sentence_placed')}>
            <Input
              value={form.caption}
              onChangeText={v => set('caption', v)}
              maxLength={LIMITS.caption}
            />
          </Field>
          <ToggleRow
            label={t('delivery_provenance_toggle')}
            hint={t('delivery_provenance_hint')}
            value={form.provenance}
            onChange={setProvenance}
          />
          {error ? <Notice tone="danger">{error}</Notice> : null}
          {saved ? <Notice tone="info">{t('saved_photos_exported_from_now_on_will_carry_thi')}</Notice> : null}
          {form.provenance ? <Notice tone="info">{t('delivery_provenance_key_note')}</Notice> : null}
          <Button
            label={t('save_delivery_info')}
            loading={busy}
            onPress={() =>
              void run(async () => {
                await delivery.save(form);
                setSaved(true);
              })
            }
          />
        </>
      )}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
});
