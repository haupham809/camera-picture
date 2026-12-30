import { t } from '../i18n';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type {
  CreateShareOptions, FeaturesApi, SessionExportOptions, ShareSummary, WatermarkLogoInfo,
} from '../features/api';
import type { CullAction } from '../features/cull/selection';
import { SuggestionPanel } from '../features/cull/SuggestionPanel';
import {
  ExportPanel, type ContactSheetActions, type DeviceActions, type SidecarActions,
} from '../features/export/ExportPanel';
import type { ExportRecipesActions } from '../features/export/ExportRecipesCard';
import type { AlbumLayoutActions } from '../features/export/AlbumLayoutCard';
import { IDLE_RECIPE_RUN, type RecipeRunTracker } from '../state/exportRecipes';
import type { TrackedJob } from '../features/export/jobs';
import { SharePanel } from '../features/share/SharePanel';
import type { PhotoOrderPanelActions } from '../features/share/PhotoOrdersBlock';
import { tracePicker } from '../features/share/tracePicker';
import { LeakTraceController } from '../state/leakTrace';
import type { CullingWatcher } from '../state/cullingReport';
import { matchesExport, type ExportTracker } from '../state/exportTracker';
import { errorText } from '../state/messages';
import { evaluatePattern, PLACEHOLDER_HINTS } from '../state/renamePattern';
import type { SessionStatsWatcher } from '../state/sessionStats';
import type { ShareInbox } from '../state/shareInbox';
import type { ReceiptActions } from '../state/shareReceipt';
import { useObservable } from '../state/store';
import { SessionStatsPanel } from '../features/stats/SessionStatsPanel';
import { Button, Field, Input, Notice } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import type { ShotView } from './types';

/**
 * Các bảng công cụ của buổi chụp, mỗi bảng một màn hình riêng.
 *
 * Tách khỏi lưới ảnh để lúc đang chụp không phải mang theo chúng. Đây là chỗ nối
 * bảng (chỉ nhận props) với kho trạng thái; theo dõi ở đây chứ không ở App để mỗi
 * lượt hỏi tiến độ không vẽ lại cả app.
 */
export function Frame({
  title,
  onBack,
  footer,
  children,
}: {
  title: string;
  onBack: () => void;
  footer?: ReactNode;
  children: ReactNode;
}) {
  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityRole="button" accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title} numberOfLines={1}>
          {title}
        </Text>
      </View>
      <View style={s.body}>{children}</View>
      {footer}
    </View>
  );
}

interface Common {
  title: string;
  shots: ShotView[];
  onBack: () => void;
}

export function SuggestScreen({
  title,
  shots,
  onBack,
  watcher,
  onAction,
  footer,
}: Common & {
  watcher: CullingWatcher;
  onAction: (ids: string[], action: CullAction) => void;
  footer?: ReactNode;
}) {
  const state = useObservable(watcher, watcher.getSnapshot());
  useEffect(() => {
    void watcher.watch();
    return () => watcher.stop();
  }, [watcher]);
  const byId = new Map(shots.map(x => [x.id, x]));
  return (
    <Frame title={title} onBack={onBack} footer={footer}>
      <SuggestionPanel
        report={state.report}
        analyzing={state.analyzing}
        error={state.error}
        shotOf={id => byId.get(id)}
        onAnalyze={() => void watcher.analyze()}
        onAction={onAction}
      />
    </Frame>
  );
}

export function StatsScreen({
  title,
  onBack,
  watcher,
}: {
  title: string;
  onBack: () => void;
  watcher: SessionStatsWatcher;
}) {
  const state = useObservable(watcher, watcher.getSnapshot());
  useEffect(() => {
    void watcher.reload();
    return () => watcher.stop();
  }, [watcher]);
  return (
    <Frame title={title} onBack={onBack}>
      <SessionStatsPanel
        stats={state.stats}
        loading={state.loading}
        loaded={state.loaded}
        error={state.error}
        onRetry={() => void watcher.reload()}
      />
    </Frame>
  );
}

