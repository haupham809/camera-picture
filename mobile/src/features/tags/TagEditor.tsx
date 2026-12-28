import { t } from '../../i18n';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { addTag, removeTag } from '../../tags/normalize';
import { Input } from '../../ui/components';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { ErrorText, IconButton } from '../widgets';

/**
 * Thẻ của một ảnh: chip có nút xoá, cộng ô nhập thêm thẻ.
 *
 * Không giữ bản sao danh sách: `tags` đến từ SessionSync (đã cập nhật lạc quan) và
 * `onChange` gửi đúng phần chênh lệch. Lỗi kiểm tra trên máy hiện ngay dưới hàng;
 * lỗi mạng/máy chủ hiện ở dòng thông báo chung của màn hình ảnh.
 */
export function TagEditor({
  tags,
  onChange,
}: {
  tags: readonly string[];
  onChange: (next: string[]) => void;
}) {
  const [draft, setDraft] = useState('');
  const [error, setError] = useState<string | null>(null);

  const submit = () => {
    const res = addTag(tags, draft);
    if (res.error) {
      setError(res.error);
      return;
    }
    setError(null);
    setDraft('');
    if (res.added) onChange(res.tags);
  };

  const remove = (tag: string) => {
    setError(null);
    onChange(removeTag(tags, tag));
  };

  return (
    <View style={s.wrap}>
      <View style={s.row}>
        <Text style={s.label}>{t('tag')}</Text>
        <View style={s.chipsClip}>
          <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.chips}>
            {tags.length === 0 ? <Text style={s.empty}>{t('no_tags_yet')}</Text> : null}
            {tags.map(tag => (
              <Pressable
                key={tag}
                role="button"
                aria-label={t('remove_tag_p0', { p0: tag })}
                onPress={() => remove(tag)}
                style={({ pressed }) => [s.chip, pressed && s.pressed]}
              >
                <Text style={s.chipText} numberOfLines={1}>
                  {tag}
                </Text>
                <Text style={s.chipX}>✕</Text>
              </Pressable>
            ))}
          </ScrollView>
        </View>
        <Input
          value={draft}
          onChangeText={v => {
            setDraft(v);
            if (error) setError(null);
          }}
          onSubmitEditing={submit}
          placeholder={t('add_tag')}
          accessibilityLabel={t('add_tag')}
          autoCapitalize="none"
          autoCorrect={false}
          returnKeyType="done"
          style={s.input}
        />
        <IconButton icon="+" label={t('add_tag')} onPress={submit} disabled={draft === ''} />
      </View>
      {error ? <ErrorText>{error}</ErrorText> : null}
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.xs },
  row: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs },
  label: { ...typography.caption, color: colors.textMuted, width: 28 },
  chipsClip: { flex: 1, overflow: 'hidden' },
  chips: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs, paddingRight: spacing.xs },
  empty: { ...typography.caption, color: colors.textFaint },
  chip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.xs,
    minHeight: HIT_SIZE,
    maxWidth: 160,
    paddingLeft: spacing.sm,
    paddingRight: spacing.sm,
    borderRadius: radius.pill,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  chipText: { ...typography.caption, color: colors.text, flexShrink: 1 },
  chipX: { ...typography.caption, color: colors.textFaint, fontSize: 11 },
  pressed: { opacity: 0.7 },
  input: {
    width: 104,
    minHeight: HIT_SIZE,
    paddingHorizontal: spacing.sm,
    paddingVertical: spacing.xs,
    fontSize: 13,
  },
});
