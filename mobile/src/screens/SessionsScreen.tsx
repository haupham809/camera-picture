import { localeTag, t } from '../i18n';
import { useState } from 'react';
import { FlatList, Pressable, StyleSheet, Text, View } from 'react-native';
import type { ClientInput } from '../api/client';
import { Button, Card, Field, Input, Notice, Pill } from '../ui/components';
import { useAction } from '../ui/useAction';
import { colors, HIT_SIZE, radius, spacing, typography } from '../ui/theme';
import { EmptyState } from '../ui/components';
import { ClientChooser } from './ClientChooser';
import type { ClientView, SessionView } from './types';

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
  query = '',
  onSearch,
  onRename,
  onDelete,
  clients = [],
  onCreateClient,
  onOpenClients,
}: {
  sessions: SessionView[];
  loading?: boolean;
  onOpenSession: (id: string) => void;
  onOpenSettings: () => void;
  /** Ném lỗi khi hỏng: form giữ nguyên chữ đã gõ để thử lại. */
  onCreateSession?: (name: string, client: string, clientId?: string) => Promise<void>;
  error?: string | null;
  onRetry?: () => void;
  hasMore?: boolean;
  loadingMore?: boolean;
  onLoadMore?: () => void;
  query?: string;
  onSearch?: (query: string) => void;
  /** Cả hai ném lỗi khi hỏng. `clientId` null nghĩa là gỡ liên kết khách. */
  onRename?: (id: string, name: string, client: string, clientId?: string | null) => Promise<void>;
  onDelete?: (id: string) => Promise<void>;
  /** Sổ khách để chọn khi tạo/sửa buổi chụp. */
  clients?: readonly ClientView[];
  onCreateClient?: (input: ClientInput) => Promise<ClientView>;
  onOpenClients?: () => void;
}) {
  const [creating, setCreating] = useState(false);
  const [managing, setManaging] = useState<string | null>(null);

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <View>
          <Text style={s.title}>{t('shooting_session')}</Text>
          <Text style={s.sub}>{loading ? t('loading') : t('p0_p1_sessions', { p0: sessions.length, p1: hasMore ? '+' : '' })}</Text>
        </View>
        <View style={s.headerActions}>
          {onOpenClients ? (
            <Pressable onPress={onOpenClients} style={s.clientsBtn} accessibilityRole="button" accessibilityLabel={t('client_book')}>
              <Text style={s.clientsBtnText}>{t('client')}</Text>
            </Pressable>
          ) : null}
          <Pressable onPress={onOpenSettings} style={s.iconBtn} accessibilityLabel={t('settings')}>
            <Text style={s.icon}>⚙</Text>
          </Pressable>
        </View>
      </View>

      {error ? (
        <View style={s.banner}>
          <Notice tone="danger">{error}</Notice>
          {onRetry ? <Button label={t('try_again')} variant="secondary" onPress={onRetry} /> : null}
        </View>
      ) : null}

      {/* Form nằm trên đầu, không ở chân danh sách: với vài chục buổi chụp, chân
          danh sách là chỗ không ai cuộn tới. */}
      <View style={s.banner}>
        {creating && onCreateSession ? (
          <NewSessionForm
            onSubmit={onCreateSession}
            onCancel={() => setCreating(false)}
            clients={clients}
            onCreateClient={onCreateClient}
          />
        ) : (
          <Button
            label={t('new_session')}
            icon="+"
            variant="secondary"
            onPress={() => setCreating(true)}
          />
        )}
        {/* Chưa có buổi nào thì ô tìm chỉ làm rối màn hình đầu tiên người mới thấy. */}
        {onSearch && !creating && (sessions.length > 0 || query !== '') ? (
          <Input
            value={query}
            onChangeText={onSearch}
            placeholder={t('search_by_session_or_client_name')}
            aria-label={t('search_sessions')}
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
        data={sessions}
        keyExtractor={item => item.id}
        contentContainerStyle={s.list}
        ItemSeparatorComponent={() => <View style={{ height: spacing.md }} />}
        extraData={managing}
        renderItem={({ item }) =>
          managing === item.id && onRename && onDelete ? (
            <ManageSession
              session={item}
              onRename={onRename}
              onDelete={onDelete}
              onClose={() => setManaging(null)}
              clients={clients}
              onCreateClient={onCreateClient}
            />
          ) : (
            <View style={[s.row, item.live && s.rowLive]}>
              <Pressable
                onPress={() => onOpenSession(item.id)}
                accessibilityRole="button"
                style={({ pressed }) => [s.rowOpen, pressed && s.rowPressed]}
              >
                <View style={s.rowMain}>
                  <View style={s.rowTop}>
                    <Text style={s.rowTitle} numberOfLines={1}>
                      {item.name}
                    </Text>
                    {item.live ? <Pill label={t('tethering')} tone="success" dot /> : null}
                  </View>
                  <Text style={s.rowMeta}>
                    {[item.client, item.date, t('p0_photos', { p0: item.shots.toLocaleString(localeTag()) })]
                      .filter(Boolean)
                      .join(' · ')}
                  </Text>
                </View>
                {onRename ? null : <Text style={s.chevron}>›</Text>}
              </Pressable>
              {onRename && onDelete ? (
                <Pressable
                  onPress={() => setManaging(item.id)}
                  accessibilityRole="button"
                  accessibilityLabel={t('edit_or_delete_p0', { p0: item.name })}
                  style={s.more}
                >
                  <Text style={s.icon}>⋯</Text>
                </Pressable>
              ) : null}
            </View>
          )
        }
        ListEmptyComponent={
          // Tải hỏng thì KHÔNG nói "chưa có buổi chụp nào": người dùng sẽ tưởng mất hết.
          loading || error ? null : query.trim() ? (
            <EmptyState
              icon="⌕"
              title={t('no_sessions_found')}
              body={t('no_sessions_or_clients_match_p0', { p0: query.trim() })}
              action={<Button label={t('clear_search')} variant="secondary" onPress={() => onSearch?.('')} />}
            />
          ) : (
            <EmptyState
              icon="◐"
              title={t('no_sessions_yet')}
              body={t('create_a_session_then_connect_a_camera_for_photo')}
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

/**
 * Sửa tên hoặc xoá, ngay tại dòng của buổi chụp.
 *
 * Nút xoá nằm sau một lần bấm mở và một lần xác nhận nói rõ mất bao nhiêu ảnh: đây là
 * thao tác duy nhất trong app không có đường quay lại.
 */
function ManageSession({
  session,
  onRename,
  onDelete,
  onClose,
  clients,
  onCreateClient,
}: {
  session: SessionView;
  onRename: (id: string, name: string, client: string, clientId?: string | null) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
  onClose: () => void;
  clients: readonly ClientView[];
  onCreateClient?: (input: ClientInput) => Promise<ClientView>;
}) {
  const [name, setName] = useState(session.name);
  const [client, setClient] = useState(session.client);
  const [clientId, setClientId] = useState<string | null>(session.clientId ?? null);
  const [confirming, setConfirming] = useState(false);
  const save = useAction();
  const remove = useAction();

  const submit = () => {
    if (!name.trim()) {
      save.setError(t('please_name_the_session'));
      return;
    }
    void save.run(async () => {
      await onRename(session.id, name.trim(), clientId ? '' : client.trim(), clientId);
      onClose();
    });
  };

  if (confirming) {
    return (
      <Card style={{ gap: spacing.md }}>
        <Text style={s.rowTitle}>{t('delete_p0', { p0: session.name })}</Text>
        <Notice tone="danger">
          {t('p0_photos_on_the_server_all_edits_and_links_sent', { p0: session.shots.toLocaleString(localeTag()) })}
        </Notice>
        {remove.error ? <Notice tone="danger">{remove.error}</Notice> : null}
        <Button label={t('keep_it')} variant="secondary" disabled={remove.busy} onPress={() => setConfirming(false)} />
        <Button
          label={t('delete_permanently')}
          variant="danger"
          loading={remove.busy}
          onPress={() => void remove.run(() => onDelete(session.id))}
        />
      </Card>
    );
  }

  return (
    <Card style={{ gap: spacing.md }}>
      <Field label={t('session_name')}>
        <Input value={name} onChangeText={setName} aria-label={t('session_name')} />
      </Field>
      <ClientChooser
        clients={clients}
        selectedId={clientId}
        onSelect={setClientId}
        freeText={client}
        onFreeTextChange={setClient}
        onCreateClient={onCreateClient}
        disabled={save.busy}
      />
      {save.error ? <Notice tone="danger">{save.error}</Notice> : null}
      <Button label={t('save')} loading={save.busy} onPress={submit} />
      <Button label={t('close')} variant="ghost" disabled={save.busy} onPress={onClose} />
      <Button label={t('delete_session')} variant="danger" disabled={save.busy} onPress={() => setConfirming(true)} />
    </Card>
  );
}

function NewSessionForm({
  onSubmit,
  onCancel,
  clients,
  onCreateClient,
}: {
  onSubmit: (name: string, client: string, clientId?: string) => Promise<void>;
  onCancel: () => void;
  clients: readonly ClientView[];
  onCreateClient?: (input: ClientInput) => Promise<ClientView>;
}) {
  const [name, setName] = useState('');
  const [client, setClient] = useState('');
  const [clientId, setClientId] = useState<string | null>(null);
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    if (!name.trim()) {
      setError(t('please_name_the_session'));
      return;
    }
    void run(() => onSubmit(name.trim(), clientId ? '' : client.trim(), clientId ?? undefined));
  };

  return (
    <Card style={{ gap: spacing.md }}>
      <Field label={t('session_name')}>
        <Input value={name} onChangeText={setName} placeholder={t('minh_lan_wedding')} autoFocus />
      </Field>
      <ClientChooser
        clients={clients}
        selectedId={clientId}
        onSelect={setClientId}
        freeText={client}
        onFreeTextChange={setClient}
        onCreateClient={onCreateClient}
        disabled={busy}
      />
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label={t('create_and_open')} loading={busy} onPress={submit} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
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
  headerActions: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs },
  iconBtn: { padding: spacing.sm },
  icon: { fontSize: 20, color: colors.textMuted },
  clientsBtn: {
    minHeight: HIT_SIZE,
    paddingHorizontal: spacing.md,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  clientsBtnText: { ...typography.label, color: colors.text },

  banner: { paddingHorizontal: spacing.lg, paddingBottom: spacing.md, gap: spacing.sm },

  list: { paddingHorizontal: spacing.lg, paddingBottom: spacing.xxl },

  row: {
    flexDirection: 'row',
    alignItems: 'stretch',
    backgroundColor: colors.surface,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: radius.lg,
  },
  rowOpen: { flex: 1, flexDirection: 'row', alignItems: 'center', padding: spacing.lg, gap: spacing.md },
  more: { width: HIT_SIZE, alignItems: 'center', justifyContent: 'center' },
  rowLive: { borderColor: colors.success + '55' },
  rowPressed: { opacity: 0.75 },
  rowMain: { flex: 1, gap: spacing.xs },
  rowTop: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  rowTitle: { ...typography.heading, flexShrink: 1 },
  rowMeta: { ...typography.caption },
  chevron: { fontSize: 22, color: colors.textFaint },
});