export function ShareScreen({
  title,
  shots,
  onBack,
  api,
  inbox,
  sessionId,
  onServer,
  copyText,
  onBeforeCreate,
  onFlagPicks,
  onShowInGrid,
  onExport,
  onDownloadReceiptPdf,
  photoOrders,
  footer,
}: Common & {
  api: FeaturesApi;
  inbox: ShareInbox;
  sessionId: string;
  /** Ảnh có file ở nơi máy chủ đọc được. Album không hiện được ảnh nào khác. */
  onServer: ReadonlySet<string>;
  /** Lưu cho xong chỉnh sửa trước khi có link. Ném lỗi thì không tạo link nào. */
  onBeforeCreate: (opts: CreateShareOptions) => Promise<void>;
  copyText?: (text: string) => Promise<void>;
  onFlagPicks: (ids: string[]) => void;
  onShowInGrid: (ids: string[], label: string) => void;
  onExport?: (ids: string[]) => void;
  /** Tải PDF biên nhận giao ảnh; vắng khi bản build chưa ghi được file. */
  onDownloadReceiptPdf?: (share: ShareSummary) => Promise<void>;
  /** Đơn đặt ảnh của link (khi máy chủ trả cờ orders). */
  photoOrders?: PhotoOrderPanelActions;
  footer?: ReactNode;
}) {
  const { shares, error, arrived } = useObservable(inbox, inbox.getSnapshot());
  const [logo, setLogo] = useState<WatermarkLogoInfo | null>(null);
  const [logoLoaded, setLogoLoaded] = useState(false);
  const [logoError, setLogoError] = useState<string | null>(null);
  const leakTrace = useMemo(
    () => new LeakTraceController(api.verifyLeak, tracePicker ?? (async () => null)),
    [api],
  );
  const receiptActions = useMemo<ReceiptActions>(
    () => ({
      downloadPdf: onDownloadReceiptPdf,
      reopen: async (shareId, receiptId) => {
        await api.reopenReceipt(shareId, receiptId);
        await inbox.reload();
      },
    }),
    [api, inbox, onDownloadReceiptPdf],
  );
  const leakTraceState = useObservable(leakTrace, leakTrace.getSnapshot());

  useEffect(() => void inbox.reload(), [inbox]);
  // Bản chốt tới lúc bảng này đang mở thì thẻ của link đã hiện nó rồi.
  useEffect(() => {
    if (arrived) inbox.dismiss();
  }, [inbox, arrived]);

  // Lỗi tải logo không chặn việc tạo link không logo; chỉ ẩn phần logo và nói lý do.
  useEffect(() => {
    let alive = true;
    setLogoLoaded(false);
    setLogoError(null);
    api
      .getWatermarkLogo()
      .then(l => {
        if (alive) setLogo(l);
      })
      .catch(e => {
        if (alive) setLogoError(errorText(e));
      })
      .finally(() => {
        if (alive) setLogoLoaded(true);
      });
    return () => {
      alive = false;
    };
  }, [api]);

  const byId = new Map(shots.map(x => [x.id, x]));
  return (
    <Frame title={title} onBack={onBack} footer={footer}>
      <SharePanel
        shares={[...(shares ?? [])]}
        visibleFor={f => {
          const matching = shots.filter(x => matchesExport(x, f));
          return { matching: matching.length, visible: matching.filter(x => onServer.has(x.id)).length };
        }}
        loading={shares === null && error === null}
        error={error}
        defaultTitle={title}
        onCreate={async opts => {
          await onBeforeCreate(opts);
          const made = await api.createShare(sessionId, opts);
          await inbox.reload();
          return made;
        }}
        onCopy={copyText}
        onRevoke={async id => {
          await api.revokeShare(id);
          await inbox.reload();
        }}
        onLoadFeedback={api.getFeedback}
        shotOf={id => byId.get(id)}
        onFlagPicks={onFlagPicks}
        submissions={{
          load: api.listSubmissions,
          reopen: async (shareId, submissionId) => {
            await api.reopenSubmission(shareId, submissionId);
            await inbox.reload();
          },
          onShowInGrid,
          onExport,
        }}
        receipts={receiptActions}
        photoOrders={photoOrders}
        logo={logo}
        logoLoading={!logoLoaded}
        logoError={logoError}
        onUploadLogo={async pngBase64 => {
          const info = await api.putWatermarkLogo(pngBase64);
          setLogo(info);
          return info;
        }}
        onRemoveLogo={async () => {
          await api.deleteWatermarkLogo();
          setLogo(null);
        }}
        leakTrace={{
          state: leakTraceState,
          canPick: !!tracePicker,
          onRun: () => void leakTrace.run(),
        }}
        insights={{ load: api.getShareInsights }}
      />
    </Frame>
  );
}

/** Phần mô tả/kho công thức; tiến độ và lệnh chạy do ExportScreen tự nối. */
export type ExportRecipesBase = Omit<
  ExportRecipesActions,
  'run' | 'onRun' | 'onSaveZip' | 'onStopTracking' | 'onResume'
