import { t } from '../../i18n';
import { useState } from 'react';
import { ScrollView, StyleSheet, Text, View } from 'react-native';
import {
  CONTACT_SHEET,
  contactSheetPageCount,
  contactSheetParams,
  type ContactSheetOptions,
} from '../../api/contactSheet';
import { Button, Card, Field, Notice, Pill } from '../../ui/components';
import { colors, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import type { SessionExportOptions } from '../api';
import { ChipGroup, ErrorText, PanelHeader, ToggleRow, WatermarkField } from '../widgets';
import { ExportRecipesCard, type ExportRecipesActions } from './ExportRecipesCard';
import { AlbumLayoutCard, type AlbumLayoutActions } from './AlbumLayoutCard';
import { summarize, type PollOutcome, type TrackedJob } from './jobs';

/** 0 đứng thay cho "giữ nguyên", vì ChipGroup cần một giá trị thật. */
const sizeOptions = () => [
  { value: 2048, label: t('social_media'), a11y: t('social_media_long_edge_2048_pixels') },
  { value: 4096, label: t('large'), a11y: t('large_long_edge_4096_pixels') },
  { value: 0, label: t('original_size'), a11y: t('keep_original_source_size') },
] as const;

const qualityOptions = () => [
  { value: 80, label: t('light_80') },
  { value: 90, label: t('good_90') },
  { value: 95, label: t('high_95') },
] as const;

const ratingOptions = () => [
  { value: 0, label: t('all_photos') },
  { value: 3, label: '3★+', a11y: t('from_3_stars') },
  { value: 4, label: '4★+', a11y: t('from_4_stars') },
  { value: 5, label: '5★', a11y: t('five_stars_a11y') },
] as const;

const columnOptions = () => [
  { value: 2, label: t('n_2_columns') },
  { value: 4, label: t('n_4_columns') },
  { value: 6, label: t('n_6_columns') },
  { value: 8, label: t('n_8_columns') },
] as const;

const statusInfo = (status: TrackedJob['status']): { label: string; tone: 'neutral' | 'accent' | 'success' | 'danger' | 'warning' } => {
  switch (status) {
    case 'queued': return { label: t('waiting'), tone: 'neutral' };
    case 'running': return { label: t('exporting'), tone: 'accent' };
    case 'done': return { label: t('done'), tone: 'success' };
    case 'failed': return { label: t('error'), tone: 'danger' };
    case 'lost': return { label: t('unknown'), tone: 'warning' };
  }
};

export interface DeviceActions {
  save: () => Promise<void>;
  upload: () => Promise<void>;
}

/** Đưa sao, cờ (và tuỳ chọn chỉnh màu) sang phần mềm trên máy tính. */
export interface SidecarActions {
  /** Số ảnh đã chấm sao, gắn cờ, loại hoặc chỉnh màu. */
  count: number;
  /** Ném lỗi khi hỏng. */
  save: (adjustments: boolean) => Promise<void>;
}

/** Tải bảng ghép ảnh do máy chủ dựng (JPEG, phía native tải thành file). */
export interface ContactSheetActions {
  /** Ném lỗi khi hỏng. */
  save: (opts: ContactSheetOptions) => Promise<void>;
  /** Tổng số ảnh trong buổi chụp, để tính số trang; bỏ trống thì luôn dùng trang 1. */
  total?: number;
}

export function ExportPanel({
  scope,
  selected,
  countFor,
  jobs,
  skipped = 0,
  outcome,
  onStart,
  onStopTracking,
  onResume,
  onOpenResult,
  onSaveResult,
  device,
  sidecars,
  contactSheet,
  serverOff,
  recipes,
  albumLayout,
  nameOf,
}: {
  /** Xuất một ảnh hay các ảnh đã chọn thì không có gì để lọc. */
  scope: 'image' | 'selection' | 'session';
  /** Số ảnh sẽ xuất khi `scope` là `selection`. */
  selected?: number;
  /** Số ảnh khớp bộ lọc, để người dùng biết trước khi bấm. Máy chủ luôn bỏ ảnh đã
   *  loại, nên con số này cũng phải bỏ. */
  countFor?: (f: { minRating: number; flaggedOnly: boolean }) => number;
  jobs: TrackedJob[] | null;
  /** Từ `exportSession`: số ảnh bị bỏ qua vì máy chủ chưa có file nào dựng được. */
  skipped?: number;
  /** Kết cục của `pollJobs`; null khi còn đang theo dõi. */
  outcome?: PollOutcome | null;
  onStart: (opts: SessionExportOptions) => Promise<void> | void;
  onStopTracking: () => void;
  /** Theo dõi lại các việc chưa xong. */
  onResume?: () => void;
  onOpenResult?: (job: TrackedJob) => void;
  /** Lấy file đã xuất về máy. Ném lỗi khi hỏng. Bỏ trống khi máy không ghi được file. */
  onSaveResult?: (job: TrackedJob) => Promise<void>;
  /** Xuất MỘT ảnh ngay trên điện thoại, không qua máy chủ. Ném lỗi khi hỏng. */
  device?: DeviceActions;
  /** Bỏ trống khi máy không ghi được file. Chỉ hiện khi `scope` là `session`. */
  sidecars?: SidecarActions;
  /** Bảng ghép ảnh của cả buổi chụp. Chỉ hiện khi `scope` là `session`. */
  contactSheet?: ContactSheetActions;
  /** Máy chủ chưa bật xuất ảnh: chỉ còn phần xuất ngay trên máy. */
  serverOff?: boolean;
  /** Công thức xuất; chỉ truyền khi phạm vi là cả buổi chụp hoặc một ảnh. */
  recipes?: ExportRecipesActions;
  /** Dàn trang album in; chỉ hiện khi phạm vi là cả buổi chụp. */
  albumLayout?: AlbumLayoutActions;
  nameOf: (imageId: string) => string | undefined;
}) {
  const [longEdge, setLongEdge] = useState<number>(2048);
  const [quality, setQuality] = useState<number>(90);
  const [minRating, setMinRating] = useState<number>(0);
  const [flaggedOnly, setFlaggedOnly] = useState(false);
  const [watermark, setWatermark] = useState('');

  const start = useAction();
  const submit = async () =>
    onStart({
      longEdge: longEdge || undefined,
      quality,
      watermark: watermark.trim() || undefined,
      ...(scope === 'session'
        ? { minRating: minRating || undefined, flaggedOnly: flaggedOnly || undefined }
        : {}),
    });

  const count =
    scope === 'image' ? 1 : scope === 'selection' ? selected : countFor?.({ minRating, flaggedOnly });
  const tracking = !!jobs && jobs.length > 0 && !outcome;

  return (
    <ScrollView style={s.wrap} contentContainerStyle={s.content}>
      <PanelHeader
        title={t('export_photos')}
        subtitle={serverOff ? undefined : t('the_server_applies_color_adjustments_and_the_pre')}
      />

      {serverOff ? null : (
        <Card style={s.card}>
          {scope === 'session' ? (
            <Field label={t('photos_to_export')} hint={t('rejected_photos_will_not_be_exported')}>
              <ChipGroup label={t('photos_to_export')} options={ratingOptions()} value={minRating} onChange={setMinRating} />
              <ToggleRow label={t('flagged_only')} value={flaggedOnly} onChange={setFlaggedOnly} />
            </Field>
          ) : null}
          {scope === 'selection' ? (
            <Text style={s.more}>{t('export_only_the_photos_you_selected_except_rejec')}</Text>
          ) : null}
          <Field label={t('size')} hint={longEdge ? t('long_edge_at_most_p0_pixels', { p0: longEdge }) : t('same_as_source_file_size')}>
            <ChipGroup label={t('size')} options={sizeOptions()} value={longEdge} onChange={setLongEdge} />
          </Field>
          <Field label={t('jpeg_quality')}>
            <ChipGroup label={t('jpeg_quality')} options={qualityOptions()} value={quality} onChange={setQuality} />
          </Field>
          <WatermarkField value={watermark} onChange={setWatermark} />
          <Notice tone="info">
            {t('photos_are_exported_from_the_largest_jpeg_on_the')}</Notice>
          {start.error ? <ErrorText>{start.error}</ErrorText> : null}
          <Button
            label={count === undefined ? t('export_photos') : count === 0 ? t('no_matching_photos') : t('export_p0_photos', { p0: count })}
            loading={start.busy}
            disabled={tracking || count === 0}
            onPress={() => void start.run(submit)}
          />
        </Card>
      )}

      {recipes && !serverOff ? (
        <ExportRecipesCard
          actions={{
            ...recipes,
            onRun: (ids: string[]) =>
              recipes.onRun(
                ids,
                scope === 'session'
                  ? { minRating: minRating || undefined, flaggedOnly: flaggedOnly || undefined }
                  : {},
              ),
          }}
        />
      ) : null}

      {scope === 'session' && albumLayout && !serverOff ? (
        <AlbumLayoutCard actions={albumLayout} />
      ) : null}

      {device ? <DeviceCard {...device} /> : null}
      {scope === 'session' && contactSheet && !serverOff ? <ContactSheetCard {...contactSheet} /> : null}
      {scope === 'session' && sidecars ? <SidecarCard {...sidecars} /> : null}

      {skipped > 0 ? (
        <Notice>{t('p0_photos_cannot_be_exported_because_the_server', { p0: skipped })}</Notice>
      ) : null}

      {jobs && jobs.length > 0 ? (
        <Progress
          jobs={jobs}
          outcome={outcome ?? null}
          onStopTracking={onStopTracking}
          onResume={onResume}
          onOpenResult={onOpenResult}
          onSaveResult={onSaveResult}
          nameOf={nameOf}
        />
      ) : null}
    </ScrollView>
  );
}

function DeviceCard({ save, upload }: DeviceActions) {
  const action = useAction();
  const [running, setRunning] = useState<'save' | 'upload' | null>(null);
  const [uploaded, setUploaded] = useState(false);
  const run = async (which: 'save' | 'upload') => {
    setRunning(which);
    setUploaded(false);
    const ok = await action.run(which === 'save' ? save : upload);
    setRunning(null);
    if (ok && which === 'upload') setUploaded(true);
  };
  return (
    <Card style={s.card}>
      <Text style={s.headline}>{t('export_on_device')}</Text>
      <Text style={s.more}>
        {t('uses_preview_images_good_enough_to_send_to_clien')}</Text>
      <View style={s.job}>
        <Button
          label={t('save_to_device')}
          variant="secondary"
          loading={running === 'save'}
          disabled={action.busy}
          onPress={() => void run('save')}
          style={s.grow}
        />
        <Button
          label={t('upload_to_storage')}
          variant="secondary"
          loading={running === 'upload'}
          disabled={action.busy}
          onPress={() => void run('upload')}
          style={s.grow}
        />
      </View>
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      {uploaded ? <Notice tone="info">{t('photos_uploaded_to_your_storage')}</Notice> : null}
    </Card>
  );
}

function ContactSheetCard({ save, total }: ContactSheetActions) {
  const action = useAction();
  const [cols, setCols] = useState<number>(CONTACT_SHEET.defaultCols);
  const [page, setPage] = useState(1);
  const shownCols = contactSheetParams({ cols }).cols;
  const pages = total === undefined ? 0 : Math.max(1, contactSheetPageCount(total, cols));
  const safePage = pages > 0 ? Math.min(page, pages) : page;
  const hasImages = total === undefined || total > 0;

  return (
    <Card style={s.card}>
      <Text style={s.headline}>{t('contact_sheet')}</Text>
      <Text style={s.more}>
        {t('the_server_arranges_previews_in_a_grid_with_file')}</Text>
      <Field label={t('columns')}>
        <ChipGroup
          label={t('columns')}
          options={columnOptions()}
          value={shownCols}
          onChange={v => {
            setCols(v);
            setPage(1);
          }}
        />
      </Field>
      {pages > 1 ? (
        <Field label={t('page')} hint={t('up_to_p0_photos_per_page', { p0: shownCols * CONTACT_SHEET.rowsPerPage })}>
          <View style={s.job}>
            <Button
              label={t('previous_page')}
              variant="secondary"
              disabled={safePage <= 1 || action.busy}
              onPress={() => setPage(Math.max(1, safePage - 1))}
              style={s.grow}
            />
            <Text style={s.pageText}>{t('page_p0_p1', { p0: safePage, p1: pages })}</Text>
            <Button
              label={t('next_page')}
              variant="secondary"
              disabled={safePage >= pages || action.busy}
              onPress={() => setPage(Math.min(pages, safePage + 1))}
              style={s.grow}
            />
          </View>
        </Field>
      ) : null}
      {total === 0 ? <Notice>{t('this_session_has_no_photos_to_arrange')}</Notice> : null}
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      <Button
        label={pages > 1 ? t('download_contact_sheet_page_p0', { p0: safePage }) : t('download_contact_sheet')}
        variant="secondary"
        loading={action.busy}
        disabled={!hasImages}
        onPress={() => void action.run(() => save({ cols: shownCols, page: safePage }))}
      />
    </Card>
  );
}

function SidecarCard({ count, save }: SidecarActions) {
  const action = useAction();
  const [adjustments, setAdjustments] = useState(false);
  return (
    <Card style={s.card}>
      <Text style={s.headline}>{t('continue_on_desktop')}</Text>
      <Text style={s.more}>
        {t('the_zip_contains_xmp_files_for_lightroom_and_cap')}</Text>
      <ToggleRow
        label={t('include_color_adjustments')}
        hint={t('approximate_only_lightroom_calculates_color_diff')}
        value={adjustments}
        onChange={setAdjustments}
      />
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      <Button
        label={count === 0 ? t('no_photos_have_been_rated_or_edited_yet') : t('get_xmp_for_p0_photos', { p0: count })}
        variant="secondary"
        loading={action.busy}
        disabled={count === 0}
        onPress={() => void action.run(() => save(adjustments))}
      />
    </Card>
  );
}

function Progress({
  jobs,
  outcome,
  onStopTracking,
  onResume,
  onOpenResult,
  onSaveResult,
  nameOf,
}: {
  jobs: TrackedJob[];
  outcome: PollOutcome | null;
  onStopTracking: () => void;
  onResume?: () => void;
  onOpenResult?: (job: TrackedJob) => void;
  onSaveResult?: (job: TrackedJob) => Promise<void>;
  nameOf: (imageId: string) => string | undefined;
}) {
  const saving = useAction();
  const sum = summarize(jobs);
  const percent = Math.round(sum.progress * 100);
  const headline = sum.finished
    ? sum.failed + sum.lost === 0
      ? t('exported_p0_photos', { p0: sum.done })
      : t('done_p0_p1_photos', { p0: sum.done, p1: sum.total })
    : t('exporting_p0_p1_photos', { p0: sum.done, p1: sum.total });

  return (
    <Card style={s.card}>
      <Text style={s.headline} aria-live="polite">
        {headline}
      </Text>
      <View
        style={s.bar}
        role="progressbar"
        aria-label={t('photo_export_progress')}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <View style={[s.barFill, { width: `${percent}%` }]} />
      </View>

      {outcome === 'timeout' ? (
        <Notice>{t('no_progress_for_a_while_the_server_may_be_busy_y')}</Notice>
      ) : null}
      {outcome === 'cancelled' && !sum.finished ? (
        <Notice tone="info">{t('stopped_watching_the_server_continues_exporting')}</Notice>
      ) : null}

      {!outcome && !sum.finished ? (
        <Button label={t('stop_watching')} variant="secondary" onPress={onStopTracking} />
      ) : outcome !== null && !sum.finished && onResume ? (
        <Button label={t('watch_again')} variant="secondary" onPress={onResume} />
      ) : null}

      {saving.error ? <ErrorText>{saving.error}</ErrorText> : null}
      <View style={s.jobs}>
        {[...jobs].sort((a, b) => ORDER[a.status] - ORDER[b.status]).slice(0, MAX_ROWS).map(j => (
          <View key={j.id} style={s.job}>
            <View style={s.grow}>
              <Text style={s.jobName} numberOfLines={1}>
                {(j.imageId && nameOf(j.imageId)) || t('waiting_photos')}
              </Text>
              {j.error ? <Text style={s.jobError}>{j.error}</Text> : null}
            </View>
            {/* Bọc lại vì Pill tự căn lên đầu hàng, lệch với tên file và nút. */}
            <View>
              <Pill label={statusInfo(j.status).label} tone={statusInfo(j.status).tone} />
            </View>
            {j.status === 'done' && onSaveResult ? (
              <Button
                label={t('save_to_device')}
                variant="ghost"
                disabled={saving.busy}
                onPress={() => void saving.run(() => onSaveResult(j))}
              />
            ) : null}
            {j.status === 'done' && onOpenResult ? (
              <Button label={t('open')} variant="ghost" onPress={() => onOpenResult(j)} />
            ) : null}
          </View>
        ))}
        {jobs.length > MAX_ROWS ? (
          <Text style={s.more}>{t('and_p0_more_photos', { p0: jobs.length - MAX_ROWS })}</Text>
        ) : null}
      </View>
    </Card>
  );
}

/** Lỗi lên đầu: đó là thứ duy nhất cần người dùng làm gì đó. */
const ORDER: Record<TrackedJob['status'], number> = { failed: 0, lost: 1, running: 2, done: 3, queued: 4 };
/** Danh sách không ảo hoá, nên giới hạn thay vì dựng một nghìn hàng. */
const MAX_ROWS = 50;

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  content: { padding: spacing.lg, gap: spacing.lg },
  card: { gap: spacing.lg },
  grow: { flex: 1 },
  headline: { ...typography.heading },
  bar: { height: 6, borderRadius: radius.pill, backgroundColor: colors.surfaceRaised, overflow: 'hidden' },
  barFill: { height: 6, backgroundColor: colors.accent },
  jobs: { gap: spacing.sm },
  job: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm, minHeight: 32 },
  jobName: { ...typography.body, fontSize: 14 },
  jobError: { ...typography.caption, color: colors.danger, lineHeight: 17 },
  more: { ...typography.caption },
  pageText: { ...typography.body, fontSize: 14, minWidth: 88, textAlign: 'center' },
});
