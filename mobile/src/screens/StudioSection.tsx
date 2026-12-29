import { localeTag, t } from '../i18n';
import { useEffect, useState } from 'react';
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native';
import { Button, Card, Field, Input, Notice, Pill, SectionLabel } from '../ui/components';
import { colors, radius, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import {
  canManageStudio,
  type InviteRole,
  type StudioInvite,
  type StudioMember,
  type StudioRole,
} from '../state/studio';

export interface StudioInviteCreatedView {
  id: string;
  url: string;
  token: string;
  role: StudioRole;
  expiresAt: string;
  maxUses: number;
}

export interface StudioActions {
  ownerId: string | null;
  role: StudioRole | null;
  members: readonly StudioMember[];
  invites: readonly StudioInvite[];
  loading: boolean;
  loaded: boolean;
  error: string | null;
  onRetry: () => void;
  createInvite: (role: InviteRole, opts?: { maxUses?: number; expiresInDays?: number }) => Promise<StudioInviteCreatedView>;
  revokeInvite: (id: string) => Promise<void>;
  changeRole: (userId: string, role: StudioRole) => Promise<void>;
  removeMember: (userId: string) => Promise<void>;
  transferOwnership: (userId: string) => Promise<void>;
  acceptInvite: (input: string) => Promise<string>;
  currentUserId?: string;
  copyText?: (text: string) => Promise<void>;
  /** Link mời vừa mở từ hệ điều hành; điền sẵn vào ô nhận lời mời. */
  initialInvite?: string | null;
}

const ROLE_LABEL: Record<StudioRole, string> = {
  get owner() { return t('studio_owner'); },
  get editor() { return t('editor'); },
  get viewer() { return t('viewer'); },
};

function memberLabel(m: StudioMember): string {
  if (m.name && m.email) return `${m.name} (${m.email})`;
  if (m.name) return m.name;
  if (m.email) return m.email;
  return m.userId.slice(0, 8);
}

function formatDay(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleDateString(localeTag());
}

/**
 * Làm việc nhóm trong studio: xem thành viên, đổi vai trò, mời bằng link, nhận
 * lời mời. Thao tác quản lý chỉ hiện cho chủ; server vẫn là bên quyết định.
 */
export function StudioSection({
  studio,
  copyText,
}: {
  studio: StudioActions;
  copyText?: (text: string) => Promise<void>;
}) {
  const [inviteRole, setInviteRole] = useState<InviteRole>('editor');
  const [created, setCreated] = useState<StudioInviteCreatedView | null>(null);
  const [copied, setCopied] = useState(false);
  const [acceptInput, setAcceptInput] = useState('');
  const [notice, setNotice] = useState<string | null>(null);
  const { busy, error, run } = useAction();
  useEffect(() => {
    if (studio.initialInvite) setAcceptInput(studio.initialInvite);
  }, [studio.initialInvite]);
  const manage = canManageStudio(studio.role);
  const me = studio.currentUserId;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('studio_team_section')}</SectionLabel>
      <Text style={s.body}>
        {t('invite_colleagues_by_link_the_studio_owner_manag')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="info">{notice}</Notice> : null}

      {studio.loading && !studio.loaded ? <ActivityIndicator color={colors.textMuted} /> : null}
      {studio.error ? (
        <>
          <Notice tone="danger">{studio.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={studio.onRetry} />
        </>
      ) : null}

      {studio.loaded ? (
        <>
          <View style={s.roleRow}>
            <Text style={s.sub}>{t('your_role')}</Text>
            {studio.role ? <Pill label={ROLE_LABEL[studio.role]} tone={studio.role === 'viewer' ? 'accent' : 'success'} /> : null}
          </View>

          <SectionLabel>{t('members_section')}</SectionLabel>
          {studio.members.map(m => {
            const isSelf = m.userId === me;
            const isAnchor = m.userId === studio.ownerId;
            return (
              <View key={m.userId} style={s.row}>
                <View style={s.rowHead}>
                  <Text style={s.name}>{memberLabel(m)}</Text>
                  <Pill label={ROLE_LABEL[m.role]} tone={m.role === 'owner' ? 'success' : m.role === 'editor' ? 'accent' : 'warning'} />
                </View>
                {m.joinedAt ? <Text style={s.meta}>{t('joined_p0', { p0: formatDay(m.joinedAt) })}</Text> : null}
                {manage && !isSelf ? (
                  <View style={s.actions}>
                    {(['editor', 'viewer', 'owner'] as const)
                      .filter(r => r !== m.role)
                      .map(r => (
                        <Pressable
                          key={r}
                          disabled={busy}
                          onPress={() => void run(() => studio.changeRole(m.userId, r))}
                          style={s.chip}
                        >
                          <Text style={s.chipText}>{t('set_p0', { p0: ROLE_LABEL[r].toLowerCase() })}</Text>
                        </Pressable>
                      ))}
                    {!isAnchor && m.role !== 'owner' ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.transferOwnership(m.userId))}
                        style={s.chip}
                      >
                        <Text style={s.chipText}>{t('transfer_ownership')}</Text>
                      </Pressable>
                    ) : null}
                    {!isAnchor ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.removeMember(m.userId))}
                        style={[s.chip, s.chipDanger]}
                      >
                        <Text style={[s.chipText, s.dangerText]}>{t('delete')}</Text>
                      </Pressable>
                    ) : null}
                  </View>
                ) : null}
              </View>
            );
          })}

          {manage ? (
            <>
              <SectionLabel>{t('invites_section')}</SectionLabel>
              <View style={s.actions}>
                {(['editor', 'viewer'] as const).map(r => (
                  <Pressable
                    key={r}
                    disabled={busy}
                    onPress={() => setInviteRole(r)}
                    style={[s.chip, inviteRole === r && s.chipActive]}
                  >
                    <Text style={[s.chipText, inviteRole === r && s.activeText]}>{ROLE_LABEL[r]}</Text>
                  </Pressable>
                ))}
              </View>
              <Button
                label={t('create_invite_link')}
                variant="secondary"
                loading={busy}
                onPress={() =>
                  void run(async () => {
                    setCopied(false);
                    const inv = await studio.createInvite(inviteRole);
                    setCreated(inv);
                    setNotice(null);
                  })
                }
              />
              {created ? (
                <Field label={t('invite_link_shown_only_once')} hint={t('valid_for_7_days_single_use_send_this_link_to_a')}>
                  <Text selectable style={s.link}>{created.url}</Text>
                  {copyText ? (
                    <Button
                      label={copied ? t('copied') : t('copy_link')}
                      variant="ghost"
                      onPress={() =>
                        void copyText(created.url).then(() => {
                          setCopied(true);
                        })
                      }
                    />
                  ) : null}
                </Field>
              ) : null}
              {studio.invites.length === 0 ? (
                <Text style={s.meta}>{t('no_invites_yet')}</Text>
              ) : (
                studio.invites.map(inv => (
                  <View key={inv.id} style={s.row}>
                    <View style={s.rowHead}>
                      <Text style={s.name}>{ROLE_LABEL[inv.role]}</Text>
                      <Pill label={inv.active ? t('active_2') : t('expired_2')} tone={inv.active ? 'success' : 'warning'} />
                    </View>
                    <Text style={s.meta}>
                      {t('expires_p0_used_p1_p2', { p0: formatDay(inv.expiresAt), p1: inv.uses, p2: inv.maxUses })}
                    </Text>
                    {inv.active ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.revokeInvite(inv.id))}
                        style={[s.chip, s.chipDanger]}
                      >
                        <Text style={[s.chipText, s.dangerText]}>{t('revoke')}</Text>
                      </Pressable>
                    ) : null}
                  </View>
                ))
              )}
            </>
          ) : null}

          <SectionLabel>{t('accept_invite_section')}</SectionLabel>
          <Field label={t('invite_link_or_code')} hint={t('paste_an_invite_link_you_received_to_join_the_te')}>
            <Input
              value={acceptInput}
              onChangeText={setAcceptInput}
              autoCapitalize="none"
              autoCorrect={false}
              placeholder="https://…/studio/invite/…"
            />
            <Button
              label={t('accept_invite')}
              variant="secondary"
              disabled={busy || !acceptInput.trim()}
              loading={busy}
              onPress={() =>
                void run(async () => {
                  setNotice(null);
                  await studio.acceptInvite(acceptInput.trim());
                  setAcceptInput('');
                  setNotice(t('joined_the_studio'));
                })
              }
            />
          </Field>
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
  roleRow: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: spacing.md },
  sub: { ...typography.caption, color: colors.textMuted },
  row: { gap: spacing.xs, paddingVertical: spacing.xs, borderTopWidth: 1, borderTopColor: colors.border },
  rowHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', gap: spacing.md },
  name: { ...typography.body, color: colors.text, flex: 1 },
  meta: { ...typography.caption, color: colors.textMuted },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.xs, marginTop: spacing.xs },
  chip: {
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.xs,
    borderRadius: radius.pill,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surfaceRaised,
  },
  chipActive: { borderColor: colors.accent },
  chipDanger: { borderColor: colors.danger },
  chipText: { ...typography.caption, color: colors.text },
  activeText: { color: colors.accent },
  dangerText: { color: colors.danger },
  link: { ...typography.mono, fontSize: 12, color: colors.text },
});
