import { useState } from 'react';
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, Card, Field, Input, Notice, Pill, SectionLabel } from '../ui/components';
import { colors, radius, spacing, typography } from '../ui/theme';
import { formatBytes } from '../ui/format';
import { useAction } from '../ui/useAction';
import { parseDriveCallback } from '../state/driveLink';
import { AboutSection, DemoSection, type AboutActions } from './AboutSections';
import type { DemoSwitch } from '../state/useDemoMode';
import { PlansSection, type PlanActions } from './PlansSection';
import { DeliverySection, type DeliveryActions } from './DeliverySection';
import { ProvenanceSection, type ProvenanceActions } from '../features/export/ProvenanceSection';
import { AuditSection, type AuditActions } from './AuditSection';
import type {
  StorageCapability,
  StorageProvider,
  StorageUsage,
} from '../account/types';
import type { StorageOptionView } from './types';
import { DeleteAccountSection, type DeletionActions } from './DeleteAccountSection';
import { CredentialsSection, type CredentialsActions } from './CredentialsSection';
import { TotpSection, type TotpActions } from './TotpSection';
import { StudioSection, type StudioActions } from './StudioSection';
import { AlbumBrandingSection, type BrandingActions } from './AlbumBrandingSection';

export interface DriveActions {
  /** Mở trang cho phép truy cập của Google. */
  open: () => Promise<void>;
  finish: (code: string, state: string) => Promise<void>;
  /** Kết quả liên kết gần nhất, kể cả khi nó về qua deep link. */
  status: { tone: 'info' | 'danger'; text: string } | null;
}

export interface AccountActions {
  email?: string;
  name?: string;
  /** Danh tính có thể gắn thêm trên bản dựng và máy chủ này. */
  linkable: readonly ('apple' | 'google')[];
  link: (p: 'apple' | 'google') => Promise<boolean>;
  signOut: () => void;
  signOutEverywhere: () => Promise<void>;
}

const PROVIDER_LABEL: Record<StorageProvider, string> = {
  device: 'Chỉ trên máy',
  managed: 'Lưu trữ của hfoto',
  google_drive: 'Google Drive của bạn',
  icloud: 'iCloud của bạn',
};

const PROVIDER_SUB: Record<StorageProvider, string> = {
  device: 'Ảnh ở lại trên thẻ nhớ và điện thoại. Không tốn phí.',
  managed: 'Chúng tôi giữ ảnh. Cần mua dung lượng.',
  google_drive: 'Bạn dùng dung lượng Drive đã có. Không mua gì thêm.',
  icloud: 'Bạn dùng dung lượng iCloud đã có.',
};

const CAPABILITY_LABEL: Record<StorageCapability, string> = {
  serverSideRender: 'Kết xuất RAW trên máy chủ',
  enforcedQuota: 'Hiển thị dung lượng còn lại',
  durable: 'Không mất khi thu hồi quyền',
};

/**
 * Chọn nơi lưu ảnh.
 *
 * Màn hình này cố ý KHÔNG bán hàng. Nó trình bày Google Drive ngang hàng với
 * lưu trữ trả phí, kể cả khi lựa chọn đó không mang lại doanh thu — vì với
 * storefront ngoài Hoa Kỳ, bán dung lượng của mình còn mất 15-30% hoa hồng cho
 * Apple, nên khoảng chênh không lớn như tưởng. Xem ADR 0002.
 *
 * Quan trọng hơn: mỗi lựa chọn hiển thị KHẢ NĂNG của nó và CẢNH BÁO mất dữ liệu
 * ngay tại chỗ, trước khi người dùng chọn. Với Drive và iCloud, người dùng hết
 * dung lượng hay thu hồi quyền là ảnh biến mất và app không làm gì được. Giấu
 * điều đó trong điều khoản sử dụng là khác biệt giữa một sản phẩm trung thực và
 * một vụ mất ảnh cưới.
 */
