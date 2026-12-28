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
  owner: 'Chủ studio',
  editor: 'Chỉnh ảnh',
  viewer: 'Chỉ xem',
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
  return d.toLocaleDateString('vi-VN');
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
      <SectionLabel>STUDIO / NHÓM</SectionLabel>
      <Text style={s.body}>
        Mời đồng nghiệp bằng link. Chủ studio quản lý thành viên; người chỉnh ảnh sửa được buổi chụp,
        ảnh, preset, album và xuất ảnh; người chỉ xem chỉ đọc.
      </Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {notice ? <Notice tone="info">{notice}</Notice> : null}

      {studio.loading && !studio.loaded ? <ActivityIndicator color={colors.textMuted} /> : null}
      {studio.error ? (
        <>
          <Notice tone="danger">{studio.error}</Notice>
          <Button label="Thử lại" variant="secondary" onPress={studio.onRetry} />
        </>
      ) : null}

      {studio.loaded ? (
        <>
          <View style={s.roleRow}>
            <Text style={s.sub}>Vai trò của bạn</Text>
            {studio.role ? <Pill label={ROLE_LABEL[studio.role]} tone={studio.role === 'viewer' ? 'accent' : 'success'} /> : null}
          </View>

          <SectionLabel>THÀNH VIÊN</SectionLabel>
          {studio.members.map(m => {
            const isSelf = m.userId === me;
            const isAnchor = m.userId === studio.ownerId;
            return (
              <View key={m.userId} style={s.row}>
                <View style={s.rowHead}>
                  <Text style={s.name}>{memberLabel(m)}</Text>
                  <Pill label={ROLE_LABEL[m.role]} tone={m.role === 'owner' ? 'success' : m.role === 'editor' ? 'accent' : 'warning'} />
                </View>
                {m.joinedAt ? <Text style={s.meta}>Tham gia {formatDay(m.joinedAt)}</Text> : null}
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
                          <Text style={s.chipText}>Đặt {ROLE_LABEL[r].toLowerCase()}</Text>
                        </Pressable>
                      ))}
                    {!isAnchor && m.role !== 'owner' ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.transferOwnership(m.userId))}
                        style={s.chip}
                      >
                        <Text style={s.chipText}>Chuyển quyền chủ</Text>
                      </Pressable>
                    ) : null}
                    {!isAnchor ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.removeMember(m.userId))}
                        style={[s.chip, s.chipDanger]}
                      >
                        <Text style={[s.chipText, s.dangerText]}>Xoá</Text>
                      </Pressable>
                    ) : null}
                  </View>
                ) : null}
              </View>
            );
          })}

          {manage ? (
            <>
              <SectionLabel>LỜI MỜI</SectionLabel>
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
                label="Tạo link mời"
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
                <Field label="Link mời (chỉ hiện một lần)" hint="Hạn 7 ngày, dùng 1 lần. Gửi link này cho đồng nghiệp.">
                  <Text selectable style={s.link}>{created.url}</Text>
                  {copyText ? (
                    <Button
                      label={copied ? 'Đã chép' : 'Chép link'}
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
                <Text style={s.meta}>Chưa có lời mời nào.</Text>
              ) : (
                studio.invites.map(inv => (
                  <View key={inv.id} style={s.row}>
                    <View style={s.rowHead}>
                      <Text style={s.name}>{ROLE_LABEL[inv.role]}</Text>
                      <Pill label={inv.active ? 'còn hiệu lực' : 'hết hiệu lực'} tone={inv.active ? 'success' : 'warning'} />
                    </View>
                    <Text style={s.meta}>
                      Hết hạn {formatDay(inv.expiresAt)} · dùng {inv.uses}/{inv.maxUses}
                    </Text>
                    {inv.active ? (
                      <Pressable
                        disabled={busy}
                        onPress={() => void run(() => studio.revokeInvite(inv.id))}
                        style={[s.chip, s.chipDanger]}
                      >
                        <Text style={[s.chipText, s.dangerText]}>Thu hồi</Text>
                      </Pressable>
                    ) : null}
                  </View>
                ))
              )}
            </>
          ) : null}

          <SectionLabel>NHẬN LỜI MỜI</SectionLabel>
          <Field label="Link hoặc mã mời" hint="Dán link mời bạn nhận được để vào studio của nhóm.">
            <Input
              value={acceptInput}
              onChangeText={setAcceptInput}
              autoCapitalize="none"
              autoCorrect={false}
              placeholder="https://…/studio/invite/…"
            />
            <Button
              label="Nhận lời mời"
              variant="secondary"
              disabled={busy || !acceptInput.trim()}
              loading={busy}
              onPress={() =>
                void run(async () => {
                  setNotice(null);
                  await studio.acceptInvite(acceptInput.trim());
                  setAcceptInput('');
                  setNotice('Đã tham gia studio.');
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
