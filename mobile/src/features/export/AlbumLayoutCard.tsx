import { t } from '../../i18n';
import { StyleSheet, Text, View } from 'react-native';
import type { AlbumLayoutResult, AlbumLayoutSummary } from '../api';
import {
  ALBUM_LAYOUT,
  albumMissingReasonText,
  type AlbumLayoutDraft,
  type AlbumLayoutStatus,
} from '../../state/albumLayout';
import { Button, Card, Field, Notice } from '../../ui/components';
import { spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import { ChipGroup, ErrorText, ToggleRow } from '../widgets';

export interface AlbumLayoutActions {
  draft: AlbumLayoutDraft;
  preview: AlbumLayoutSummary | null;
  previewing: boolean;
  previewError: string | null;
  enabled: boolean;
  status: AlbumLayoutStatus;
  error: string | null;
  result: AlbumLayoutResult | null;
  jobId: string | null;
  downloadReady: boolean;
  onDraft: (patch: Partial<AlbumLayoutDraft>) => void;
  onRetryPreview: () => void;
  onCreate: () => Promise<void>;
  /** Lưu PDF về máy qua native; vắng khi bản dựng không ghi được file. */
  onSavePdf?: () => Promise<void>;
}

const MAX_WARNINGS = 5;

const sizeOptions = () =>
  ALBUM_LAYOUT.sizes.map(size => ({
    value: size,
    label: t('album_size_p0', { p0: size.replace('x', '×') }),
  }));

const perPageOptions = () => [
  { value: 0, label: t('album_per_page_auto') },
  ...[1, 2, 3, 4].map(n => ({ value: n, label: t('album_photos_per_page_p0', { p0: n }) })),
];

const ratingOptions = () => [
  { value: 0, label: t('all_photos') },
  { value: 3, label: '3★+', a11y: t('from_3_stars') },
  { value: 4, label: '4★+', a11y: t('from_4_stars') },
  { value: 5, label: '5★', a11y: t('five_stars_a11y') },
];

/**
 * Dàn trang album in: chọn khổ, bìa, số ảnh mỗi trang, bộ lọc; xem tóm tắt bố
 * cục do máy chủ tính (số trang, ảnh bị cắt nhiều, ảnh thiếu) rồi tạo và tải PDF.
 */
export function AlbumLayoutCard({ actions }: { actions: AlbumLayoutActions }) {
  const { draft, preview, status } = actions;
  const save = useAction();
  if (!actions.enabled) return null;
  const busy = status === 'queued' || status === 'running';
  const canCreate = !busy && !!preview && preview.photoCount > 0;
  const warnings = preview?.warnings ?? [];
  const shownWarnings = warnings.slice(0, MAX_WARNINGS);
  const missing = preview?.missing ?? [];

  return (
    <Card style={s.card}>
      <Text style={s.headline}>{t('album_layout')}</Text>
      <Text style={s.more}>{t('album_layout_intro')}</Text>

      <Field label={t('album_size')}>
        <ChipGroup
          label={t('album_size')}
          options={sizeOptions()}
          value={draft.size}
          onChange={size => actions.onDraft({ size })}
        />
      </Field>

      <Field label={t('album_per_page')}>
        <ChipGroup
          label={t('album_per_page')}
          options={perPageOptions()}
          value={draft.perPage}
          onChange={perPage => actions.onDraft({ perPage })}
        />
      </Field>

      <ToggleRow
        label={t('album_cover')}
        hint={t('album_cover_hint')}
        value={draft.cover}
        onChange={cover => actions.onDraft({ cover })}
      />

      <Field label={t('album_filter')}>
        <ChipGroup
          label={t('album_filter')}
          options={ratingOptions()}
          value={draft.minRating}
          onChange={minRating => actions.onDraft({ minRating })}
        />
        <ToggleRow
          label={t('flagged_only')}
          value={draft.flaggedOnly}
          onChange={flaggedOnly => actions.onDraft({ flaggedOnly })}
        />
      </Field>

      {actions.previewing ? <Text style={s.more}>{t('album_previewing')}</Text> : null}
      {actions.previewError ? (
        <View style={s.gap}>
          <ErrorText>{actions.previewError}</ErrorText>
          <Button label={t('try_again')} variant="secondary" onPress={actions.onRetryPreview} />
        </View>
      ) : null}

      {preview && !actions.previewing ? (
        preview.photoCount === 0 ? (
          <Notice>{t('album_no_photos_match')}</Notice>
        ) : (
          <View style={s.summary}>
            <Text style={s.summaryLine}>
              {t('album_summary_p0_pages_p1_photos', {
                p0: preview.pageCount,
                p1: preview.photoCount,
              })}
            </Text>
            {warnings.length > 0 ? (
              <Notice tone="warning">
                {t('album_crop_warnings_p0', { p0: warnings.length })}
                {'\n'}
                {shownWarnings
                  .map(w => t('album_crop_warning_item', { p0: w.filename, p1: w.cropPercent }))
                  .join('\n')}
                {warnings.length > shownWarnings.length
                  ? `\n${t('album_and_p0_more', { p0: warnings.length - shownWarnings.length })}`
                  : ''}
              </Notice>
            ) : null}
            {missing.length > 0 ? (
              <Notice tone="warning">
                {t('album_missing_p0', { p0: missing.length })}
                {'\n'}
                {missing
                  .map(m =>
                    t('album_missing_item', { p0: m.filename, p1: albumMissingReasonText(m) }),
                  )
                  .join('\n')}
              </Notice>
            ) : null}
          </View>
        )
      ) : null}

      {actions.error ? <ErrorText>{actions.error}</ErrorText> : null}

      {status === 'done' && actions.downloadReady ? (
        <View style={s.gap}>
          <Notice tone="info">{t('album_ready')}</Notice>
          {save.error ? <ErrorText>{save.error}</ErrorText> : null}
          {actions.onSavePdf ? (
            <Button
              label={t('album_download_pdf')}
              variant="secondary"
              loading={save.busy}
              onPress={() => void save.run(actions.onSavePdf!)}
            />
          ) : null}
        </View>
      ) : null}

      <Button
        label={busy ? t('album_creating_pdf') : t('album_create_pdf')}
        loading={busy}
        disabled={!canCreate}
        onPress={() => void actions.onCreate()}
      />
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.lg },
  headline: { ...typography.heading },
  more: { ...typography.caption },
  gap: { gap: spacing.sm },
  summary: { gap: spacing.sm },
  summaryLine: { ...typography.body },
});
