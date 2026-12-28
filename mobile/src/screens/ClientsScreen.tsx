import { useState } from 'react';
import { ActivityIndicator, FlatList, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type { ClientInput } from '../api/client';
import { cleanClientInput, clientProblem } from '../state/clientBook';
import { Button, Card, EmptyState, Field, Input, Notice, SectionLabel } from '../ui/components';
import { useAction } from '../ui/useAction';
import { colors, radius, spacing, typography } from '../ui/theme';
import type { ClientView, SessionView } from './types';

/** Sổ khách hàng: tìm, xem danh sách, tạo khách mới. */
export function ClientsScreen({
  clients,
  loading,
  error,
  onRetry,
  hasMore,
  loadingMore,
  onLoadMore,
  query = '',
  onSearch,
  onCreate,
  onOpenClient,
  onBack,
}: {
  clients: readonly ClientView[];
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  hasMore?: boolean;
  loadingMore?: boolean;
  onLoadMore?: () => void;
  query?: string;
  onSearch?: (query: string) => void;
  /** Ném lỗi khi hỏng: form giữ nguyên chữ đã gõ. */
  onCreate?: (input: ClientInput) => Promise<void>;
  onOpenClient: (id: string) => void;
  onBack: () => void;
}) {
  const [creating, setCreating] = useState(false);

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel="Quay lại">
          <Text style={s.back}>‹</Text>
        </Pressable>
        <View style={{ flex: 1 }}>
          <Text style={s.title}>Sổ khách hàng</Text>
          <Text style={s.sub}>{loading ? 'đang tải…' : `${clients.length}${hasMore ? '+' : ''} khách`}</Text>
        </View>
      </View>

      {error ? (
        <View style={s.banner}>
          <Notice tone="danger">{error}</Notice>
          {onRetry ? <Button label="Thử lại" variant="secondary" onPress={onRetry} /> : null}
        </View>
      ) : null}

      <View style={s.banner}>
        {creating && onCreate ? (
          <ClientForm
            submitLabel="Tạo khách"
            onSubmit={async input => {
              await onCreate(input);
              setCreating(false);
            }}
            onCancel={() => setCreating(false)}
          />
        ) : onCreate ? (
          <Button label="Khách mới" icon="+" variant="secondary" onPress={() => setCreating(true)} />
        ) : null}
        {onSearch && !creating && (clients.length > 0 || query !== '') ? (
          <Input
            value={query}
            onChangeText={onSearch}
            placeholder="Tìm theo tên, số điện thoại, email hoặc ghi chú"
            aria-label="Tìm khách hàng"
            autoCorrect={false}
            autoCapitalize="none"
            maxLength={60}
            clearButtonMode="while-editing"
            returnKeyType="search"
          />
        ) : null}
      </View>

      <FlatList
        keyboardShouldPersistTaps="handled"
        onEndReached={onLoadMore}
        onEndReachedThreshold={0.6}
        data={clients}
        keyExtractor={item => item.id}
        contentContainerStyle={s.list}
        ItemSeparatorComponent={() => <View style={{ height: spacing.md }} />}
        renderItem={({ item }) => (
          <Pressable
            onPress={() => onOpenClient(item.id)}
            accessibilityRole="button"
            accessibilityLabel={`Mở khách ${item.name}`}
            style={({ pressed }) => [s.row, pressed && { opacity: 0.75 }]}
          >
            <View style={{ flex: 1, gap: spacing.xs }}>
              <Text style={s.rowTitle} numberOfLines={1}>{item.name}</Text>
              {item.phone || item.email ? (
                <Text style={s.rowMeta} numberOfLines={1}>
                  {[item.phone, item.email].filter(Boolean).join(' · ')}
                </Text>
              ) : null}
              {item.note ? (
                <Text style={s.rowNote} numberOfLines={2}>{item.note}</Text>
              ) : null}
            </View>
            <Text style={s.chevron}>›</Text>
          </Pressable>
        )}
        ListEmptyComponent={
          loading || error ? null : query.trim() ? (
            <EmptyState
              icon="⌕"
              title="Không tìm thấy khách nào"
              body={`Không có khách nào khớp với "${query.trim()}".`}
              action={<Button label="Xoá từ khoá" variant="secondary" onPress={() => onSearch?.('')} />}
            />
          ) : (
            <EmptyState
              icon="☺"
              title="Sổ khách hàng đang trống"
              body="Tạo khách để gắn nhiều buổi chụp của cùng một người và giữ lại số điện thoại, email, ghi chú."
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

/** Chi tiết một khách: liên hệ, ghi chú, các buổi chụp đã gắn và nút xoá khách. */
export function ClientDetailScreen({
  client,
  sessions,
  loading,
  error,
  onRetry,
  onSave,
  onDelete,
  onDetach,
  onOpenSession,
  onBack,
}: {
  client: ClientView;
  sessions: readonly SessionView[];
  loading?: boolean;
  error?: string | null;
  onRetry?: () => void;
  /** Ném lỗi khi hỏng. */
  onSave: (input: ClientInput) => Promise<void>;
  onDelete: () => Promise<void>;
  onDetach: (sessionId: string) => Promise<void>;
  onOpenSession: (id: string) => void;
  onBack: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const remove = useAction();
  const detach = useAction();

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel="Quay lại">
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title} numberOfLines={1}>{client.name}</Text>
      </View>

      <ScrollView contentContainerStyle={s.detailBody}>
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            {onRetry ? <Button label="Thử lại" variant="secondary" onPress={onRetry} /> : null}
          </>
        ) : null}

        {editing ? (
          <ClientForm
            initial={{ name: client.name, phone: client.phone, email: client.email, note: client.note }}
            submitLabel="Lưu"
            onSubmit={async input => {
              await onSave(input);
              setEditing(false);
            }}
            onCancel={() => setEditing(false)}
          />
        ) : (
          <Card style={{ gap: spacing.md }}>
            <Field label="Tên">
              <Text style={s.value}>{client.name}</Text>
            </Field>
            <Field label="Điện thoại">
              <Text style={s.value}>{client.phone || 'Chưa có'}</Text>
            </Field>
            <Field label="Email">
              <Text style={s.value}>{client.email || 'Chưa có'}</Text>
            </Field>
            <Field label="Ghi chú">
              <Text style={s.value}>{client.note || 'Chưa có'}</Text>
            </Field>
            <Button label="Sửa thông tin" variant="secondary" onPress={() => setEditing(true)} />
          </Card>
        )}

        <Card style={{ gap: spacing.md }}>
          <SectionLabel>XOÁ KHÁCH</SectionLabel>
          {confirming ? (
            <>
              <Notice tone="warning">
                Xoá khách khỏi sổ không xoá buổi chụp nào. Các buổi chụp đã gắn sẽ chỉ gỡ liên kết và giữ tên khách như chữ tự do.
              </Notice>
              {remove.error ? <Notice tone="danger">{remove.error}</Notice> : null}
              <Button label="Giữ lại" variant="secondary" disabled={remove.busy} onPress={() => setConfirming(false)} />
              <Button
                label="Xoá khách"
                variant="danger"
                loading={remove.busy}
                onPress={() => void remove.run(onDelete)}
              />
            </>
          ) : (
            <Button label="Xoá khách khỏi sổ" variant="danger" onPress={() => setConfirming(true)} />
          )}
        </Card>

        <SectionLabel>BUỔI CHỤP CỦA KHÁCH</SectionLabel>
        {loading && sessions.length === 0 ? <ActivityIndicator color={colors.textMuted} /> : null}
        {detach.error ? <Notice tone="danger">{detach.error}</Notice> : null}
        {!loading && sessions.length === 0 ? (
          <EmptyState
            icon="◐"
            title="Chưa có buổi chụp nào"
            body="Gắn buổi chụp bằng nút Sửa ở danh sách buổi chụp hoặc khi tạo buổi mới."
          />
        ) : null}
        {sessions.map(sess => (
          <View key={sess.id} style={s.sessionRow}>
            <Pressable
              onPress={() => onOpenSession(sess.id)}
              accessibilityRole="button"
              accessibilityLabel={`Mở buổi chụp ${sess.name}`}
              style={{ flex: 1, gap: spacing.xs }}
            >
              <Text style={s.rowTitle} numberOfLines={1}>{sess.name}</Text>
              <Text style={s.rowMeta}>
                {[sess.date, `${sess.shots.toLocaleString('vi-VN')} ảnh`].filter(Boolean).join(' · ')}
              </Text>
            </Pressable>
            <Button
              label="Gỡ"
              variant="ghost"
              disabled={detach.busy}
              onPress={() => void detach.run(() => onDetach(sess.id))}
            />
          </View>
        ))}
      </ScrollView>
    </View>
  );
}

function ClientForm({
  initial,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: ClientInput;
  submitLabel: string;
  onSubmit: (input: ClientInput) => Promise<void>;
  onCancel: () => void;
}) {
  const [input, setInput] = useState<ClientInput>(
    initial ?? { name: '', phone: '', email: '', note: '' },
  );
  const { busy, error, setError, run } = useAction();
  const set = (patch: Partial<ClientInput>) => setInput(v => ({ ...v, ...patch }));

  const submit = () => {
    const problem = clientProblem(input);
    if (problem) {
      setError(problem);
      return;
    }
    void run(() => onSubmit(cleanClientInput(input)));
  };

  return (
    <Card style={{ gap: spacing.md }}>
      <Field label="Tên">
        <Input
          value={input.name}
          onChangeText={name => set({ name })}
          placeholder="Chị Lan"
          aria-label="Tên khách"
          maxLength={120}
          editable={!busy}
        />
      </Field>
      <Field label="Điện thoại" hint="Nhập được số quốc tế hoặc dạng 0912 345 678.">
        <Input
          value={input.phone}
          onChangeText={phone => set({ phone })}
          aria-label="Số điện thoại"
          keyboardType="phone-pad"
          maxLength={40}
          editable={!busy}
        />
      </Field>
      <Field label="Email">
        <Input
          value={input.email}
          onChangeText={email => set({ email })}
          aria-label="Email"
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="email-address"
          maxLength={254}
          editable={!busy}
        />
      </Field>
      <Field label="Ghi chú" hint="Chữ thuần, tối đa 2000 ký tự.">
        <Input
          value={input.note}
          onChangeText={note => set({ note })}
          aria-label="Ghi chú"
          multiline
          maxLength={2000}
          editable={!busy}
        />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label={submitLabel} loading={busy} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
    </Card>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingTop: spacing.lg,
    paddingBottom: spacing.md,
    paddingRight: spacing.lg,
    gap: spacing.xs,
  },
  backBtn: { paddingHorizontal: spacing.md, paddingVertical: spacing.xs },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  title: { ...typography.title, fontSize: 20, flexShrink: 1 },
  sub: { ...typography.caption, marginTop: 2 },
  banner: { paddingHorizontal: spacing.lg, paddingBottom: spacing.md, gap: spacing.sm },
  list: { paddingHorizontal: spacing.lg, paddingBottom: spacing.xxl },

  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.md,
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
    padding: spacing.lg,
  },
  rowTitle: { ...typography.heading },
  rowMeta: { ...typography.caption },
  rowNote: { ...typography.body, color: colors.textMuted, fontSize: 13 },
  chevron: { fontSize: 22, color: colors.textFaint },

  detailBody: { padding: spacing.lg, gap: spacing.lg, paddingBottom: spacing.xxl },
  value: { ...typography.body },
  sessionRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.sm,
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
    paddingHorizontal: spacing.lg,
    paddingVertical: spacing.md,
  },
});