>;

export function ExportScreen({
  title,
  shots,
  onBack,
  exporter,
  ids,
  single,
  onStart,
  onOpenResult,
  onSaveResult,
  device,
  sidecars,
  contactSheet,
  serverOff,
  openError,
  recipes,
  recipeRun,
  onStartRecipes,
  onSaveRecipeZip,
  albumLayout,
}: Common & {
  exporter: ExportTracker;
  /** null là cả buổi chụp. */
  ids: readonly string[] | null;
  /** Mở từ một tấm ảnh: xuất đúng tấm đó dù nó đang bị loại. */
  single: boolean;
  /** Lưu cho xong chỉnh sửa rồi xếp việc. Ném lỗi khi không xếp được. */
  onStart: (ids: string[] | null, opts: SessionExportOptions) => Promise<void>;
  onOpenResult: (job: TrackedJob) => void;
  onSaveResult?: (job: TrackedJob) => Promise<void>;
  /** Chỉ dùng khi `single`. */
  device?: DeviceActions;
  sidecars?: SidecarActions;
  /** Tổng số ảnh của buổi chụp do màn hình này biết, để tính số trang bảng ghép. */
  contactSheet?: Omit<ContactSheetActions, 'total'>;
  serverOff?: boolean;
  openError?: string | null;
  /** Công thức xuất; chỉ hiện khi cả buổi chụp hoặc một ảnh. */
  recipes?: ExportRecipesBase;
  recipeRun?: RecipeRunTracker;
  onStartRecipes?: (recipeIds: string[], opts: SessionExportOptions) => Promise<void>;
  onSaveRecipeZip?: () => Promise<void>;
  albumLayout?: AlbumLayoutActions;
}) {
  const state = useObservable(exporter, exporter.getSnapshot());
  const recipeState = useObservable(recipeRun ?? null, IDLE_RECIPE_RUN);
  const byId = new Map(shots.map(x => [x.id, x]));
  const picked = ids ? ids.filter(id => byId.has(id) && (single || !byId.get(id)!.rejected)) : null;
  const recipeActions: ExportRecipesActions | undefined =
    recipes && recipeRun && onStartRecipes && (picked === null || single)
      ? {
          ...recipes,
          run: recipeState,
          onRun: (recipeIds, opts) => onStartRecipes(recipeIds, opts ?? {}),
          onSaveZip: onSaveRecipeZip,
          onStopTracking: () => recipeRun.stop(),
          onResume: () => recipeRun.resume(),
        }
      : undefined;
  return (
    <Frame title={title} onBack={onBack} footer={openError ? <Notice tone="danger">{openError}</Notice> : null}>
      <ExportPanel
        scope={picked === null ? 'session' : single ? 'image' : 'selection'}
        selected={picked?.length}
        countFor={f => shots.filter(x => matchesExport(x, f)).length}
        jobs={state.jobs}
        skipped={state.skipped}
        outcome={state.outcome}
        onStart={opts => onStart(picked, opts)}
        onStopTracking={() => exporter.stop()}
        onResume={() => exporter.resume()}
        onOpenResult={onOpenResult}
        onSaveResult={onSaveResult}
        device={single ? device : undefined}
        sidecars={sidecars}
        contactSheet={contactSheet ? { ...contactSheet, total: shots.length } : undefined}
        serverOff={serverOff}
        recipes={recipeActions}
        albumLayout={albumLayout}
        nameOf={id => byId.get(id)?.filename}
      />
    </Frame>
  );
}

