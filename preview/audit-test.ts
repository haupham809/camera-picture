/**
 * Kiểm thử phần nhật ký hoạt động — chạy trong Node, không cần backend.
 *
 * Phần dễ sai nằm ở: mã hoạt động → nhãn tiếng Việt, vòng tải thêm giữ đúng con
 * trỏ, và cách ApiClient dựng URL `?limit=&before=`. Việc khớp server thật là
 * của itest.ts.
 *
 * Chạy:
 *   cd preview && npx tsx audit-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore, type AuditEvent, type AuditPage } from '@app/api/client';
import {
  AUDIT_LABELS,
  AuditLog,
  auditDetail,
  auditLabel,
  formatAuditTime,
  type AuditClient,
  type AuditLogState,
} from '@app/state/audit';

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

async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

function ev(id: string, action: string, over: Partial<AuditEvent> = {}): AuditEvent {
  return {
    id,
    userId: 'u1',
    action,
    createdAt: '2026-12-25T09:00:00Z',
    ...over,
  };
}

// --- nhãn và chi tiết ---
console.log('\nNhãn hoạt động');
{
  eq('auth.signup', auditLabel('auth.signup'), 'Tạo tài khoản');
  eq('auth.signin', auditLabel('auth.signin'), 'Đăng nhập bằng mật khẩu');
  eq('auth.signin_totp', auditLabel('auth.signin_totp'), 'Đăng nhập bằng mã xác thực');
  eq('auth.signin_oidc', auditLabel('auth.signin_oidc'), 'Đăng nhập bằng Apple hoặc Google');
  eq('auth.signout_everywhere', auditLabel('auth.signout_everywhere'), 'Đăng xuất khỏi mọi thiết bị');
  eq('auth.totp_enable', auditLabel('auth.totp_enable'), 'Bật xác thực hai lớp');
  eq('auth.totp_disable', auditLabel('auth.totp_disable'), 'Tắt xác thực hai lớp');
  eq('auth.totp_backup_codes', auditLabel('auth.totp_backup_codes'), 'Tạo lại mã dự phòng');
  eq('session.delete', auditLabel('session.delete'), 'Xoá buổi chụp');
  eq('image.delete', auditLabel('image.delete'), 'Xoá ảnh');
  eq('preset.create', auditLabel('preset.create'), 'Tạo preset màu');
  eq('preset.delete', auditLabel('preset.delete'), 'Xoá preset màu');
  eq('storage.select', auditLabel('storage.select'), 'Đổi nơi lưu ảnh');

  // Mọi mã đã biết đều có nhãn khác chính nó (không bị quên khi thêm hằng mới).
  const missing = Object.entries(AUDIT_LABELS)
    .filter(([code, label]) => !label || label === code)
    .map(([code]) => code);
  eq('không mã nào thiếu nhãn', missing, []);
  eq('mã lạ giữ nguyên', auditLabel('future.action'), 'future.action');

  eq('provider Google', auditDetail(ev('1', 'auth.signin_oidc', { metadata: { provider: 'google' } })), 'Google');
  eq(
    'factor dự phòng',
    auditDetail(ev('2', 'auth.signin_totp', { metadata: { factor: 'backup_code' } })),
    'mã dự phòng',
  );
  eq('kind LUT', auditDetail(ev('3', 'preset.create', { metadata: { kind: 'lut' } })), 'LUT .cube');
  eq('provider Apple', auditDetail(ev('4', 'auth.signin_oidc', { metadata: { provider: 'apple' } })), 'Apple');
  eq(
    'đổi nơi lưu đọc từ target',
    auditDetail(ev('5', 'storage.select', { targetKind: 'storage', targetId: 'google_drive' })),
    'Google Drive',
  );
  eq('không metadata thì rỗng', auditDetail(ev('6', 'session.delete', { targetId: 'x' })), '');
}

// --- thời gian ---
console.log('\nĐịnh dạng thời gian');
{
  const local = new Date(2026, 11, 25, 9, 5, 0);
  eq('HH:mm dd/mm/yyyy', formatAuditTime(local.toISOString()), '09:05 25/12/2026');
  const evening = new Date(2026, 0, 2, 23, 59, 0);
  eq('đệm số 0', formatAuditTime(evening.toISOString()), '23:59 02/01/2026');
  eq('chuỗi hỏng giữ nguyên', formatAuditTime('không-phải-ngày'), 'không-phải-ngày');
}

// --- AuditLog: phân trang ---
console.log('\nTrạng thái tải theo trang');
{
  const calls: Array<{ limit?: number; before?: string }> = [];
  let failNext: Error | null = null;
  const pages: Record<string, AuditPage> = {
    '': {
      events: [ev('e3', 'auth.signin'), ev('e2', 'preset.create', { metadata: { kind: 'basic' } })],
      nextBefore: 'cur-2',
    },
    'cur-2': {
      events: [ev('e1', 'auth.signup')],
    },
  };
  const client: AuditClient = {
    async listAudit(opts = {}) {
      calls.push({ limit: opts.limit, before: opts.before });
      if (failNext) {
        const e = failNext;
        failNext = null;
        throw e;
      }
      return pages[opts.before ?? ''] ?? { events: [] };
    },
  };
  const log = new AuditLog(client, 2);
  eq('chưa tải thì rỗng', log.getSnapshot().events, []);

  await log.reload();
  eq('gọi trang đầu với limit', calls[0], { limit: 2, before: undefined });
  eq('trang đầu có sự kiện', log.getSnapshot().events.map(e => e.id), ['e3', 'e2']);
  eq('còn trang nữa', log.getSnapshot().hasMore, true);
  eq('đã tải xong', [log.getSnapshot().loaded, log.getSnapshot().loading], [true, false]);

  await log.loadMore();
  eq('tải thêm gửi con trỏ', calls[1], { limit: 2, before: 'cur-2' });
  eq('nối thêm vào cuối', log.getSnapshot().events.map(e => e.id), ['e3', 'e2', 'e1']);
  eq('hết trang', log.getSnapshot().hasMore, false);
  await log.loadMore();
  eq('hết trang thì không gọi nữa', calls.length, 2);

  // Lỗi khi tải thêm: giữ nguyên sự kiện cũ, hasMore vẫn true để thử lại.
  const failing: AuditClient = {
    async listAudit(opts = {}) {
      calls.push({ limit: opts.limit, before: opts.before });
      if ((opts.before ?? '') === '') {
        return { events: [ev('e1', 'auth.signin')], nextBefore: 'next' };
      }
      throw new ApiError('network', 'mất mạng');
    },
  };
  calls.length = 0;
  const log2 = new AuditLog(failing, 10);
  await log2.reload();
  await log2.loadMore();
  eq('lỗi tải thêm giữ sự kiện cũ', log2.getSnapshot().events.map(e => e.id), ['e1']);
  eq('lỗi được báo', log2.getSnapshot().error?.code, 'network');
  eq('còn thử lại được', log2.getSnapshot().hasMore, true);
  await log2.loadMore();
  eq('thử lại dùng đúng con trỏ cũ', calls.at(-1), { limit: 10, before: 'next' });

  // Lượt tải cũ về muộn không được đè lượt mới.
  let release!: () => void;
  let callCount = 0;
  const slow: AuditClient = {
    async listAudit() {
      const mine = ++callCount;
      if (mine === 1) await new Promise<void>(r => (release = r));
      return { events: [ev(mine === 1 ? 'cu' : 'moi', 'auth.signin')], nextBefore: '' };
    },
  };
  const log3 = new AuditLog(slow, 10);
  const first = log3.reload();
  const second = log3.reload();
  await second;
  release();
  await first;
  eq('kết quả cũ bị bỏ qua', log3.getSnapshot().events.map(e => e.id), ['moi']);

  // Máy chủ chưa bật endpoint → ẩn phần, không báo lỗi.
  const hidden = new AuditLog({
    listAudit: async () => {
      throw new ApiError('not_configured', 'chưa bật', 501);
    },
  });
  await hidden.reload();
  const hs: AuditLogState = hidden.getSnapshot();
  eq('501 thì ẩn phần', [hs.available, hs.error, hs.loaded], [false, null, true]);

  // Đã tải: sự kiện trùng id không bị nhân đôi khi trang chồng lấn.
  const overlap: AuditClient = {
    async listAudit(opts = {}) {
      return opts.before
        ? { events: [ev('e2', 'preset.create'), ev('e0', 'auth.signup')] }
        : { events: [ev('e2', 'preset.create')], nextBefore: 'c' };
    },
  };
  const log4 = new AuditLog(overlap, 5);
  await log4.reload();
  await log4.loadMore();
  eq('không nhân đôi id', log4.getSnapshot().events.map(e => e.id), ['e2', 'e0']);

  // Lỗi lần đầu: giữ đứng ở loading=false, có lỗi, chưa loaded.
  const broken = new AuditLog({
    listAudit: async () => {
      throw new ApiError('internal', 'lỗi');
    },
  });
  await broken.reload();
  eq('lỗi lần đầu', [broken.getSnapshot().loading, broken.getSnapshot().loaded, broken.getSnapshot().error?.code], [
    false,
    false,
    'internal',
  ]);
}

// --- ApiClient.listAudit: URL và thứ tự ---
console.log('\nApiClient.listAudit');
{
  const seen: Array<{ url: string; method: string; auth: string | null }> = [];
  let reply: unknown = { events: [ev('e1', 'auth.signup')] };
  const client = new ApiClient({
    baseUrl: 'http://may-chu:8080/',
    tokens: memoryTokenStore('bi-mat'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      seen.push({
        url,
        method: init.method!,
        auth: (init.headers as Record<string, string>).Authorization ?? null,
      });
      return new Response(JSON.stringify(reply), { status: 200 });
    }) as unknown as typeof fetch,
  });

  const page = await client.listAudit();
  eq('mặc định limit=50', seen[0]!.url, 'http://may-chu:8080/v1/audit?limit=50');
  eq('dùng GET', seen[0]!.method, 'GET');
  eq('gửi token', seen[0]!.auth, 'Bearer bi-mat');
  eq('trả sự kiện', page.events.map(e => e.id), ['e1']);
  eq('nextBefore rỗng khi vắng', page.nextBefore, '');

  await client.listAudit({ limit: 20, before: 'abc+/=' });
  eq(
    'limit và before được mã hoá',
    seen[1]!.url,
    'http://may-chu:8080/v1/audit?limit=20&before=abc%2B%2F%3D',
  );

  reply = {};
  const empty = await client.listAudit({ limit: 5 });
  eq('events null/thiếu thành mảng rỗng', empty.events, []);
  eq('nextBefore thiếu thành chuỗi rỗng', empty.nextBefore, '');
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