export function StorageScreen({
  options,
  selected,
  usage,
  loading,
  error,
  onRetry,
  onSelect,
  purchases,
  drive,
  account,
  delivery,
  provenance,
  credentials,
  totp,
  deletion,
  audit,
  clients,
  studio,
  branding,
  copyText,
  demo,
  about,
  onBack,
}: {
  options: readonly StorageOptionView[];
  selected: StorageProvider;
  /** null khi chưa đọc được, hoặc khi nhà cung cấp không báo hạn mức. */
  usage: StorageUsage | null;
  loading?: boolean;
  /** Lỗi tải danh sách. Lỗi của từng thao tác do màn hình này tự hiện. */
  error?: string | null;
  onRetry?: () => void;
  /** Ném lỗi khi hỏng, như mọi hàm bất đồng bộ trong props ở đây. */
  onSelect: (p: StorageProvider) => Promise<void>;
  /** null khi bản dựng chưa kèm cửa hàng — hiện lý do thay vì một nút chết. */
  purchases: PlanActions | null;
  drive: DriveActions;
  account?: AccountActions;
  /** Vắng khi máy chủ chưa bật hồ sơ giao ảnh — ẩn cả phần. */
  delivery?: DeliveryActions;
  /** Kiểm tra chữ ký nguồn gốc ảnh xuất; vắng thì ẩn cả phần. */
  provenance?: ProvenanceActions;
  credentials?: CredentialsActions | null;
  /** null/thiếu khi máy chủ chưa bật TOTP — phần bảo mật không hiện. */
  totp?: TotpActions | null;
  deletion?: DeletionActions | null;
  /** Nhật ký hoạt động tài khoản; vắng thì ẩn cả phần. */
  audit?: AuditActions | null;
  /** Lối vào sổ khách hàng; vắng thì ẩn phần này. */
  clients?: { open: () => void };
  /** Nhóm studio; vắng thì ẩn phần studio. */
  studio?: StudioActions | null;
  /** Thương hiệu album khách; vắng thì ẩn phần thương hiệu. */
  branding?: BrandingActions | null;
  /** Chép chữ vào bộ nhớ tạm; thiếu thì khoá/mã hiện dạng chọn được. */
  copyText?: (text: string) => Promise<void>;
  /** null khi nền tảng không có máy ảnh giả. */
  demo?: DemoSwitch | null;
  about?: AboutActions;
  onBack: () => void;
}) {
  const { busy, error: actionError, run } = useAction();
  const pct = usage && usage.limitBytes > 0 ? Math.min(1, usage.usedBytes / usage.limitBytes) : 0;
  const nearlyFull = pct > 0.85;
  const over = usage !== null && usage.enforced && usage.usedBytes > usage.limitBytes;
  const hasDrive = options.some(o => o.provider === 'google_drive');

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel="Quay lại">
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title}>Cài đặt</Text>
      </View>

      <ScrollView contentContainerStyle={s.body}>
        {selected === 'managed' && usage ? (
          <Card>
            <View style={s.quotaHead}>
              <SectionLabel>DUNG LƯỢNG</SectionLabel>
              {nearlyFull ? <Pill label={over ? 'VƯỢT MỨC' : 'SẮP ĐẦY'} tone="warning" dot /> : null}
            </View>
            <Text style={s.quotaNum}>
              {formatBytes(usage.usedBytes)}
              <Text style={s.quotaOf}> / {formatBytes(usage.limitBytes)}</Text>
            </Text>
            <View style={s.bar}>
              <View
                style={[
                  s.barFill,
                  { width: `${pct * 100}%`, backgroundColor: nearlyFull ? colors.warning : colors.accent },
                ]}
              />
            </View>
            {over ? (
              <View style={s.gapTop}>
                <Notice tone="warning">
                  Bạn đang dùng quá dung lượng, thường là do gói đã kết thúc. Không ảnh nào bị xoá:
                  bạn vẫn xem và tải về được. Ảnh mới chưa tải lên được cho tới khi bạn mua gói hoặc
                  xoá bớt buổi chụp cũ.
                </Notice>
              </View>
            ) : null}
            {purchases ? null : (
              <View style={s.gapTop}>
                <Notice tone="info">
                  Bản ứng dụng này chưa bật mua dung lượng.
                  {hasDrive ? ' Bạn vẫn có thể dùng Google Drive của mình.' : ''}
                </Notice>
              </View>
            )}
          </Card>
        ) : null}
        {/* Người đang trả tiền phải tới được chỗ huỷ gói, kể cả khi đã đổi nơi lưu. */}
        {purchases && (selected === 'managed' || purchases.current.length > 0) ? (
          <PlansSection plans={purchases} hasDrive={hasDrive} />
        ) : null}

        <SectionLabel>LỰA CHỌN</SectionLabel>
        {loading && options.length === 0 ? <ActivityIndicator color={colors.textMuted} /> : null}
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            {onRetry ? <Button label="Thử lại" variant="secondary" onPress={onRetry} /> : null}
          </>
        ) : null}
        {actionError ? <Notice tone="danger">{actionError}</Notice> : null}

        {options.map(opt => {
          const active = opt.provider === selected;
          return (
            <Pressable
              role="radio"
              aria-checked={active}
              key={opt.provider}
              disabled={busy}
              onPress={() => {
                if (!active) void run(() => onSelect(opt.provider));
              }}
              style={({ pressed }) => [s.opt, active && s.optActive, pressed && { opacity: 0.8 }]}
            >
              <View style={s.optHead}>
                <View style={[s.radio, active && s.radioOn]}>
                  {active ? <View style={s.radioDot} /> : null}
                </View>
                <View style={{ flex: 1 }}>
                  <Text style={s.optTitle}>{PROVIDER_LABEL[opt.provider]}</Text>
                  <Text style={s.optSub}>{PROVIDER_SUB[opt.provider]}</Text>
                </View>
              </View>

              {opt.capabilities.length > 0 ? (
                <View style={s.caps}>
                  {opt.capabilities.map(c => (
                    <Pill key={c} label={CAPABILITY_LABEL[c as StorageCapability] ?? c} tone="success" />
                  ))}
                </View>
              ) : null}

              {/* Khác biệt tính năng phải hiện TRƯỚC khi chọn, không phải để
                  người dùng phát hiện lúc bấm nút xuất file. */}
              {!opt.capabilities.includes('serverSideRender') && opt.provider !== 'device' ? (
                <Pill label="Không kết xuất RAW trên máy chủ" tone="warning" />
              ) : null}

              {opt.warning ? <Notice tone="warning">{opt.warning}</Notice> : null}

              {opt.provider === 'google_drive' && active ? (
                <DriveLink drive={drive} />
              ) : null}
            </Pressable>
          );
        })}

        <Notice tone="info">
          Đổi nơi lưu KHÔNG tự chuyển ảnh cũ. Ảnh đã lưu ở nơi trước vẫn nằm nguyên đó.
        </Notice>

        {delivery ? <DeliverySection delivery={delivery} /> : null}
        {provenance ? <ProvenanceSection provenance={provenance} /> : null}
        {credentials ? <CredentialsSection actions={credentials} /> : null}
        {totp ? <TotpSection actions={totp} copyText={copyText} /> : null}
        {studio ? <StudioSection studio={studio} copyText={copyText} /> : null}
        {branding ? <AlbumBrandingSection branding={branding} /> : null}
        {audit ? <AuditSection audit={audit} /> : null}
        {clients ? (
          <Card style={{ gap: spacing.md }}>
            <SectionLabel>SỔ KHÁCH HÀNG</SectionLabel>
            <Text style={s.optSub}>Tên, số điện thoại, email, ghi chú và các buổi chụp của từng khách.</Text>
            <Button label="Mở sổ khách hàng" variant="secondary" onPress={clients.open} />
          </Card>
        ) : null}
        {demo ? <DemoSection demo={demo} /> : null}
        {account ? <AccountSection account={account} /> : null}
        {about ? <AboutSection about={about} /> : null}
        {deletion ? <DeleteAccountSection actions={deletion} /> : null}
      </ScrollView>
    </View>
  );
}

