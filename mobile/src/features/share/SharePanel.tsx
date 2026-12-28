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
import { useObservable } from '../../state/store';
import { ChipGroup, ErrorText, PanelHeader, Thumb, ToggleRow, WatermarkField } from '../widgets';
import { LeakTraceSection, type LeakTraceActions } from './LeakTraceSection';
import {
  attentionLine, formatDwell, GuestInsights, rankAttention, watchingText,
} from './insights';
import { logoPicker } from './logoPicker';
import { QrBlock } from './ShareQrSection';
import { SubmissionBlock, type SubmissionActions } from './SubmissionBlock';
import {
  coverageProblem, DEFAULT_LOGO, downloadHint, expiryText, LOGO_OPACITIES, LOGO_POSITIONS, LOGO_SIZES,
  logoCreateOptions, logoDataUrl, logoPlacementHint, logoProblem, MIN_PASSWORD, parseSelectionLimit, passwordProblem, rankPicks,
  shareHasLogo, shareState, shareTraits,
} from './status';

const EXPIRY = [
  { value: 1, label: '1 ngày' },
  { value: 7, label: '7 ngày' },
  { value: 30, label: '30 ngày' },
  { value: 90, label: '90 ngày' },
] as const;

const RATINGS = [
  { value: 0, label: 'Mọi ảnh' },
  { value: 3, label: '3★+', a11y: 'Từ 3 sao' },
  { value: 4, label: '4★+', a11y: 'Từ 4 sao' },
  { value: 5, label: '5★', a11y: '5 sao' },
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
  logo,
  logoLoading,
  logoError,
  onUploadLogo,
  onRemoveLogo,
  leakTrace,
  /** Thống kê mức chú ý của khách; vắng là ẩn phần này. */
  insights,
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
        title="Chia sẻ cho khách"
        subtitle="Khách mở link trên trình duyệt để xem, chọn ảnh thích và để lại góp ý."
      />

      <Card style={s.card}>
        <Field label="Tiêu đề khách nhìn thấy">
          <Input
            value={title}
            onChangeText={setTitle}
            aria-label="Tiêu đề khách nhìn thấy"
            maxLength={120}
          />
        </Field>
        <Field label="Link hết hạn sau">
          <ChipGroup label="Link hết hạn sau" options={EXPIRY} value={days} onChange={setDays} />
        </Field>
        <Field label="Ảnh được chia sẻ" hint="Ảnh đã loại không bao giờ hiện cho khách.">
          <ChipGroup label="Ảnh được chia sẻ" options={RATINGS} value={minRating} onChange={setMinRating} />
          <ToggleRow label="Chỉ ảnh có cờ" value={flaggedOnly} onChange={setFlaggedOnly} />
        </Field>
        <ToggleRow label="Hiện tên file" value={showFilenames} onChange={setShowFilenames} />
        <ToggleRow
          label="Hiện màu đã chỉnh"
          hint={
            graded
              ? 'Khách thấy preset và chỉnh sửa của bạn. Ảnh chụp thêm sau khi tạo link hiện đúng màu bạn đặt cho ảnh chụp tiếp, không đặt thì là màu gốc.'
              : 'Khách thấy ảnh màu gốc từ máy ảnh.'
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
          label="Cho khách tải ảnh"
          hint={downloadHint(allowDownload, watermark, logoOn && hasLogo)}
          value={allowDownload}
          onChange={setAllowDownload}
        />
        <ToggleRow
          label="Album trực tiếp"
          hint="Trang khách tự cập nhật ảnh mới lọt bộ lọc mà không tải lại, và có chế độ trình chiếu cho màn hình lớn."
          value={liveOn}
          onChange={setLiveOn}
        />
        <ToggleRow
          label="Cho khách chốt ảnh"
          hint="Khách chọn xong bấm chốt, danh sách khoá lại và bạn nhận được ngay. Mỗi link chỉ một người chốt được."
          value={selectionOn}
          onChange={setSelectionOn}
        />
        {selectionOn ? (
          <Field label="Số ảnh được chọn" hint="Khách không chốt được quá số này, chọn ít hơn thì vẫn được. Bỏ trống là không giới hạn.">
            <Input
              value={selectionText}
              onChangeText={setSelectionText}
              aria-label="Số ảnh được chọn"
              inputMode="numeric"
              maxLength={4}
            />
          </Field>
        ) : null}
        <Field
          label="Mật khẩu (không bắt buộc)"
          hint={`Ít nhất ${MIN_PASSWORD} ký tự. Đặt xong sẽ không xem lại được.`}
        >
          <Input
            value={password}
            onChangeText={setPassword}
            aria-label="Mật khẩu, không bắt buộc"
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
        <Button label="Tạo link" loading={create.busy} disabled={badPassword !== null || logoGap !== null || badSelection !== null}
          onPress={() => void create.run(submit)} />
      </Card>

      {created ? (
        <Card style={[s.card, s.created]}>
          <Text style={s.name}>Link đã sẵn sàng</Text>
          <Text style={s.url} selectable>
            {created.url}
          </Text>
          {onCopy ? (
            <CopyButton url={created.url} onCopy={onCopy} />
          ) : (
            <Text style={s.caption}>Nhấn giữ link ở trên để chọn và chép.</Text>
          )}
          <QrBlock
            shareId={created.id}
            sessionName={defaultTitle}
            shareTitle={created.shareTitle}
            url={created.url}
          />
          <Notice>
            {created.locked
              ? 'Hãy chép ngay: link chỉ hiện một lần. Gửi mật khẩu cho khách qua kênh khác với link.'
              : 'Hãy chép ngay: link chỉ hiện một lần. Link chưa đặt mật khẩu nên ai có link cũng xem được ảnh.'}
          </Notice>
        </Card>
      ) : null}

      <View style={s.section}>
        <SectionLabel>{`Các link đã tạo (${shares.length})`}</SectionLabel>
        {error ? <ErrorText>{error}</ErrorText> : null}
        {!loading && !error && shares.length === 0 ? (
          <EmptyState icon="↗" title="Chưa có link nào" body="Tạo link ở trên rồi gửi cho khách." />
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
        throw new UserError(e instanceof Error ? e.message : 'Không chọn được logo.');
      }
      if (!picked || !onUpload) return;
      await onUpload(picked.pngBase64);
      onUploaded();
    });

  return (
    <>
      <Field label="Logo studio (không bắt buộc)">
        {loading ? <Text style={s.caption}>Đang tải logo…</Text> : null}
        {!loading && loadError ? <ErrorText>{loadError}</ErrorText> : null}
        {!loading && !loadError && logo ? (
          <View style={s.logoRow}>
            <Image
              source={{ uri: logoDataUrl(logo.pngBase64) }}
              style={s.logoPreview}
              resizeMode="contain"
              accessibilityLabel="Logo studio hiện tại"
            />
            <View style={s.logoMeta}>
              <Text style={s.caption}>{`${logo.width}×${logo.height} px · ${formatBytes(logo.byteSize)}`}</Text>
              <View style={s.logoButtons}>
                {logoPicker ? (
                  <Button
                    label="Đổi logo"
                    variant="secondary"
                    loading={upload.busy}
                    onPress={() => void pickAndUpload()}
                  />
                ) : null}
                {onRemove ? (
                  <Button
                    label="Xoá logo"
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
              <Button label="Chọn logo" variant="secondary" loading={upload.busy} onPress={() => void pickAndUpload()} />
            ) : (
              <Text style={s.caption}>
                Bản này chưa chọn được ảnh từ thư viện. Trên iOS, logo chọn qua module ảnh của ứng dụng.
              </Text>
            )}
            <Text style={s.caption}>PNG hoặc JPEG, tối đa 2 MB. Máy chủ chuẩn hoá lại ảnh trước khi lưu.</Text>
          </View>
        ) : null}
        {upload.error ? <ErrorText>{upload.error}</ErrorText> : null}
        {remove.error ? <ErrorText>{remove.error}</ErrorText> : null}
      </Field>

      <ToggleRow
        label="Đóng logo lên ảnh"
        hint={
          !logo
            ? 'Tải logo lên trước, rồi bật để đóng lên mọi ảnh khách xem.'
            : enabled
              ? 'Logo được chụp vào link lúc tạo. Chữ đóng dấu vẫn ở góc dưới bên phải.'
              : 'Logo hiện không đóng lên ảnh của link mới.'
        }
        value={enabled}
        onChange={onEnabledChange}
        disabled={!logo}
      />
      {logo && enabled ? (
        <>
          <Field label="Vị trí logo" hint={logoPlacementHint(choice.position)}>
            <ChipGroup
              label="Vị trí logo"
              options={LOGO_POSITIONS}
              value={choice.position}
              onChange={position => onChoiceChange({ ...choice, position })}
              scroll
            />
          </Field>
          <Field label="Cỡ logo">
            <ChipGroup
              label="Cỡ logo"
              options={LOGO_SIZES}
              value={choice.scale}
              onChange={scale => onChoiceChange({ ...choice, scale })}
            />
          </Field>
          <Field label="Độ rõ logo">
            <ChipGroup
              label="Độ rõ logo"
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
        label={copied ? 'Đã chép link' : 'Chép link'}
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
  insights?: { load: (shareId: string) => Promise<ShareInsights> };
}) {
  const [confirming, setConfirming] = useState(false);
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
          {share.title || 'Không có tiêu đề'}
        </Text>
        {shareHasLogo(share) ? <Pill label="Logo" tone="accent" /> : null}
        {share.live ? <Pill label="Live" tone="accent" /> : null}
        {share.hasPassword ? <Pill label="Có mật khẩu" /> : null}
        <Pill label={expiryText(share, now)} tone={active ? 'success' : 'neutral'} dot={active} />
      </View>

      {share.photoCount !== undefined ? (
        <Text style={s.caption}>
          {`${share.photoCount} ảnh · ♥ ${share.favouriteCount ?? 0} · ${share.commentCount ?? 0} góp ý`}
        </Text>
      ) : null}
      {traits ? <Text style={s.caption}>{traits}</Text> : null}

      {share.selection && submissions ? (
        <SubmissionBlock share={share} actions={submissions} shotOf={shotOf} onFlagPicks={onFlagPicks} />
      ) : null}

      {insights ? (
        <Button
          label={showInsights ? 'Ẩn thống kê xem ảnh' : 'Thống kê xem ảnh'}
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
          <Text style={s.caption}>Khách sẽ không mở được link này nữa. Không thể khôi phục.</Text>
          <View style={s.actions}>
            <Button label="Giữ lại" variant="secondary" onPress={() => setConfirming(false)} style={s.grow} />
            <Button
              label="Thu hồi link"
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
            label={feedback ? 'Tải lại góp ý' : 'Xem góp ý'}
            variant="secondary"
            loading={load.busy}
            onPress={() =>
              void load.run(async () => setFeedback(await onLoadFeedback(share.id)))
            }
            style={s.grow}
          />
          {active ? (
            <Button label="Thu hồi" variant="danger" onPress={() => setConfirming(true)} style={s.grow} />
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
  const nameOf = (id: string, fallback?: string) => shotOf(id)?.filename ?? fallback ?? 'Ảnh';
  return (
    <View style={s.section}>
      <View style={s.head}>
        <Text style={[s.label, s.grow]}>Khách đang xem</Text>
        <Button
          label="Làm mới"
          variant="secondary"
          loading={state.loading}
          onPress={() => void ctrl.reload()}
        />
      </View>
      {state.error ? <ErrorText>{state.error}</ErrorText> : null}
      {!report && state.loading ? <Text style={s.caption}>Đang tải thống kê…</Text> : null}
      {report && summary ? (
        <>
          <Text style={s.attentionTitle}>{watchingText(report.watching.count)}</Text>
          {report.watching.images.length > 0 ? (
            <Text style={s.caption}>
              {`Đang xem: ${report.watching.images.map(x => `${nameOf(x.imageId)} (${x.count})`).join(', ')}`}
            </Text>
          ) : null}
          <Text style={s.caption}>
            {`${summary.totalOpens} lượt mở · tổng thời gian dừng ${formatDwell(summary.totalDwellMs)}`}
          </Text>
          {summary.longest.length > 0 ? (
            <View style={s.section}>
              <Text style={s.label}>Xem lâu nhất</Text>
              {summary.longest.map(row => (
                <View key={row.imageId} style={s.attentionRow}>
                  <Text style={[s.caption, s.grow]} numberOfLines={1}>{nameOf(row.imageId, row.filename)}</Text>
                  <Text style={s.caption}>{attentionLine(row)}</Text>
                </View>
              ))}
            </View>
          ) : (
            <Text style={s.caption}>Chưa có lượt xem ảnh lớn nào.</Text>
          )}
          {summary.skippedCount > 0 ? (
            <View style={s.section}>
              <Text style={s.label}>{`Bị bỏ qua (${summary.skippedCount})`}</Text>
              {summary.skipped.map(row => (
                <View key={row.imageId} style={s.attentionRow}>
                  <Text style={[s.caption, s.grow]} numberOfLines={1}>{nameOf(row.imageId, row.filename)}</Text>
                  <Text style={s.caption}>{attentionLine(row)}</Text>
                </View>
              ))}
              {summary.skippedCount > summary.skipped.length ? (
                <Text style={s.caption}>{`… và ${summary.skippedCount - summary.skipped.length} ảnh nữa`}</Text>
              ) : null}
            </View>
          ) : null}
          {report.hiddenImages > 0 ? (
            <Text style={s.caption}>
              {`${report.hiddenImages} ảnh đã có số liệu nhưng không còn hiện trong link.`}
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
    return <Text style={s.caption}>Khách chưa chọn ảnh hay góp ý gì.</Text>;
  }
  return (
    <View style={s.section}>
      {picks.length > 0 ? (
        <>
          <Text style={s.label}>{`Khách thích ${picks.length} ảnh`}</Text>
          <View style={s.clip}>
            <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.picks}>
              {picks.map(p => {
                const shot = shotOf(p.imageId);
                return (
                  <View
                    key={p.imageId}
                    style={s.pick}
                    accessible
                    aria-label={`${shot?.filename ?? 'Ảnh đã xoá'}, ${p.count} lượt thích`}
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
              label={`Gắn cờ ${picks.length} ảnh khách thích`}
              variant="secondary"
              onPress={() => onFlagPicks(picks.map(p => p.imageId))}
            />
          ) : null}
        </>
      ) : null}

      {feedback.comments.map((c, i) => (
        <View key={`${c.imageId}-${c.createdAt}-${i}`} style={s.comment}>
          <Text style={s.caption}>
            {`${c.author || 'Khách'} · ${shotOf(c.imageId)?.filename ?? 'ảnh đã xoá'}`}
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
