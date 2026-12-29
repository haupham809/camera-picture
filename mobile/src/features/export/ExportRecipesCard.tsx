import { t } from '../../i18n';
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
      <Text style={s.headline}>{t('export_recipes')}</Text>
      <Text style={s.more}>
        {t('save_sets_of_long_edge_jpeg_quality_watermark_an')}</Text>

      {deleteError ? <Notice tone="danger">{deleteError}</Notice> : null}
      {actions.error ? (
        <>
          <Notice tone="danger">{actions.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={actions.onRetry} />
        </>
      ) : null}

      {!actions.loaded && actions.loading ? <Text style={s.more}>{t('loading')}</Text> : null}
      {actions.loaded && recipes.length === 0 && !actions.error ? (
        <Text style={s.more}>{t('no_recipes_yet_create_a_recipe_to_export_separat')}</Text>
      ) : null}

      {recipes.map(r => (
        <View key={r.id} style={s.row}>
          <Pressable
            role="checkbox"
            aria-checked={selected.has(r.id)}
            aria-label={t('select_recipe_p0', { p0: r.name })}
            onPress={() => toggle(r.id)}
            style={[s.check, selected.has(r.id) && s.checkOn]}
          >
            <Text style={s.checkMark}>{selected.has(r.id) ? '✓' : ''}</Text>
          </Pressable>
          <View style={s.grow}>
            <Text style={s.name}>{r.name}</Text>
            <Text style={s.more}>{describeRecipe(r)}</Text>
            <Text style={s.folder}>{t('folder_in_zip_p0', { p0: recipeFolderName(r.name) })}</Text>
          </View>
          <View style={s.rowActions}>
            <Button label={t('edit_2')} variant="ghost" disabled={saving || deleting === r.id} onPress={() => openEdit(r)} />
            {deleting === r.id ? (
              <Button
                label={t('confirm_delete')}
                variant="danger"
                loading={deleting === r.id}
                onPress={() => void remove(r.id)}
              />
            ) : (
              <Button label={t('delete')} variant="danger" disabled={saving} onPress={() => setDeleting(r.id)} />
            )}
          </View>
        </View>
      ))}

      {editor === null ? (
        <Button label={t('add_recipe')} variant="secondary" onPress={openNew} />
      ) : (
        <RecipeForm
          title={editor === 'new' ? t('new_recipe') : t('edit_recipe')}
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
            {t('p0_recipes_selected_folder_in_zip_p1', { p0: picked.length, p1: folders.join(', ') })}
          </Text>
        </View>
      ) : null}
      {start.error ? <ErrorText>{start.error}</ErrorText> : null}
      <Button
        label={
          picked.length === 0
            ? t('select_recipes_to_export')
            : t('export_with_p0_recipes', { p0: picked.length })
        }
        loading={start.busy}
        disabled={picked.length === 0 || (!!sum && !sum.finished)}
        onPress={() => void start.run(() => actions.onRun(picked.map(r => r.id)))}
      />

      {run.skipped > 0 ? (
        <Notice>{t('p0_photos_cannot_be_exported_because_the_server', { p0: run.skipped })}</Notice>
      ) : null}

      {run.jobs && run.jobs.length > 0 && sum ? (
        <View style={s.progress}>
          <SectionLabel>{t('progress')}</SectionLabel>
          <Text style={s.progressText} aria-live="polite">
            {sum.finished
              ? sum.failed + sum.lost === 0
                ? t('exported_p0_copies', { p0: sum.done })
                : t('done_p0_p1_copies', { p0: sum.done, p1: sum.total })
              : t('exporting_p0_p1_copies', { p0: sum.done, p1: sum.total })}
          </Text>
          {run.outcome === 'timeout' ? (
            <Notice>{t('no_progress_for_a_while_the_server_may_be_busy_y')}</Notice>
          ) : null}
          {run.outcome === 'cancelled' && !sum.finished ? (
            <Notice tone="info">{t('stopped_watching_the_server_continues_exporting_2')}</Notice>
          ) : null}
          {run.outcome === null && !sum.finished ? (
            <Button label={t('stop_watching')} variant="secondary" onPress={actions.onStopTracking} />
          ) : null}
          {run.outcome !== null && !sum.finished ? (
            <Button label={t('watch_again')} variant="secondary" onPress={actions.onResume} />
          ) : null}
          {zip.error ? <ErrorText>{zip.error}</ErrorText> : null}
          {actions.onSaveZip ? (
            <Button
              label={zipReady ? t('download_zip_to_device') : t('waiting_for_export_to_finish_to_download_zip')}
              variant="secondary"
              loading={zip.busy}
              disabled={!zipReady}
              onPress={() => void zip.run(() => actions.onSaveZip!())}
            />
          ) : null}
          {sum.failed > 0 && sum.finished ? (
            <Notice tone="warning">
              {t('p0_copies_failed_the_zip_is_still_downloadable_a', { p0: sum.failed })}
            </Notice>
          ) : null}
        </View>
      ) : run.runId === null && run.jobs !== null && run.jobs.length === 0 ? (
        <Notice>{t('no_matching_photos_to_export_with_the_recipe')}</Notice>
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
      <Field label={t('recipe_name')}>
        <Input
          value={draft.name}
          onChangeText={name => set({ name })}
          placeholder={t('print')}
          accessibilityLabel={t('export_recipe_name')}
        />
      </Field>
      <Field label={t('long_edge_pixels')} hint={t('from_p0_to_p1_leave_empty_0_to_keep_source_size', { p0: EXPORT_RECIPE.minLongEdge, p1: EXPORT_RECIPE.maxLongEdge })}>
        <Input
          value={draft.longEdge ? String(draft.longEdge) : ''}
          onChangeText={t => set({ longEdge: num(t) })}
          keyboardType="number-pad"
          placeholder="2048"
          accessibilityLabel={t('long_edge')}
        />
      </Field>
      <Field label={t('jpeg_quality_1_100')}>
        <Input
          value={String(draft.quality)}
          onChangeText={t => set({ quality: num(t) })}
          keyboardType="number-pad"
          accessibilityLabel={t('jpeg_quality')}
        />
      </Field>
      <Field label={t('file_name_pattern')} hint={t('goc_original_name_ten_session_name_ngay_shooting')}>
        <Input
          value={draft.filenamePattern}
          onChangeText={filenamePattern => set({ filenamePattern })}
          autoCapitalize="none"
          autoCorrect={false}
          placeholder="{goc}"
          accessibilityLabel={t('file_name_pattern')}
        />
      </Field>
      <WatermarkField value={draft.watermark} onChange={watermark => set({ watermark })} />
      <ToggleRow
        label={t('overlay_studio_logo')}
        hint={t('uses_the_logo_you_uploaded_in_settings_album_log')}
        value={draft.useLogo}
        onChange={useLogo => set({ useLogo })}
      />
      {draft.useLogo ? (
        <>
          <Field label={t('logo_position')}>
            <ChipGroup
              label={t('logo_position')}
              options={EXPORT_RECIPE.logoPositions}
              value={draft.logoPosition}
              onChange={logoPosition => set({ logoPosition })}
            />
          </Field>
          <Field label={t('logo_scale')} hint={t('p0_p1_of_short_edge', { p0: EXPORT_RECIPE.minLogoScale, p1: EXPORT_RECIPE.maxLogoScale })}>
            <Input
              value={Number.isFinite(draft.logoScale) ? String(draft.logoScale) : ''}
              onChangeText={t => set({ logoScale: dec(t) })}
              keyboardType="decimal-pad"
              accessibilityLabel={t('logo_scale')}
            />
          </Field>
          <Field label={t('logo_opacity')} hint={`${EXPORT_RECIPE.minLogoOpacity}..${EXPORT_RECIPE.maxLogoOpacity}`}>
            <Input
              value={Number.isFinite(draft.logoOpacity) ? String(draft.logoOpacity) : ''}
              onChangeText={t => set({ logoOpacity: dec(t) })}
              keyboardType="decimal-pad"
              accessibilityLabel={t('logo_opacity')}
            />
          </Field>
        </>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <View style={s.formActions}>
        <Button label={t('save_recipe')} loading={saving} onPress={onSave} style={s.grow} />
        <Button label={t('cancel')} variant="ghost" disabled={saving} onPress={onCancel} />
      </View>
    </View>
  );
}

function errorMessage(e: unknown): string {
  if (e && typeof e === 'object' && 'message' in e) return String((e as { message: unknown }).message);
  return t('could_not_save_the_recipe');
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
