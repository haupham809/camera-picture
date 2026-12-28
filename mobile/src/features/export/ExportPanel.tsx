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
import { summarize, type PollOutcome, type TrackedJob } from './jobs';

/** 0 đứng thay cho "giữ nguyên", vì ChipGroup cần một giá trị thật. */
const SIZES = [
  { value: 2048, label: 'Mạng xã hội', a11y: 'Mạng xã hội, cạnh dài 2048 pixel' },
  { value: 4096, label: 'Lớn', a11y: 'Lớn, cạnh dài 4096 pixel' },
  { value: 0, label: 'Giữ nguyên', a11y: 'Giữ nguyên kích thước nguồn' },
] as const;

const QUALITY = [
  { value: 80, label: 'Nhẹ 80' },
  { value: 90, label: 'Tốt 90' },
  { value: 95, label: 'Cao 95' },
] as const;

const RATINGS = [
  { value: 0, label: 'Mọi ảnh' },
  { value: 3, label: '3★+', a11y: 'Từ 3 sao' },
  { value: 4, label: '4★+', a11y: 'Từ 4 sao' },
  { value: 5, label: '5★', a11y: '5 sao' },
] as const;

const COLUMNS = [
  { value: 2, label: '2 cột' },
  { value: 4, label: '4 cột' },
  { value: 6, label: '6 cột' },
  { value: 8, label: '8 cột' },
] as const;

