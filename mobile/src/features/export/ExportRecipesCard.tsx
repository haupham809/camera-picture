import { useEffect, useMemo, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import type { ExportRecipeRecord } from '../../api/client';
import type { PollOutcome, TrackedJob } from './jobs';
import { summarize } from './jobs';
import {
  describeRecipe,
  draftFromRecipe,
  EMPTY_RECIPE_DRAFT,
  EXPORT_RECIPE,
  recipeFolderName,
  recipeProblem,
  recipeRunZipReady,
  uniqueRecipeFolders,
  type ExportRecipeDraft,
} from '../../state/exportRecipes';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../../ui/components';
import { colors, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import { ChipGroup, ErrorText, ToggleRow, WatermarkField } from '../widgets';

export interface RecipeRunView {
  runId: string | null;
  jobs: TrackedJob[] | null;
  skipped: number;
  outcome: PollOutcome | null;
}

export interface ExportRecipesActions {
  recipes: readonly ExportRecipeRecord[];
  loading: boolean;
  loaded: boolean;
  enabled: boolean;
  error: string | null;
  onRetry: () => void;
  /** Các hàm ghi NÉM lỗi khi hỏng để form giữ lại dữ liệu. */
  onCreate: (draft: ExportRecipeDraft) => Promise<unknown>;
  onUpdate: (id: string, draft: ExportRecipeDraft) => Promise<unknown>;
  onDelete: (id: string) => Promise<void>;
  /** Chạy các công thức đã chọn cho buổi chụp/ảnh hiện tại. */
  onRun: (recipeIds: string[], opts?: { minRating?: number; flaggedOnly?: boolean }) => Promise<void>;
  run: RecipeRunView;
  /** Lưu ZIP về máy; không có khi bản build không ghi được file. */
  onSaveZip?: () => Promise<void>;
  onStopTracking: () => void;
  onResume: () => void;
}

/**
 * Lưu, sửa, xoá công thức xuất và chạy nhiều công thức một lượt thành một ZIP.
 *
 * Các bản của từng công thức nằm trong thư mục riêng (server xử lý trùng tên bằng
 * " (2)"), nên bản in và bản Facebook không đè lên nhau kể cả khi ảnh gốc trùng tên.
 */
export function ExportRecipesCard({ actions }: { actions: ExportRecipesActions }) {
  const { recipes, run } = actions;
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [editor, setEditor] = useState<'new' | string | null>(null);
  const [draft, setDraft] = useState<ExportRecipeDraft>(EMPTY_RECIPE_DRAFT);
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const start = useAction();
  const zip = useAction();

  // Công thức đã bị xoá/đổi id không được giữ trong lựa chọn.
  useEffect(() => {
    setSelected(prev => {
      const ids = new Set(recipes.map(r => r.id));
      const next = new Set([...prev].filter(id => ids.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [recipes]);

  const picked = useMemo(
    () => recipes.filter(r => selected.has(r.id)),
    [recipes, selected],
  );
  const folders = useMemo(
    () => uniqueRecipeFolders(picked.map(r => r.name)),
    [picked],
  );
  const sum = run.jobs ? summarize(run.jobs) : null;
  const zipReady = recipeRunZipReady(run);

  const toggle = (id: string) =>
    setSelected(prev => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  const openNew = () => {
    setDraft(EMPTY_RECIPE_DRAFT);
    setFormError(null);
    setEditor('new');
  };

  const openEdit = (r: ExportRecipeRecord) => {
    setDraft(draftFromRecipe(r));
    setFormError(null);
    setEditor(r.id);
  };

  const save = async () => {
    const problem = recipeProblem(draft);
    if (problem) {
      setFormError(problem);
      return;
    }
    setFormError(null);
    setSaving(true);
    try {
      if (editor === 'new') await actions.onCreate(draft);
      else if (editor) await actions.onUpdate(editor, draft);
      setEditor(null);
    } catch (e) {
      setFormError(errorMessage(e));
    } finally {
      setSaving(false);
    }
  };

  const remove = async (id: string) => {
    setDeleting(id);
    setDeleteError(null);
    try {
      await actions.onDelete(id);
    } catch (e) {
      setDeleteError(errorMessage(e));
    } finally {
      setDeleting(null);
    }
  };

  if (!actions.enabled) return null;

  return (
    <Card style={s.card}>
      <Text style={s.headline}>Công thức xuất</Text>
      <Text style={s.more}>
        Lưu bộ cạnh dài, chất lượng JPEG, đóng dấu và mẫu tên file cho từng đích (bản in, Facebook, gửi khách).
        Chọn nhiều công thức để chạy một lượt rồi tải về thành một ZIP: mỗi công thức một thư mục riêng.
      </Text>

      {deleteError ? <Notice tone="danger">{deleteError}</Notice> : null}
      {actions.error ? (
        <>
          <Notice tone="danger">{actions.error}</Notice>
          <Button label="Thử lại" variant="secondary" onPress={actions.onRetry} />
        </>
      ) : null}

      {!actions.loaded && actions.loading ? <Text style={s.more}>đang tải…</Text> : null}
      {actions.loaded && recipes.length === 0 && !actions.error ? (
        <Text style={s.more}>Chưa có công thức nào. Tạo một công thức để xuất riêng bản in, bản Facebook hay bản gửi khách.</Text>
      ) : null}

      {recipes.map(r => (
        <View key={r.id} style={s.row}>
          <Pressable
            role="checkbox"
            aria-checked={selected.has(r.id)}
            aria-label={`Chọn công thức ${r.name}`}
            onPress={() => toggle(r.id)}
            style={[s.check, selected.has(r.id) && s.checkOn]}
          >
            <Text style={s.checkMark}>{selected.has(r.id) ? '✓' : ''}</Text>
          </Pressable>
          <View style={s.grow}>
            <Text style={s.name}>{r.name}</Text>
            <Text style={s.more}>{describeRecipe(r)}</Text>
            <Text style={s.folder}>{`Thư mục trong ZIP: ${recipeFolderName(r.name)}`}</Text>
          </View>
          <View style={s.rowActions}>
            <Button label="Sửa" variant="ghost" disabled={saving || deleting === r.id} onPress={() => openEdit(r)} />
            {deleting === r.id ? (
              <Button
                label="Xác nhận xoá"
                variant="danger"
                loading={deleting === r.id}
                onPress={() => void remove(r.id)}
              />
            ) : (
              <Button label="Xoá" variant="danger" disabled={saving} onPress={() => setDeleting(r.id)} />
            )}
          </View>
        </View>
      ))}

      {editor === null ? (
        <Button label="Thêm công thức" variant="secondary" onPress={openNew} />
      ) : (
        <RecipeForm
          title={editor === 'new' ? 'Công thức mới' : 'Sửa công thức'}
          draft={draft}
          onChange={setDraft}
          error={formError}
          saving={saving}
          onSave={() => void save()}
          onCancel={() => setEditor(null)}
        />
      )}

      {picked.length > 0 ? (
        <View style={s.summary}>
          <Text style={s.more}>
            {`Đã chọn ${picked.length} công thức. Thư mục trong ZIP: ${folders.join(', ')}`}
          </Text>
        </View>
      ) : null}
      {start.error ? <ErrorText>{start.error}</ErrorText> : null}
      <Button
        label={
          picked.length === 0
            ? 'Chọn công thức để xuất'
            : `Xuất theo ${picked.length} công thức`
        }
        loading={start.busy}
        disabled={picked.length === 0 || (!!sum && !sum.finished)}
        onPress={() => void start.run(() => actions.onRun(picked.map(r => r.id)))}
      />

      {run.skipped > 0 ? (
        <Notice>{`${run.skipped} ảnh không được xuất vì máy chủ chưa có file nào dùng được.`}</Notice>
      ) : null}

      {run.jobs && run.jobs.length > 0 && sum ? (
        <View style={s.progress}>
          <SectionLabel>TIẾN ĐỘ</SectionLabel>
          <Text style={s.progressText} aria-live="polite">
            {sum.finished
              ? sum.failed + sum.lost === 0
                ? `Đã xuất xong ${sum.done} bản`
                : `Xong ${sum.done}/${sum.total} bản`
              : `Đang xuất ${sum.done}/${sum.total} bản`}
          </Text>
          {run.outcome === 'timeout' ? (
            <Notice>Lâu rồi chưa có tiến triển. Máy chủ có thể đang bận; bạn theo dõi lại sau cũng được.</Notice>
          ) : null}
          {run.outcome === 'cancelled' && !sum.finished ? (
            <Notice tone="info">Đã dừng theo dõi. Máy chủ vẫn xuất tiếp các bản còn lại.</Notice>
          ) : null}
          {run.outcome === null && !sum.finished ? (
            <Button label="Dừng theo dõi" variant="secondary" onPress={actions.onStopTracking} />
          ) : null}
          {run.outcome !== null && !sum.finished ? (
            <Button label="Theo dõi lại" variant="secondary" onPress={actions.onResume} />
          ) : null}
          {zip.error ? <ErrorText>{zip.error}</ErrorText> : null}
          {actions.onSaveZip ? (
            <Button
              label={zipReady ? 'Tải ZIP về máy' : 'Đang chờ xuất xong để tải ZIP'}
              variant="secondary"
              loading={zip.busy}
              disabled={!zipReady}
              onPress={() => void zip.run(() => actions.onSaveZip!())}
            />
          ) : null}
          {sum.failed > 0 && sum.finished ? (
            <Notice tone="warning">
              {`${sum.failed} bản lỗi. ZIP vẫn tải được và ghi danh sách thiếu vào THIEU.txt.`}
            </Notice>
          ) : null}
        </View>
      ) : run.runId === null && run.jobs !== null && run.jobs.length === 0 ? (
        <Notice>Không có ảnh nào khớp để xuất theo công thức.</Notice>
      ) : null}
    </Card>
  );
}

function RecipeForm({
  title,
  draft,
  onChange,
  error,
  saving,
  onSave,
  onCancel,
}: {
  title: string;
  draft: ExportRecipeDraft;
  onChange: (d: ExportRecipeDraft) => void;
  error: string | null;
  saving: boolean;
  onSave: () => void;
  onCancel: () => void;
}) {
  const set = (patch: Partial<ExportRecipeDraft>) => onChange({ ...draft, ...patch });
  const num = (text: string) => {
    const clean = text.replace(/[^\d]/g, '');
    return clean === '' ? 0 : Number(clean);
  };
  const dec = (text: string) => {
    const clean = text.replace(',', '.').replace(/[^\d.]/g, '');
    return clean === '' || clean === '.' ? NaN : Number(clean);
  };
  return (
    <View style={s.form}>
      <SectionLabel>{title.toUpperCase()}</SectionLabel>
      <Field label="Tên công thức">
        <Input
          value={draft.name}
          onChangeText={name => set({ name })}
          placeholder="Bản in"
          accessibilityLabel="Tên công thức xuất"
        />
      </Field>
      <Field label="Cạnh dài (pixel)" hint={`Từ ${EXPORT_RECIPE.minLongEdge} tới ${EXPORT_RECIPE.maxLongEdge}; để trống/0 là giữ nguyên cỡ nguồn.`}>
        <Input
          value={draft.longEdge ? String(draft.longEdge) : ''}
          onChangeText={t => set({ longEdge: num(t) })}
          keyboardType="number-pad"
          placeholder="2048"
          accessibilityLabel="Cạnh dài"
        />
      </Field>
      <Field label="Chất lượng JPEG (1..100)">
        <Input
          value={String(draft.quality)}
          onChangeText={t => set({ quality: num(t) })}
          keyboardType="number-pad"
          accessibilityLabel="Chất lượng JPEG"
        />
      </Field>
      <Field label="Mẫu tên file" hint="{goc} tên gốc · {ten} tên buổi chụp · {ngay} ngày chụp · {so} số thứ tự. Đuôi luôn là .jpg.">
        <Input
          value={draft.filenamePattern}
          onChangeText={filenamePattern => set({ filenamePattern })}
          autoCapitalize="none"
          autoCorrect={false}
          placeholder="{goc}"
          accessibilityLabel="Mẫu tên file"
        />
      </Field>
      <WatermarkField value={draft.watermark} onChange={watermark => set({ watermark })} />
      <ToggleRow
        label="Đóng logo studio"
        hint="Dùng logo bạn đã tải lên trong Cài đặt / logo album."
        value={draft.useLogo}
        onChange={useLogo => set({ useLogo })}
      />
      {draft.useLogo ? (
        <>
          <Field label="Vị trí logo">
            <ChipGroup
              label="Vị trí logo"
              options={EXPORT_RECIPE.logoPositions}
              value={draft.logoPosition}
              onChange={logoPosition => set({ logoPosition })}
            />
          </Field>
          <Field label="Tỉ lệ logo" hint={`${EXPORT_RECIPE.minLogoScale}..${EXPORT_RECIPE.maxLogoScale} theo cạnh ngắn`}>
            <Input
              value={Number.isFinite(draft.logoScale) ? String(draft.logoScale) : ''}
              onChangeText={t => set({ logoScale: dec(t) })}
              keyboardType="decimal-pad"
              accessibilityLabel="Tỉ lệ logo"
            />
          </Field>
          <Field label="Độ rõ logo" hint={`${EXPORT_RECIPE.minLogoOpacity}..${EXPORT_RECIPE.maxLogoOpacity}`}>
            <Input
              value={Number.isFinite(draft.logoOpacity) ? String(draft.logoOpacity) : ''}
              onChangeText={t => set({ logoOpacity: dec(t) })}
              keyboardType="decimal-pad"
              accessibilityLabel="Độ rõ logo"
            />
          </Field>
        </>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <View style={s.formActions}>
        <Button label="Lưu công thức" loading={saving} onPress={onSave} style={s.grow} />
        <Button label="Huỷ" variant="ghost" disabled={saving} onPress={onCancel} />
      </View>
    </View>
  );
}

function errorMessage(e: unknown): string {
  if (e && typeof e === 'object' && 'message' in e) return String((e as { message: unknown }).message);
  return 'Không lưu được công thức.';
}

const s = StyleSheet.create({
  card: { gap: spacing.lg },
  headline: { ...typography.heading },
  more: { ...typography.caption, lineHeight: 18 },
  folder: { ...typography.caption, color: colors.textMuted, lineHeight: 17 },
  grow: { flex: 1 },
  row: { flexDirection: 'row', alignItems: 'flex-start', gap: spacing.sm },
  rowActions: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs, flexWrap: 'wrap' },
  check: {
    width: 28,
    height: 28,
    borderRadius: 6,
    borderWidth: 1,
    borderColor: colors.border,
    alignItems: 'center',
    justifyContent: 'center',
    marginTop: 2,
  },
  checkOn: { borderColor: colors.accent, backgroundColor: colors.accent },
  checkMark: { color: colors.background, fontWeight: '700' },
  name: { ...typography.body },
  form: { gap: spacing.md, borderTopWidth: 1, borderTopColor: colors.border, paddingTop: spacing.lg },
  formActions: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  summary: { backgroundColor: colors.surface, borderRadius: radius.md, padding: spacing.sm },
  progress: { gap: spacing.sm, borderTopWidth: 1, borderTopColor: colors.border, paddingTop: spacing.lg },
  progressText: { ...typography.body },
});
