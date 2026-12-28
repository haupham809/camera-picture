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
      <SectionLabel>THƯƠNG HIỆU ALBUM</SectionLabel>
      <Notice tone="info">
        Khách mở link album sẽ thấy tên studio, logo, ảnh bìa, lời chào và màu nhấn này. Đổi ở
        đây có hiệu lực ngay cả với link đã gửi còn hiệu lực; link đã thu hồi hoặc hết hạn vẫn
        không mở được. Ảnh PNG/JPEG tối đa 2 MB, mỗi cạnh tối đa 2048 px; máy chủ chuẩn hoá lại
        thành PNG nên mất EXIF/ICC.
      </Notice>

      {branding.error ? (
        <>
          <Notice tone="danger">{branding.error}</Notice>
          <Button label="Thử lại" variant="secondary" onPress={branding.onRetry} />
        </>
      ) : branding.loading && !branding.loaded ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : branding.loaded ? (
        <>
          <Field label="Tên studio" hint="Tối đa 80 ký tự. Hiện trên đầu trang album khách.">
            <Input
              value={form.studioName}
              onChangeText={v => set('studioName', v)}
              maxLength={80}
              placeholder="Studio Ánh Dương"
            />
          </Field>

          <Field label="Lời chào" hint="Tối đa 300 ký tự, xuống dòng được. Để trống thì không hiện.">
            <Input
              value={form.greeting}
              onChangeText={v => set('greeting', v)}
              maxLength={300}
              multiline
              style={s.multiline}
              placeholder="Cảm ơn bạn đã ghé thăm album của chúng tôi!"
            />
          </Field>

          <Field label="Màu nhấn" hint="Mã hex #rrggbb. Để trống dùng màu mặc định #4c8dff.">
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
                <Text style={[s.swatchText, { color: preview.ink }]}>Aa · Chữ trên màu nhấn</Text>
              </View>
              <Text style={s.meta}>
                Tương phản nền tối {preview.contrast.toFixed(2)}:1 · chữ{' '}
                {preview.ink === '#000000' ? 'đen' : 'trắng'} {preview.inkContrast.toFixed(2)}:1
              </Text>
              {preview.adjusted ? (
                <Notice tone="warning">
                  Màu hơi tối nên trang khách tự kéo sáng thành {preview.accent} để đủ tương phản
                  đọc được.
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
                accessibilityLabel="Logo hiện tại"
              />
            ) : (
              <Text style={s.empty}>Chưa có logo.</Text>
            )}
            <View style={s.mediaActions}>
              {branding.pickImage ? (
                <Button
                  label={branding.branding.logo ? 'Đổi logo' : 'Chọn logo'}
                  variant="secondary"
                  disabled={busy || branding.uploading !== null}
                  loading={branding.uploading === 'logo'}
                  onPress={() => void pick('logo')}
                />
              ) : (
                <Text style={s.meta}>Bản dựng này chưa có hộp chọn ảnh.</Text>
              )}
              {branding.branding.logo ? (
                <Button
                  label="Bỏ logo"
                  variant="ghost"
                  disabled={busy || branding.uploading !== null}
                  onPress={() => void run(() => branding.removeImage('logo'))}
                />
              ) : null}
            </View>
          </View>

          <SectionLabel>ẢNH BÌA</SectionLabel>
          <View style={s.mediaRow}>
            {branding.branding.cover ? (
              <Image
                source={{ uri: `data:image/png;base64,${branding.branding.cover.pngBase64}` }}
                style={s.cover}
                resizeMode="cover"
                accessibilityLabel="Ảnh bìa hiện tại"
              />
            ) : (
              <Text style={s.empty}>Chưa có ảnh bìa.</Text>
            )}
            <View style={s.mediaActions}>
              {branding.pickImage ? (
                <Button
                  label={branding.branding.cover ? 'Đổi ảnh bìa' : 'Chọn ảnh bìa'}
                  variant="secondary"
                  disabled={busy || branding.uploading !== null}
                  loading={branding.uploading === 'cover'}
                  onPress={() => void pick('cover')}
                />
              ) : null}
              {branding.branding.cover ? (
                <Button
                  label="Bỏ ảnh bìa"
                  variant="ghost"
                  disabled={busy || branding.uploading !== null}
                  onPress={() => void run(() => branding.removeImage('cover'))}
                />
              ) : null}
            </View>
          </View>

          {error ? <Notice tone="danger">{error}</Notice> : null}
          {saved ? <Notice tone="info">Đã lưu thương hiệu. Album khách dùng ngay bản này.</Notice> : null}
          <Button
            label="Lưu thương hiệu"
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
