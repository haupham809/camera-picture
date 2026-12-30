import { t, type MessageKey } from '../i18n';
import { useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';
import type {
  BookingLink,
  BookingPackage,
  BookingPackageInput,
  BookingRequest,
  BookingRequestStatus,
  BookingSettings,
  BookingSettingsInput,
} from '../features/api';
import {
  bookingCustomerLine,
  bookingPackageSummary,
  bookingRequestWhen,
  bookingStatusKey,
  bookingActionKey,
  nextBookingStatuses,
  formatBookingVnd,
} from '../state/booking';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { ToggleRow } from '../features/widgets';
import { errorText } from '../state/messages';
import { colors, spacing, typography } from '../ui/theme';

export interface BookingActions {
  settings: BookingSettings;
  settingsLoading: boolean;
  settingsLoaded: boolean;
  settingsSaving: boolean;
  packages: readonly BookingPackage[];
  packagesLoading: boolean;
  packagesLoaded: boolean;
  links: readonly BookingLink[];
  linksLoading: boolean;
  linkUrl: string;
  requests: readonly BookingRequest[];
  requestsLoading: boolean;
  requestsLoaded: boolean;
  busyKey: string | null;
  error: string | null;
  onReload: () => void;
  saveSettings: (input: BookingSettingsInput) => Promise<void>;
  savePackage: (input: BookingPackageInput, id?: string) => Promise<void>;
  removePackage: (id: string) => Promise<void>;
  createLink: (title: string, days: number) => Promise<void>;
  setLinkEnabled: (link: BookingLink, enabled: boolean) => Promise<void>;
  revokeLink: (link: BookingLink) => Promise<void>;
  setStatus: (req: BookingRequest, to: BookingRequestStatus) => Promise<void>;
  setDeposit: (req: BookingRequest, paid: boolean, reference: string) => Promise<void>;
  convert: (req: BookingRequest) => Promise<void>;
  copyText?: (text: string) => Promise<void>;
}

interface PackageDraft {
  name: string;
  description: string;
  durationMinutes: string;
  price: string;
  deposit: string;
  active: boolean;
}

const EMPTY_DRAFT: PackageDraft = { name: '', description: '', durationMinutes: '60', price: '', deposit: '0', active: true };
const intOrNaN = (v: string): number => (/^\d+$/.test(v.trim()) ? Number.parseInt(v.trim(), 10) : Number.NaN);

/** Lỗi kiểm trên máy đã dịch sẵn; lỗi API đi qua errorText theo mã. */
function formErrorText(e: unknown): string {
  if (e instanceof Error && typeof (e as { status?: unknown }).status !== 'number') return e.message;
  return errorText(e);
}

function toPackageInput(d: PackageDraft): BookingPackageInput {
  return {
    name: d.name.trim(),
    description: d.description.trim(),
    durationMinutes: intOrNaN(d.durationMinutes),
    price: intOrNaN(d.price),
    deposit: d.deposit.trim() === '' ? 0 : intOrNaN(d.deposit),
    active: d.active,
  };
}

function fromPackage(p: BookingPackage): PackageDraft {
  return {
    name: p.name, description: p.description || '', durationMinutes: String(p.durationMinutes),
    price: String(p.price), deposit: String(p.deposit), active: p.active,
  };
}

function linkStateKey(l: BookingLink): MessageKey {
  if (l.revokedAt) return 'booking_link_revoked';
  if (!l.active) {
    if (l.enabled) return 'booking_link_expired';
    return 'booking_link_inactive';
  }
  return 'booking_link_active';
}

/**
 * Khu “Đặt lịch chụp” trong Cài đặt: thông tin nhận chuyển khoản, gói dịch vụ,
 * link công khai và danh sách yêu cầu (xác nhận, đã cọc thủ công, huỷ, tạo khách +
 * buổi chụp). Ứng dụng không tự đối soát ngân hàng và không quản lý lịch trống thật.
 */
export function BookingSection({ booking }: { booking: BookingActions }) {
  const [settings, setSettings] = useState<BookingSettingsInput>({
    bankBin: booking.settings.bankBin,
    bankAccount: booking.settings.bankAccount,
    bankAccountName: booking.settings.bankAccountName,
    message: booking.settings.message,
  });
  const [settingsError, setSettingsError] = useState<string | null>(null);
  const [settingsSaved, setSettingsSaved] = useState(false);

  const [editingId, setEditingId] = useState<string | null>(null);
  const [showForm, setShowForm] = useState(false);
  const [draft, setDraft] = useState<PackageDraft>(EMPTY_DRAFT);
  const [packageError, setPackageError] = useState<string | null>(null);

  const [linkTitle, setLinkTitle] = useState('');
  const [linkDays, setLinkDays] = useState('30');
  const [linkError, setLinkError] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const [convertNotice, setConvertNotice] = useState<string | null>(null);

  useEffect(() => {
    setSettings({
      bankBin: booking.settings.bankBin,
      bankAccount: booking.settings.bankAccount,
      bankAccountName: booking.settings.bankAccountName,
      message: booking.settings.message,
    });
  }, [booking.settings]);

  const patchSettings = (p: Partial<BookingSettingsInput>) => {
    setSettingsSaved(false);
    setSettingsError(null);
    setSettings(s => ({ ...s, ...p }));
  };

  const submitSettings = async () => {
    setSettingsError(null);
    try {
      await booking.saveSettings(settings);
      setSettingsSaved(true);
    } catch (e) {
      setSettingsError(formErrorText(e));
    }
  };

  const openNewPackage = () => {
    setEditingId(null);
    setDraft(EMPTY_DRAFT);
    setPackageError(null);
    setShowForm(true);
  };

  const openEditPackage = (p: BookingPackage) => {
    setEditingId(p.id);
    setDraft(fromPackage(p));
    setPackageError(null);
    setShowForm(true);
  };

  const submitPackage = async () => {
    setPackageError(null);
    try {
      await booking.savePackage(toPackageInput(draft), editingId ?? undefined);
      setShowForm(false);
      setEditingId(null);
      setDraft(EMPTY_DRAFT);
    } catch (e) {
      setPackageError(formErrorText(e));
    }
  };

  const submitLink = async () => {
    setLinkError(null);
    const days = intOrNaN(linkDays);
    if (!Number.isInteger(days) || days < 1 || days > 365) {
      setLinkError(t('booking_link_problem_days'));
      return;
    }
    try {
      await booking.createLink(linkTitle, days);
      setLinkTitle('');
      setCopied(false);
    } catch (e) {
      setLinkError(formErrorText(e));
    }
  };

  const copyLink = async () => {
    if (!booking.copyText || !booking.linkUrl) return;
    try {
      await booking.copyText(booking.linkUrl);
      setCopied(true);
    } catch { /* bỏ qua: người dùng vẫn chọn được chữ */ }
  };

  const runRequest = async (fn: () => Promise<void>, converted?: boolean) => {
    setConvertNotice(null);
    try {
      await fn();
      if (converted) setConvertNotice(t('booking_request_converted'));
    } catch { /* lỗi đã nằm trong booking.error */ }
  };

  const busy = booking.busyKey !== null;
  const loading = booking.settingsLoading || booking.packagesLoading || booking.requestsLoading;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('booking_section')}</SectionLabel>
      <Notice tone="info">{t('booking_intro')}</Notice>
      {booking.error ? <Notice tone="danger">{booking.error}</Notice> : null}
      {loading && !booking.requestsLoaded && !booking.settingsLoaded ? (
        <ActivityIndicator color={colors.textMuted} />
      ) : (
        <>
          {/* ---- Thông tin nhận chuyển khoản ---- */}
          <SectionLabel>{t('booking_settings_title')}</SectionLabel>
          <Field label={t('booking_bank_bin')} hint={t('booking_bank_bin_hint')}>
            <Input value={settings.bankBin} onChangeText={v => patchSettings({ bankBin: v })} inputMode="numeric" maxLength={6} />
          </Field>
          <Field label={t('booking_bank_account')}>
            <Input value={settings.bankAccount} onChangeText={v => patchSettings({ bankAccount: v })} inputMode="numeric" maxLength={19} />
          </Field>
          <Field label={t('booking_bank_name')}>
            <Input value={settings.bankAccountName} onChangeText={v => patchSettings({ bankAccountName: v })} maxLength={50} autoCapitalize="characters" />
          </Field>
          <Field label={t('booking_message')} hint={t('booking_message_hint')}>
            <Input value={settings.message} onChangeText={v => patchSettings({ message: v })} maxLength={300} multiline style={s.multiline} />
          </Field>
          {settingsError ? <Notice tone="danger">{settingsError}</Notice> : null}
          {settingsSaved ? <Notice tone="info">{t('booking_settings_saved')}</Notice> : null}
          <Button
            label={t('booking_save_settings')}
            loading={booking.settingsSaving}
            disabled={busy}
            onPress={() => void submitSettings()}
          />

          {/* ---- Gói dịch vụ ---- */}
          <SectionLabel>{t('booking_packages_title')}</SectionLabel>
          {booking.packages.length === 0 ? <Text style={s.caption}>{t('booking_no_packages')}</Text> : null}
          {booking.packages.map(p => (
            <View key={p.id} style={s.box}>
              <Text style={s.title}>{p.name}</Text>
              {p.description ? <Text style={s.sub}>{p.description}</Text> : null}
              <Text style={s.sub}>{bookingPackageSummary(p)}</Text>
              <View style={s.row}>
                <Button label={t('booking_package_edit')} variant="secondary" disabled={busy} onPress={() => openEditPackage(p)} />
                <Button label={t('booking_package_remove')} variant="ghost" disabled={busy} onPress={() => void booking.removePackage(p.id).catch(() => {})} />
              </View>
            </View>
          ))}
          {showForm ? (
            <View style={s.box}>
              <Text style={s.title}>{editingId ? t('booking_package_edit_title') : t('booking_package_new_title')}</Text>
              <Field label={t('booking_package_name')}>
                <Input value={draft.name} onChangeText={v => setDraft(d => ({ ...d, name: v }))} maxLength={80} />
              </Field>
              <Field label={t('booking_package_description')}>
                <Input value={draft.description} onChangeText={v => setDraft(d => ({ ...d, description: v }))} maxLength={500} multiline style={s.multiline} />
              </Field>
              <Field label={t('booking_package_duration')}>
                <Input value={draft.durationMinutes} onChangeText={v => setDraft(d => ({ ...d, durationMinutes: v }))} inputMode="numeric" maxLength={4} />
              </Field>
              <Field label={t('booking_package_price')}>
                <Input value={draft.price} onChangeText={v => setDraft(d => ({ ...d, price: v }))} inputMode="numeric" maxLength={9} />
              </Field>
              <Field label={t('booking_package_deposit')}>
                <Input value={draft.deposit} onChangeText={v => setDraft(d => ({ ...d, deposit: v }))} inputMode="numeric" maxLength={9} />
              </Field>
              <ToggleRow label={t('booking_package_active')} value={draft.active} onChange={v => setDraft(d => ({ ...d, active: v }))} />
              {packageError ? <Notice tone="danger">{packageError}</Notice> : null}
              <View style={s.row}>
                <Button label={t('booking_package_save')} loading={busy} disabled={busy} onPress={() => void submitPackage()} />
                <Button label={t('booking_package_cancel')} variant="ghost" disabled={busy} onPress={() => { setShowForm(false); setEditingId(null); }} />
              </View>
            </View>
          ) : (
            <Button label={t('booking_package_add')} variant="secondary" disabled={busy} onPress={openNewPackage} />
          )}

          {/* ---- Link đặt lịch ---- */}
          <SectionLabel>{t('booking_links_title')}</SectionLabel>
          <Field label={t('booking_link_title')}>
            <Input value={linkTitle} onChangeText={setLinkTitle} maxLength={120} />
          </Field>
          <Field label={t('booking_link_days')}>
            <Input value={linkDays} onChangeText={setLinkDays} inputMode="numeric" maxLength={3} />
          </Field>
          {linkError ? <Notice tone="danger">{linkError}</Notice> : null}
          <Button label={t('booking_link_create')} variant="secondary" loading={booking.busyKey === 'link:create'} disabled={busy} onPress={() => void submitLink()} />
          {booking.linkUrl ? (
            <View style={s.box}>
              <Text style={s.sub}>{t('booking_link_created_hint')}</Text>
              <Text selectable style={s.mono}>{booking.linkUrl}</Text>
              {booking.copyText ? (
                <Button
                  label={copied ? t('booking_link_copied') : t('booking_link_copy')}
                  variant="secondary"
                  onPress={() => void copyLink()}
                />
              ) : null}
            </View>
          ) : null}
          {booking.links.length === 0 ? <Text style={s.caption}>{t('booking_link_empty')}</Text> : null}
          {booking.links.map(l => (
            <View key={l.id} style={s.box}>
              <Text style={s.title}>{l.title || l.id.slice(0, 8)}</Text>
              <Text style={s.sub}>{t(linkStateKey(l))}</Text>
              <Text style={s.sub}>{l.expiresAt}</Text>
              {!l.revokedAt ? (
                <View style={s.row}>
                  <Button
                    label={l.enabled ? t('booking_link_disable') : t('booking_link_enable')}
                    variant="secondary"
                    disabled={busy}
                    onPress={() => void booking.setLinkEnabled(l, !l.enabled).catch(() => {})}
                  />
                  <Button
                    label={t('booking_link_revoke')}
                    variant="ghost"
                    disabled={busy}
                    onPress={() => void booking.revokeLink(l).catch(() => {})}
                  />
                </View>
              ) : null}
            </View>
          ))}

          {/* ---- Yêu cầu đặt lịch ---- */}
          <SectionLabel>{t('booking_requests_title')}</SectionLabel>
          <Button label={t('booking_refresh')} variant="ghost" disabled={busy} onPress={() => { setConvertNotice(null); booking.onReload(); }} />
          {convertNotice ? <Notice tone="info">{convertNotice}</Notice> : null}
          {booking.requests.length === 0 ? <Text style={s.caption}>{t('booking_requests_empty')}</Text> : null}
          {booking.requests.map(req => {
            const actions = nextBookingStatuses(req.status);
            return (
              <View key={req.id} style={s.box}>
                <Text style={s.title}>{req.code} · {t(bookingStatusKey(req.status))}</Text>
                <Text style={s.sub}>{bookingCustomerLine(req)}</Text>
                <Text style={s.sub}>{req.packageName} · {bookingRequestWhen(req)}</Text>
                <Text style={s.sub}>
                  {t('booking_vnd', { p0: formatBookingVnd(req.price) })} · {t('booking_package_deposit')}: {t('booking_vnd', { p0: formatBookingVnd(req.deposit) })}
                </Text>
                <Text style={s.sub}>
                  {req.depositPaid ? t('booking_request_deposit_paid') : t('booking_request_deposit_unpaid')}
                  {req.depositReference ? ` · ${req.depositReference}` : ''}
                </Text>
                {req.customer.note ? <Text style={s.sub}>{req.customer.note}</Text> : null}
                {req.clientId && req.sessionId ? (
                  <Text style={s.sub}>{t('booking_request_linked')} · {req.clientId.slice(0, 8)} · {req.sessionId.slice(0, 8)}</Text>
                ) : null}
                <View style={s.row}>
                  {actions.map(to => (
                    <Button
                      key={to}
                      label={t(bookingActionKey(to))}
                      variant={to === 'cancelled' ? 'ghost' : 'secondary'}
                      disabled={busy}
                      onPress={() => void runRequest(() => booking.setStatus(req, to))}
                    />
                  ))}
                </View>
                <View style={s.row}>
                  <Button
                    label={req.depositPaid ? t('booking_request_unmark_paid') : t('booking_request_mark_paid')}
                    variant="secondary"
                    disabled={busy}
                    onPress={() => void runRequest(() => booking.setDeposit(req, !req.depositPaid, req.depositReference || ''))}
                  />
                  {!req.clientId || !req.sessionId ? (
                    <Button
                      label={t('booking_request_convert')}
                      disabled={busy || req.status === 'cancelled'}
                      loading={booking.busyKey === `req:${req.id}:convert`}
                      onPress={() => void runRequest(() => booking.convert(req), true)}
                    />
                  ) : null}
                </View>
              </View>
            );
          })}
        </>
      )}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  caption: { ...typography.caption, lineHeight: 17 },
  box: { gap: spacing.sm, padding: spacing.md, borderRadius: 12, borderWidth: 1, borderColor: colors.border },
  title: { ...typography.heading, fontSize: 15 },
  sub: { ...typography.caption, color: colors.textMuted, lineHeight: 18 },
  row: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  multiline: { minHeight: 72, textAlignVertical: 'top' },
  mono: { ...typography.caption, color: colors.text, lineHeight: 18 },
});