/**
 * Liên kết Drive.
 *
 * Ô dán địa chỉ không phải lối đi phụ cho lập trình viên: bình thường trang callback
 * của máy chủ mở lại app, và khi nó hỏng thì đây là đường duy nhất để hoàn tất.
 */
function DriveLink({ drive }: { drive: DriveActions }) {
  const [opened, setOpened] = useState(false);
  const [pasted, setPasted] = useState('');
  const { busy, error, setError, run } = useAction();

  return (
    <View style={{ gap: spacing.md }}>
      <Button
        label="Liên kết Google Drive"
        variant="secondary"
        icon="G"
        loading={busy}
        onPress={() =>
          void run(async () => {
            await drive.open();
            setOpened(true);
          })
        }
      />
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {drive.status ? <Notice tone={drive.status.tone}>{drive.status.text}</Notice> : null}
      {opened && drive.status?.tone !== 'info' ? (
        <Field
          label="Địa chỉ trang sau khi cho phép"
          hint="Nếu ứng dụng không tự mở lại, hãy chép toàn bộ địa chỉ trên trình duyệt rồi dán vào đây."
        >
          <Input
            value={pasted}
            onChangeText={setPasted}
            autoCapitalize="none"
            autoCorrect={false}
            placeholder="https://…?state=…&code=…"
          />
          <Button
            label="Hoàn tất liên kết"
            disabled={busy || !pasted.trim()}
            onPress={() => {
              const cb = parseDriveCallback(pasted);
              if (cb?.kind !== 'ok') {
                setError('Địa chỉ này thiếu mã xác nhận. Hãy chép lại toàn bộ địa chỉ.');
                return;
              }
              void run(() => drive.finish(cb.code, cb.state)).then(ok => {
                if (ok) setPasted('');
              });
            }}
          />
        </Field>
      ) : null}
    </View>
  );
}

