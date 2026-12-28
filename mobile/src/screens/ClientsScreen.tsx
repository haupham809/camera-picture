import { localeTag, t } from '../i18n';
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
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <View style={{ flex: 1 }}>
          <Text style={s.title}>{t('client_book')}</Text>
          <Text style={s.sub}>{loading ? t('loading') : t('p0_p1_clients', { p0: clients.length, p1: hasMore ? '+' : '' })}</Text>
        </View>
      </View>

      {error ? (
        <View style={s.banner}>
          <Notice tone="danger">{error}</Notice>
          {onRetry ? <Button label={t('try_again')} variant="secondary" onPress={onRetry} /> : null}
        </View>
      ) : null}

      <View style={s.banner}>
        {creating && onCreate ? (
          <ClientForm
            submitLabel={t('new_client_2')}
            onSubmit={async input => {
              await onCreate(input);
              setCreating(false);
            }}
            onCancel={() => setCreating(false)}
          />
        ) : onCreate ? (
          <Button label={t('new_client')} icon="+" variant="secondary" onPress={() => setCreating(true)} />
        ) : null}
        {onSearch && !creating && (clients.length > 0 || query !== '') ? (
          <Input
            value={query}
            onChangeText={onSearch}
            placeholder={t('search_by_name_phone_email_or_notes')}
            aria-label={t('search_clients_2')}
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
            accessibilityLabel={t('open_client_p0', { p0: item.name })}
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
              title={t('no_clients_found')}
              body={t('no_clients_match_p0', { p0: query.trim() })}
              action={<Button label={t('clear_search')} variant="secondary" onPress={() => onSearch?.('')} />}
            />
          ) : (
            <EmptyState
              icon="☺"
              title={t('client_book_is_empty')}
              body={t('create_a_client_to_group_several_sessions_for_on')}
            />
          )
        }
        ListFooterComponent={
          hasMore ? (
            <Button
              label={t('load_more')}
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
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title} numberOfLines={1}>{client.name}</Text>
      </View>

      <ScrollView contentContainerStyle={s.detailBody}>
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            {onRetry ? <Button label={t('try_again')} variant="secondary" onPress={onRetry} /> : null}
          </>
        ) : null}

        {editing ? (
          <ClientForm
            initial={{ name: client.name, phone: client.phone, email: client.email, note: client.note }}
            submitLabel={t('save')}
            onSubmit={async input => {
              await onSave(input);
              setEditing(false);
            }}
            onCancel={() => setEditing(false)}
          />
        ) : (
          <Card style={{ gap: spacing.md }}>
            <Field label={t('name')}>
              <Text style={s.value}>{client.name}</Text>
            </Field>
            <Field label={t('phone')}>
              <Text style={s.value}>{client.phone || t('none')}</Text>
            </Field>
            <Field label="Email">
              <Text style={s.value}>{client.email || t('none')}</Text>
            </Field>
            <Field label={t('notes')}>
              <Text style={s.value}>{client.note || t('none')}</Text>
            </Field>
            <Button label={t('edit_details')} variant="secondary" onPress={() => setEditing(true)} />
          </Card>
        )}

        <Card style={{ gap: spacing.md }}>
          <SectionLabel>{t('delete_client_section')}</SectionLabel>
          {confirming ? (
            <>
              <Notice tone="warning">
                {t('removing_a_client_from_the_book_does_not_delete')}</Notice>
              {remove.error ? <Notice tone="danger">{remove.error}</Notice> : null}
              <Button label={t('keep_it')} variant="secondary" disabled={remove.busy} onPress={() => setConfirming(false)} />
              <Button
                label={t('delete_client')}
                variant="danger"
                loading={remove.busy}
                onPress={() => void remove.run(onDelete)}
              />
            </>
          ) : (
            <Button label={t('remove_client_from_book')} variant="danger" onPress={() => setConfirming(true)} />
          )}
        </Card>

        <SectionLabel>{t('client_sessions_section')}</SectionLabel>
        {loading && sessions.length === 0 ? <ActivityIndicator color={colors.textMuted} /> : null}
        {detach.error ? <Notice tone="danger">{detach.error}</Notice> : null}
        {!loading && sessions.length === 0 ? (
          <EmptyState
            icon="◐"
            title={t('no_sessions_yet')}
            body={t('link_sessions_with_the_edit_button_in_the_sessio')}
          />
        ) : null}
        {sessions.map(sess => (
          <View key={sess.id} style={s.sessionRow}>
            <Pressable
              onPress={() => onOpenSession(sess.id)}
              accessibilityRole="button"
              accessibilityLabel={t('open_session_p0', { p0: sess.name })}
              style={{ flex: 1, gap: spacing.xs }}
            >
              <Text style={s.rowTitle} numberOfLines={1}>{sess.name}</Text>
              <Text style={s.rowMeta}>
                {[sess.date, t('p0_photos', { p0: sess.shots.toLocaleString(localeTag()) })].filter(Boolean).join(' · ')}
              </Text>
            </Pressable>
            <Button
              label={t('unlink')}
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
      <Field label={t('name')}>
        <Input
          value={input.name}
          onChangeText={name => set({ name })}
          placeholder={t('ms_lan')}
          aria-label={t('client_name')}
          maxLength={120}
          editable={!busy}
        />
      </Field>
      <Field label={t('phone')} hint={t('international_numbers_or_formats_like_0912_345_6')}>
        <Input
          value={input.phone}
          onChangeText={phone => set({ phone })}
          aria-label={t('phone_number')}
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
      <Field label={t('notes')} hint={t('plain_text_up_to_2000_characters')}>
        <Input
          value={input.note}
          onChangeText={note => set({ note })}
          aria-label={t('notes')}
          multiline
          maxLength={2000}
          editable={!busy}
        />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label={submitLabel} loading={busy} onPress={submit} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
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
