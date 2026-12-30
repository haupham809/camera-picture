import { localeTag, t } from '../../i18n';
import { useEffect, useMemo, useState } from 'react';
import { Image, ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, Card, EmptyState, Field, Input, Notice, Pill, SectionLabel } from '../../ui/components';
import { formatBytes } from '../../ui/format';
import { colors, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import { UserError } from '../../state/messages';
import type {
  CreatedShare, CreateShareOptions, ShareFeedback, ShareInsights, ShareSummary, WatermarkLogoInfo, WatermarkLogoOptions,
} from '../api';
import { IDLE_SHARE_RECEIPT, receiptHeadline, ShareReceiptController, type ReceiptActions } from '../../state/shareReceipt';
import { useObservable } from '../../state/store';
import { ChipGroup, ErrorText, PanelHeader, Thumb, ToggleRow, WatermarkField } from '../widgets';
import { LeakTraceSection, type LeakTraceActions } from './LeakTraceSection';
import {
  attentionLine, formatDwell, GuestInsights, rankAttention, watchingText,
} from './insights';
import { logoPicker } from './logoPicker';
import { QrBlock } from './ShareQrSection';
import { PhotoOrdersBlock, type PhotoOrderPanelActions } from './PhotoOrdersBlock';
import { SubmissionBlock, type SubmissionActions } from './SubmissionBlock';
import {
  coverageProblem, DEFAULT_LOGO, downloadHint, expiryText, LOGO_OPACITIES, LOGO_POSITIONS, LOGO_SIZES,
  logoCreateOptions, logoDataUrl, logoPlacementHint, logoProblem, MIN_PASSWORD, parseSelectionLimit, passwordProblem, rankPicks,
  shareHasLogo, shareState, shareTraits,
} from './status';

const expiryOptions = () => [
  { value: 1, label: t('n_1_day') },
  { value: 7, label: t('n_7_days') },
  { value: 30, label: t('n_30_days') },
  { value: 90, label: t('n_90_days') },
] as const;

const ratingOptions = () => [
  { value: 0, label: t('all_photos') },
  { value: 3, label: '3★+', a11y: t('from_3_stars') },
  { value: 4, label: '4★+', a11y: t('from_4_stars') },
  { value: 5, label: '5★', a11y: t('five_stars_a11y') },
] as const;

/**
 * Chia sẻ buổi chụp cho khách.
 *
 * Mọi link đều có hạn (mặc định 7 ngày, không có lựa chọn "mãi mãi"): link nằm
 * trong khung chat của khách nhiều năm, còn nhiếp ảnh gia thì quên nó sau một tuần.
 */
export function SharePanel({
  shares,
  visibleFor,
  defaultTitle = '',
  loading,
  error,
  onCreate,
  onCopy,
  onRevoke,
  onLoadFeedback,
  shotOf,
  onFlagPicks,
  submissions,
  receipts,
  logo,
  logoLoading,
  logoError,
  onUploadLogo,
  onRemoveLogo,
  leakTrace,
  /** Thống kê mức chú ý của khách; vắng là ẩn phần này. */
  insights,
  photoOrders,
  now = Date.now(),
}: {
  shares: ShareSummary[];
  /** Số ảnh khách sẽ thấy lúc này với bộ lọc đang chọn, và số ảnh khớp bộ lọc. */
  visibleFor?: (f: { minRating: number; flaggedOnly: boolean }) => { visible: number; matching: number };
  defaultTitle?: string;
  loading?: boolean;
  error?: string | null;
  onCreate: (opts: CreateShareOptions) => Promise<CreatedShare>;
  /** Chép vào bộ nhớ tạm. React Native không còn Clipboard trong lõi nên bên gọi tiêm
   *  vào. Bỏ trống thì không có nút chép, người dùng nhấn giữ link để chọn. */
  onCopy?: (url: string) => Promise<void> | void;
  onRevoke: (shareId: string) => Promise<void>;
  onLoadFeedback: (shareId: string) => Promise<ShareFeedback>;
  shotOf: (imageId: string) => { uri: string; filename: string; rejected?: boolean } | undefined;
  /** Gắn cờ các ảnh khách chọn. */
  onFlagPicks?: (imageIds: string[]) => void;
  /** Đọc, mở lại và dùng danh sách khách đã chốt. */
  submissions?: SubmissionActions;
  /** Tải PDF và mở lại biên nhận giao ảnh. */
  receipts?: ReceiptActions;
  /** Đơn khách đặt trên link nhận đặt ảnh (khi studio đã bật bán hàng). */
  photoOrders?: PhotoOrderPanelActions;
  /** Logo studio đang lưu trên máy chủ; `null` là chưa tải lên. */
  logo?: WatermarkLogoInfo | null;
  logoLoading?: boolean;
  logoError?: string | null;
  onUploadLogo?: (pngBase64: string) => Promise<WatermarkLogoInfo>;
  onRemoveLogo?: () => Promise<void>;
  /** Truy vết ảnh rò rỉ; vắng là ẩn phần này (ví dụ máy chủ chưa bật). */
  leakTrace?: LeakTraceActions;
  insights?: { load: (shareId: string) => Promise<ShareInsights> };
  now?: number;
}) {
  const [title, setTitle] = useState(defaultTitle);
  const [days, setDays] = useState<number>(7);
  const [password, setPassword] = useState('');
  const [minRating, setMinRating] = useState<number>(0);
  const [flaggedOnly, setFlaggedOnly] = useState(false);
  const [showFilenames, setShowFilenames] = useState(false);
  // Bật sẵn: gửi khách bản chưa chỉnh là ngoại lệ, không phải mặc định.
  const [graded, setGraded] = useState(true);
  const [watermark, setWatermark] = useState('');
  const [logoOn, setLogoOn] = useState(false);
  const [logoChoice, setLogoChoice] = useState<WatermarkLogoOptions>(DEFAULT_LOGO);
  const [allowDownload, setAllowDownload] = useState(false);
  const [liveOn, setLiveOn] = useState(false);
  const [selectionOn, setSelectionOn] = useState(false);
  const [selectionText, setSelectionText] = useState('');
  const [receiptOn, setReceiptOn] = useState(false);
  const [ordersOn, setOrdersOn] = useState(false);
  const [created, setCreated] = useState<{
    url: string; id: string; locked: boolean; shareTitle?: string;
  } | null>(null);

  const create = useAction();
  const badPassword = passwordProblem(password);
  const gap = coverageProblem(visibleFor?.({ minRating, flaggedOnly }));
  const hasLogo = !!logo;
  const logoGap = logoProblem(logoOn, hasLogo);
  const selection = parseSelectionLimit(selectionText);
  const badSelection = selectionOn ? selection.problem : null;
  const submit = async () => {
    const res = await onCreate({
      title: title.trim() || undefined,
      expiresInDays: days,
      password: password || undefined,
      minRating: minRating || undefined,
      flaggedOnly: flaggedOnly || undefined,
      showFilenames: showFilenames || undefined,
      graded,
      watermark: watermark.trim() || undefined,
      watermarkLogo: logoCreateOptions(logoOn, hasLogo, logoChoice),
      allowDownload: allowDownload || undefined,
      selection: selectionOn ? { limit: selection.limit } : undefined,
      live: liveOn || undefined,
      receipt: receiptOn || undefined,
      orders: ordersOn || undefined,
    });
    setCreated({
      url: res.url, id: res.id, locked: password !== '', shareTitle: title.trim() || undefined,
    });
    // Không giữ mật khẩu trong bộ nhớ lâu hơn cần thiết.
    setPassword('');
  };

  return (
    <ScrollView style={s.wrap} contentContainerStyle={s.content} keyboardShouldPersistTaps="handled">
      <PanelHeader
        title={t('share_with_client')}
        subtitle={t('clients_open_the_link_in_a_browser_to_view_photo')}
      />

      <Card style={s.card}>
        <Field label={t('title_clients_see')}>
          <Input
            value={title}
            onChangeText={setTitle}
            aria-label={t('title_clients_see')}
            maxLength={120}
          />
        </Field>
        <Field label={t('link_expires_after')}>
          <ChipGroup label={t('link_expires_after')} options={expiryOptions()} value={days} onChange={setDays} />
        </Field>
        <Field label={t('shared_photos')} hint={t('rejected_photos_never_appear_for_clients')}>
          <ChipGroup label={t('shared_photos')} options={ratingOptions()} value={minRating} onChange={setMinRating} />
          <ToggleRow label={t('flagged_only')} value={flaggedOnly} onChange={setFlaggedOnly} />
        </Field>
        <ToggleRow label={t('show_file_names')} value={showFilenames} onChange={setShowFilenames} />
        <ToggleRow
          label={t('show_edited_color')}
          hint={
            graded
              ? t('clients_see_your_preset_and_edits_photos_taken_a')
              : t('clients_see_the_original_camera_color')
          }
          value={graded}
          onChange={setGraded}
        />
        <WatermarkField value={watermark} onChange={setWatermark} />
        <LogoField
          logo={logo ?? null}
          loading={!!logoLoading}
          loadError={logoError ?? null}
          enabled={logoOn && hasLogo}
          onEnabledChange={setLogoOn}
          choice={logoChoice}
          onChoiceChange={setLogoChoice}
          onUpload={onUploadLogo}
          onUploaded={() => setLogoOn(true)}
          onRemove={onRemoveLogo}
          onRemoved={() => setLogoOn(false)}
        />
        <ToggleRow
          label={t('allow_clients_to_download')}
          hint={downloadHint(allowDownload, watermark, logoOn && hasLogo)}
          value={allowDownload}
          onChange={setAllowDownload}
        />
        <ToggleRow
          label={t('live_album')}
          hint={t('the_client_page_updates_with_new_photos_matching')}
          value={liveOn}
          onChange={setLiveOn}
        />
        <ToggleRow
          label={t('allow_clients_to_finalize_selection')}
          hint={t('clients_pick_photos_and_finalize_the_list_locks')}
          value={selectionOn}
          onChange={setSelectionOn}
        />
        <ToggleRow
          label={t('photo_delivery_receipt')}
          hint={t('photo_delivery_receipt_hint')}
          value={receiptOn}
          onChange={setReceiptOn}
        />
        <ToggleRow
          label={t('photo_orders_toggle')}
          hint={t('photo_orders_toggle_hint')}
          value={ordersOn}
          onChange={setOrdersOn}
        />
        {selectionOn ? (
          <Field label={t('photo_limit')} hint={t('clients_cannot_finalize_more_than_this_fewer_is')}>
            <Input
              value={selectionText}
              onChangeText={setSelectionText}
              aria-label={t('photo_limit')}
              inputMode="numeric"
              maxLength={4}
            />
          </Field>
        ) : null}
        <Field
          label={t('password_optional')}
          hint={t('at_least_p0_characters_it_cannot_be_viewed_again', { p0: MIN_PASSWORD })}
        >
          <Input
            value={password}
            onChangeText={setPassword}
            aria-label={t('password_optional_2')}
            secureTextEntry
            autoCapitalize="none"
            autoComplete="new-password"
          />
        </Field>
        {gap ? <Notice>{gap}</Notice> : null}
        {logoGap ? <Notice>{logoGap}</Notice> : null}
        {badSelection ? <ErrorText>{badSelection}</ErrorText> : null}
        {badPassword ? <ErrorText>{badPassword}</ErrorText> : null}
        {create.error ? <ErrorText>{create.error}</ErrorText> : null}
        <Button label={t('create_link')} loading={create.busy} disabled={badPassword !== null || logoGap !== null || badSelection !== null}
          onPress={() => void create.run(submit)} />
      </Card>

      {created ? (
        <Card style={[s.card, s.created]}>
          <Text style={s.name}>{t('link_is_ready')}</Text>
          <Text style={s.url} selectable>
            {created.url}
          </Text>
          {onCopy ? (
            <CopyButton url={created.url} onCopy={onCopy} />
          ) : (
            <Text style={s.caption}>{t('hold_the_link_above_to_select_and_copy')}</Text>
          )}
          <QrBlock
            shareId={created.id}
            sessionName={defaultTitle}
            shareTitle={created.shareTitle}
            url={created.url}
          />
          <Notice>
            {created.locked
              ? t('copy_it_now_the_link_is_shown_only_once_send_the')
              : t('copy_it_now_the_link_is_shown_only_once_the_link')}
          </Notice>
        </Card>
      ) : null}

      <View style={s.section}>
        <SectionLabel>{t('created_links_p0', { p0: shares.length })}</SectionLabel>
        {error ? <ErrorText>{error}</ErrorText> : null}
        {!loading && !error && shares.length === 0 ? (
          <EmptyState icon="↗" title={t('no_links_yet')} body={t('create_a_link_above_and_send_it_to_the_client')} />
        ) : null}
        {shares.map(share => (
          <ShareCard
            key={share.id}
            share={share}
            sessionName={defaultTitle}
            now={now}
            onCopy={onCopy}
            onRevoke={async id => {
              await onRevoke(id);
              // Link vừa tạo mà bị thu hồi thì thẻ "đã sẵn sàng" không còn đúng.
              setCreated(c => (c?.id === id ? null : c));
            }}
            onLoadFeedback={onLoadFeedback}
            shotOf={shotOf}
            onFlagPicks={onFlagPicks}
            submissions={submissions}
            receipts={receipts}
            photoOrders={photoOrders}
            insights={insights}
          />
        ))}
      </View>

      <LeakTraceSection trace={leakTrace} />
    </ScrollView>
  );
}

/**
 * Logo studio: xem/tải/xoá logo, rồi chọn vị trí, cỡ và độ rõ khi đóng lên ảnh.
 *
 * Logo nằm trên tài khoản chứ không riêng link nào; lúc tạo link nó được chụp vào
 * link nên đổi logo sau này không làm khách thấy khác ở link đã gửi.
 */
function LogoField({
  logo,
  loading,
  loadError,
  enabled,
  onEnabledChange,
  choice,
  onChoiceChange,
  onUpload,
  onUploaded,
  onRemove,
  onRemoved,
}: {
  logo: WatermarkLogoInfo | null;
  loading: boolean;
  loadError: string | null;
  enabled: boolean;
  onEnabledChange: (v: boolean) => void;
  choice: WatermarkLogoOptions;
  onChoiceChange: (v: WatermarkLogoOptions) => void;
  onUpload?: (pngBase64: string) => Promise<WatermarkLogoInfo>;
  onUploaded: () => void;
  onRemove?: () => Promise<void>;
  onRemoved: () => void;
}) {
  const upload = useAction();
  const remove = useAction();
  // Chọn ảnh hỏng/lớn quá cỡ là lỗi của người dùng, không phải lỗi máy chủ: giữ nguyên câu.
  const pickAndUpload = () =>
    upload.run(async () => {
      let picked: { pngBase64: string } | null;
      try {
        picked = logoPicker ? await logoPicker() : null;
      } catch (e) {
        throw new UserError(e instanceof Error ? e.message : t('could_not_select_a_logo'));
      }
      if (!picked || !onUpload) return;
      await onUpload(picked.pngBase64);
      onUploaded();
    });

  return (
    <>
      <Field label={t('studio_logo_optional')}>
        {loading ? <Text style={s.caption}>{t('loading_logo')}</Text> : null}
        {!loading && loadError ? <ErrorText>{loadError}</ErrorText> : null}
        {!loading && !loadError && logo ? (
          <View style={s.logoRow}>
            <Image
              source={{ uri: logoDataUrl(logo.pngBase64) }}
              style={s.logoPreview}
              resizeMode="contain"
              accessibilityLabel={t('current_studio_logo')}
            />
            <View style={s.logoMeta}>
              <Text style={s.caption}>{`${logo.width}×${logo.height} px · ${formatBytes(logo.byteSize)}`}</Text>
              <View style={s.logoButtons}>
                {logoPicker ? (
                  <Button
                    label={t('change_logo')}
                    variant="secondary"
                    loading={upload.busy}
                    onPress={() => void pickAndUpload()}
                  />
                ) : null}
                {onRemove ? (
                  <Button
                    label={t('remove_logo')}
                    variant="danger"
                    loading={remove.busy}
                    onPress={() =>
                      void remove.run(async () => {
                        await onRemove();
                        onRemoved();
                      })
                    }
                  />
                ) : null}
              </View>
            </View>
          </View>
        ) : null}
        {!loading && !loadError && !logo ? (
          <View style={s.logoEmpty}>
            {logoPicker && onUpload ? (
              <Button label={t('choose_logo')} variant="secondary" loading={upload.busy} onPress={() => void pickAndUpload()} />
            ) : (
              <Text style={s.caption}>
                {t('this_build_cannot_pick_photos_from_the_library_o_2')}</Text>
            )}
            <Text style={s.caption}>{t('png_or_jpeg_up_to_2_mb_the_server_normalizes_the')}</Text>
          </View>
        ) : null}
        {upload.error ? <ErrorText>{upload.error}</ErrorText> : null}
        {remove.error ? <ErrorText>{remove.error}</ErrorText> : null}
      </Field>

      <ToggleRow
        label={t('overlay_logo_on_photos')}
        hint={
          !logo
            ? t('upload_the_logo_first_then_turn_this_on_to_overl')
            : enabled
              ? t('the_logo_is_captured_into_the_link_when_created')
              : t('the_logo_is_not_overlaid_on_photos_in_new_links')
        }
        value={enabled}
        onChange={onEnabledChange}
        disabled={!logo}
      />
      {logo && enabled ? (
        <>
          <Field label={t('logo_position')} hint={logoPlacementHint(choice.position)}>
            <ChipGroup
              label={t('logo_position')}
              options={LOGO_POSITIONS}
              value={choice.position}
              onChange={position => onChoiceChange({ ...choice, position })}
              scroll
            />
          </Field>
          <Field label={t('logo_size')}>
            <ChipGroup
              label={t('logo_size')}
              options={LOGO_SIZES}
              value={choice.scale}
              onChange={scale => onChoiceChange({ ...choice, scale })}
            />
          </Field>
          <Field label={t('logo_opacity')}>
            <ChipGroup
              label={t('logo_opacity')}
              options={LOGO_OPACITIES}
              value={choice.opacity}
              onChange={opacity => onChoiceChange({ ...choice, opacity })}
            />
          </Field>
        </>
      ) : null}
    </>
  );
}

function CopyButton({ url, onCopy }: { url: string; onCopy: (url: string) => Promise<void> | void }) {
  const [copied, setCopied] = useState(false);
  const copy = useAction();
  const run = () =>
    copy.run(async () => {
      await onCopy(url);
      setCopied(true);
    });
  return (
    <>
      <Button
        label={copied ? t('link_copied') : t('copy_link')}
        variant="secondary"
        loading={copy.busy}
        onPress={() => void run()}
      />
      {copy.error ? <ErrorText>{copy.error}</ErrorText> : null}
    </>
  );
}

function ShareCard({
  share,
  sessionName,
  now,
  onCopy,
  onRevoke,
  onLoadFeedback,
  shotOf,
  onFlagPicks,
  submissions,
  receipts,
  photoOrders,
  insights,
}: {
  share: ShareSummary;
  sessionName: string;
  now: number;
  onCopy?: (url: string) => Promise<void> | void;
  onRevoke: (id: string) => Promise<void>;
  onLoadFeedback: (id: string) => Promise<ShareFeedback>;
  shotOf: (id: string) => { uri: string; filename: string; rejected?: boolean } | undefined;
  onFlagPicks?: (ids: string[]) => void;
  submissions?: SubmissionActions;
  receipts?: ReceiptActions;
  photoOrders?: PhotoOrderPanelActions;
  insights?: { load: (shareId: string) => Promise<ShareInsights> };
}) {
  const [confirming, setConfirming] = useState(false);
  const receiptController = useMemo(() => new ShareReceiptController(receipts ?? null), [receipts]);
  const receiptState = useObservable(receiptController, IDLE_SHARE_RECEIPT);
  const [feedback, setFeedback] = useState<ShareFeedback | null>(null);
  const [showInsights, setShowInsights] = useState(false);
  const load = useAction();
  const revoke = useAction();
  const active = shareState(share, now) === 'active';
  const traits = shareTraits(share);

  return (
    <Card style={s.card}>
      <View style={s.head}>
        <Text style={[s.name, s.grow]} numberOfLines={1}>
          {share.title || t('untitled')}
        </Text>
        {shareHasLogo(share) ? <Pill label="Logo" tone="accent" /> : null}
        {share.live ? <Pill label="Live" tone="accent" /> : null}
        {share.hasPassword ? <Pill label={t('password_protected')} /> : null}
        <Pill label={expiryText(share, now)} tone={active ? 'success' : 'neutral'} dot={active} />
      </View>

      {share.photoCount !== undefined ? (
        <Text style={s.caption}>
          {t('p0_photos_p1_p2_comments', { p0: share.photoCount, p1: share.favouriteCount ?? 0, p2: share.commentCount ?? 0 })}
        </Text>
      ) : null}
      {traits ? <Text style={s.caption}>{traits}</Text> : null}

      {share.receipt ? (
        <View style={s.section}>
          <Text style={s.label}>{t('photo_delivery_receipt')}</Text>
          {share.receiptSummary ? (
            <>
              <Text style={s.caption}>
                {receiptHeadline(
                  share.receiptSummary,
                  new Date(share.receiptSummary.confirmedAt).toLocaleString(localeTag(), {
                    dateStyle: 'short', timeStyle: 'short',
                  }),
                )}
              </Text>
              <View style={s.actions}>
                {receiptController.canDownload(share) ? (
                  <Button
                    label={t('download_receipt_pdf')}
                    variant="secondary"
                    loading={receiptState.busyId === share.id && receiptState.busyKind === 'download'}
                    disabled={receiptState.busyId !== null}
                    onPress={() => void receiptController.download(share)}
                    style={s.grow}
                  />
                ) : null}
                {receiptController.canReopen(share) ? (
                  <Button
                    label={t('reopen_receipt')}
                    variant="ghost"
                    loading={receiptState.busyId === share.id && receiptState.busyKind === 'reopen'}
                    disabled={receiptState.busyId !== null}
                    onPress={() => void receiptController.reopen(share)}
                    style={s.grow}
                  />
                ) : null}
              </View>
            </>
          ) : (
            <Text style={s.caption}>{t('receipt_not_confirmed')}</Text>
          )}
          {receiptState.error?.id === share.id ? <ErrorText>{receiptState.error.message}</ErrorText> : null}
        </View>
      ) : null}

      {share.orders ? (
        photoOrders ? (
          <PhotoOrdersBlock shareId={share.id} actions={photoOrders} />
        ) : (
          <Text style={s.caption}>{t('photo_orders_no_actions')}</Text>
        )
      ) : null}

      {share.selection && submissions ? (
        <SubmissionBlock share={share} actions={submissions} shotOf={shotOf} onFlagPicks={onFlagPicks} />
      ) : null}

      {insights ? (
        <Button
          label={showInsights ? t('hide_view_stats') : t('view_stats')}
          variant="secondary"
          onPress={() => setShowInsights(v => !v)}
        />
      ) : null}
      {showInsights && insights ? (
        <InsightsPanel load={insights.load} shareId={share.id} shotOf={shotOf} />
      ) : null}

      {active && share.url && onCopy ? <CopyButton url={share.url} onCopy={onCopy} /> : null}
      {active && share.url && !onCopy ? (
        <Text style={s.url} selectable>
          {share.url}
        </Text>
      ) : null}
      {active && share.url ? (
        <QrBlock
          shareId={share.id}
          sessionName={sessionName}
          shareTitle={share.title}
          url={share.url}
        />
      ) : null}

      {confirming ? (
        // Hỏi lại ngay tại chỗ: thu hồi là không đảo ngược được, và khách đang mở
        // link sẽ mất quyền xem.
        <View style={s.confirm}>
          <Text style={s.caption}>{t('clients_will_no_longer_be_able_to_open_this_link')}</Text>
          <View style={s.actions}>
            <Button label={t('keep_it')} variant="secondary" onPress={() => setConfirming(false)} style={s.grow} />
            <Button
              label={t('revoke_link')}
              variant="danger"
              loading={revoke.busy}
              onPress={() =>
                void revoke.run(async () => {
                  await onRevoke(share.id);
                  setConfirming(false);
                })
              }
              style={s.grow}
            />
          </View>
        </View>
      ) : (
        <View style={s.actions}>
          <Button
            label={feedback ? t('reload_feedback') : t('view_feedback')}
            variant="secondary"
            loading={load.busy}
            onPress={() =>
              void load.run(async () => setFeedback(await onLoadFeedback(share.id)))
            }
            style={s.grow}
          />
          {active ? (
            <Button label={t('revoke')} variant="danger" onPress={() => setConfirming(true)} style={s.grow} />
          ) : null}
        </View>
      )}
      {load.error ? <ErrorText>{load.error}</ErrorText> : null}
      {revoke.error ? <ErrorText>{revoke.error}</ErrorText> : null}

      {feedback ? <Feedback feedback={feedback} shotOf={shotOf} onFlagPicks={onFlagPicks} /> : null}
    </Card>
  );
}

/** "Đang có N khách xem" + ảnh xem lâu nhất + ảnh bị bỏ qua, tự làm mới khi mở. */
function InsightsPanel({
  load,
  shareId,
  shotOf,
}: {
  load: (shareId: string) => Promise<ShareInsights>;
  shareId: string;
  shotOf: (id: string) => { uri: string; filename: string } | undefined;
}) {
  const ctrl = useMemo(() => new GuestInsights({ getShareInsights: load }, shareId), [load, shareId]);
  const state = useObservable(ctrl, ctrl.getSnapshot());
  useEffect(() => {
    void ctrl.reload();
    ctrl.watch();
    return () => ctrl.stop();
  }, [ctrl]);

  const report = state.report;
  const summary = useMemo(() => (report ? rankAttention(report.photos) : null), [report]);
  const nameOf = (id: string, fallback?: string) => shotOf(id)?.filename ?? fallback ?? t('photo_noun');
  return (
    <View style={s.section}>
      <View style={s.head}>
        <Text style={[s.label, s.grow]}>{t('viewing_now')}</Text>
        <Button
          label={t('refresh')}
          variant="secondary"
          loading={state.loading}
          onPress={() => void ctrl.reload()}
        />
      </View>
      {state.error ? <ErrorText>{state.error}</ErrorText> : null}
      {!report && state.loading ? <Text style={s.caption}>{t('loading_stats')}</Text> : null}
      {report && summary ? (
        <>
          <Text style={s.attentionTitle}>{watchingText(report.watching.count)}</Text>
          {report.watching.images.length > 0 ? (
            <Text style={s.caption}>
              {t('viewing_p0', { p0: report.watching.images.map(x => `${nameOf(x.imageId)} (${x.count})`).join(', ') })}
            </Text>
          ) : null}
          <Text style={s.caption}>
            {t('p0_views_total_dwell_p1', { p0: summary.totalOpens, p1: formatDwell(summary.totalDwellMs) })}
          </Text>
          {summary.longest.length > 0 ? (
            <View style={s.section}>
              <Text style={s.label}>{t('viewed_longest')}</Text>
              {summary.longest.map(row => (
                <View key={row.imageId} style={s.attentionRow}>
                  <Text style={[s.caption, s.grow]} numberOfLines={1}>{nameOf(row.imageId, row.filename)}</Text>
                  <Text style={s.caption}>{attentionLine(row)}</Text>
                </View>
              ))}
            </View>
          ) : (
            <Text style={s.caption}>{t('no_long_photo_views_yet')}</Text>
          )}
          {summary.skippedCount > 0 ? (
            <View style={s.section}>
              <Text style={s.label}>{t('overlooked_p0', { p0: summary.skippedCount })}</Text>
              {summary.skipped.map(row => (
                <View key={row.imageId} style={s.attentionRow}>
                  <Text style={[s.caption, s.grow]} numberOfLines={1}>{nameOf(row.imageId, row.filename)}</Text>
                  <Text style={s.caption}>{attentionLine(row)}</Text>
                </View>
              ))}
              {summary.skippedCount > summary.skipped.length ? (
                <Text style={s.caption}>{t('and_p0_more_photos_2', { p0: summary.skippedCount - summary.skipped.length })}</Text>
              ) : null}
            </View>
          ) : null}
          {report.hiddenImages > 0 ? (
            <Text style={s.caption}>
              {t('p0_photos_have_data_but_no_longer_appear_in_the', { p0: report.hiddenImages })}
            </Text>
          ) : null}
        </>
      ) : null}
    </View>
  );
}

function Feedback({
  feedback,
  shotOf,
  onFlagPicks,
}: {
  feedback: ShareFeedback;
  shotOf: (id: string) => { uri: string; filename: string } | undefined;
  onFlagPicks?: (ids: string[]) => void;
}) {
  const picks = rankPicks(feedback.favourites);
  if (picks.length === 0 && feedback.comments.length === 0) {
    return <Text style={s.caption}>{t('clients_have_not_selected_photos_or_left_feedbac')}</Text>;
  }
  return (
    <View style={s.section}>
      {picks.length > 0 ? (
        <>
          <Text style={s.label}>{t('clients_liked_p0_photos', { p0: picks.length })}</Text>
          <View style={s.clip}>
            <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.picks}>
              {picks.map(p => {
                const shot = shotOf(p.imageId);
                return (
                  <View
                    key={p.imageId}
                    style={s.pick}
                    accessible
                    aria-label={t('p0_p1_likes', { p0: shot?.filename ?? t('photo_deleted'), p1: p.count })}
                  >
                    <View style={s.pickImg}>
                      <Thumb uri={shot?.uri ?? ''} size={64} />
                    </View>
                    <Text style={s.caption}>{`♥ ${p.count}`}</Text>
                  </View>
                );
              })}
            </ScrollView>
          </View>
          {onFlagPicks ? (
            <Button
              label={t('flag_p0_photos_clients_liked', { p0: picks.length })}
              variant="secondary"
              onPress={() => onFlagPicks(picks.map(p => p.imageId))}
            />
          ) : null}
        </>
      ) : null}

      {feedback.comments.map((c, i) => (
        <View key={`${c.imageId}-${c.createdAt}-${i}`} style={s.comment}>
          <Text style={s.caption}>
            {`${c.author || t('client')} · ${shotOf(c.imageId)?.filename ?? t('deleted_photo')}`}
          </Text>
          <Text style={s.commentText}>{c.text}</Text>
        </View>
      ))}
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  content: { padding: spacing.lg, gap: spacing.lg },
  section: { gap: spacing.sm },
  card: { gap: spacing.md },
  created: { borderColor: colors.success + '66' },
  clip: { overflow: 'hidden' },
  grow: { flex: 1 },
  head: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  name: { ...typography.body, fontWeight: '600' },
  label: { ...typography.label },
  caption: { ...typography.caption, lineHeight: 17 },
  url: { ...typography.mono, color: colors.text, lineHeight: 18 },
  actions: { flexDirection: 'row', gap: spacing.sm },
  confirm: { gap: spacing.sm },
  picks: { gap: spacing.sm },
  pick: { gap: 2, alignItems: 'center' },
  pickImg: { width: 64, height: 64, borderRadius: radius.sm, overflow: 'hidden' },
  comment: { borderLeftWidth: 2, borderLeftColor: colors.border, paddingLeft: spacing.md, gap: 2 },
  commentText: { ...typography.body, fontSize: 14, lineHeight: 20 },
  attentionTitle: { ...typography.body, fontWeight: '600' },
  attentionRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  logoRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.md },
  logoPreview: {
    width: 72, height: 56, borderRadius: radius.sm,
    backgroundColor: colors.surfaceRaised, borderWidth: 1, borderColor: colors.border,
  },
  logoMeta: { flex: 1, gap: spacing.sm },
  logoButtons: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  logoEmpty: { alignItems: 'flex-start', gap: spacing.sm },
});
