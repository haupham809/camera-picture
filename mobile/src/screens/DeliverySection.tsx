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
      <SectionLabel>THÔNG TIN GIAO ẢNH</SectionLabel>
      <Notice tone="info">
        Thông tin này được nhúng vào mọi ảnh xuất JPEG (EXIF, XMP, IPTC) — cả bản máy chủ kết
        xuất lẫn bản xuất ngay trên máy. Để trống thì ảnh xuất giữ nguyên như cũ. Ảnh xem trước
        trong album cho khách không mang thông tin này.
      </Notice>
      {delivery.error ? (
        <>
          <Notice tone="danger">{delivery.error}</Notice>
          {delivery.onRetry ? (
            <Button label="Thử lại" variant="secondary" onPress={delivery.onRetry} />
          ) : null}
        </>
      ) : delivery.loading ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : (
        <>
          <Field label="Tác giả" hint="Tên nhiếp ảnh gia hoặc studio. Ghi vào EXIF Artist, XMP dc:creator, IPTC By-line.">
            <Input
              value={form.creator}
              onChangeText={v => set('creator', v)}
              maxLength={LIMITS.creator}
              placeholder="Nguyễn Văn A / Studio Ảnh Việt"
            />
          </Field>
          <Field label="Bản quyền">
            <Input
              value={form.copyright}
              onChangeText={v => set('copyright', v)}
              maxLength={LIMITS.copyright}
              placeholder="© 2026 Nguyễn Văn A"
            />
          </Field>
          <Field label="Credit">
            <Input
              value={form.credit}
              onChangeText={v => set('credit', v)}
              maxLength={LIMITS.credit}
              placeholder="Ảnh: Studio Ảnh Việt"
            />
          </Field>
          <Field label="Email liên hệ" hint="Email nằm trong file gửi khách — chỉ điền nếu bạn muốn khách thấy.">
            <Input
              value={form.email}
              onChangeText={v => set('email', v)}
              maxLength={LIMITS.email}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="email-address"
              placeholder="ten@studio.vn"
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
          <Field label="Điều khoản sử dụng">
            <Input
              value={form.usageTerms}
              onChangeText={v => set('usageTerms', v)}
              maxLength={LIMITS.usageTerms}
              placeholder="Chỉ dùng cho mục đích cá nhân, không chỉnh sửa"
            />
          </Field>
          <Field label="Đường dẫn giấy phép">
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
          <Field label="Mô tả ngắn" hint="Tuỳ chọn. Một câu mô tả chung, nằm trong Caption/Abstract của mọi ảnh xuất.">
            <Input
              value={form.caption}
              onChangeText={v => set('caption', v)}
              maxLength={LIMITS.caption}
            />
          </Field>
          <ToggleRow
            label="Ký chữ ký nguồn gốc khi xuất ảnh"
            hint="Máy chủ ký JPEG do máy chủ kết xuất (một ảnh, cả buổi, ZIP công thức xuất) bằng khoá của máy chủ. Mặc định tắt. Bản xuất ngay trên máy và ảnh album cho khách không mang chữ ký này."
            value={form.provenance}
            onChange={setProvenance}
          />
          {error ? <Notice tone="danger">{error}</Notice> : null}
          {saved ? <Notice tone="info">Đã lưu. Ảnh xuất từ bây giờ sẽ mang thông tin này.</Notice> : null}
          {form.provenance ? (
            <Notice tone="info">
              Chữ ký nguồn gốc chỉ được nhúng khi máy chủ có khoá ký cấu hình; thiếu khoá thì ảnh xuất ra
              không có chữ ký.
            </Notice>
          ) : null}
          <Button
            label="Lưu thông tin giao ảnh"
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