export function RenameScreen({
  title,
  sessionName,
  shots,
  onBack,
  onApply,
}: {
  title: string;
  /** Tên buổi chụp, dùng cho placeholder {ten}. */
  sessionName: string;
  shots: ShotView[];
  onBack: () => void;
  onApply: (req: { pattern: string; start: number }) => Promise<{ count: number }>;
}) {
  const [pattern, setPattern] = useState('{ten}-{so}');
  const [startText, setStartText] = useState('1');
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ tone: 'ok' | 'error'; text: string } | null>(null);

  const trimmedStart = startText.trim();
  const start = /^\d+$/.test(trimmedStart) ? Number(trimmedStart) : NaN;
  // Cùng quy tắc với server (state/renamePattern.ts), để người dùng thấy đúng
  // tên sẽ nhận trước khi bấm áp dụng.
  const preview = useMemo(
    () =>
      evaluatePattern(
        pattern,
        sessionName,
        shots.map(shot => ({
          id: shot.id,
          filename: shot.filename,
          capturedAt: shot.capturedAt ?? '',
        })),
        start,
      ),
    [pattern, sessionName, shots, start],
  );
  const shown = preview.ok ? preview.names.slice(0, 5) : [];
  const total = preview.ok ? preview.names.length : 0;
  const changed = preview.ok
    ? preview.names.filter(x => x.oldFilename !== x.newFilename).length
    : 0;

  const apply = async () => {
    if (busy || !preview.ok || changed === 0) return;
    setBusy(true);
    setResult(null);
    try {
      const res = await onApply({ pattern, start });
      setResult({
        tone: 'ok',
        text: res.count > 0 ? t('renamed_p0_photos', { p0: res.count }) : t('no_photos_to_rename'),
      });
    } catch (e) {
      setResult({ tone: 'error', text: errorText(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Frame title={title} onBack={onBack}>
      <ScrollView contentContainerStyle={s.rsContent} keyboardShouldPersistTaps="handled">
        <Text style={s.rsHeading}>{t('batch_rename')}</Text>
        <Text style={s.rsSub}>
          {t('rename_every_non_deleted_photo_in_the_session_us')}</Text>

        <Field label={t('file_name_pattern')} hint={PLACEHOLDER_HINTS.map(x => `${x.token} ${x.label}`).join(' · ')}>
          <Input
            value={pattern}
            onChangeText={setPattern}
            autoCapitalize="none"
            autoCorrect={false}
            placeholder="{ten}-{so}"
            accessibilityLabel={t('file_name_pattern')}
          />
        </Field>

        <Field label={t('starting_number')} hint={t('at_least_4_digits_expands_as_needed')}>
          <Input
            value={startText}
            onChangeText={setStartText}
            keyboardType="number-pad"
            accessibilityLabel={t('starting_number')}
          />
        </Field>

        <View style={s.rsPreview}>
          <Text style={s.rsPreviewTitle}>{t('preview')}</Text>
          {!preview.ok ? (
            <Notice tone="danger">{preview.error}</Notice>
          ) : total === 0 ? (
            <Text style={s.rsMuted}>{t('this_session_has_no_photos_to_rename')}</Text>
          ) : (
            <>
              {shown.map(x => (
                <View key={x.id} style={s.rsRow}>
                  <Text style={s.rsOld} numberOfLines={1}>
                    {x.oldFilename}
                  </Text>
                  <Text style={s.rsArrow}>→</Text>
                  <Text style={s.rsNew} numberOfLines={1}>
                    {x.newFilename}
                  </Text>
                </View>
              ))}
              {total > shown.length ? (
                <Text style={s.rsMuted}>{t('and_p0_more_photos_2', { p0: total - shown.length })}</Text>
              ) : null}
              {changed === 0 ? (
                <Text style={s.rsMuted}>{t('the_pattern_produces_the_current_names_nothing_t')}</Text>
              ) : (
                <Text style={s.rsMuted}>{t('p0_p1_photos_will_be_renamed', { p0: changed, p1: total })}</Text>
              )}
            </>
          )}
        </View>

        {result ? (
          <Notice tone={result.tone === 'ok' ? 'info' : 'danger'}>{result.text}</Notice>
        ) : null}

        <Button
          label={busy ? t('renaming') : t('apply_to_whole_session')}
          onPress={() => void apply()}
          disabled={busy || !preview.ok || changed === 0}
          loading={busy}
        />
      </ScrollView>
    </Frame>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  header: { flexDirection: 'row', alignItems: 'center', paddingTop: spacing.lg, paddingRight: spacing.lg },
  backBtn: { paddingHorizontal: spacing.md, paddingVertical: spacing.xs },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  title: { ...typography.label, flex: 1 },
  body: { flex: 1 },

  rsContent: { padding: spacing.lg, gap: spacing.lg, paddingBottom: spacing.xxl },
  rsHeading: { ...typography.heading },
  rsSub: { ...typography.caption, lineHeight: 18 },
  rsPreview: {
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: 10,
    padding: spacing.md,
    gap: spacing.xs,
  },
  rsPreviewTitle: { ...typography.label, textTransform: 'uppercase', letterSpacing: 0.6 },
  rsRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs },
  rsOld: { ...typography.mono, flex: 1 },
  rsArrow: { color: colors.textMuted, fontSize: 12 },
  rsNew: { ...typography.mono, color: colors.text, flex: 1 },
  rsMuted: { ...typography.caption },
});
