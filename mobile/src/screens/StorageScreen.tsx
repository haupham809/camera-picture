import { t, type Locale } from '../i18n';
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
import { PhotoOrderSettingsSection, type PhotoOrderSettingsActions } from './PhotoOrderSettingsSection';
import { BookingSection, type BookingActions } from './BookingSection';
import { PhotoPaymentsSection, type PhotoPaymentsSectionActions } from './PhotoPaymentsSection';
import { StudioReportsSection, type StudioReportsActions } from './StudioReportsSection';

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
  get device() { return t('device_only'); },
  get managed() { return t('hfoto_storage'); },
  get google_drive() { return t('your_google_drive'); },
  get icloud() { return t('your_icloud'); },
};

const PROVIDER_SUB: Record<StorageProvider, string> = {
  get device() { return t('photos_stay_on_the_memory_card_and_phone_no_cost'); },
  get managed() { return t('we_store_the_photos_storage_must_be_purchased'); },
  get google_drive() { return t('you_use_your_existing_drive_storage_nothing_to_b'); },
  get icloud() { return t('you_use_your_existing_icloud_storage'); },
};

const CAPABILITY_LABEL: Record<StorageCapability, string> = {
  get serverSideRender() { return t('server_side_raw_rendering'); },
  get enforcedQuota() { return t('shows_remaining_storage'); },
  get durable() { return t('survives_revoked_access'); },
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
  photoOrders,
  booking,
  photoPayments,
  reports,
  copyText,
  demo,
  about,
  locale,
  onChangeLocale,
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
  photoOrders?: PhotoOrderSettingsActions;
  /** Khu đặt lịch chụp có cọc; vắng thì ẩn cả phần. */
  booking?: BookingActions;
  /** Đối soát chuyển khoản (TN-20); vắng thì ẩn phần này. */
  photoPayments?: PhotoPaymentsSectionActions;
  /** Báo cáo doanh thu (TN-23), chỉ với chủ studio; vắng thì ẩn phần này. */
  reports?: StudioReportsActions;
  /** Chép chữ vào bộ nhớ tạm; thiếu thì khoá/mã hiện dạng chọn được. */
  copyText?: (text: string) => Promise<void>;
  /** null khi nền tảng không có máy ảnh giả. */
  demo?: DemoSwitch | null;
  about?: AboutActions;
  locale?: Locale;
  onChangeLocale?: (locale: Locale) => void;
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
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title}>{t('settings')}</Text>
      </View>

      <ScrollView contentContainerStyle={s.body}>
        {selected === 'managed' && usage ? (
          <Card>
            <View style={s.quotaHead}>
              <SectionLabel>{t('storage_usage_section')}</SectionLabel>
              {nearlyFull ? <Pill label={over ? t('over_limit_pill') : t('almost_full')} tone="warning" dot /> : null}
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
                  {t('you_are_over_your_storage_limit_usually_because')}</Notice>
              </View>
            ) : null}
            {purchases ? null : (
              <View style={s.gapTop}>
                <Notice tone="info">
                  {t('in_app_storage_purchase_not_enabled')}
                  {hasDrive ? t('you_can_still_use_your_own_google_drive') : ''}
                </Notice>
              </View>
            )}
          </Card>
        ) : null}
        {/* Người đang trả tiền phải tới được chỗ huỷ gói, kể cả khi đã đổi nơi lưu. */}
        {purchases && (selected === 'managed' || purchases.current.length > 0) ? (
          <PlansSection plans={purchases} hasDrive={hasDrive} />
        ) : null}

        {onChangeLocale ? (
          <Card style={{ gap: spacing.sm }}>
            <SectionLabel>{t('language_section')}</SectionLabel>
            <View style={{ flexDirection: 'row', gap: spacing.sm }}>
              <Button
                label={t('language_vi')}
                variant={(locale ?? 'vi') === 'vi' ? 'primary' : 'secondary'}
                onPress={() => onChangeLocale('vi')}
              />
              <Button
                label={t('language_en')}
                variant={(locale ?? 'vi') === 'en' ? 'primary' : 'secondary'}
                onPress={() => onChangeLocale('en')}
              />
            </View>
          </Card>
        ) : null}

        <SectionLabel>{t('storage_choice_section')}</SectionLabel>
        {loading && options.length === 0 ? <ActivityIndicator color={colors.textMuted} /> : null}
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            {onRetry ? <Button label={t('try_again')} variant="secondary" onPress={onRetry} /> : null}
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
                <Pill label={t('no_server_side_raw_rendering')} tone="warning" />
              ) : null}

              {opt.warning ? <Notice tone="warning">{opt.warning}</Notice> : null}

              {opt.provider === 'google_drive' && active ? (
                <DriveLink drive={drive} />
              ) : null}
            </Pressable>
          );
        })}

        <Notice tone="info">
          {t('changing_storage_does_not_move_old_photos_photos')}</Notice>

        {delivery ? <DeliverySection delivery={delivery} /> : null}
        {provenance ? <ProvenanceSection provenance={provenance} /> : null}
        {credentials ? <CredentialsSection actions={credentials} /> : null}
        {totp ? <TotpSection actions={totp} copyText={copyText} /> : null}
        {studio ? <StudioSection studio={studio} copyText={copyText} /> : null}
        {branding ? <AlbumBrandingSection branding={branding} /> : null}
        {photoOrders ? <PhotoOrderSettingsSection orders={photoOrders} /> : null}
        {booking ? <BookingSection booking={booking} /> : null}
        {photoPayments ? <PhotoPaymentsSection payments={photoPayments} /> : null}
        {reports ? <StudioReportsSection reports={reports} /> : null}
        {audit ? <AuditSection audit={audit} /> : null}
        {clients ? (
          <Card style={{ gap: spacing.md }}>
            <SectionLabel>{t('client_book_section')}</SectionLabel>
            <Text style={s.optSub}>{t('names_phone_numbers_emails_notes_and_sessions_fo')}</Text>
            <Button label={t('open_client_book')} variant="secondary" onPress={clients.open} />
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
        label={t('link_google_drive')}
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
          label={t('callback_address')}
          hint={t('if_the_app_does_not_reopen_automatically_copy_th')}
        >
          <Input
            value={pasted}
            onChangeText={setPasted}
            autoCapitalize="none"
            autoCorrect={false}
            placeholder="https://…?state=…&code=…"
          />
          <Button
            label={t('complete_linking')}
            disabled={busy || !pasted.trim()}
            onPress={() => {
              const cb = parseDriveCallback(pasted);
              if (cb?.kind !== 'ok') {
                setError(t('this_address_is_missing_the_confirmation_code_co'));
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
      <SectionLabel>{t('account_section')}</SectionLabel>
      {account.name ? <Text style={s.optTitle}>{account.name}</Text> : null}
      {/* Người dùng Sign in with Apple được phép ẩn email hoàn toàn. */}
      <Text style={s.optSub}>{account.email || t('email_hidden')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {linked ? <Notice tone="info">{linked}</Notice> : null}

      {account.linkable.map(p => (
        <Button
          key={p}
          label={t('link_p0', { p0: p === 'apple' ? 'Apple' : 'Google' })}
          variant="secondary"
          disabled={busy}
          onPress={() => {
            setLinked(null);
            void run(async () => {
              if (await account.link(p)) setLinked(t('linked'));
            }, 'link');
          }}
        />
      ))}

      <Button label={t('sign_out')} variant="secondary" disabled={busy} onPress={account.signOut} />
      {confirming ? (
        <>
          <Notice tone="warning">
            {t('all_signed_in_devices_including_this_one_will_ha')}</Notice>
          <Button
            label={t('confirm_sign_out_everywhere')}
            variant="danger"
            loading={busy}
            onPress={() => void run(account.signOutEverywhere)}
          />
          <Button label={t('cancel')} variant="ghost" onPress={() => setConfirming(false)} />
        </>
      ) : (
        <Button
          label={t('sign_out_of_all_devices')}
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
