import { t } from '../i18n';
import { useEffect, useState } from 'react';
import { ActivityIndicator, Image, StyleSheet, Text, View } from 'react-native';
import type {
  AlbumBranding,
  AlbumBrandingInput,
  BrandingImageKind,
} from '../api/client';
import { accentProblem, resolveAccent } from '../state/albumBranding';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { colors, radius, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface BrandingActions {
  branding: AlbumBranding;
  loading: boolean;
  loaded: boolean;
  error: string | null;
  saving: boolean;
  uploading: BrandingImageKind | null;
  onRetry: () => void;
  save: (input: AlbumBrandingInput) => Promise<void>;
  uploadImage: (kind: BrandingImageKind, pngBase64: string) => Promise<void>;
  removeImage: (kind: BrandingImageKind) => Promise<void>;
  /** Hộp chọn ảnh của nền tảng (iOS: ImageExport.pickImage); vắng thì ẩn nút chọn. */
  pickImage?: (() => Promise<{ pngBase64: string } | null>) | null;
}

/**
 * Thương hiệu riêng cho album khách: tên studio, màu nhấn, lời chào, logo và
 * ảnh bìa. Ô màu hiển thị trước màu đã điều chỉnh tương phản và màu chữ máy chủ
 * sẽ dùng, để người dùng thấy ngay kết quả thay vì đoán.
 */
export function AlbumBrandingSection({ branding }: { branding: BrandingActions }) {
  const [form, setForm] = useState<AlbumBrandingInput>({
    studioName: branding.branding.studioName,
    accent: branding.branding.accent,
    greeting: branding.branding.greeting,
  });
  const [saved, setSaved] = useState(false);
  const { busy, error, run } = useAction();

  useEffect(() => {
    setForm({
      studioName: branding.branding.studioName,
      accent: branding.branding.accent,
      greeting: branding.branding.greeting,
    });
  }, [branding.branding.studioName, branding.branding.accent, branding.branding.greeting]);

  const accentErr = accentProblem(form.accent);
  const preview = accentErr ? null : resolveAccent(form.accent);

  const set = (key: keyof AlbumBrandingInput, value: string) => {
    setSaved(false);
    setForm(f => ({ ...f, [key]: value }));
  };

  const pick = (kind: BrandingImageKind) =>
    run(async () => {
      if (!branding.pickImage) return;
      const picked = await branding.pickImage();
      if (!picked?.pngBase64) return;
      setSaved(false);
      await branding.uploadImage(kind, picked.pngBase64);
    });

  return (
    <Card style={s.card}>
      <SectionLabel>{t('brand_section')}</SectionLabel>
      <Notice tone="info">{t('brand_intro')}</Notice>

      {branding.error ? (
        <>
          <Notice tone="danger">{branding.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={branding.onRetry} />
        </>
      ) : branding.loading && !branding.loaded ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : branding.loaded ? (
        <>
          <Field label={t('brand_studio_name')} hint={t('brand_studio_name_hint')}>
            <Input
              value={form.studioName}
              onChangeText={v => set('studioName', v)}
              maxLength={80}
              placeholder={t('brand_studio_placeholder')}
            />
          </Field>

          <Field label={t('brand_greeting')} hint={t('brand_greeting_hint')}>
            <Input
              value={form.greeting}
              onChangeText={v => set('greeting', v)}
              maxLength={300}
              multiline
              style={s.multiline}
              placeholder={t('brand_greeting_placeholder')}
            />
          </Field>

          <Field label={t('brand_accent')} hint={t('brand_accent_hint')}>
            <Input
              value={form.accent}
              onChangeText={v => set('accent', v)}
              maxLength={9}
              autoCapitalize="none"
              autoCorrect={false}
              placeholder="#4c8dff"
            />
          </Field>
          {accentErr ? <Notice tone="danger">{accentErr}</Notice> : null}
          {preview ? (
            <View style={s.previewWrap}>
              <View style={[s.swatch, { backgroundColor: preview.accent }]}>
                <Text style={[s.swatchText, { color: preview.ink }]}>{t('brand_swatch_sample')}</Text>
              </View>
              <Text style={s.meta}>
                {t('brand_contrast_against_dark', {
                  p0: preview.contrast.toFixed(2),
                  p1: preview.ink === '#000000' ? t('brand_color_black') : t('brand_color_white'),
                  p2: preview.inkContrast.toFixed(2),
                })}
              </Text>
              {preview.adjusted ? (
                <Notice tone="warning">
                  {t('brand_accent_adjusted', { p0: preview.accent })}
                </Notice>
              ) : null}
            </View>
          ) : null}

          <SectionLabel>LOGO</SectionLabel>
          <View style={s.mediaRow}>
            {branding.branding.logo ? (
              <Image
                source={{ uri: `data:image/png;base64,${branding.branding.logo.pngBase64}` }}
                style={s.logo}
                resizeMode="contain"
                accessibilityLabel={t('brand_logo_current')}
              />
            ) : (
              <Text style={s.empty}>{t('brand_no_logo')}</Text>
            )}
            <View style={s.mediaActions}>
              {branding.pickImage ? (
                <Button
                  label={branding.branding.logo ? t('brand_change_logo') : t('brand_choose_logo')}
                  variant="secondary"
                  disabled={busy || branding.uploading !== null}
                  loading={branding.uploading === 'logo'}
                  onPress={() => void pick('logo')}
                />
              ) : (
                <Text style={s.meta}>{t('brand_no_picker')}</Text>
              )}
              {branding.branding.logo ? (
                <Button
                  label={t('brand_remove_logo')}
                  variant="ghost"
                  disabled={busy || branding.uploading !== null}
                  onPress={() => void run(() => branding.removeImage('logo'))}
                />
              ) : null}
            </View>
          </View>

          <SectionLabel>{t('brand_cover_section')}</SectionLabel>
          <View style={s.mediaRow}>
            {branding.branding.cover ? (
              <Image
                source={{ uri: `data:image/png;base64,${branding.branding.cover.pngBase64}` }}
                style={s.cover}
                resizeMode="cover"
                accessibilityLabel={t('brand_cover_current')}
              />
            ) : (
              <Text style={s.empty}>{t('brand_no_cover')}</Text>
            )}
            <View style={s.mediaActions}>
              {branding.pickImage ? (
                <Button
                  label={branding.branding.cover ? t('brand_change_cover') : t('brand_choose_cover')}
                  variant="secondary"
                  disabled={busy || branding.uploading !== null}
                  loading={branding.uploading === 'cover'}
                  onPress={() => void pick('cover')}
                />
              ) : null}
              {branding.branding.cover ? (
                <Button
                  label={t('brand_remove_cover')}
                  variant="ghost"
                  disabled={busy || branding.uploading !== null}
                  onPress={() => void run(() => branding.removeImage('cover'))}
                />
              ) : null}
            </View>
          </View>

          {error ? <Notice tone="danger">{error}</Notice> : null}
          {saved ? <Notice tone="info">{t('brand_saved')}</Notice> : null}
          <Button
            label={t('brand_save')}
            loading={busy || branding.saving}
            disabled={!!accentErr}
            onPress={() =>
              void run(async () => {
                await branding.save(form);
                setSaved(true);
              })
            }
          />
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  multiline: { minHeight: 88, textAlignVertical: 'top' },
  previewWrap: { gap: spacing.xs },
  swatch: {
    borderRadius: radius.md,
    paddingVertical: spacing.md,
    paddingHorizontal: spacing.lg,
    alignItems: 'center',
    justifyContent: 'center',
  },
  swatchText: { ...typography.body, fontWeight: '700' },
  meta: { ...typography.caption, color: colors.textMuted },
  mediaRow: { gap: spacing.sm },
  mediaActions: { gap: spacing.xs },
  logo: { width: 88, height: 88, borderRadius: radius.md, backgroundColor: colors.surfaceRaised },
  cover: { width: '100%', height: 120, borderRadius: radius.md, backgroundColor: colors.surfaceRaised },
  empty: { ...typography.caption, color: colors.textMuted },
});
