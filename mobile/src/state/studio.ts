import { t } from '../i18n';
import { toApiError, type ApiError } from '../api/client';
import { Observable } from './observable';

export type StudioRole = 'owner' | 'editor' | 'viewer';
export type InviteRole = 'editor' | 'viewer';

export interface StudioMember {
  userId: string;
  role: StudioRole;
  joinedAt?: string;
  name?: string;
  email?: string;
}

export interface StudioInvite {
  id: string;
  role: StudioRole;
  createdAt: string;
  expiresAt: string;
  revokedAt?: string;
  maxUses: number;
  uses: number;
  active: boolean;
}

/** Phần API mà controller cần; tách ra để test trong Node không cần fetch. */
export interface StudioClient {
  studioInfo(): Promise<{
    studioOwnerId: string;
    role: StudioRole;
    members: StudioMember[];
    invites?: StudioInvite[];
  }>;
  listStudioInvites(): Promise<StudioInvite[]>;
  createStudioInvite(
    role: InviteRole,
    opts?: { maxUses?: number; expiresInDays?: number },
  ): Promise<{ id: string; url: string; token: string; role: StudioRole; expiresAt: string; maxUses: number }>;
  revokeStudioInvite(id: string): Promise<void>;
  changeStudioMemberRole(userId: string, role: StudioRole): Promise<void>;
  removeStudioMember(userId: string): Promise<void>;
  transferStudioOwnership(userId: string): Promise<void>;
  acceptStudioInvite(token: string): Promise<{ studioOwnerId: string; role: StudioRole }>;
}

export interface StudioState {
  ownerId: string | null;
  role: StudioRole | null;
  members: readonly StudioMember[];
  invites: readonly StudioInvite[];
  loading: boolean;
  loaded: boolean;
  error: ApiError | null;
}

export const IDLE_STUDIO: StudioState = {
  ownerId: null,
  role: null,
  members: [],
  invites: [],
  loading: false,
  loaded: false,
  error: null,
};

export function canManageStudio(role: StudioRole | null | undefined): boolean {
  return role === 'owner';
}

export function canEditStudio(role: StudioRole | null | undefined): boolean {
  return role === 'owner' || role === 'editor';
}

const TOKEN_RE = /^[A-Za-z0-9_-]{43}$/;

/**
 * Lấy mã mời từ token trần hoặc từ link mời (…/studio/invite/<token>).
 * Chấp nhận cả link có query/hash; trả null khi chuỗi không giống mã mời.
 */
export function parseStudioInviteToken(input: string): string | null {
  const trimmed = input.trim();
  if (!trimmed) return null;
  if (TOKEN_RE.test(trimmed)) return trimmed;
  let path = trimmed;
  try {
    if (/^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed)) {
      const url = new URL(trimmed);
      // Gộp host vào đường dẫn: deep link dạng hfoto://studio/invite/<token>
      // có host là "studio" còn pathname bắt đầu bằng "/invite/".
      path = `/${url.host}${url.pathname}`;
    }
  } catch {
    return null;
  }
  const match = path.match(/\/studio\/invite\/([A-Za-z0-9_-]{43})(?:[?#/]|$)/);
  return match ? match[1]! : null;
}

/** Trạng thái studio và các thao tác quản lý nhóm; không import React. */
export class StudioController extends Observable<StudioState> {
  private generation = 0;

  constructor(private readonly client: StudioClient) {
    super(IDLE_STUDIO);
  }

  reset(): void {
    this.generation++;
    this.set(IDLE_STUDIO);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true });
    try {
      const info = await this.client.studioInfo();
      if (mine !== this.generation) return;
      let invites = info.invites ?? [];
      // Server chỉ kèm lời mời cho chủ; nếu thiếu thì gọi riêng (lỗi quyền không
      // được làm hỏng phần xem thành viên).
      if (info.role === 'owner' && info.invites === undefined) {
        try {
          invites = await this.client.listStudioInvites();
        } catch {
          invites = [];
        }
      }
      if (mine !== this.generation) return;
      this.set({
        ownerId: info.studioOwnerId,
        role: info.role,
        members: info.members ?? [],
        invites,
        loading: false,
        loaded: true,
        error: null,
      });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, error: toApiError(e) });
    }
  }

  /** Các thao tác ghi NÉM lỗi để form giữ nội dung người dùng vừa nhập. */
  async createInvite(
    role: InviteRole,
    opts: { maxUses?: number; expiresInDays?: number } = {},
  ): Promise<{ id: string; url: string; token: string; role: StudioRole; expiresAt: string; maxUses: number }> {
    const created = await this.client.createStudioInvite(role, opts);
    await this.reload();
    return created;
  }

  async revokeInvite(id: string): Promise<void> {
    await this.client.revokeStudioInvite(id);
    await this.reload();
  }

  async changeRole(userId: string, role: StudioRole): Promise<void> {
    await this.client.changeStudioMemberRole(userId, role);
    await this.reload();
  }

  async removeMember(userId: string): Promise<void> {
    await this.client.removeStudioMember(userId);
    await this.reload();
  }

  async transferOwnership(userId: string): Promise<void> {
    await this.client.transferStudioOwnership(userId);
    await this.reload();
  }

  /** Nhận lời mời từ link hay token trần; chuỗi không hợp lệ bị từ chối trước khi gọi mạng. */
  async acceptInvite(input: string): Promise<string> {
    const token = parseStudioInviteToken(input);
    if (!token) throw new Error(t('invalid_invite_link_or_code'));
    await this.client.acceptStudioInvite(token);
    await this.reload();
    return token;
  }
}
