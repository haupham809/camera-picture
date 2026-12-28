import { t } from '../../i18n';
import { StyleSheet, View } from 'react-native';
import { spacing } from '../../ui/theme';
import { ChipGroup, type ChipOption } from '../widgets';
import { updateFilter, type CullFilter, type ShowMode, type SortMode } from './filter';

const showOptions = (): readonly { value: ShowMode; label: string }[] => [
  { value: 'all', label: t('all') },
  { value: 'kept', label: t('not_rejected') },
  { value: 'flagged', label: t('flagged_2') },
  { value: 'unrated', label: t('unrated') },
  { value: 'rejected', label: t('rejected') },
];

const starOptions = (): readonly ChipOption<number>[] => [
  { value: 0, label: t('any_rating'), a11y: t('do_not_filter_by_rating') },
  ...[1, 2, 3, 4].map(n => ({ value: n, label: `${n}★+`, a11y: t('p0_stars_or_more', { p0: n }) })),
  { value: 5, label: '5★', a11y: t('five_stars_a11y') },
];

const sortOptions = (): readonly ChipOption<SortMode>[] => [
  { value: 'newest', label: t('newest') },
  { value: 'oldest', label: t('oldest') },
  { value: 'rating', label: t('highest_rated') },
  { value: 'filename', label: t('file_name') },
];

/** Thanh lọc. Số ảnh nằm ngay trên nút để biết trước kết quả, khỏi bấm thử. */
export function FilterBar({
  filter,
  counts,
  tags,
  onChange,
}: {
  filter: CullFilter;
  /** Từ `countByShow`. */
  counts: Record<ShowMode, number>;
  /** Các thẻ có trong buổi chụp (từ `tagCounts`). Rỗng hoặc vắng thì ẩn hàng lọc theo thẻ. */
  tags?: readonly { tag: string; count: number }[];
  onChange: (f: CullFilter) => void;
}) {
  const set = (patch: Partial<CullFilter>) => onChange(updateFilter(filter, patch));
  return (
    <View style={s.wrap}>
      <ChipGroup
        label={t('show')}
        scroll
        value={filter.show}
        onChange={show => set({ show })}
        options={showOptions().map(o => ({
          value: o.value,
          label: `${o.label} ${counts[o.value]}`,
          a11y: t('p0_p1_photos', { p0: o.label, p1: counts[o.value] }),
        }))}
      />
      {tags && tags.length > 0 ? (
        <ChipGroup
          label={t('tag')}
          scroll
          value={filter.tag ?? ''}
          onChange={tag => set({ tag })}
          options={[
            { value: '', label: t('all_tags'), a11y: t('do_not_filter_by_tag') },
            ...tags.map(tag => ({
              value: tag.tag,
              label: `${tag.tag} ${tag.count}`,
              a11y: t('tag_p0_p1_photos', { p0: tag.tag, p1: tag.count }),
            })),
          ]}
        />
      ) : null}
      <ChipGroup
        label={t('minimum_stars')}
        scroll
        value={filter.minRating}
        onChange={minRating => set({ minRating })}
        options={starOptions()}
      />
      <ChipGroup label={t('sort')} scroll value={filter.sort} onChange={sort => set({ sort })} options={sortOptions()} />
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm, paddingHorizontal: spacing.lg, paddingVertical: spacing.sm },
});
