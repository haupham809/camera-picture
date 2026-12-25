import { useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, View } from 'react-native';
import { Button, Card, Field, Input, Notice, Pill } from '../ui/components';
import { useAction } from '../ui/useAction';
import { colors, radius, spacing, typography } from '../ui/theme';
import { EmptyState } from '../ui/components';
import type { SessionView } from './types';

/**
 * Danh sách buổi chụp.
 *
 * Buổi đang tether được đẩy lên đầu và đánh dấu rõ: khi đang chụp, đó là thứ
 * duy nhất người dùng quan tâm, và họ mở app bằng một tay trong lúc tay kia cầm
 * máy ảnh.
 */
export function SessionsScreen({
  sessions,
  loading,
  onOpenSession,
  onOpenSettings,
  onCreateSession,
  error,
  onRetry,
  hasMore,
  loadingMore,
  onLoadMore,
}: {
  sessions: SessionView[];
  loading?: boolean;
  onOpenSession: (id: string) => void;
  onOpenSettings: () => void;
  /** Ném lỗi khi hỏng: form giữ nguyên chữ đã gõ để thử lại. */
  onCreateSession?: (name: string, client: string) => Promise<void>;
  error?: string | null;
  onRetry?: () => void;
  hasMore?: boolean;
  loadingMore?: boolean;
  onLoadMore?: () => void;
}) {
  const [creating, setCreating] = useState(false);

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <View>
          <Text style={s.title}>Buổi chụp</Text>
          <Text style={s.sub}>{loading ? 'đang tải…' : `${sessions.length}${hasMore ? '+' : ''} buổi`}</Text>
        </View>
        <Pressable onPress={onOpenSettings} style={s.iconBtn} accessibilityLabel="Cài đặt">
          <Text style={s.icon}>⚙</Text>
        </Pressable>
      </View>

      {error ? (
        <View style={s.banner}>
          <Notice tone="danger">{error}</Notice>
          {onRetry ? <Button label="Thử lại" variant="secondary" onPress={onRetry} /> : null}
        </View>
      ) : null}

      {/* Form nằm trên đầu, không ở chân danh sách: với vài chục buổi chụp, chân
          danh sách là chỗ không ai cuộn tới. */}
      <View style={s.banner}>
        {creating && onCreateSession ? (
          <NewSessionForm onSubmit={onCreateSession} onCancel={() => setCreating(false)} />
        ) : (
          <Button
            label="Buổi chụp mới"
            icon="+"
            variant="secondary"
            onPress={() => setCreating(true)}
          />
        )}
      </View>

      <FlatList
        keyboardShouldPersistTaps="handled"
        onEndReached={onLoadMore}
        onEndReachedThreshold={0.6}
        data={sessions}
        keyExtractor={item => item.id}
        contentContainerStyle={s.list}
        ItemSeparatorComponent={() => <View style={{ height: spacing.md }} />}
        renderItem={({ item }) => (
          <Pressable
            onPress={() => onOpenSession(item.id)}
            style={({ pressed }) => [s.row, item.live && s.rowLive, pressed && s.rowPressed]}
          >
            <View style={s.rowMain}>
              <View style={s.rowTop}>
                <Text style={s.rowTitle} numberOfLines={1}>
                  {item.name}
                </Text>
                {item.live ? <Pill label="ĐANG TETHER" tone="success" dot /> : null}
              </View>
              <Text style={s.rowMeta}>
                {[item.client, item.date, `${item.shots.toLocaleString('vi-VN')} ảnh`]
                  .filter(Boolean)
                  .join(' · ')}
              </Text>
            </View>
            <Text style={s.chevron}>›</Text>
          </Pressable>
        )}
        ListEmptyComponent={
          // Tải hỏng thì KHÔNG nói "chưa có buổi chụp nào": người dùng sẽ tưởng mất hết.
          loading || error ? null : (
            <EmptyState
              icon="◐"
              title="Chưa có buổi chụp nào"
              body="Tạo buổi chụp rồi kết nối máy ảnh để ảnh bắt đầu chảy về."
            />
          )
        }
        ListFooterComponent={
          hasMore ? (
            <Button
              label="Tải thêm"
              variant="ghost"
              loading={loadingMore}
              onPress={onLoadMore}
              style={{ marginTop: spacing.md }}
            />
          ) : null
        }
      />
    </View>
  );
}

function NewSessionForm({
  onSubmit,
  onCancel,
}: {
  onSubmit: (name: string, client: string) => Promise<void>;
  onCancel: () => void;
}) {
  const [name, setName] = useState('');
  const [client, setClient] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    if (!name.trim()) {
      setError('Hãy đặt tên cho buổi chụp.');
      return;
    }
    void run(() => onSubmit(name.trim(), client.trim()));
  };

  return (
    <Card style={{ gap: spacing.md }}>
      <Field label="Tên buổi chụp">
        <Input value={name} onChangeText={setName} placeholder="Tiệc cưới Minh & Lan" autoFocus />
      </Field>
      <Field label="Khách hàng (không bắt buộc)">
        <Input value={client} onChangeText={setClient} onSubmitEditing={submit} />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label="Tạo và mở" loading={busy} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
    </Card>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  header: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    justifyContent: 'space-between',
    paddingHorizontal: spacing.lg,
    paddingTop: spacing.xl,
    paddingBottom: spacing.lg,
  },
  title: { ...typography.title },
  sub: { ...typography.caption, marginTop: 2 },
  iconBtn: { padding: spacing.sm },
  icon: { fontSize: 20, color: colors.textMuted },

  banner: { paddingHorizontal: spacing.lg, paddingBottom: spacing.md, gap: spacing.sm },

  list: { paddingHorizontal: spacing.lg, paddingBottom: spacing.xxl },

  row: {
    flexDirection: 'row',
    alignItems: 'center',
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
    padding: spacing.lg,
    gap: spacing.md,
  },
  rowLive: { borderColor: colors.success + '55' },
  rowPressed: { opacity: 0.75 },
  rowMain: { flex: 1, gap: spacing.xs },
  rowTop: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  rowTitle: { ...typography.heading, flexShrink: 1 },
  rowMeta: { ...typography.caption },
  chevron: { fontSize: 22, color: colors.textFaint },
});
