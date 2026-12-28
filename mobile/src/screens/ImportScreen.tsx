import { localeTag, t } from '../i18n';
import { useLocale } from '../i18n/useLocale';
import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { FlatList, Pressable, StyleSheet, Text, View } from 'react-native';
import { captureErrorText, type CardItem } from '../state/tetherController';
import { Button, EmptyState, Notice } from '../ui/components';
import { formatBytes } from '../ui/format';
import { colors, HIT_SIZE, radius, spacing, typography } from '../ui/theme';
import { Frame } from './SessionTools';

interface DayRow {
  kind: 'day';
  key: string;
  label: string;
  /** Ảnh mới trong ngày: thứ mà nút chọn cả ngày sẽ chọn. */
  ids: string[];
  count: number;
}
type Row = DayRow | { kind: 'item'; key: string; entry: CardItem };

const OLD: Record<Exclude<CardItem['status'], 'new'>, string> = {
  get here() { return t('already_in_this_session'); },
  get elsewhere() { return t('in_another_session'); },
};

/**
 * Chọn ảnh có sẵn trên thẻ để đưa vào buổi chụp.
 *
 * KHÔNG chọn sẵn tấm nào: thẻ thường còn ảnh của khách khác, và đưa nhầm vào đây là
 * lộ ảnh của họ. Chọn theo ngày vì đó gần như luôn là ranh giới giữa hai buổi.
 *
 * Danh sách không có ảnh nhỏ: máy ảnh chỉ trả preview từng tấm một, vài nghìn tấm sẽ
 * chiếm đường truyền của chính máy đang chụp. Tên file và giờ khớp với màn hình máy ảnh.
 */
export function ImportScreen({
  title,
  cameraId,
  load,
  onImport,
  error: tetherError,
  onBack,
}: {
  title: string;
  /** null khi máy vừa rớt kết nối. */
  cameraId: string | null;
  load: () => Promise<CardItem[]>;
  onImport: (ids: string[]) => void;
  error?: string | null;
  onBack: () => void;
}) {
  const [items, setItems] = useState<CardItem[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    // Máy khác, hoặc nối lại: danh sách cũ không còn dùng để nhập được nữa.
    setItems(null);
    setPicked(new Set());
    setError(null);
    if (!cameraId) return;
    let cancelled = false;
    load().then(
      found => !cancelled && setItems(found),
      (e: unknown) => !cancelled && setError(captureErrorText(e)),
    );
    return () => {
      cancelled = true;
    };
  }, [cameraId, load, attempt]);

  const locale = useLocale();
  const rows = useMemo(() => toRows(items ?? []), [items, locale]);

  const toggle = useCallback((ids: readonly string[], on: boolean) => {
    setPicked(old => {
      const next = new Set(old);
      for (const id of ids) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }, []);

  const problem = cameraId ? error : (tetherError ?? t('no_camera_connected'));

  return (
    <Frame
      title={title}
      onBack={onBack}
      footer={
        items && items.length > 0 ? (
          <View style={s.footer}>
            <Button
              label={picked.size === 0 ? t('choose_photos_to_import') : t('import_p0_photos', { p0: picked.size.toLocaleString(localeTag()) })}
              disabled={picked.size === 0}
              onPress={() => onImport([...picked])}
            />
          </View>
        ) : null
      }
    >
      <FlatList
        data={rows}
        extraData={picked}
        keyExtractor={r => r.key}
        contentContainerStyle={s.list}
        ListHeaderComponent={
          <View style={s.intro}>
            <Text role="heading" style={typography.heading}>
              {t('import_photos_on_card')}</Text>
            <Text style={s.caption}>
              {t('only_the_photos_you_choose_enter_this_session_ch')}</Text>
            {problem ? (
              <>
                <Notice tone="danger">{problem}</Notice>
                {cameraId ? (
                  <Button label={t('try_again')} variant="secondary" onPress={() => setAttempt(n => n + 1)} />
                ) : null}
              </>
            ) : items === null ? (
              <Text style={s.caption}>{t('reading_memory_card')}</Text>
            ) : null}
          </View>
        }
        ListEmptyComponent={
          items && !problem ? (
            <EmptyState icon="▢" title={t('no_photos_on_the_card_yet')} body={t('photos_you_take_from_now_on_will_arrive_in_this')} />
          ) : null
        }
        renderItem={({ item: row }) => {
          if (row.kind === 'day') {
            const all = row.ids.length > 0 && row.ids.every(id => picked.has(id));
            return (
              <Check
                checked={all}
                disabled={row.ids.length === 0}
                label={t('p0_p1_photos', { p0: row.label, p1: row.count })}
                onPress={() => toggle(row.ids, !all)}
              >
                <Text style={s.day}>{row.label}</Text>
                <Text style={s.caption}>
                  {row.ids.length === row.count ? t('p0_photos', { p0: row.count }) : t('p0_p1_new_photos', { p0: row.ids.length, p1: row.count })}
                </Text>
              </Check>
            );
          }
          const { item, status } = row.entry;
          const time = clock(item.capturedAt);
          return (
            <Check
              checked={picked.has(item.id)}
              disabled={status === 'here'}
              label={`${item.filename}, ${time}${status === 'new' ? '' : `, ${OLD[status]}`}`}
              onPress={() => toggle([item.id], !picked.has(item.id))}
              indent
            >
              <Text style={typography.body} numberOfLines={1}>
                {item.filename}
              </Text>
              <Text style={s.caption}>
                {[time, item.byteSize > 0 ? formatBytes(item.byteSize) : '', status === 'new' ? '' : OLD[status]]
                  .filter(Boolean)
                  .join(' · ')}
              </Text>
            </Check>
          );
        }}
      />
    </Frame>
  );
}

function Check({
  checked,
  disabled,
  label,
  onPress,
  indent,
  children,
}: {
  checked: boolean;
  disabled?: boolean;
  label: string;
  onPress: () => void;
  indent?: boolean;
  children: ReactNode;
}) {
  return (
    <Pressable
      role="checkbox"
      aria-checked={checked}
      aria-disabled={disabled}
      aria-label={label}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [s.row, indent && s.indent, pressed && s.pressed, disabled && s.disabled]}
    >
      <View style={[s.box, checked && s.boxOn]}>{checked ? <Text style={s.tick}>✓</Text> : null}</View>
      <View style={s.text}>{children}</View>
    </Pressable>
  );
}

