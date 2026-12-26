import { StyleSheet, View } from 'react-native';
import { spacing } from '../../ui/theme';
import { ChipGroup, type ChipOption } from '../widgets';
import { updateFilter, type CullFilter, type ShowMode, type SortMode } from './filter';

const SHOW: readonly { value: ShowMode; label: string }[] = [
  { value: 'all', label: 'Tất cả' },
  { value: 'kept', label: 'Chưa loại' },
  { value: 'flagged', label: 'Có cờ' },
  { value: 'unrated', label: 'Chưa chấm' },
  { value: 'rejected', label: 'Đã loại' },
];

const STARS: readonly ChipOption<number>[] = [
  { value: 0, label: 'Mọi sao', a11y: 'Không lọc theo sao' },
  ...[1, 2, 3, 4].map(n => ({ value: n, label: `${n}★+`, a11y: `Từ ${n} sao trở lên` })),
  { value: 5, label: '5★', a11y: '5 sao' },
];

const SORT: readonly ChipOption<SortMode>[] = [
  { value: 'newest', label: 'Mới nhất' },
  { value: 'oldest', label: 'Cũ nhất' },
  { value: 'rating', label: 'Nhiều sao' },
  { value: 'filename', label: 'Tên file' },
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
        label="Hiển thị"
        scroll
        value={filter.show}
        onChange={show => set({ show })}
        options={SHOW.map(o => ({
          value: o.value,
          label: `${o.label} ${counts[o.value]}`,
          a11y: `${o.label}, ${counts[o.value]} ảnh`,
        }))}
      />
      {tags && tags.length > 0 ? (
        <ChipGroup
          label="Thẻ"
          scroll
          value={filter.tag ?? ''}
          onChange={tag => set({ tag })}
          options={[
            { value: '', label: 'Mọi thẻ', a11y: 'Không lọc theo thẻ' },
            ...tags.map(t => ({
              value: t.tag,
              label: `${t.tag} ${t.count}`,
              a11y: `Thẻ ${t.tag}, ${t.count} ảnh`,
            })),
          ]}
        />
      ) : null}
      <ChipGroup
        label="Số sao tối thiểu"
        scroll
        value={filter.minRating}
        onChange={minRating => set({ minRating })}
        options={STARS}
      />
      <ChipGroup label="Sắp xếp" scroll value={filter.sort} onChange={sort => set({ sort })} options={SORT} />
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm, paddingHorizontal: spacing.lg, paddingVertical: spacing.sm },
});
