import { useState } from 'react';
import { ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, Card, EmptyState, Field, Input, Notice, Pill, SectionLabel } from '../../ui/components';
import { colors, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import type { CreatedShare, CreateShareOptions, ShareFeedback, ShareSummary } from '../api';
import { ChipGroup, ErrorText, PanelHeader, Thumb, ToggleRow, WatermarkField } from '../widgets';
import {
  coverageProblem, downloadHint, expiryText, MIN_PASSWORD, passwordProblem, rankPicks, shareState, shareTraits,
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
  shotOf: (imageId: string) => { uri: string; filename: string } | undefined;
  /** Gắn cờ các ảnh khách chọn. */
  onFlagPicks?: (imageIds: string[]) => void;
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
  const [allowDownload, setAllowDownload] = useState(false);
  const [created, setCreated] = useState<{ url: string; id: string; locked: boolean } | null>(null);

  const create = useAction();
  const badPassword = passwordProblem(password);
  const gap = coverageProblem(visibleFor?.({ minRating, flaggedOnly }));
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
      allowDownload: allowDownload || undefined,
    });
    setCreated({ url: res.url, id: res.id, locked: password !== '' });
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
        <ToggleRow
          label="Cho khách tải ảnh"
          hint={downloadHint(allowDownload, watermark)}
          value={allowDownload}
          onChange={setAllowDownload}
        />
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
        {badPassword ? <ErrorText>{badPassword}</ErrorText> : null}
        {create.error ? <ErrorText>{create.error}</ErrorText> : null}
        <Button label="Tạo link" loading={create.busy} disabled={badPassword !== null}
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
          />
        ))}
      </View>
    </ScrollView>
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
  now,
  onCopy,
  onRevoke,
  onLoadFeedback,
  shotOf,
  onFlagPicks,
}: {
  share: ShareSummary;
  now: number;
  onCopy?: (url: string) => Promise<void> | void;
  onRevoke: (id: string) => Promise<void>;
  onLoadFeedback: (id: string) => Promise<ShareFeedback>;
  shotOf: (id: string) => { uri: string; filename: string } | undefined;
  onFlagPicks?: (ids: string[]) => void;
}) {
  const [confirming, setConfirming] = useState(false);
  const [feedback, setFeedback] = useState<ShareFeedback | null>(null);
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
        {share.hasPassword ? <Pill label="Có mật khẩu" /> : null}
        <Pill label={expiryText(share, now)} tone={active ? 'success' : 'neutral'} dot={active} />
      </View>

      {share.photoCount !== undefined ? (
        <Text style={s.caption}>
          {`${share.photoCount} ảnh · ♥ ${share.favouriteCount ?? 0} · ${share.commentCount ?? 0} góp ý`}
        </Text>
      ) : null}
      {traits ? <Text style={s.caption}>{traits}</Text> : null}

      {active && share.url && onCopy ? <CopyButton url={share.url} onCopy={onCopy} /> : null}
      {active && share.url && !onCopy ? (
        <Text style={s.url} selectable>
          {share.url}
        </Text>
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
});