/** Danh sách vào đã xếp mới nhất trước, nên mỗi ngày là một đoạn liền nhau. */
function toRows(items: readonly CardItem[]): Row[] {
  const rows: Row[] = [];
  let day: DayRow | undefined;
  for (const entry of items) {
    const label = dayLabel(entry.item.capturedAt);
    if (day?.label !== label) {
      day = { kind: 'day', key: `day:${label}`, label, ids: [], count: 0 };
      rows.push(day);
    }
    day.count++;
    // Ảnh đã ở buổi khác vẫn chọn được từng tấm, nhưng "chọn cả ngày" không gom theo.
    if (entry.status === 'new') day.ids.push(entry.item.id);
    rows.push({ kind: 'item', key: entry.item.id, entry });
  }
  return rows;
}

function dayLabel(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? t('unknown_date') : d.toLocaleDateString(localeTag());
}

function clock(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime())
    ? ''
    : d.toLocaleTimeString(localeTag(), { hour: '2-digit', minute: '2-digit' });
}

const s = StyleSheet.create({
  list: { paddingHorizontal: spacing.lg, paddingBottom: spacing.xl },
  intro: { gap: spacing.sm, paddingVertical: spacing.md },
  caption: { ...typography.caption, lineHeight: 17 },
  day: { ...typography.heading },
  row: { minHeight: HIT_SIZE, flexDirection: 'row', alignItems: 'center', gap: spacing.md, paddingVertical: spacing.sm },
  indent: { paddingLeft: spacing.lg },
  pressed: { opacity: 0.7 },
  disabled: { opacity: 0.45 },
  text: { flex: 1, gap: 2 },
  box: {
    width: 24,
    height: 24,
    borderRadius: radius.sm,
    borderWidth: 1,
    borderColor: colors.textFaint,
    alignItems: 'center',
    justifyContent: 'center',
  },
  boxOn: { backgroundColor: colors.accent, borderColor: colors.accent },
  tick: { color: colors.accentText, fontSize: 14, fontWeight: '700' },
  footer: { padding: spacing.lg, borderTopWidth: 1, borderTopColor: colors.border },
});
