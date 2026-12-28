/**
 * Kiểm thử trạng thái studio của mobile — chạy trong Node, không cần React hay
 * backend. Dùng client giả để kiểm tra phần logic điều khiển.
 *
 * Chạy:
 *   cd preview && npx tsx studio-test.ts
 */

import { ApiError } from '@app/api/client';
import {
  canEditStudio,
  canManageStudio,
  IDLE_STUDIO,
  parseStudioInviteToken,
  StudioController,
  type StudioClient,
  type StudioInvite,
  type StudioMember,
  type StudioRole,
} from '@app/state/studio';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

const TOKEN = 'AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde';

console.log('\nStudio: nhận dạng link/token mời');
{
  eq('token trần', parseStudioInviteToken(TOKEN), TOKEN);
  eq('link đầy đủ', parseStudioInviteToken(`https://app.example/studio/invite/${TOKEN}`), TOKEN);
  eq('link có query', parseStudioInviteToken(`https://app.example/studio/invite/${TOKEN}?from=zalo`), TOKEN);
  eq('deep link', parseStudioInviteToken(`hfoto://studio/invite/${TOKEN}`), TOKEN);
  eq('chuỗi rỗng', parseStudioInviteToken('   '), null);
  eq('mã sai độ dài', parseStudioInviteToken('abc'), null);
  eq('link sai đường dẫn', parseStudioInviteToken(`https://app.example/khac/${TOKEN}`), null);
  check('vai trò chủ quản lý được', canManageStudio('owner') && !canManageStudio('editor'));
  check('chỉnh ảnh và chủ sửa được', canEditStudio('owner') && canEditStudio('editor') && !canEditStudio('viewer'));
}

function fakeClient(overrides: Partial<StudioClient> = {}) {
  const calls: { name: string; args: unknown[] }[] = [];
  const members: StudioMember[] = [
    { userId: 'u-owner', role: 'owner', name: 'Chủ' },
    { userId: 'u-editor', role: 'editor', name: 'Biên tập' },
  ];
  const invites: StudioInvite[] = [
    { id: 'inv-1', role: 'editor', createdAt: '2026-12-20T00:00:00Z', expiresAt: '2026-12-27T00:00:00Z', maxUses: 1, uses: 0, active: true },
  ];
  const base: StudioClient = {
    async studioInfo() {
      return { studioOwnerId: 'u-owner', role: 'owner', members, invites };
    },
    async listStudioInvites() {
      calls.push({ name: 'listStudioInvites', args: [] });
      return invites;
    },
    async createStudioInvite(role, opts) {
      calls.push({ name: 'createStudioInvite', args: [role, opts] });
      return { id: 'inv-2', url: `https://app.example/studio/invite/${TOKEN}`, token: TOKEN, role, expiresAt: '2027-01-04T00:00:00Z', maxUses: opts?.maxUses ?? 1 };
    },
    async revokeStudioInvite(id) {
      calls.push({ name: 'revokeStudioInvite', args: [id] });
    },
    async changeStudioMemberRole(userId, role) {
      calls.push({ name: 'changeStudioMemberRole', args: [userId, role] });
    },
    async removeStudioMember(userId) {
      calls.push({ name: 'removeStudioMember', args: [userId] });
    },
    async transferStudioOwnership(userId) {
      calls.push({ name: 'transferStudioOwnership', args: [userId] });
    },
    async acceptStudioInvite(token) {
      calls.push({ name: 'acceptStudioInvite', args: [token] });
      return { studioOwnerId: 'u-owner', role: 'editor' as StudioRole };
    },
  };
  const client: StudioClient = { ...base, ...overrides };
  return { client, calls };
}

console.log('\nStudio: tải và thao tác quản lý');
{
  const { client, calls } = fakeClient();
  const ctrl = new StudioController(client);
  eq('trạng thái ban đầu rỗng', ctrl.getSnapshot().loaded, false);
  await ctrl.reload();
  eq('đã tải xong', [ctrl.getSnapshot().loading, ctrl.getSnapshot().loaded], [false, true]);
  eq('vai trò và thành viên', [ctrl.getSnapshot().role, ctrl.getSnapshot().members.length], ['owner', 2]);
  eq('chủ nhận danh sách lời mời từ studioInfo', ctrl.getSnapshot().invites.length, 1);
  eq('không gọi riêng listStudioInvites khi đã có', calls.filter(c => c.name === 'listStudioInvites').length, 0);

  const created = await ctrl.createInvite('viewer', { maxUses: 2, expiresInDays: 3 });
  eq('trả link vừa tạo', created.token, TOKEN);
  eq('gửi đúng vai trò và tuỳ chọn', calls.find(c => c.name === 'createStudioInvite')?.args, ['viewer', { maxUses: 2, expiresInDays: 3 }]);
  await ctrl.revokeInvite('inv-2');
  eq('thu hồi đúng id', calls.find(c => c.name === 'revokeStudioInvite')?.args, ['inv-2']);
  await ctrl.changeRole('u-editor', 'viewer');
  eq('đổi vai trò', calls.find(c => c.name === 'changeStudioMemberRole')?.args, ['u-editor', 'viewer']);
  await ctrl.removeMember('u-editor');
  eq('xoá thành viên', calls.find(c => c.name === 'removeStudioMember')?.args, ['u-editor']);
  await ctrl.transferOwnership('u-editor');
  eq('chuyển quyền chủ', calls.find(c => c.name === 'transferStudioOwnership')?.args, ['u-editor']);
}

console.log('\nStudio: nhận lời mời');
{
  const { client, calls } = fakeClient();
  const ctrl = new StudioController(client);
  await ctrl.acceptInvite(`https://app.example/studio/invite/${TOKEN}?x=1`);
  eq('gửi token đã tách từ link', calls.find(c => c.name === 'acceptStudioInvite')?.args, [TOKEN]);
  let rejected = false;
  try {
    await ctrl.acceptInvite('link sai');
  } catch {
    rejected = true;
  }
  check('link sai bị từ chối trước khi gọi mạng', rejected);
  eq('không gọi thêm API', calls.filter(c => c.name === 'acceptStudioInvite').length, 1);
}

console.log('\nStudio: thành viên không phải chủ và lỗi mạng');
{
  const { client, calls } = fakeClient({
    async studioInfo() {
      return {
        studioOwnerId: 'u-owner',
        role: 'viewer',
        members: [{ userId: 'u-viewer', role: 'viewer' }],
      };
    },
  });
  const ctrl = new StudioController(client);
  await ctrl.reload();
  eq('viewer không gọi danh sách lời mời', calls.filter(c => c.name === 'listStudioInvites').length, 0);
  eq('viewer không có lời mời', ctrl.getSnapshot().invites, []);
  eq('viewer không quản lý được', canManageStudio(ctrl.getSnapshot().role), false);

  const failing = new StudioController(
    fakeClient({
      async studioInfo() {
        throw new ApiError('forbidden', 'không đủ quyền', 403);
      },
    }).client,
  );
  await failing.reload();
  eq('lỗi được chuyển thành ApiError', [failing.getSnapshot().loaded, failing.getSnapshot().error?.code], [false, 'forbidden']);

  const owner = new StudioController(fakeClient().client);
  await owner.reload();
  owner.reset();
  eq('reset trả về trạng thái rỗng', owner.getSnapshot(), IDLE_STUDIO);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