const STATUS: Record<TrackedJob['status'], { label: string; tone: 'neutral' | 'accent' | 'success' | 'danger' | 'warning' }> = {
  queued: { label: 'Đang chờ', tone: 'neutral' },
  running: { label: 'Đang xuất', tone: 'accent' },
  done: { label: 'Xong', tone: 'success' },
  failed: { label: 'Lỗi', tone: 'danger' },
  lost: { label: 'Không rõ', tone: 'warning' },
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
        title="Xuất ảnh"
        subtitle={serverOff ? undefined : 'Máy chủ áp chỉnh màu và preset, rồi lưu thành JPEG.'}
      />

      {serverOff ? null : (
        <Card style={s.card}>
          {scope === 'session' ? (
            <Field label="Ảnh cần xuất" hint="Ảnh đã loại sẽ không được xuất.">
              <ChipGroup label="Ảnh cần xuất" options={RATINGS} value={minRating} onChange={setMinRating} />
              <ToggleRow label="Chỉ ảnh có cờ" value={flaggedOnly} onChange={setFlaggedOnly} />
            </Field>
          ) : null}
          {scope === 'selection' ? (
            <Text style={s.more}>Chỉ xuất các ảnh bạn đã chọn, trừ ảnh đã loại.</Text>
          ) : null}
          <Field label="Kích thước" hint={longEdge ? `Cạnh dài tối đa ${longEdge} pixel` : 'Bằng kích thước file nguồn'}>
            <ChipGroup label="Kích thước" options={SIZES} value={longEdge} onChange={setLongEdge} />
          </Field>
          <Field label="Chất lượng JPEG">
            <ChipGroup label="Chất lượng JPEG" options={QUALITY} value={quality} onChange={setQuality} />
          </Field>
          <WatermarkField value={watermark} onChange={setWatermark} />
          <Notice tone="info">
            Ảnh được xuất từ bản JPEG lớn nhất trên máy chủ. Nếu file RAW đã được tải lên, đó có thể là ảnh
            JPEG máy ảnh lưu sẵn bên trong. Máy chủ không tráng file RAW.
          </Notice>
          {start.error ? <ErrorText>{start.error}</ErrorText> : null}
          <Button
            label={count === undefined ? 'Xuất ảnh' : count === 0 ? 'Không có ảnh nào khớp' : `Xuất ${count} ảnh`}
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

      {device ? <DeviceCard {...device} /> : null}
      {scope === 'session' && contactSheet && !serverOff ? <ContactSheetCard {...contactSheet} /> : null}
      {scope === 'session' && sidecars ? <SidecarCard {...sidecars} /> : null}

      {skipped > 0 ? (
        <Notice>{`${skipped} ảnh không được xuất vì máy chủ chưa có file nào dùng được.`}</Notice>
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
      <Text style={s.headline}>Xuất ngay trên máy</Text>
      <Text style={s.more}>
        Dùng ảnh xem trước nên đủ để gửi khách xem, chưa đủ để in. Không kèm chữ đóng dấu.
      </Text>
      <View style={s.job}>
        <Button
          label="Lưu vào máy"
          variant="secondary"
          loading={running === 'save'}
          disabled={action.busy}
          onPress={() => void run('save')}
          style={s.grow}
        />
        <Button
          label="Lên kho lưu trữ"
          variant="secondary"
          loading={running === 'upload'}
          disabled={action.busy}
          onPress={() => void run('upload')}
          style={s.grow}
        />
      </View>
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      {uploaded ? <Notice tone="info">Đã tải ảnh lên nơi lưu trữ của bạn.</Notice> : null}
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
      <Text style={s.headline}>Bảng ghép ảnh</Text>
      <Text style={s.more}>
        Máy chủ ghép ảnh xem trước thành lưới kèm tên file, số sao, cờ và dấu loại, rồi tải về để lưu hoặc gửi khách.
        Ảnh chưa có bản xem trước trên máy chủ sẽ hiện ô giữ chỗ.
      </Text>
      <Field label="Số cột">
        <ChipGroup
          label="Số cột"
          options={COLUMNS}
          value={shownCols}
          onChange={v => {
            setCols(v);
            setPage(1);
          }}
        />
      </Field>
      {pages > 1 ? (
        <Field label="Trang" hint={`Mỗi trang tối đa ${shownCols * CONTACT_SHEET.rowsPerPage} ảnh`}>
          <View style={s.job}>
            <Button
              label="Trang trước"
              variant="secondary"
              disabled={safePage <= 1 || action.busy}
              onPress={() => setPage(Math.max(1, safePage - 1))}
              style={s.grow}
            />
            <Text style={s.pageText}>{`Trang ${safePage}/${pages}`}</Text>
            <Button
              label="Trang sau"
              variant="secondary"
              disabled={safePage >= pages || action.busy}
              onPress={() => setPage(Math.min(pages, safePage + 1))}
              style={s.grow}
            />
          </View>
        </Field>
      ) : null}
      {total === 0 ? <Notice>Buổi chụp chưa có ảnh nào để ghép.</Notice> : null}
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      <Button
        label={pages > 1 ? `Tải bảng ghép ảnh (trang ${safePage})` : 'Tải bảng ghép ảnh'}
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
      <Text style={s.headline}>Làm tiếp trên máy tính</Text>
      <Text style={s.more}>
        Gói ZIP gồm file XMP cho Lightroom, Capture One và một bảng CSV. Chép các file XMP vào cạnh file RAW trước
        khi nhập ảnh, và đừng ghi đè file XMP đã có.
      </Text>
      <ToggleRow
        label="Kèm chỉnh màu"
        hint="Chỉ gần đúng: Lightroom tính màu theo cách khác. Không kèm preset, cũng không kèm nhiệt độ và sắc của ảnh RAW."
        value={adjustments}
        onChange={setAdjustments}
      />
      {action.error ? <ErrorText>{action.error}</ErrorText> : null}
      <Button
        label={count === 0 ? 'Chưa có ảnh nào được chấm hay chỉnh' : `Lấy XMP của ${count} ảnh`}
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
      ? `Đã xuất xong ${sum.done} ảnh`
      : `Xong ${sum.done}/${sum.total} ảnh`
    : `Đang xuất ${sum.done}/${sum.total} ảnh`;

  return (
    <Card style={s.card}>
      <Text style={s.headline} aria-live="polite">
        {headline}
      </Text>
      <View
        style={s.bar}
        role="progressbar"
        aria-label="Tiến độ xuất ảnh"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
      >
        <View style={[s.barFill, { width: `${percent}%` }]} />
      </View>

      {outcome === 'timeout' ? (
        <Notice>Lâu rồi chưa có tiến triển. Máy chủ có thể đang bận; bạn theo dõi lại sau cũng được.</Notice>
      ) : null}
      {outcome === 'cancelled' && !sum.finished ? (
        <Notice tone="info">Đã dừng theo dõi. Máy chủ vẫn xuất tiếp các ảnh còn lại.</Notice>
      ) : null}

      {!outcome && !sum.finished ? (
        <Button label="Dừng theo dõi" variant="secondary" onPress={onStopTracking} />
      ) : outcome !== null && !sum.finished && onResume ? (
        <Button label="Theo dõi lại" variant="secondary" onPress={onResume} />
      ) : null}

      {saving.error ? <ErrorText>{saving.error}</ErrorText> : null}
      <View style={s.jobs}>
        {[...jobs].sort((a, b) => ORDER[a.status] - ORDER[b.status]).slice(0, MAX_ROWS).map(j => (
          <View key={j.id} style={s.job}>
            <View style={s.grow}>
              <Text style={s.jobName} numberOfLines={1}>
                {(j.imageId && nameOf(j.imageId)) || 'Ảnh đang chờ'}
              </Text>
              {j.error ? <Text style={s.jobError}>{j.error}</Text> : null}
            </View>
            {/* Bọc lại vì Pill tự căn lên đầu hàng, lệch với tên file và nút. */}
            <View>
              <Pill label={STATUS[j.status].label} tone={STATUS[j.status].tone} />
            </View>
            {j.status === 'done' && onSaveResult ? (
              <Button
                label="Lưu vào máy"
                variant="ghost"
                disabled={saving.busy}
                onPress={() => void saving.run(() => onSaveResult(j))}
              />
            ) : null}
            {j.status === 'done' && onOpenResult ? (
              <Button label="Mở" variant="ghost" onPress={() => onOpenResult(j)} />
            ) : null}
          </View>
        ))}
        {jobs.length > MAX_ROWS ? (
          <Text style={s.more}>{`và ${jobs.length - MAX_ROWS} ảnh khác`}</Text>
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