function AccountSection({ account }: { account: AccountActions }) {
  const [confirming, setConfirming] = useState(false);
  const [linked, setLinked] = useState<string | null>(null);
  const { busy, error, run } = useAction();

  return (
    <Card style={{ gap: spacing.md }}>
      <SectionLabel>TÀI KHOẢN</SectionLabel>
      {account.name ? <Text style={s.optTitle}>{account.name}</Text> : null}
      {/* Người dùng Sign in with Apple được phép ẩn email hoàn toàn. */}
      <Text style={s.optSub}>{account.email || 'Email được ẩn'}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {linked ? <Notice tone="info">{linked}</Notice> : null}

      {account.linkable.map(p => (
        <Button
          key={p}
          label={`Liên kết ${p === 'apple' ? 'Apple' : 'Google'}`}
          variant="secondary"
          disabled={busy}
          onPress={() => {
            setLinked(null);
            void run(async () => {
              if (await account.link(p)) setLinked('Đã liên kết.');
            }, 'link');
          }}
        />
      ))}

      <Button label="Đăng xuất" variant="secondary" disabled={busy} onPress={account.signOut} />
      {confirming ? (
        <>
          <Notice tone="warning">
            Mọi thiết bị đang đăng nhập, kể cả máy này, sẽ phải đăng nhập lại.
          </Notice>
          <Button
            label="Xác nhận đăng xuất mọi nơi"
            variant="danger"
            loading={busy}
            onPress={() => void run(account.signOutEverywhere)}
          />
          <Button label="Huỷ" variant="ghost" onPress={() => setConfirming(false)} />
        </>
      ) : (
        <Button
          label="Đăng xuất mọi thiết bị"
          variant="danger"
          disabled={busy}
          onPress={() => setConfirming(true)}
        />
      )}
    </Card>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  header: { flexDirection: 'row', alignItems: 'center', paddingTop: spacing.lg, paddingBottom: spacing.md },
  backBtn: { paddingHorizontal: spacing.md, paddingVertical: spacing.xs },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  title: { ...typography.title, fontSize: 20 },

  body: { padding: spacing.lg, gap: spacing.lg, paddingBottom: spacing.xxl },

  gapTop: { marginTop: spacing.lg, gap: spacing.md },

  quotaHead: { flexDirection: 'row', justifyContent: 'space-between', alignItems: 'center' },
  quotaNum: { ...typography.title, fontSize: 26, marginBottom: spacing.md },
  quotaOf: { ...typography.body, color: colors.textMuted, fontSize: 16 },
  bar: { height: 6, borderRadius: radius.pill, backgroundColor: colors.surfaceRaised, overflow: 'hidden' },
  barFill: { height: 6 },

  opt: {
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
    padding: spacing.lg,
    gap: spacing.md,
  },
  optActive: { borderColor: colors.accent },
  optHead: { flexDirection: 'row', alignItems: 'flex-start', gap: spacing.md },
  optTitle: { ...typography.heading, fontSize: 15 },
  optSub: { ...typography.caption, marginTop: 2, lineHeight: 17 },

  radio: {
    width: 20,
    height: 20,
    borderRadius: 10,
    borderWidth: 2,
    borderColor: colors.border,
    alignItems: 'center',
    justifyContent: 'center',
    marginTop: 1,
  },
  radioOn: { borderColor: colors.accent },
  radioDot: { width: 9, height: 9, borderRadius: 5, backgroundColor: colors.accent },

  caps: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.xs },
});
