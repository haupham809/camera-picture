/**
 * Kiểm thử logic của ứng dụng — chạy trong Node, không cần backend.
 *
 * Phần lớn các bài ở đây dựng lại một THỨ TỰ sự kiện cụ thể: hai lệnh ghi về đích
 * ngược nhau, máy khác ghi xen giữa, đổi buổi chụp khi mạng chưa trả lời. Những
 * lỗi đó làm mất dữ liệu trong im lặng và gần như không tái hiện được bằng tay,
 * nên server giả ở đây cho phép giữ từng câu trả lời lại và thả ra theo ý.
 *
 * Việc client khớp với server THẬT là chuyện của itest.ts.
 *
 * Chạy:
 *   cd preview && npx tsx app-test.ts
 */

import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  ApiClient,
  ApiError,
  memoryTokenStore,
  persistentTokenStore,
  toApiError,
  toBase64DataUri,
  type EditHistoryEntry,
  type EditRecord,
  type ImageRecord,
  type LookRecord,
  type PutEditRequest,
} from '@app/api/client';
import { createOidcAdapter, type SignInModule } from '@app/account/nativeSignIn';
import { isMfaChallenge, type DeletionInfo, type OidcAdapter } from '@app/account/types';
import { NEUTRAL } from '@app/color/adjust';
import { cssAdjustFilter } from '@app/color/webFilter';
import { DeviceExporter, type DeviceExportDeps, type DeviceRender } from '@app/export/deviceExport';
import { copyLook } from '@app/features/adjust/clipboard';
import { createFeaturesApi, type CullingReport, type Job } from '@app/features/api';
import { planCull } from '@app/features/cull/selection';
import { exifLine, toShotView } from '@app/screens/types';
import { deleteAccount, deletionProblem, type DeletionDeps } from '@app/state/accountDeletion';
import { providerState, submitOidc } from '@app/state/authOptions';
import { parseDriveCallback } from '@app/state/driveLink';
import { BatchEditor } from '@app/state/batchEditor';
import { CullingWatcher } from '@app/state/cullingReport';
import { ExportTracker, matchesExport, settleEdits } from '@app/state/exportTracker';
import { EditHistoryStore } from '@app/state/editHistory';
import { relativeTime, summarizeVersion } from '@app/features/history/summary';
import { probeFeatures } from '@app/state/features';
import {
  DEFAULT_LOOK,
  describeLook,
  effectiveLook,
  fromRecord,
  hasColor,
  photoLookPatch,
  sameLook,
  toSessionLook,
  type PhotoLook,
} from '@app/state/look';
import { LookEditor } from '@app/state/lookEditor';
import { credentialProblem, errorText } from '@app/state/messages';
import { backFrom, sessionIdOf, type Route } from '@app/state/navigation';
import { basicAdjustments, cubeProblem, matchesBasic, PresetStore, toBasic } from '@app/state/presets';
import { PreviewUrls, previewUriFor } from '@app/state/previewUrls';
import { SessionList } from '@app/state/sessionList';
import { SessionSync } from '@app/state/sessionSync';
import {
  credentialsView,
  emailCodeProblem,
  emailProblem,
  newPasswordProblem,
  normalizeEmailCode,
  RESEND_WAIT_MS,
  resendWait,
} from '@app/state/recovery';
import {
  backupCodeProblem,
  formatBackupCode,
  formatBackupCodes,
  mfaFactorBody,
  mfaFactorProblem,
  normalizeBackupCode,
  normalizeTotpCode,
  shouldAutoSubmitTotp,
  totpCodeProblem,
} from '@app/state/totp';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail: unknown = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail === '' ? '' : ' — ' + JSON.stringify(detail)}`);
  }
}

async function codeOf(p: Promise<unknown>): Promise<string> {
  try {
    await p;
    return 'không lỗi';
  } catch (e) {
    return toApiError(e).code;
  }
}

/** Đợi mọi việc đã sẵn sàng chạy xong. Không dựa vào thời gian thật. */
async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

interface Call {
  method: string;
  path: string;
  body: unknown;
  auth: string | null;
}
type Handler = (c: Call) => unknown | Promise<unknown>;

class Reply {
  constructor(
    readonly status: number,
    readonly body?: unknown,
  ) {}
}
const fail = (status: number, code: string, message = '') => new Reply(status, { code, message });

function fakeClient(handler: Handler, opts: { token?: string | null; timeoutMs?: number } = {}) {
  const calls: Call[] = [];
  let kicked = 0;
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore(opts.token === undefined ? 'tok' : opts.token),
    timeoutMs: opts.timeoutMs,
    onUnauthorized: () => kicked++,
    fetchImpl: (async (url: string, init: RequestInit) => {
      const c: Call = {
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
        auth: (init.headers as Record<string, string>).Authorization ?? null,
      };
      calls.push(c);
      const out = await handler(c);
      if (out instanceof Response) return out;
      const r = out instanceof Reply ? out : new Reply(200, out);
      return new Response(r.body === undefined ? null : JSON.stringify(r.body), {
        status: r.status,
      });
    }) as unknown as typeof fetch,
  });
  return { client, calls, kicked: () => kicked };
}

function gate<T = void>() {
  let open!: (v: T) => void;
  const wait = new Promise<T>(r => (open = r));
  return { wait, open };
}

function image(id: string, revision: number, over: Partial<ImageRecord> = {}): ImageRecord {
  return {
    id,
    clientId: `c-${id}`,
    filename: `${id}.NEF`,
    format: 'NEF',
    byteSize: 1,
    capturedAt: '2026-08-26T09:00:00Z',
    isRaw: true,
    revision,
    deleted: false,
    updatedAt: '',
    ...over,
  };
}

/** Buổi chụp giả với bộ đếm revision như server thật: PUT ghi đè cả bản ghi. */
class FakeSession {
  rev = 0;
  images: ImageRecord[] = [];
  edits = new Map<string, EditRecord>();

  addImage(id: string) {
    this.images.push(image(id, ++this.rev));
  }
  put(imageId: string, r: PutEditRequest): EditRecord {
    const e: EditRecord = {
      imageId,
      rating: r.rating,
      flagged: r.flagged,
      rejected: r.rejected,
      presetId: r.presetId || undefined,
      overrides: r.overrides,
      revision: ++this.rev,
      updatedAt: '',
    };
    this.edits.set(imageId, e);
    return e;
  }
  changes(since: number) {
    return {
      images: this.images.filter(i => i.revision > since),
      edits: [...this.edits.values()].filter(e => e.revision > since),
      revision: this.rev,
      hasMore: false,
    };
  }
  handle: Handler = c => {
    if (c.method === 'PUT') return this.put(c.path.split('/')[3]!, c.body as PutEditRequest);
    return this.changes(Number(/since=(\d+)/.exec(c.path)![1]));
  };
}

const full = (over: Partial<PutEditRequest> = {}): PutEditRequest => ({
  rating: 0,
  flagged: false,
  rejected: false,
  ...over,
});

async function syncTests() {
  console.log('\nĐồng bộ và chỉnh sửa');

  {
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ rating: 4, presetId: 'p1', overrides: { amount: 0.5, exposure: 0.2 } }));
    const { client } = fakeClient(s.handle);
    const sync = new SessionSync(client, 's');
    await sync.sync();
    await sync.putEdit('a', { flagged: true });
    const e = s.edits.get('a')!;
    check('gắn cờ không ghi rating 0 đè lên điểm đã chấm', e.rating === 4 && e.flagged, e);
    check('gắn cờ giữ nguyên preset và cường độ', e.presetId === 'p1' && e.overrides?.amount === 0.5, e);

    await sync.putEdit('a', { overrides: { amount: 0.9 } });
    const o = s.edits.get('a')!.overrides!;
    check('đổi cường độ không xoá override khác', o.amount === 0.9 && o.exposure === 0.2, o);
  }

  {
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ rating: 5 }));
    const { client, calls } = fakeClient(s.handle);
    const sync = new SessionSync(client, 's');
    await sync.putEdit('a', { flagged: true });
    check('ghi trước lần đồng bộ đầu thì đồng bộ trước đã', calls[0]!.method === 'GET', calls[0]);
    check('… nên điểm cũ còn nguyên', s.edits.get('a')!.rating === 5);
  }

  {
    const { client, calls } = fakeClient(() => fail(500, 'internal'));
    const sync = new SessionSync(client, 's');
    await sync.putEdit('a', { flagged: true });
    check('không đồng bộ được thì KHÔNG ghi mù', !calls.some(c => c.method === 'PUT'));
    check('… và báo lỗi, hoàn tác', !!sync.getSnapshot().editError && !sync.getSnapshot().edits.has('a'));
  }

  {
    // Máy khác ghi ảnh b (revision thấp hơn) giữa lúc ta đang ghi ảnh a.
    const s = new FakeSession();
    s.addImage('a');
    s.addImage('b');
    const { client } = fakeClient(s.handle);
    const sync = new SessionSync(client, 's');
    await sync.sync();
    s.put('b', full({ rating: 3 }));
    await sync.putEdit('a', { rating: 1 });
    await sync.sync();
    check(
      'ghi của ta không nhảy con trỏ qua thay đổi của máy khác',
      sync.getSnapshot().edits.get('b')?.rating === 3,
    );
  }

  {
    const s = new FakeSession();
    s.addImage('a');
    const first = gate();
    let puts = 0;
    let most = 0;
    let now = 0;
    const { client, calls } = fakeClient(async c => {
      if (c.method !== 'PUT') return s.handle(c);
      most = Math.max(most, ++now);
      if (puts++ === 0) await first.wait;
      now--;
      return s.handle(c);
    });
    const sync = new SessionSync(client, 's');
    await sync.sync();
    const p1 = sync.putEdit('a', { rating: 1 });
    const p2 = sync.putEdit('a', { rating: 2 });
    const p3 = sync.putEdit('a', { flagged: true });
    await settle();
    const seen = sync.getSnapshot().edits.get('a')!;
    check('giao diện thấy ngay mọi thay đổi còn đang gửi', seen.rating === 2 && seen.flagged, seen);
    first.open();
    await Promise.all([p1, p2, p3]);
    const e = s.edits.get('a')!;
    check('mỗi ảnh chỉ có một lệnh ghi trên đường', most === 1, most);
    check('thay đổi dồn lại gộp thành một lệnh', calls.filter(c => c.method === 'PUT').length === 2);
    check('kết quả cuối đúng thứ tự người dùng bấm', e.rating === 2 && e.flagged, e);
  }

  {
    // Lệnh đầu hỏng khi lệnh sau đã xếp hàng: chỉ phần hỏng bị hoàn tác.
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ rating: 3 }));
    const first = gate();
    let puts = 0;
    const { client } = fakeClient(async c => {
      if (c.method === 'PUT' && puts++ === 0) {
        await first.wait;
        return fail(500, 'internal');
      }
      return s.handle(c);
    });
    const sync = new SessionSync(client, 's');
    await sync.sync();
    const p1 = sync.putEdit('a', { rating: 5 });
    const p2 = sync.putEdit('a', { flagged: true });
    await settle();
    first.open();
    await Promise.all([p1, p2]);
    const e = sync.getSnapshot().edits.get('a')!;
    check('hoàn tác không cuốn theo thay đổi bấm sau', e.rating === 3 && e.flagged, e);
    check('server cũng nhận đúng như vậy', s.edits.get('a')!.rating === 3 && s.edits.get('a')!.flagged);
  }

  {
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ presetId: 'da-xoa', overrides: { amount: 1 } }));
    const { client, calls } = fakeClient(s.handle);
    const sync = new SessionSync(client, 's');
    await sync.sync();
    await sync.putEdit('a', { rating: 5 });
    const e = s.edits.get('a')!;
    check('chấm sao ảnh có preset đã xoá KHÔNG gỡ preset', e.rating === 5 && e.presetId === 'da-xoa', e);
    check('… và chỉ gửi một lệnh', calls.filter(c => c.method === 'PUT').length === 1);
  }

  {
    // Lướt nhanh: ảnh a hỏng, ảnh b xong ngay sau đó.
    const s = new FakeSession();
    s.addImage('a');
    s.addImage('b');
    let broken = true;
    const { client } = fakeClient(c =>
      c.method === 'PUT' && c.path.includes('/a/') && broken ? fail(500, 'internal') : s.handle(c),
    );
    const sync = new SessionSync(client, 's');
    await sync.sync();
    const [ea, eb] = await Promise.all([sync.putEdit('a', { rating: 1 }), sync.putEdit('b', { rating: 2 })]);
    check('putEdit trả lỗi của đúng ảnh hỏng', ea?.code === 'internal' && eb === null, [ea, eb]);
    await sync.putEdit('b', { rating: 3 });
    const st = sync.getSnapshot();
    check('ảnh khác lưu xong không xoá mất thông báo lỗi', !!st.editError && st.editErrorImageId === 'a');
    broken = false;
    await sync.putEdit('a', { rating: 1 });
    check('… lưu lại được chính ảnh đó thì hết lỗi', sync.getSnapshot().editError === null);

    broken = true;
    void sync.putEdit('a', { rating: 4 });
    check('flush báo thay đổi không lưu được', (await sync.flush())?.code === 'internal');
    check('flush khi không còn gì chờ thì yên lặng', (await sync.flush()) === null);
  }

  {
    const s = new FakeSession();
    s.addImage('a');
    const g = gate();
    let gets = 0;
    const { client } = fakeClient(async c => {
      const out = s.handle(c);
      if (gets++ === 0) await g.wait;
      return out;
    });
    const sync = new SessionSync(client, 's');
    const p1 = sync.sync();
    await settle();
    s.addImage('b');
    const p2 = sync.sync();
    const p3 = sync.sync();
    g.open();
    await Promise.all([p1, p2, p3]);
    check('sync gọi giữa chừng không bị bỏ', sync.getSnapshot().images.length === 2);
    check('… và nhiều lượt gộp làm một', gets === 2, gets);
    await sync.sync();
    check('sync sau đó vẫn chạy', gets === 3, gets);
  }

  {
    const slow = gate();
    const { client } = fakeClient(async c => {
      const id = c.path.split('/')[3]!;
      if (id === 's1') await slow.wait;
      return { images: [image(`cua-${id}`, 1)], edits: [], revision: 1, hasMore: false };
    });
    const s1 = new SessionSync(client, 's1');
    const s2 = new SessionSync(client, 's2');
    const p = s1.sync();
    await s2.sync();
    slow.open();
    await p;
    const ids = s2.getSnapshot().images.map(i => i.id);
    check('kết quả về muộn không rò sang buổi chụp khác', ids.join() === 'cua-s2', ids);
  }

  {
    const pages = [
      { images: [image('a', 1), image('b', 2)], edits: [], revision: 2, hasMore: false },
      { images: [image('a', 3, { deleted: true })], edits: [], revision: 3, hasMore: false },
    ];
    const { client } = fakeClient(() => pages.shift());
    const sync = new SessionSync(client, 's');
    await sync.sync();
    await sync.sync();
    check('ảnh bị xoá ở nơi khác biến mất khỏi lưới', sync.getSnapshot().images.map(i => i.id).join() === 'b');
  }
}

async function clientTests() {
  console.log('\nApiClient');

  {
    const { client } = fakeClient(() => new Promise(() => {}), { timeoutMs: 20 });
    check('server im lặng thì hết hạn, báo network', (await codeOf(client.me())) === 'network');
  }
  {
    const stuck = new Response(new ReadableStream({ start() {} }), { status: 200 });
    const { client } = fakeClient(() => stuck, { timeoutMs: 20 });
    check('đứt giữa chừng khi đang đọc thân cũng hết hạn', (await codeOf(client.me())) === 'network');
  }
  {
    const { client, kicked } = fakeClient(() => fail(401, 'unauthorized'));
    check('401 thường: lỗi unauthorized', (await codeOf(client.me())) === 'unauthorized');
    check('… xoá token và đưa về đăng nhập', client.tokens.get() === null && kicked() === 1);
  }
  {
    const { client, kicked } = fakeClient(() => fail(401, 'unauthorized'));
    await codeOf(client.signIn('a@b', 'sai'));
    await codeOf(client.linkIdentity({ provider: 'apple', idToken: 'x', nonce: 'y' }));
    check('sai mật khẩu hoặc liên kết hỏng không đá người dùng ra', kicked() === 0 && client.tokens.get() === 'tok');
  }
  {
    const g = gate();
    const { client, kicked } = fakeClient(async () => {
      await g.wait;
      return fail(401, 'unauthorized');
    });
    const p = codeOf(client.me());
    client.tokens.set('moi');
    g.open();
    await p;
    check('401 của phiên cũ về muộn không xoá phiên mới', client.tokens.get() === 'moi' && kicked() === 0);
  }
  {
    const { client, calls } = fakeClient(() => fail(500, 'internal'));
    await codeOf(client.signOutEverywhere());
    check('thu hồi mọi phiên hỏng thì KHÔNG giả vờ đã đăng xuất', client.tokens.get() === 'tok');
    const p = codeOf(client.signOut());
    check('đăng xuất thường xoá token ngay', client.tokens.get() === null);
    await p;
    check('… mà request vẫn mang token cũ', calls[1]!.auth === 'Bearer tok');
  }
  {
    const { client } = fakeClient(() => ({ options: [{ provider: 'device', capabilities: null }], selected: '' }));
    const o = await client.storageOptions();
    check('capabilities null từ Go không làm sập màn hình', o.options[0]!.capabilities.length === 0 && o.selected === 'device');
  }
  for (const n of [0, 1, 2, 3, 20_000]) {
    const b = Uint8Array.from({ length: n }, (_, i) => (i * 7) % 256);
    const want = `data:image/png;base64,${Buffer.from(b).toString('base64')}`;
    check(`base64 đúng với ${n} byte`, toBase64DataUri(b.buffer as ArrayBuffer, 'image/png') === want);
  }
  {
    const disk: { v: string | null } = { v: 'cu' };
    const make = () =>
      persistentTokenStore({
        read: async () => disk.v,
        write: async t => void (await settle(), (disk.v = t)),
        clear: async () => void (disk.v = null),
      });
    const t = make();
    check('trước hydrate chưa có token', t.get() === null);
    await t.hydrate();
    check('hydrate nạp lại phiên đã lưu', t.get() === 'cu');
    t.set('a');
    t.set(null);
    for (let i = 0; i < 4; i++) await settle();
    check('ghi rồi xoá liền nhau: kho dừng ở trạng thái cuối', disk.v === null, disk.v);
  }
}

async function listTests() {
  console.log('\nDanh sách buổi chụp');
  const row = (ID: string) => ({ ID, Name: ID, ShotCount: 7 });
  let broken = false;
  const { client, calls } = fakeClient(c => {
    if (broken) return fail(500, 'internal');
    return c.path.includes('before=')
      ? { sessions: [row('b'), row('c')], nextBefore: '' }
      : { sessions: [row('a'), row('b')], nextBefore: 'x/y=' };
  });
  const list = new SessionList(client, 2);
  await list.reload();
  check('trang đầu, còn nữa', list.getSnapshot().sessions.length === 2 && list.getSnapshot().hasMore);
  await Promise.all([list.loadMore(), list.loadMore()]);
  check('con trỏ được mã hoá trong URL', calls[1]!.path.includes('before=x%2Fy%3D'), calls[1]!.path);
  check('cuộn bắn nhiều lần chỉ tải một trang', calls.length === 2, calls.length);
  check('không lặp buổi chụp giữa hai trang', list.getSnapshot().sessions.map(s => s.ID).join() === 'a,b,c');
  check('hết trang thì dừng', !list.getSnapshot().hasMore);
  broken = true;
  await list.reload();
  check('tải lại hỏng: có lỗi, danh sách cũ còn', !!list.getSnapshot().error && list.getSnapshot().sessions.length === 3);
  broken = false;
  await list.reload();
  check('thử lại thành công thì hết lỗi', list.getSnapshot().error === null);

  console.log('\nTìm, đổi tên và xoá buổi chụp');
  const rows = new Map([['a', 'Cưới Đức'], ['b', 'Kỷ yếu'], ['c', 'Cưới Lan']]);
  let hold: Promise<void> | null = null;
  let refuse: Reply | null = null;
  const srv = fakeClient(async c => {
    const id = c.path.split('/')[3] ?? '';
    if (c.method !== 'GET' && refuse) return refuse;
    if (c.method === 'PATCH') {
      const b = c.body as { name: string; clientName: string };
      rows.set(id, b.name);
      return { ID: id, Name: b.name, ClientName: b.clientName };
    }
    if (c.method === 'DELETE') {
      rows.delete(id);
      return new Reply(204);
    }
    const q = decodeURIComponent(/q=([^&]*)/.exec(c.path)?.[1] ?? '');
    // Chụp kết quả TRƯỚC khi chờ, như một câu truy vấn đang chạy.
    const found = [...rows].filter(([, n]) => n.includes(q));
    if (hold) await hold;
    return { sessions: found.map(([ID, Name]) => ({ ID, Name, ClientName: '', ShotCount: 7 })), nextBefore: '' };
  });
  const s = new SessionList(srv.client, 50, 0);
  const names = () => s.getSnapshot().sessions.map(x => x.Name).join();
  const tick = async () => {
    await new Promise(r => setTimeout(r, 5));
    await settle();
  };
  await s.reload();

  const before = srv.calls.length;
  s.search('C');
  s.search('Cư');
  s.search('Cưới');
  check('từ khoá hiện ngay, chưa chờ máy chủ', s.getSnapshot().query === 'Cưới' && s.getSnapshot().loading);
  await tick();
  check('gõ liền tay chỉ hỏi máy chủ một lần', srv.calls.length === before + 1, srv.calls.length - before);
  check('tìm thấy đúng buổi', names() === 'Cưới Đức,Cưới Lan', names());

  const slow = gate();
  hold = slow.wait;
  s.search('Kỷ');
  await tick();
  hold = null;
  s.search('Lan');
  slow.open();
  await settle();
  check('kết quả của từ khoá cũ về muộn không hiện ra', !names().includes('Kỷ yếu'), names());
  await tick();
  check('kết quả của từ khoá mới', names() === 'Cưới Lan', names());
  s.search('');
  await tick();

  await s.rename('b', 'Kỷ yếu 12A', 'Lớp 12A');
  const renamed = s.getSnapshot().sessions.find(x => x.ID === 'b');
  check('đổi tên: cập nhật tại chỗ, giữ số ảnh', renamed?.Name === 'Kỷ yếu 12A' && renamed.ClientName === 'Lớp 12A' && renamed.ShotCount === 7, renamed);

  refuse = fail(500, 'internal');
  check('xoá hỏng: báo lỗi', (await codeOf(s.remove('a'))) === 'internal');
  check('xoá hỏng: buổi chụp còn nguyên trong danh sách', names().includes('Cưới Đức'));
  refuse = fail(404, 'not_found');
  check('máy khác đã xoá trước thì không phải lỗi', (await codeOf(s.remove('a'))) === 'không lỗi' && !names().includes('Cưới Đức'));
  refuse = null;
  rows.delete('a');

  const mid = gate();
  hold = mid.wait;
  const stale = s.reload();
  await settle();
  hold = null;
  await s.remove('b');
  mid.open();
  await stale;
  await settle();
  check('danh sách tải dở không làm buổi đã xoá sống lại', names() === 'Cưới Lan', names());
}

async function presetTests() {
  console.log('\nPreset và màu');
  let recs = [{ id: 'p1', name: 'Ấm' }];
  let lutCalls = 0;
  const { client } = fakeClient(c => {
    if (c.path.endsWith('/lut')) {
      lutCalls++;
      return new Response(Uint8Array.from([1, 2, 3]));
    }
    if (c.method === 'POST') {
      const r = { id: 'p2', name: (c.body as { name: string }).name };
      recs = [...recs, r];
      return new Reply(201, r);
    }
    if (c.method === 'PUT') return { id: 'p1', name: (c.body as { name: string }).name };
    if (c.method === 'DELETE') return new Reply(204);
    return { presets: recs };
  });
  const store = new PresetStore(client);
  await store.reload();
  const names = () => store.getSnapshot().presets.map(p => p.name).join();
  check('"Gốc" luôn đứng đầu với id rỗng', store.getSnapshot().presets[0]!.id === '' && names() === 'Gốc,Ấm');
  check('LUT nạp thành data URI', store.getSnapshot().presets[1]!.lutUri === 'data:image/png;base64,AQID');
  await store.create('Phim', 'x');
  await store.rename('p1', 'Ấm hơn');
  await settle();
  check('nhập và đổi tên hiện ngay', names() === 'Gốc,Ấm hơn,Phim', names());
  check('đổi tên không tải lại LUT', lutCalls === 2, lutCalls);
  await store.remove('p1');
  check('xoá hiện ngay', names() === 'Gốc,Phim', names());

  check('.cube hợp lệ được nhận', cubeProblem('TITLE "x"\nLUT_3D_SIZE 2\n0 0 0') === null);
  check('LUT 1D và chữ bất kỳ bị chặn', !!cubeProblem('LUT_1D_SIZE 2') && !!cubeProblem('xin chào') && !!cubeProblem(' '));
}

async function basicPresetTests() {
  console.log('\nPreset tự lưu');
  const look = { ...NEUTRAL, amount: 0.4, exposure: 1.5, saturation: -0.2 };
  let lutCalls = 0;
  let sent: { name: string; basic?: Record<string, number>; cube?: string } | null = null;
  const { client } = fakeClient(c => {
    if (c.path.endsWith('/lut')) {
      lutCalls++;
      return fail(404, 'not_found');
    }
    if (c.method === 'POST') {
      sent = c.body as typeof sent;
      return new Reply(201, { id: 'b2', ...sent });
    }
    return { presets: [{ id: 'b1', name: 'Cũ', basic: { exposure: 0.5, la: 9, contrast: 7 } }] };
  });
  const store = new PresetStore(client);
  await store.reload();
  check('preset tự lưu không đi hỏi LUT', lutCalls === 0 && store.getSnapshot().error === null);
  await store.createFrom('  Cưới ấm ', look);
  await settle();
  check('chỉ gửi phần đã chỉnh, không gửi cường độ LUT',
    JSON.stringify(sent) === JSON.stringify({ name: 'Cưới ấm', basic: { exposure: 1.5, saturation: -0.2 } }), sent);
  const saved = store.getSnapshot().presets.at(-1)!;
  check('lưu xong hiện ngay trong danh sách', saved.id === 'b2' && saved.basic?.exposure === 1.5 && lutCalls === 0, saved);

  const old = basicAdjustments(store.getSnapshot().presets[1]!.basic!);
  check('khoá lạ bị bỏ, giá trị quá khoảng bị kẹp', !('la' in old) && old.contrast === 1 && old.exposure === 0.5, old);

  // Đúng việc màn hình ảnh làm khi chạm preset.
  const saves: PhotoLook[] = [];
  const ed = new LookEditor({ ...NEUTRAL, presetId: 'phim', amount: 0.7, tint: 0.3 }, l => saves.push(l));
  ed.apply(basicAdjustments(saved.basic!));
  const after = saves[0]!;
  check('áp preset đặt đúng các thanh trượt', after.exposure === 1.5 && after.saturation === -0.2 && matchesBasic(after, saved.basic!));
  check('phần preset không nói tới thì về 0, không giữ của ảnh cũ', after.tint === 0);
  check('LUT và cường độ đang dùng không bị đụng', after.presetId === 'phim' && after.amount === 0.7);
  ed.undo();
  check('hoàn tác trả lại màu trước khi áp', saves.at(-1)!.tint === 0.3 && saves.at(-1)!.exposure === 0);
  check('kéo tay xong thì preset không còn sáng', !matchesBasic({ ...after, exposure: 1 }, saved.basic!));
  check('lưu rồi áp lại ra đúng màu cũ', matchesBasic(look, toBasic(look)));
}

async function deviceExportTests() {
  console.log('\nXuất ngay trên máy');
  const shot: DeviceRender = {
    imageId: 'a', filename: 'DSC_1.NEF', uri: 'asset://a/preview', presetId: 'p1',
    preset: { id: 'p1', name: 'Ấm', lutUri: 'data:lut' }, amount: 0.6, adjustments: { ...NEUTRAL, exposure: 1 },
  };
  const setup = (over: { provider?: 'device' | 'managed' | 'google_drive'; status?: number; share?: () => Promise<unknown>; downloadFails?: boolean } = {}) => {
    const log: string[] = [];
    const provider = over.provider ?? 'managed';
    const confirmed: Array<{ storageKey: string; tier: string; width?: number }> = [];
    const uploads: Array<Record<string, string>> = [];
    const deps: DeviceExportDeps = {
      files: {
        writeJPEG: async (_b, name) => (log.push(`ghi ${name}`), `file:///x/${name}`),
        download: async (url, headers, name) => {
          log.push(`tải ${url}${headers.Authorization ? ' có token' : ''}`);
          if (over.downloadFails) throw new Error('HTTP 500');
          return `file:///x/${name}`;
        },
        uploadFile: async (_u, _url, _m, headers) => {
          uploads.push(headers);
          return { status: over.status ?? 200, body: '{"id":"drive-1"}' };
        },
        remove: async uri => void log.push(`xoá ${uri}`),
      },
      client: {
        downloadUrl: async () => ({ provider, url: 'https://kho/a.jpg', method: 'GET', storageKey: 'k', expiresAt: '' }),
        requestUpload: async (_id, req) => (log.push(`xin ${req.tier} ${req.byteSize}`), {
          provider, url: 'https://kho/put', method: 'PUT', headers: { Authorization: 'x' }, storageKey: 'da-chinh/DSC_1.jpg', expiresAt: '',
        }),
        confirmAsset: async (_id, x) => void confirmed.push(x),
        storageOptions: async () => ({ options: [], selected: provider }),
        sessionXmpSource: (id, adjustments) => ({ url: `https://api/${id}/${adjustments}`, headers: { Authorization: 'Bearer t' } }),
      },
      resolveUri: async uri => (uri ? 'https://kho/preview.jpg' : null),
      render: async (uri, lut, amount, a) => {
        log.push(`dựng ${uri} ${lut} ${amount} ${a.exposure}`);
        return { base64: 'AAAA', width: 1620, height: 1080, byteSize: 3 };
      },
      share: over.share ?? (async uri => void log.push(`chia sẻ ${uri}`)),
    };
    return { it: new DeviceExporter(deps), log, confirmed, uploads };
  };
  const textOf = async (p: Promise<unknown>) => p.then(() => '', e => errorText(e));

  {
    const { it, log } = setup();
    await it.save(shot);
    check('dựng đúng màu đang hiện, chia sẻ rồi dọn file', log.join('|') ===
      'dựng https://kho/preview.jpg data:lut 0.6 1|ghi DSC_1.jpg|chia sẻ file:///x/DSC_1.jpg|xoá file:///x/DSC_1.jpg', log);
  }
  {
    const { it, log } = setup({ share: async () => { throw new Error('không mở được bảng chia sẻ'); } });
    const text = await textOf(it.save(shot));
    check('chia sẻ hỏng vẫn dọn file và nói rõ lý do', log.at(-1)!.startsWith('xoá') && text.includes('bảng chia sẻ'), text);
  }
  {
    const { it, log } = setup();
    const text = await textOf(it.save({ ...shot, preset: { id: 'p1', name: 'Ấm', lutUri: null } }));
    check('LUT chưa về thì KHÔNG xuất ra file màu gốc', text.includes('preset') && log.length === 0, text);
    check('preset tự lưu không cần LUT', (await textOf(it.save({ ...shot, preset: { id: 'b', name: 'b', basic: { exposure: 1 } } }))) === '');
    check('chưa có bản xem trước thì nói rõ', (await textOf(it.save({ ...shot, uri: '' }))).includes('xem trước'));
  }
  {
    const { it, log, confirmed, uploads } = setup();
    await it.upload(shot);
    check('tải lên: xin chỗ, đẩy file, xác nhận', log.includes('xin export 3') && confirmed[0]?.storageKey === 'da-chinh/DSC_1.jpg' && confirmed[0].tier === 'export' && confirmed[0].width === 1620, confirmed);
    check('header của nơi lưu trữ được gửi kèm', uploads[0]?.Authorization === 'x' && uploads[0]['Content-Type'] === 'image/jpeg');
  }
  {
    const { it, confirmed } = setup({ provider: 'google_drive' });
    await it.upload(shot);
    check('Drive: khoá là id file Google trả về', confirmed[0]?.storageKey === 'drive-1');
  }
  {
    const { it, log, confirmed } = setup({ status: 403 });
    const text = await textOf(it.upload(shot));
    check('nơi lưu trữ từ chối thì KHÔNG xác nhận', confirmed.length === 0 && text.includes('403') && log.at(-1)!.startsWith('xoá'), text);
  }
  {
    const { it, log } = setup({ provider: 'device' });
    check('chọn chỉ lưu trên máy thì chỉ đường sang Cài đặt', (await textOf(it.upload(shot))).includes('Cài đặt') && log.length === 0);
  }
  {
    const { it, log } = setup();
    await it.saveExported('a', 'DSC_1.NEF');
    check('file máy chủ đã xuất: tải về, chia sẻ, dọn', log.join('|') ===
      'tải https://kho/a.jpg|chia sẻ file:///x/DSC_1.jpg|xoá file:///x/DSC_1.jpg', log);
  }
  {
    const { it, log } = setup();
    await it.saveSidecars('s1', 'Minh & Lan', true);
    check('gói XMP: tải kèm token, chia sẻ, dọn', log.join('|') ===
      'tải https://api/s1/true có token|chia sẻ file:///x/Minh & Lan XMP.zip|xoá file:///x/Minh & Lan XMP.zip', log);
    const broken = setup({ downloadFails: true });
    const text = await textOf(broken.it.saveSidecars('s1', '', false));
    check('gói XMP hỏng thì báo lý do và không mở bảng chia sẻ', text.includes('XMP') && text.includes('500') && broken.log.length === 1, text);
  }
}

async function previewTests() {
  console.log('\nẢnh xem trước');
  const assets = { preview: { storageKey: 'k1', byteSize: 1 } };
  const none = new Map<string, string>();
  check('bản cục bộ được ưu tiên', previewUriFor(image('a', 1, { assets }), new Map([['c-a', 'file:///a']])) === 'file:///a');
  check('không có gì thì rỗng, KHÔNG phải storageKey', previewUriFor(image('a', 1), none) === '');
  check('RAW gốc không bao giờ được đem hiển thị', previewUriFor(image('a', 1, { assets: { original: assets.preview } }), none) === '');
  const uri = previewUriFor(image('a', 1, { assets }), none);

  let now = 0;
  let mode: 'ok' | 'headers' | 'broken' = 'ok';
  const { client, calls } = fakeClient(() =>
    mode === 'broken'
      ? fail(404, 'not_found')
      : {
          url: `http://s3/${calls.length}`,
          expiresAt: new Date(600_000).toISOString(),
          ...(mode === 'headers' ? { headers: { Authorization: 'x' } } : {}),
        },
  );
  const urls = new PreviewUrls(client, () => now);
  const [u1, u2] = await Promise.all([urls.resolve(uri), urls.resolve(uri)]);
  check('hai ô cùng ảnh chỉ xin một URL', u1 === 'http://s3/1' && u2 === u1 && calls.length === 1, [u1, u2]);
  check('gọi đúng đường dẫn tier', calls[0]!.path === '/v1/images/a/assets/preview/download-url', calls[0]!.path);
  now = 500_000;
  await urls.resolve(uri);
  check('còn hạn thì dùng lại', calls.length === 1);
  now = 599_000;
  await urls.resolve(uri);
  check('sắp hết hạn thì xin mới', calls.length === 2);

  mode = 'broken';
  const other = previewUriFor(image('b', 1, { assets }), none);
  now = 0;
  check('lỗi thì trả null, không ném', (await urls.resolve(other)) === null);
  await urls.resolve(other);
  check('lỗi không bị hỏi dồn', calls.length === 3, calls.length);
  mode = 'headers';
  const uriOf = (id: string) => `asset://${id}/preview?k=1`;
  check('URL đòi header riêng mà bản build không tải được thành file thì coi như không xem được',
    (await urls.resolve(uriOf('d'))) === null && !urls.needsRelink(uriOf('d')));

  const got: Array<{ url: string; auth?: string; name: string }> = [];
  const removed: string[] = [];
  let failWith = '';
  let hold: Promise<void> = Promise.resolve();
  const files = {
    download: async (url: string, headers: Record<string, string>, name: string) => {
      got.push({ url, auth: headers.Authorization, name });
      await hold;
      if (failWith) throw new Error(failWith);
      return `file:///${name}`;
    },
    remove: async (u: string) => void removed.push(u),
  };
  const drive = new PreviewUrls(client, () => now, files);
  const f1 = await drive.resolve(uriOf('d1'));
  check('header được chuyển cho phía native, ô ảnh nhận file', !!f1?.startsWith('file:///') && got[0]?.auth === 'x', got);
  await drive.resolve(uriOf('d1'));
  check('file còn hạn thì không tải lại', got.length === 1);
  now = 599_000;
  const f2 = await drive.resolve(uriOf('d1'));
  check('hết hạn thì tải file mới và xoá file cũ', f2 !== f1 && removed.join() === f1, removed);
  now = 0;
  for (let i = 0; i < 85; i++) await drive.resolve(uriOf(`n${i}`));
  check('chỉ giữ 80 file, bỏ cái cũ nhất trước', got.length - removed.length === 80 && removed.includes(f2!), removed.length);
  check('file đã xoá thì không đưa ra nữa', drive.peek(uriOf('d1')) === undefined && !!drive.peek(uriOf('n84')));

  let open = () => {};
  hold = new Promise(r => (open = r));
  const late = drive.resolve(uriOf('tre'));
  await settle();
  drive.dispose();
  open();
  check('đổi tài khoản: xoá hết, kể cả lượt đang tải dở', (await late) === null && removed.length === got.length, [removed.length, got.length]);

  failWith = 'HTTP 401';
  check('Google từ chối token thì báo cần liên kết lại', (await drive.resolve(uriOf('e1'))) === null && drive.needsRelink(uriOf('e1')));
  failWith = 'HTTP 404';
  check('file mất thật thì KHÔNG bảo liên kết lại', (await drive.resolve(uriOf('e2'))) === null && !drive.needsRelink(uriOf('e2')));
  const gone = new PreviewUrls(fakeClient(() => fail(409, 'not_linked')).client, () => now, files);
  check('máy chủ báo mất liên kết cũng vậy', (await gone.resolve(uriOf('g'))) === null && gone.needsRelink(uriOf('g')));

  let most = 0;
  let inflight = 0;
  const slow = fakeClient(async () => {
    most = Math.max(most, ++inflight);
    await settle();
    inflight--;
    return { url: 'u', expiresAt: new Date(Date.now() + 1e6).toISOString() };
  });
  const many = new PreviewUrls(slow.client);
  await Promise.all(Array.from({ length: 30 }, (_, i) => many.resolve(`asset://i${i}/preview?k=`)));
  check('không quá 6 lượt xin song song, và không lượt nào kẹt', most === 6 && slow.calls.length === 30, most);
}

const NEUTRAL_LOOK: PhotoLook = { ...DEFAULT_LOOK };

async function lookTests() {
  console.log('\nMàu của từng ảnh');
  const e = (over: Partial<EditRecord>): EditRecord => ({
    imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', ...over,
  });
  // Cùng các ca với TestEffective trong backend/internal/look: hai bên phải cùng một luật.
  const arrived: LookRecord = { presetId: 'phim', overrides: { amount: 0.6, exposure: 0.5 } };
  const of = (over: Partial<EditRecord> | null, look: LookRecord | undefined = arrived) => {
    const { presetId, amount, exposure } = effectiveLook(over ? e(over) : undefined, look);
    return [presetId, amount, exposure].join();
  };
  check('chưa đụng tới: mang màu của buổi chụp', of(null) === 'phim,0.6,0.5', of(null));
  check('chỉ có sao và cờ: vẫn mang màu đó', of({ rating: 5, flagged: true, overrides: {} }) === 'phim,0.6,0.5');
  check('chủ ý để màu gốc khác với chưa đụng tới', of(photoLookPatch({ ...NEUTRAL, presetId: '' })) === ',1,0');
  check('thanh chỉnh về 0 cũng là chủ ý', of({ overrides: { exposure: 0 } }) === ',1,0');
  check('có preset riêng thì không lẫn màu của buổi', of({ presetId: 'am' }) === 'am,1,0');
  check('giá trị sai kiểu coi như không có', !hasColor(e({ overrides: { exposure: null, tint: 'x' } })));
  check('khoá lạ không phải là màu', !hasColor(e({ overrides: { la: 1 } })));
  check('buổi không đặt màu: ảnh gốc', sameLook(effectiveLook(undefined, null), DEFAULT_LOOK));
  const copy = copyLook({ presetId: 'phim', overrides: { ...effectiveLook(undefined, arrived) } });
  check('chép look gồm cả màu của buổi đang hiện', copy.presetId === 'phim' && copy.adjustments.amount === 0.6);

  const s = new FakeSession();
  s.addImage('a');
  s.addImage('b');
  s.put('a', full({ overrides: { khoa_moi: 7 } }));
  const { client } = fakeClient(s.handle);
  const sync = new SessionSync(client, 's');
  await sync.sync();
  await sync.putEdit('a', photoLookPatch({ ...NEUTRAL_LOOK, exposure: 0.5 }));
  const o = s.edits.get('a')!.overrides!;
  check('lưu chỉnh màu giữ khoá lạ', o.khoa_moi === 7 && o.exposure === 0.5 && o.amount === 0.85, o);
  check('presetId không lọt vào overrides', !('presetId' in o));

  void sync.putEdit('a', { rating: 5 });
  await settleEdits(sync);
  check('trước khi xuất: thay đổi đang chờ đã tới nơi', s.edits.get('a')!.rating === 5);
  const deaf = fakeClient(c => (c.method === 'PUT' ? fail(500, 'internal') : s.handle(c)));
  const sync2 = new SessionSync(deaf.client, 's');
  await sync2.sync();
  void sync2.putEdit('a', { rating: 1 });
  check('không ghi được thì DỪNG xuất', (await codeOf(settleEdits(sync2))) === 'internal');

  console.log('\nChỉnh màu: hoàn tác và lưu');
  const saves: PhotoLook[] = [];
  const ed = new LookEditor(NEUTRAL_LOOK, l => saves.push(l));
  for (let i = 1; i <= 30; i++) ed.change({ exposure: i / 30 }, 'exposure');
  check('đang kéo thì chưa lưu gì', saves.length === 0);
  ed.commit();
  check('thả tay lưu đúng một lần, giá trị cuối', saves.length === 1 && saves[0]!.exposure === 1, saves);
  ed.apply({ presetId: 'phim' });
  ed.undo();
  check('hoàn tác chọn preset cũng được lưu', saves.length === 3 && saves[2]!.presetId === '' && saves[2]!.exposure === 1);
  ed.undo();
  check('hoàn tác tiếp về trước khi kéo', saves[3]!.exposure === 0);
  ed.redo();
  check('làm lại cũng lưu', saves[4]!.exposure === 1);
  ed.change({ contrast: 0.4 }, 'contrast');
  ed.change({ contrast: 0 }, 'contrast');
  ed.commit();
  check('kéo đi kéo về không gửi gì', saves.length === 5);

  ed.receive({ ...ed.getSnapshot().present });
  check('bản ghi của chính mình về lại không làm mất lịch sử', ed.getSnapshot().past.length === 1);
  ed.receive(NEUTRAL_LOOK);
  check('lưu hỏng: ảnh về màu cũ', ed.getSnapshot().present.exposure === 0);
  check('… và nút hoàn tác không trỏ về đúng thứ đang hiện', ed.getSnapshot().past.length === 0);
  ed.change({ tint: 0.5 }, 'tint');
  ed.receive({ ...NEUTRAL_LOOK, tint: -1 });
  check('máy khác ghi giữa lúc kéo không giật thanh trượt', ed.getSnapshot().present.tint === 0.5);

  check('CSS xấp xỉ: trung tính là không có filter', cssAdjustFilter(NEUTRAL) === '' && cssAdjustFilter(null) === '');
  check('CSS xấp xỉ: tăng sáng ra brightness > 1',
    Number(/brightness\(([\d.]+)\)/.exec(cssAdjustFilter({ ...NEUTRAL, exposure: 1 }))?.[1]) > 1);
}

async function newShotsTests() {
  console.log('\nMàu cho ảnh chụp tiếp');
  const film = { id: '0198a000-0000-7000-8000-000000000001', name: 'Phim' };
  const presets = [{ id: '', name: 'Gốc' }, film, { id: 'warm', name: 'Ấm' }, { id: 'x', name: 'Cưới ấm', basic: { exposure: 0.5 } }];
  const reason = (look: PhotoLook) => {
    try {
      toSessionLook(look, presets);
      return '';
    } catch (err) {
      return errorText(err);
    }
  };
  const mine = { ...DEFAULT_LOOK, presetId: film.id, exposure: 0.5 };
  const sent = toSessionLook(mine, presets);
  check('gửi preset và đủ mọi thanh chỉnh', sent?.presetId === film.id && sent.overrides?.amount === 0.85 && sent.overrides.tint === 0, sent);
  check('presetId không lọt vào overrides', !('presetId' in sent!.overrides!));
  check('màu gốc là tắt', toSessionLook(DEFAULT_LOOK, presets) === null);
  check('preset dựng sẵn: nói rõ, không gửi như không có gì', reason({ ...mine, presetId: 'warm' }).includes('“Ấm” là preset dựng sẵn'));
  check('preset không còn: nói rõ', reason({ ...mine, presetId: film.id.replace(/1$/, '2') }).includes('Không tìm thấy preset'));
  check('mô tả màu bằng tên người dùng biết',
    describeLook(mine, presets) === 'Phim 85% · Cưới ấm' && describeLook({ ...DEFAULT_LOOK, tint: 0.1 }, presets) === 'đã chỉnh màu',
    describeLook(mine, presets));

  // Máy chủ giả: gắn màu đang đặt vào ảnh lúc nhận, như server thật.
  const s = new FakeSession();
  let look: LookRecord | null = null;
  let hold: ReturnType<typeof gate> | null = null;
  let broken = false;
  const { client, calls } = fakeClient(async c => {
    if (!c.path.endsWith('/look')) {
      const page = { ...s.handle(c) as object, sessionLook: look };
      if (hold && c.method === 'GET') await hold.wait;
      return page;
    }
    if (broken) return fail(500, 'internal');
    look = c.method === 'PUT' ? (c.body as LookRecord) : null;
    return c.method === 'PUT' ? { ID: 's', Look: look } : new Reply(204);
  });
  const shoot = (id: string) => s.images.push(image(id, ++s.rev, look ? { look } : {}));
  const phone = new SessionSync(client, 's');
  const ipad = new SessionSync(client, 's');
  shoot('truoc');
  await phone.sync();
  await phone.setSessionLook(sent);
  shoot('sau');
  await Promise.all([phone.sync(), ipad.sync()]);
  const seen = (d: SessionSync, id: string) => {
    const st = d.getSnapshot();
    return toShotView(st.images.find(i => i.id === id)!, st.edits.get(id), '');
  };
  check('máy khác thấy cả màu đang đặt lẫn màu của ảnh mới',
    ipad.getSnapshot().sessionLook?.presetId === film.id && seen(ipad, 'sau').presetId === film.id && seen(ipad, 'sau').adjustments?.exposure === 0.5);
  check('ảnh chụp trước đó giữ màu gốc', seen(ipad, 'truoc').presetId === '');
  await ipad.putEdit('sau', { rating: 5 });
  check('chấm sao xong màu còn nguyên', seen(ipad, 'sau').presetId === film.id && seen(ipad, 'sau').rating === 5);
  await ipad.putEdit('sau', photoLookPatch({ ...NEUTRAL, presetId: '' }));
  check('chọn Gốc cho riêng tấm này thì ra màu gốc', seen(ipad, 'sau').presetId === '' && seen(ipad, 'sau').adjustments?.exposure === 0);

  // Lượt kéo khởi hành trước khi tắt, về sau khi tắt, mang theo màu cũ.
  hold = gate();
  const stale = phone.sync();
  await settle();
  await phone.setSessionLook(null);
  hold.open();
  await stale;
  hold = null;
  check('câu trả lời cũ không bật lại màu vừa tắt', phone.getSnapshot().sessionLook === null);
  shoot('cuoi');
  await phone.sync();
  check('tắt rồi thì ảnh mới về màu gốc, ảnh cũ giữ nguyên',
    seen(phone, 'cuoi').presetId === '' && s.images.find(i => i.id === 'sau')?.look?.presetId === film.id);

  await phone.setSessionLook(sent);
  broken = true;
  check('máy chủ không nhận thì báo lỗi, và vẫn hiện màu máy chủ đang giữ',
    (await codeOf(phone.setSessionLook(null))) === 'internal' && phone.getSnapshot().sessionLook?.presetId === film.id);
  broken = false;
  calls.length = 0;
  await Promise.all([phone.setSessionLook(sent), phone.setSessionLook(null)]);
  check('đặt rồi tắt ngay: gửi lần lượt, lệnh cuối thắng',
    calls.map(c => c.method).join() === 'PUT,DELETE' && look === null && phone.getSnapshot().sessionLook === null);
  check('bản ghi từ máy chủ đọc lại đúng màu đã gửi', sameLook(fromRecord(sent!), mine));
}

async function batchTests() {
  console.log('\nSửa hàng loạt');
  const s = new FakeSession();
  for (const id of ['a', 'b', 'c']) s.addImage(id);
  s.put('a', full({ rating: 2, flagged: true }));
  let broken = 'b';
  const { client } = fakeClient(c =>
    c.method === 'PUT' && c.path.includes(`/${broken}/`) ? fail(500, 'internal') : s.handle(c),
  );
  const sync = new SessionSync(client, 's');
  await sync.sync();
  const batch = new BatchEditor((id, p) => sync.putEdit(id, p));
  const plan = planCull(['a', 'b', 'c'], sync.getSnapshot().edits, { type: 'reject', value: true });
  const running = batch.apply(plan, 'Đã loại');
  check('đang chạy một lô thì không nhận lô khác', (await batch.apply(plan, 'x')) === false);
  await running;
  const st = batch.getSnapshot();
  check('nói rõ mấy ảnh được, mấy ảnh hỏng',
    st.failed.length === 1 && !!st.message?.includes('2 ảnh') && !!st.message.includes('1 ảnh chưa lưu'), st.message);
  check('hoàn tác chỉ gồm ảnh đã lưu', st.undo.map(p => p.imageId).sort().join() === 'a,c');
  broken = '-';
  await batch.retry();
  check('thử lại đúng ảnh hỏng', s.edits.get('b')?.rejected === true && batch.getSnapshot().failed.length === 0);
  await batch.undo();
  const a = s.edits.get('a')!;
  check('hoàn tác cả lô, kể cả phần thử lại',
    ['a', 'b', 'c'].every(id => !s.edits.get(id)!.rejected) && a.flagged && a.rating === 2, a);
  check('hoàn tác xong thì hết nút hoàn tác', batch.getSnapshot().undo.length === 0);
}

async function toolTests() {
  console.log('\nXuất ảnh, gợi ý, tính năng chưa bật');
  const now = { sleep: async () => {} };
  const job = (id: string, status: Job['status'], imageId = id): Job => ({ id, kind: 'export', status, imageId });

  {
    const t = new ExportTracker({
      exportImage: async id => {
        if (id === 'raw') throw new ApiError('conflict', 'chưa có JPEG', 409);
        if (id === 'loi') throw new ApiError('internal', '', 500);
        return { jobId: `j-${id}`, status: 'queued' };
      },
      exportSession: async () => ({ jobIds: [], count: 0, skipped: 3 }),
      getJob: async id => {
        if (id.startsWith('khong-xep')) throw new Error('không được hỏi việc này');
        return job(id, 'done', id.slice(2));
      },
    }, now);
    await t.startImages(['x', 'raw', 'loi'], {});
    await settle();
    const st = t.getSnapshot();
    check('ảnh chưa có JPEG tính là bỏ qua, không phải lỗi', st.skipped === 1);
    check('ảnh không xếp được vẫn hiện trong danh sách',
      st.jobs?.map(j => `${j.imageId}:${j.status}`).sort().join() === 'loi:failed,x:done', st.jobs);
    check('theo dõi tới khi xong', st.outcome === 'finished');
    check('mọi ảnh đều hỏng thì ném lỗi', (await codeOf(t.startImages(['loi'], {}))) === 'internal');
    await t.startSession('s', {});
    await settle();
    check('xuất cả buổi mà không có ảnh nào: vẫn báo số bỏ qua', t.getSnapshot().skipped === 3 && t.getSnapshot().jobs?.length === 0);
  }
  {
    let finish = false;
    let wake = () => {};
    const t = new ExportTracker({
      exportImage: async id => ({ jobId: id, status: 'queued' }),
      exportSession: async () => ({ jobIds: [], count: 0, skipped: 0 }),
      getJob: async id => job(id, finish ? 'done' : 'running'),
    }, { sleep: () => new Promise(r => { wake = r; }) });
    await t.startImages(['x'], {});
    await settle();
    t.stop();
    wake();
    await settle();
    check('dừng theo dõi được báo là đã dừng', t.getSnapshot().outcome === 'cancelled');
    finish = true;
    t.resume();
    await settle();
    check('theo dõi lại thì thấy kết quả', t.getSnapshot().outcome === 'finished' && t.getSnapshot().jobs?.[0]?.status === 'done');
  }

  check('số ảnh sẽ xuất không tính ảnh đã loại',
    !matchesExport({ rejected: true, rating: 5, flagged: true }, {}) &&
      matchesExport({ rejected: false, rating: 3, flagged: true }, { minRating: 3, flaggedOnly: true }) &&
      !matchesExport({ rejected: false, rating: 2, flagged: true }, { minRating: 3 }));

  {
    const report = (done: number, pending: number): CullingReport => ({
      status: { done, pending, failed: 0, skipped: 1 }, images: [], groups: [],
    });
    const answers = [report(0, 0), report(1, 2), report(3, 0)];
    let asked = 0;
    const w = new CullingWatcher(
      { analyzeSession: async () => ({ queued: 3 }), getCulling: async () => answers[Math.min(asked++, 2)]! },
      's',
      async () => {},
    );
    await w.watch();
    check('chưa phân tích thì không hiện "không có gợi ý nào"', w.getSnapshot().report === null);
    await w.analyze();
    const st = w.getSnapshot();
    check('hỏi lại tới khi máy chủ đo xong', st.report?.status.done === 3 && asked === 3 && !st.analyzing, asked);
  }
  {
    const off = new ApiError('not_configured', '', 501);
    const no = new ApiError('not_found', '', 404);
    const lost = new ApiError('network', '');
    const found = await probeFeatures({
      getJob: async () => { throw off; },
      getCulling: async () => { throw no; },
      listShares: async () => { throw lost; },
    });
    check('chỉ 501 mới là chưa bật; 404 và mất mạng thì không', JSON.stringify(found) === '{"export":true}', found);
  }
  {
    const { client, calls } = fakeClient(() => ({ jobIds: null, count: 0 }));
    const api = createFeaturesApi((m, p, b) => client.request(m, p, b));
    await api.exportSession('s 1', { longEdge: 2048 });
    check('API tính năng dùng chung token của ApiClient',
      calls[0]!.auth === 'Bearer tok' && calls[0]!.path === '/v1/sessions/s%201/export', calls[0]);
  }
}

async function restTests() {
  console.log('\nĐiều hướng, đăng nhập, lưu trữ');
  const ctx = { sessionId: 's', title: 'T' };
  const photo: Route = { name: 'photo', imageId: 'a', ...ctx };
  for (const name of ['photo', 'client', 'presets'] as const) {
    check(`màn hình ${name} vẫn giữ buổi chụp`, sessionIdOf({ ...photo, name }) === 's');
  }
  check('từ ảnh quay về LƯỚI, không về danh sách', JSON.stringify(backFrom(photo)) === JSON.stringify({ name: 'tether', ...ctx }));
  const fromClient = backFrom({ ...photo, name: 'client' });
  check('từ chế độ khách quay về đúng ảnh', fromClient.name === 'photo' && fromClient.imageId === 'a');

  for (const name of ['suggest', 'share'] as const) {
    check(`bảng ${name} giữ buổi chụp và quay về lưới`,
      sessionIdOf({ name, ...ctx }) === 's' && backFrom({ name, ...ctx }).name === 'tether');
  }
  const fromPhoto = backFrom({ name: 'export', ids: ['a'], imageId: 'a', ...ctx });
  check('xuất một ảnh xong quay về đúng ảnh', fromPhoto.name === 'photo' && fromPhoto.imageId === 'a');
  check('xuất cả buổi xong quay về lưới', backFrom({ name: 'export', ids: null, ...ctx }).name === 'tether');

  const adapter = { isAvailable: () => true, signIn: async () => null };
  const server = { password: true, apple: true, google: false };
  check('không có SDK native thì ẩn nút', !providerState('apple', server, false, null).visible);
  check('bản dựng thiếu cấu hình thì ẩn nút', !providerState('apple', server, false, { ...adapter, isAvailable: () => false }).visible);
  const offline = providerState('apple', null, false, adapter);
  check('chưa hỏi được máy chủ thì giữ nút mờ kèm lý do', offline.visible && !offline.enabled && !!offline.reason);
  check('máy chủ chưa bật thì ẩn nút', !providerState('google', server, false, adapter).visible);
  check('máy chủ chưa bật thì khoá nút, có lý do', !providerState('google', server, false, adapter).enabled && !!providerState('google', server, false, adapter).reason);
  check('đủ cả hai thì mở nút', providerState('apple', server, false, adapter).enabled && providerState('apple', server, false, adapter).visible);

  check('form: email sai, mật khẩu ngắn', !!credentialProblem('abc', 'x', false) && !!credentialProblem('a@b.c', 'ngan', true));
  check('form: đăng nhập không áp luật 12 ký tự', credentialProblem('a@b.c', 'ngan', false) === null);
  const err = (code: string) => Object.assign(new Error('RAW'), { name: 'ApiError', code });
  check('link_required có hướng dẫn riêng', errorText(err('link_required'), 'oidc').includes('liên kết'));
  check('401 lúc đăng nhập khác 401 giữa chừng', errorText(err('unauthorized'), 'signin') !== errorText(err('unauthorized')));
  check('thông báo của server không lọt ra ngoài', !errorText(err('internal')).includes('RAW'));
  check('bị giới hạn lượt thử có câu riêng', errorText(err('rate_limited')).includes('quá nhiều lần'));
  check('máy chủ bận có câu riêng', errorText(err('busy')).includes('bận'));

  const cb = parseDriveCallback(' https://a.b/cb?state=s%2B1&code=4%2FabC&scope=x#frag ');
  check('đọc được code và state', cb?.kind === 'ok' && cb.code === '4/abC' && cb.state === 's+1', cb);
  check('deep link scheme riêng cũng đọc được', parseDriveCallback('camera://drive?code=c&state=s')?.kind === 'ok');
  check('người dùng từ chối', parseDriveCallback('x://y?error=access_denied&state=s')?.kind === 'denied');
  check('URL khác bị bỏ qua', parseDriveCallback('x://y?code=c') === null && parseDriveCallback('http://127.0.0.1:5199/') === null);

  console.log('\nHiển thị');
  const bare = toShotView(image('a', 1), undefined, '');
  const tuned = toShotView(image('a', 1), { imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', overrides: { exposure: 9 } }, '');
  check('lưới nhận chỉnh màu đã lưu, đã kẹp khoảng', tuned.adjustments?.exposure === 3 && tuned.capturedAt === '2026-08-26T09:00:00Z');
  check('EXIF thiếu hết thì dòng thông số rỗng', exifLine(bare) === '', exifLine(bare));
  const some = toShotView(image('a', 1, { exif: { iso: 400, shutter: '1/250', focal: null } }), undefined, '');
  check('EXIF thiếu một phần chỉ hiện phần có', exifLine(some) === '1/250 · ISO 400', exifLine(some));
}

/** Quên mật khẩu, xác minh email, đổi mật khẩu. */
async function recoveryTests() {
  console.log('\nQuên mật khẩu và xác minh email');
  check('mã email nhận khoảng trắng và gạch nối', emailCodeProblem(' 1234-5678 ') === null && normalizeEmailCode(' 1234 5678') === '12345678');
  check('mã email sai dạng bị chặn', !!emailCodeProblem('123456') && !!emailCodeProblem('123456789') && !!emailCodeProblem('1234567a'));
  check('email sai dạng bị chặn', !!emailProblem('abc') && !!emailProblem('a b@c') && emailProblem(' a@b.com ') === null);
  check('mật khẩu mới: đủ 12 ký tự, không quá 72 byte',
    !!newPasswordProblem('ngắn quá') && newPasswordProblem('mật khẩu đủ dài') === null &&
    newPasswordProblem('a'.repeat(72)) === null && !!newPasswordProblem('a'.repeat(73)) && !!newPasswordProblem('ậ'.repeat(25)));
  check('đếm ngược gửi lại', resendWait(null, 5) === 0 && resendWait(1000, 1000) === RESEND_WAIT_MS / 1000 && resendWait(1000, 1000 + RESEND_WAIT_MS - 1) === 1 && resendWait(1000, 1000 + RESEND_WAIT_MS) === 0);

  const me = { id: 'u', email: 'a@b.com', emailVerified: false, hasPassword: true };
  const view = (over: object, mail = true) => JSON.stringify(credentialsView({ ...me, ...over }, mail));
  check('chưa xác minh thì nhắc và cho đổi mật khẩu', view({}) === '{"verify":true,"change":true}');
  check('máy chủ không gửi được email thì ẩn xác minh, vẫn đổi được mật khẩu', view({}, false) === '{"verify":false,"change":true}');
  check('tài khoản Apple ẩn email, không mật khẩu: không hiện gì', view({ email: undefined, hasPassword: false }) === '{"verify":false,"change":false}');

  const err = (code: string) => Object.assign(new Error('RAW'), { name: 'ApiError', code });
  check('401 của mã email và của đổi mật khẩu có câu riêng', errorText(err('unauthorized'), 'code').includes('Mã') && errorText(err('unauthorized'), 'password').includes('Mật khẩu hiện tại'));

  const c = fakeClient(call => {
    if (call.path === '/v1/auth/password/forgot' || call.path === '/v1/auth/email/verify/send') return new Reply(202, {});
    if (call.path === '/v1/auth/email/verify') return { id: 'u', email: 'a@b.com', emailVerified: true };
    return new Reply(204);
  });
  await c.client.forgotPassword('a@b.com');
  await c.client.resetPassword('a@b.com', '12345678', 'mat-khau-moi-du-dai');
  await c.client.changePassword('cu', 'moi');
  await c.client.sendVerifyEmail();
  const user = await c.client.verifyEmail('12345678');
  check('đường dẫn và thân request đúng', JSON.stringify(c.calls.map(x => [x.path, x.body])) === JSON.stringify([
    ['/v1/auth/password/forgot', { email: 'a@b.com' }],
    ['/v1/auth/password/reset', { email: 'a@b.com', code: '12345678', newPassword: 'mat-khau-moi-du-dai' }],
    ['/v1/auth/password/change', { currentPassword: 'cu', newPassword: 'moi' }],
    ['/v1/auth/email/verify/send', undefined],
    ['/v1/auth/email/verify', { code: '12345678' }],
  ]), c.calls);
  check('đặt lại và đổi mật khẩu không đụng token đang có', user.emailVerified && c.client.tokens.get() === 'tok');

  const bad = fakeClient(() => fail(401, 'unauthorized'));
  for (const p of [bad.client.resetPassword('a', 'b', 'c'), bad.client.changePassword('a', 'b'), bad.client.verifyEmail('1')]) await codeOf(p);
  check('sai mã hay sai mật khẩu không đá về đăng nhập', bad.kicked() === 0 && bad.client.tokens.get() === 'tok');
}

/**
 * Xác thực hai lớp (TOTP): định dạng đầu vào và các lời gọi client.
 *
 * Chạy bằng fakeClient nên khẳng định đúng HÌNH DẠNG JSON mà server thật mong
 * đợi (tên trường, đường dẫn, khi nào lưu token) — phần khớp với server thật
 * nằm ở itest.ts.
 */
async function nativeSignInTests() {
  console.log('\nĐăng nhập Apple/Google qua module native');

  // Giả ios/SignIn: Apple chỉ trả tên lần đầu, native giữ tên tới khi được báo đã gửi.
  const fakeNative = () => {
    let first = true;
    let kept: string | undefined;
    const delivered: string[] = [];
    const next: { fail?: string; cancel?: boolean } = {};
    const native: SignInModule = {
      apple: true,
      google: true,
      async signIn(provider) {
        if (next.fail) throw Object.assign(new Error('RAW'), { code: next.fail });
        if (next.cancel) return null;
        if (provider === 'google') return { idToken: 'g.g.g', nonce: 'n-g' };
        if (first) kept = 'Trần Văn A';
        first = false;
        return { idToken: 'a.a.a', nonce: 'n-a', user: 'apple-1', ...(kept ? { name: kept } : {}) };
      },
      nameDelivered(user) {
        delivered.push(user);
        kept = undefined;
      },
    };
    return { native, delivered, next };
  };
  const ok = { token: 'tok-1', user: { id: 'u1', emailVerified: true } };
  const textOf = async (p: Promise<unknown>) => {
    try {
      await p;
      return '';
    } catch (e) {
      return errorText(e, 'oidc');
    }
  };

  check('không có module native thì không có adapter', createOidcAdapter(undefined) === null);
  const noGoogle = createOidcAdapter({ ...fakeNative().native, google: false })!;
  check('thiếu client ID chỉ tắt Google', noGoogle.isAvailable('apple') && !noGoogle.isAvailable('google'));

  // Mất mạng đúng lúc gửi tên: lần sau Apple không trả tên nữa nhưng server vẫn phải nhận được.
  {
    const { native, delivered } = fakeNative();
    const oidc = createOidcAdapter(native)!;
    let online = false;
    const { client, calls } = fakeClient(() => (online ? ok : fail(500, 'internal')), { token: null });
    const go = () => submitOidc(oidc, 'apple', req => client.signInWithOIDC(req));
    check('server hỏng thì báo lỗi', (await textOf(go())) !== '');
    check('server hỏng thì chưa bỏ tên', delivered.length === 0);
    online = true;
    const res = await go();
    const body = calls.at(-1)!.body as Record<string, unknown>;
    check('lần thử lại vẫn gửi tên', res?.token === 'tok-1' && body.name === 'Trần Văn A');
    check('gửi nonce gốc và đúng nhà cung cấp', body.nonce === 'n-a' && body.provider === 'apple' && body.idToken === 'a.a.a');
    check('không gửi định danh Apple lên server', !('user' in body));
    check('server nhận xong mới bỏ tên', delivered.join() === 'apple-1');
    await go();
    check('đã gửi rồi thì thôi gửi tên', !('name' in (calls.at(-1)!.body as object)));
  }

  {
    const { native, delivered, next } = fakeNative();
    const oidc = createOidcAdapter(native)!;
    const { client, calls } = fakeClient(() => ok, { token: null });
    const go = (p: 'apple' | 'google') => submitOidc(oidc, p, req => client.signInWithOIDC(req));
    next.cancel = true;
    check('tự đóng hộp thoại: không lỗi, không gọi server', (await go('google')) === null && calls.length === 0);
    next.cancel = false;
    await go('google');
    check('Google không báo tên đã gửi', calls.length === 1 && delivered.length === 0);

    next.fail = 'network';
    check('mất mạng tới nhà cung cấp có câu riêng', (await textOf(go('google'))).includes('Không kết nối được Google'));
    next.fail = 'state_mismatch';
    check('sai state có câu riêng', (await textOf(go('google'))).includes('không khớp'));
    next.fail = 'busy';
    check('đang mở hộp thoại khác có câu riêng', (await textOf(go('google'))).includes('hộp thoại'));
    next.fail = 'rejected';
    const texts = [await textOf(go('apple')), await textOf(go('google'))];
    check('lỗi khác không lộ chữ của native', texts.every(t => t !== '' && !t.includes('RAW')) && texts[0] !== texts[1]);
    check('hỏng ở native thì không gọi server', calls.length === 1);
  }

  {
    const { client } = fakeClient(() => fail(401, 'unauthorized', 'token không hợp lệ'), { token: null });
    const text = await textOf(submitOidc(createOidcAdapter(fakeNative().native), 'google', r => client.signInWithOIDC(r)));
    check('server báo nonce sai: bảo thử lại, không nói về mật khẩu', text === 'Không xác minh được tài khoản. Hãy thử lại.');
  }
}

async function totpTests() {
  console.log('\nXác thực hai lớp (TOTP)');
  check('mã TOTP 6 chữ số hợp lệ, kể cả có khoảng trắng', totpCodeProblem('123456') === null && totpCodeProblem('123 456') === null && normalizeTotpCode('12 34 56') === '123456');
  check('mã TOTP thiếu/thừa/chữ bị chặn', !!totpCodeProblem('12345') && !!totpCodeProblem('1234567') && !!totpCodeProblem('12a456'));
  check('tự gửi khi đủ 6 số và không bận', shouldAutoSubmitTotp('123456', false) && !shouldAutoSubmitTotp('123456', true) && !shouldAutoSubmitTotp('12345', false));
  check('mã dự phòng nhận chữ thường, khoảng trắng, không gạch', backupCodeProblem('abcd efgh ijkl mnop') === null && normalizeBackupCode('abcd-efgh-ijkl-mnop') === 'ABCDEFGHIJKLMNOP');
  check('mã dự phòng sai độ dài/ký tự bị chặn', !!backupCodeProblem('ABCD') && !!backupCodeProblem('ABCD-EFGH-IJKL-MN0P'));
  check('định dạng mã dự phòng 4-4-4-4', formatBackupCode('abcdefghijklmnop') === 'ABCD-EFGH-IJKL-MNOP');
  check('chép tất cả mã mỗi dòng một mã', formatBackupCodes(['abcdefghijklmnop', 'QRSTUVWXYZ234567']) === 'ABCD-EFGH-IJKL-MNOP\nQRST-UVWX-YZ23-4567');
  check('mfaFactorBody chọn đúng trường', JSON.stringify(mfaFactorBody('totp', ' 123 456 ')) === '{"code":"123456"}' && JSON.stringify(mfaFactorBody('backup_code', 'abcd-efgh-ijkl-mnop')) === '{"backupCode":"ABCDEFGHIJKLMNOP"}');
  check('mfaFactorProblem theo từng yếu tố', mfaFactorProblem('totp', '123456') === null && mfaFactorProblem('totp', 'abc') !== null && mfaFactorProblem('backup_code', 'ABCD-EFGH-IJKL-MNOP') === null);

  const err = (code: string) => Object.assign(new Error('RAW'), { name: 'ApiError', code });
  check('401 bước mã có câu riêng', errorText(err('unauthorized'), 'mfa').includes('Mã xác thực'));
  check('401 quản lý TOTP có câu riêng', errorText(err('unauthorized'), 'totp').includes('Mật khẩu'));
  check('409 quản lý TOTP có câu riêng', errorText(err('conflict'), 'totp') !== errorText(err('conflict'), 'general'));

  // signIn trả thách thức MFA: KHÔNG lưu token, KHÔNG đá người dùng ra ngoài.
  const challenge = { mfaRequired: true, ticket: 'phieu-1', methods: ['totp', 'backup_code'] };
  const a = fakeClient(() => challenge, { token: null });
  const out = await a.client.signIn('a@example.com', 'mat-khau-du-dai-12');
  check('signin trả MFA challenge', isMfaChallenge(out) && out.ticket === 'phieu-1' && out.methods.includes('backup_code'));
  check('signin MFA không lưu token', a.client.tokens.get() === null);
  check('signin gửi credentialCheck nên 401 không đá', a.kicked() === 0 && a.calls[0]!.path === '/v1/auth/signin');

  // 401 ở bước mã không kích hoạt onUnauthorized (mã sai không phải phiên hết hạn).
  const b = fakeClient(() => fail(401, 'unauthorized', 'sai'), { token: null });
  await codeOf(b.client.signInWithTOTP('phieu-1', { code: '000000' }));
  check('sai mã không đá về đăng nhập', b.kicked() === 0);

  // Đăng nhập thành công bằng mã TOTP: đúng thân request, lưu token.
  let c = fakeClient(call => (call.path === '/v1/auth/signin/totp' ? { token: 'tok-mfa', user: { id: 'u1', emailVerified: false } } : fail(500, 'internal')), { token: null });
  const res = await c.client.signInWithTOTP('phieu-1', { code: '123456' });
  check('signin/totp gửi ticket + code', JSON.stringify(c.calls[0]!.body) === '{"ticket":"phieu-1","code":"123456"}' && c.calls[0]!.method === 'POST');
  check('signin/totp lưu token', res.token === 'tok-mfa' && c.client.tokens.get() === 'tok-mfa');

  c = fakeClient(() => ({ token: 'tok-bk', user: { id: 'u1', emailVerified: false } }), { token: null });
  await c.client.signInWithTOTP('phieu-2', { backupCode: 'ABCDEFGHIJKLMNOP' });
  check('signin/totp gửi backupCode', JSON.stringify(c.calls[0]!.body) === '{"ticket":"phieu-2","backupCode":"ABCDEFGHIJKLMNOP"}');

  // Quản lý TOTP.
  const d = fakeClient(call => {
    if (call.path === '/v1/auth/totp' && call.method === 'GET') return { enabled: true, backupCodesRemaining: 7 };
    if (call.path === '/v1/auth/totp/setup') return { secret: 'GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ', otpauthUri: 'otpauth://totp/hfoto:a?secret=x' };
    if (call.path === '/v1/auth/totp/confirm') return { backupCodes: ['A', 'B'] };
    if (call.path === '/v1/auth/totp/regenerate' || call.path === '/v1/auth/totp/backup-codes') return { backupCodes: ['C'] };
    if (call.path === '/v1/auth/totp/disable') return new Reply(204);
    return fail(500, 'internal');
  });
  const st = await d.client.totpStatus();
  check('totpStatus đọc đúng GET /v1/auth/totp', st.enabled && st.backupCodesRemaining === 7 && d.calls[0]!.method === 'GET' && d.calls[0]!.auth === 'Bearer tok');
  const setup = await d.client.totpSetup('mat-khau');
  check('totpSetup gửi mật khẩu hiện tại', setup.secret.length > 0 && JSON.stringify(d.calls[1]!.body) === '{"password":"mat-khau"}');
  await d.client.totpSetup();
  check('totpSetup không mật khẩu gửi thân rỗng', JSON.stringify(d.calls[2]!.body) === '{}');
  const conf = await d.client.totpConfirm('123456');
  check('totpConfirm trả danh sách mã dự phòng', conf.backupCodes.length === 2 && JSON.stringify(d.calls[3]!.body) === '{"code":"123456"}');
  await d.client.totpDisable({ code: '654321' });
  check('totpDisable gửi đúng yếu tố và nhận 204', d.calls[4]!.path === '/v1/auth/totp/disable' && JSON.stringify(d.calls[4]!.body) === '{"code":"654321"}');
  const regen = await d.client.totpRegenerateBackupCodes('111111');
  check('tạo lại mã dự phòng', regen.backupCodes[0] === 'C' && d.calls[5]!.path === '/v1/auth/totp/backup-codes');
  check('lỗi quản lý TOTP không đá về đăng nhập', d.kicked() === 0);

  // 401 khi đọc trạng thái là phiên hết hạn thật → phải đá về đăng nhập.
  const e = fakeClient(() => fail(401, 'unauthorized', 'hết phiên'));
  await codeOf(e.client.totpStatus());
  check('totpStatus 401 đá về đăng nhập', e.kicked() === 1);
}

async function historyTests() {
  console.log('\nLịch sử chỉnh sửa');

  {
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ rating: 4, presetId: 'p1', overrides: { exposure: 0.5 } }));
    const entries: EditHistoryEntry[] = [
      {
        id: 'h2', imageId: 'a', revision: s.rev, presetId: 'p1', rating: 4, flagged: false, rejected: false,
        overrides: { exposure: 0.5 }, recordedAt: '2026-08-26T10:00:00Z',
      },
      {
        id: 'h1', imageId: 'a', revision: 1, rating: 2, flagged: false, rejected: false,
        overrides: { exposure: 0.2 }, recordedAt: '2026-08-26T09:00:00Z',
      },
    ];
    const { client, calls } = fakeClient(c => {
      if (c.method === 'GET' && c.path.includes('/edits')) return { entries };
      if (c.method === 'POST' && c.path.endsWith('/h1/restore')) {
        const rec = s.put('a', full({ rating: 2, overrides: { exposure: 0.2 } }));
        entries.unshift({
          id: 'h3', imageId: 'a', revision: rec.revision, rating: 2, flagged: false, rejected: false,
          overrides: { exposure: 0.2 }, recordedAt: '2026-08-26T11:00:00Z',
        });
        return rec;
      }
      return s.handle(c);
    });
    const sync = new SessionSync(client, 's');
    const store = new EditHistoryStore(client, sync, 'a');
    await store.load();
    check('tải được lịch sử', store.getSnapshot().loaded && store.getSnapshot().entries.length === 2);
    check('… gọi đúng ảnh đang mở', calls.some(c => c.path === '/v1/images/a/edits'), calls[0]);

    const ok = await store.restore('h1');
    const st = store.getSnapshot();
    check('khôi phục xong thì tải lại, bản mới đứng đầu', ok && st.entries[0]?.id === 'h3' && st.restoringId === null, st);
    check(
      'khôi phục đi vào bản chỉnh sửa hiện tại qua đường đồng bộ',
      sync.getSnapshot().edits.get('a')?.rating === 2 && sync.getSnapshot().edits.get('a')?.overrides?.exposure === 0.2,
      sync.getSnapshot().edits.get('a'),
    );

    // Khôi phục một bản khi đang có lệnh ghi trên đường: phải chờ lệnh đó xong rồi
    // mới gửi, nếu không lệnh ghi có thể về sau và đè lên bản vừa khôi phục.
    const s2 = new FakeSession();
    s2.addImage('a');
    const gatePut = gate();
    let puts = 0;
    const order: string[] = [];
    const fake2 = fakeClient(async c => {
      if (c.method === 'PUT') {
        order.push('PUT');
        if (puts++ === 0) await gatePut.wait;
        return s2.handle(c);
      }
      if (c.method === 'POST' && c.path.includes('/restore')) {
        order.push('POST');
        return s2.put('a', full({ rating: 1 }));
      }
      return s2.handle(c);
    });
    const sync2 = new SessionSync(fake2.client, 's');
    await sync2.sync();
    const pPut = sync2.putEdit('a', { rating: 5 });
    const pRestore = sync2.restoreEdit('a', 'h1');
    await settle();
    check('khôi phục xếp sau lệnh ghi đang bay', order.join() === 'PUT', order);
    gatePut.open();
    await Promise.all([pPut, pRestore]);
    check('… và không bị lệnh ghi cũ đè lên', order.join() === 'PUT,POST' && s2.edits.get('a')?.rating === 1, order);
    check('bản khôi phục cũng cập nhật giao diện', sync2.getSnapshot().edits.get('a')?.rating === 1);
  }

  {
    const { client } = fakeClient(() => fail(404, 'not_found', 'không tìm thấy'));
    const store = new EditHistoryStore(client, { restoreEdit: async () => null }, 'a');
    await store.load();
    check('máy chủ cũ trả 404: ẩn nút, không báo lỗi', !store.getSnapshot().available && store.getSnapshot().error === null);
  }
  {
    const { client } = fakeClient(() => fail(501, 'not_configured'));
    const store = new EditHistoryStore(client, { restoreEdit: async () => null }, 'a');
    await store.load();
    check('máy chủ chưa bật (501): ẩn nút', !store.getSnapshot().available && store.getSnapshot().error === null);
  }
  {
    const { client } = fakeClient(() => fail(500, 'internal'));
    const store = new EditHistoryStore(client, { restoreEdit: async () => null }, 'a');
    await store.load();
    check(
      'lỗi khác: vẫn hiện nút và báo lỗi để thử lại',
      store.getSnapshot().available && store.getSnapshot().error?.code === 'internal',
    );
  }
  {
    const s = new FakeSession();
    s.addImage('a');
    s.put('a', full({ rating: 5 }));
    const { client } = fakeClient(c => {
      if (c.method === 'GET' && c.path.includes('/edits')) {
        return { entries: [{ id: 'h1', imageId: 'a', revision: 1, rating: 2, flagged: false, rejected: false, recordedAt: '' }] };
      }
      if (c.method === 'POST') return fail(500, 'internal');
      return s.handle(c);
    });
    const sync = new SessionSync(client, 's');
    await sync.sync();
    const store = new EditHistoryStore(client, sync, 'a');
    await store.load();
    const ok = await store.restore('h1');
    const st = store.getSnapshot();
    check(
      'khôi phục hỏng: báo lỗi, giữ nguyên bản hiện tại',
      !ok && st.restoreError?.code === 'internal' && st.restoringId === null && sync.getSnapshot().edits.get('a')?.rating === 5,
      st.restoreError,
    );
    store.dismissRestoreError();
    check('đóng được thông báo lỗi khôi phục', store.getSnapshot().restoreError === null);
  }

  {
    const presets = [{ id: 'p1', name: 'Phim' }];
    const older: EditHistoryEntry = {
      id: 'h1', imageId: 'a', revision: 1, presetId: '', rating: 2, flagged: false, rejected: false,
      overrides: { custom: 3, exposure: 0.2, amount: 0.85 }, recordedAt: '2026-08-26T09:00:00Z',
    };
    const newer: EditHistoryEntry = {
      id: 'h2', imageId: 'a', revision: 2, presetId: 'p1', rating: 4, flagged: true, rejected: false,
      overrides: { custom: 3, exposure: 0.5, saturation: -0.2, amount: 0.7 }, recordedAt: '2026-08-26T10:00:00Z',
    };
    const now = summarizeVersion(newer, older, presets);
    check('tóm tắt sao, preset, cờ', now.stars === '★★★★☆' && now.preset === 'Phim' && now.flags.join() === 'Gắn cờ', now);
    check(
      'liệt kê đúng thanh chỉnh khác bản trước',
      now.changes.join(' | ') === 'Preset: Gốc → Phim | Cường độ 70% | Phơi sáng +0.5 | Bão hoà -0.2',
      now.changes,
    );
    const oldest = summarizeVersion(older, undefined, presets);
    check('bản cũ nhất: bỏ cường độ khi không có preset', oldest.changes.join(' | ') === 'Phơi sáng +0.2', oldest.changes);
    check('bản giống hệt bản trước: không có thay đổi', summarizeVersion(newer, { ...newer, id: 'x' }, presets).changes.length === 0);
    check('preset đã xoá vẫn có nhãn riêng', summarizeVersion({ ...newer, presetId: 'gone' }, older, presets).preset === 'Preset đã xoá');
    check('chưa chấm sao và bị loại', summarizeVersion({ ...newer, rating: 0, flagged: false, rejected: true }, older, presets).flags.join() === 'Loại');

    const t = Date.parse('2026-08-26T10:00:00Z');
    check('thời gian tương đối: vừa xong', relativeTime('2026-08-26T10:00:00Z', t + 10_000) === 'vừa xong');
    check('thời gian tương đối: phút', relativeTime('2026-08-26T10:00:00Z', t + 5 * 60_000) === '5 phút trước');
    check('thời gian tương đối: giờ', relativeTime('2026-08-26T10:00:00Z', t + 3 * 3_600_000) === '3 giờ trước');
    check('thời gian tương đối: ngày', relativeTime('2026-08-26T10:00:00Z', t + 26 * 3_600_000) === '1 ngày trước');
    check('thời gian tương đối: ngày hỏng thì rỗng', relativeTime('không-phải-ngày', t) === '');
  }
}

function sourceTests() {
  console.log('\nRanh giới mã nguồn');
  const root = fileURLToPath(new URL('../mobile/src/', import.meta.url).href);
  const bad = readdirSync(root, { recursive: true, encoding: 'utf8' })
    .filter(f => /\.tsx?$/.test(f) && !f.startsWith('demo'))
    .filter(f => /from '[^']*demo\/fixtures'/.test(readFileSync(root + f, 'utf8')));
  check('mã sản phẩm không import dữ liệu mẫu', bad.length === 0, bad);
}

async function hslStateTests() {
  console.log('\nBộ HSL trong state');
  const base = { ...NEUTRAL, presetId: '', amount: 0.85, hslYellowHue: 0.4, hslAquaSat: -0.7 };
  // look.ts
  const e = (over: Partial<EditRecord>): EditRecord => ({
    imageId: 'a', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', ...over,
  });
  check('khoá HSL cũng là màu riêng', hasColor(e({ overrides: { hslRedHue: 0 } })) && !hasColor(e({ overrides: { hslRedHue: 'x' } })));
  check('cùng look xét cả HSL', sameLook(base, { ...base }) && !sameLook(base, { ...base, hslYellowHue: 0.5 }));
  check('mô tả màu HSL', describeLook(base, []) === 'đã chỉnh màu' && describeLook({ ...DEFAULT_LOOK, hslRedLum: 0.2 }, []) === 'đã chỉnh màu');
  const patch = photoLookPatch(base);
  check('lưu màu ghi đủ khoá HSL', patch.overrides!.hslYellowHue === 0.4 && patch.overrides!.hslAquaSat === -0.7 && patch.overrides!.hslRedHue === 0);
  const sent = toSessionLook(base, []);
  check('màu cho ảnh chụp tiếp mang theo HSL', sent?.overrides?.hslYellowHue === 0.4 && sent.overrides.hslAquaSat === -0.7);
  // presets.ts
  const basic = toBasic(base);
  check('preset thanh chỉnh gửi cả HSL', basic.hslYellowHue === 0.4 && basic.hslAquaSat === -0.7 && !('hslRedHue' in basic));
  const restored = basicAdjustments(basic);
  check('áp lại preset HSL ra đúng giá trị', restored.hslYellowHue === 0.4 && restored.hslAquaSat === -0.7 && matchesBasic(base, basic));
  // lookEditor.ts
  const saves: PhotoLook[] = [];
  const ed = new LookEditor({ ...NEUTRAL, presetId: '' }, l => saves.push(l));
  ed.change({ hslRedHue: 0.5 }, 'hslRedHue');
  ed.change({ hslRedHue: 0.8 }, 'hslRedHue');
  ed.commit();
  check('kéo thanh HSL gộp một bước, lưu một lần', saves.length === 1 && saves[0]!.hslRedHue === 0.8);
  ed.undo();
  check('hoàn tác HSL về 0 và lưu', saves.length === 2 && saves[1]!.hslRedHue === 0);
  ed.redo();
  check('làm lại HSL cũng lưu', saves.length === 3 && saves[2]!.hslRedHue === 0.8);
  // clipboard.ts: copyLook giữ đủ HSL và chuẩn hoá khoá thiếu về 0.
  const copied = copyLook({ presetId: '', overrides: { hslBlueLum: 0.6 } });
  check('chép look có HSL', copied.adjustments.hslBlueLum === 0.6 && copied.adjustments.hslRedHue === 0);
  const applied: PhotoLook[] = [];
  const ed2 = new LookEditor({ ...NEUTRAL, presetId: '' }, l => applied.push(l));
  ed2.apply(copied.adjustments);
  check('dán look ghi HSL vào ảnh', applied[0]!.hslBlueLum === 0.6 && applied[0]!.hslBlueHue === 0);
}

async function messageOf(p: Promise<unknown>): Promise<string> {
  try {
    await p;
    return '';
  } catch (e) {
    return errorText(e);
  }
}

async function deletionTests() {
  console.log('\nXoá tài khoản');
  const byPassword: DeletionInfo = { password: true, totp: false, activePurchase: false };
  const byTotp: DeletionInfo = { ...byPassword, totp: true };
  const byApple: DeletionInfo = { password: false, totp: false, provider: 'apple', activePurchase: false };
  const typed = { password: 'mat-khau-cua-toi', code: '', useBackup: false };

  /** Ghi lại thứ tự các bước để kiểm: không dọn máy trước khi máy chủ xoá xong. */
  const setup = (handler: Handler, over: Partial<DeletionDeps> = {}) => {
    const log: string[] = [];
    const f = fakeClient(c => {
      log.push(`${c.method} ${c.path}`);
      return handler(c);
    });
    const deps: DeletionDeps = {
      client: f.client,
      oidc: null,
      wipeFiles: async () => void log.push(`wipe token=${f.client.tokens.get()}`),
      onDeleted: notice => log.push(`deleted ${notice}`),
      ...over,
    };
    return { ...f, deps, log };
  };
  const untouched = (x: ReturnType<typeof setup>) =>
    x.client.tokens.get() === 'tok' && !x.log.some(l => /^(wipe|deleted)/.test(l));

  {
    const x = setup(() => new Reply(204));
    const ok = await deleteAccount(x.deps, byPassword, typed);
    check(
      'xoá xong mới bỏ token, rồi dọn file, rồi mới rời màn hình',
      ok && x.log.length === 3 && x.log[0] === 'POST /v1/me/delete' && x.log[1] === 'wipe token=null' && x.log[2]!.startsWith('deleted Đã xoá'),
      x.log,
    );
    check('gửi đúng mật khẩu và không thừa trường nào', JSON.stringify(x.calls[0]!.body) === '{"password":"mat-khau-cua-toi"}', x.calls[0]);
    check('không hiện thành "phiên hết hạn"', x.kicked() === 0);
  }
  {
    const written: (string | null)[] = [];
    const secure = {
      read: async () => 'tok',
      write: async (t: string) => void written.push(t),
      clear: async () => void written.push(null),
    };
    const tokens = persistentTokenStore(secure);
    await tokens.hydrate();
    const client = new ApiClient({
      baseUrl: 'http://x',
      tokens,
      fetchImpl: (async () => new Response(null, { status: 204 })) as unknown as typeof fetch,
    });
    await deleteAccount({ client, oidc: null, wipeFiles: async () => {}, onDeleted: () => {} }, byPassword, typed);
    await settle();
    check('token trong Keychain cũng bị xoá', tokens.get() === null && JSON.stringify(written) === '[null]', written);
    await tokens.hydrate();
    check('… và mở lại app không sống lại', tokens.get() === null);
  }
  {
    const x = setup(() => new Reply(204));
    await deleteAccount(x.deps, byTotp, { ...typed, code: '123 456' });
    await deleteAccount(x.deps, byTotp, { ...typed, code: 'abcd-efgh-ijkl-mnop', useBackup: true });
    check(
      'kèm mã xác thực hoặc mã dự phòng',
      JSON.stringify(x.calls.map(c => c.body)) ===
        '[{"password":"mat-khau-cua-toi","code":"123456"},{"password":"mat-khau-cua-toi","backupCode":"ABCDEFGHIJKLMNOP"}]',
      x.calls,
    );
    check('thiếu mật khẩu hay mã thì không gửi gì', !!deletionProblem(byPassword, { ...typed, password: '' }) && !!deletionProblem(byTotp, typed) && deletionProblem(byPassword, typed) === null);
    const y = setup(() => new Reply(204));
    check('… và nói rõ thiếu gì', (await messageOf(deleteAccount(y.deps, byTotp, typed))).includes('6 chữ số') && y.calls.length === 0 && untouched(y));
  }
  {
    const x = setup(c => (c.path === '/v1/me' ? { id: 'u', emailVerified: false } : fail(401, 'unauthorized')));
    const msg = await messageOf(deleteAccount(x.deps, byPassword, typed));
    check('sai mật khẩu: báo lỗi, vẫn đăng nhập, không dọn gì', msg.includes('Mật khẩu') && untouched(x) && x.kicked() === 0, [msg, x.log]);
  }
  {
    const x = setup(() => fail(401, 'unauthorized'));
    await messageOf(deleteAccount(x.deps, byPassword, typed));
    check('phiên đã hết hạn thật: về đăng nhập, không nói là đã xoá', x.kicked() === 1 && !x.log.some(l => l.startsWith('deleted')), x.log);
  }
  for (const code of ['rate_limited', 'internal', 'busy']) {
    const x = setup(() => fail(500, code));
    check(`lỗi ${code}: tài khoản và máy giữ nguyên`, (await codeOf(deleteAccount(x.deps, byPassword, typed))) === code && untouched(x), x.log);
  }
  {
    const lost = (me: Handler): Handler => c => {
      if (c.path === '/v1/me') return me(c);
      throw new TypeError('Network request failed');
    };
    const done = setup(lost(() => fail(401, 'unauthorized')));
    check('đứt mạng nhưng máy chủ đã xoá: coi là xong', (await deleteAccount(done.deps, byPassword, typed)) && done.log.at(-1)!.startsWith('deleted') && done.kicked() === 0, done.log);
    const pending = setup(lost(() => ({ id: 'u', emailVerified: false })));
    const m1 = await messageOf(deleteAccount(pending.deps, byPassword, typed));
    check('đứt mạng và tài khoản còn đó: không dọn máy', m1.includes('chưa xoá xong') && untouched(pending), m1);
    const unknown = setup(lost(() => {
      throw new TypeError('Network request failed');
    }));
    const m2 = await messageOf(deleteAccount(unknown.deps, byPassword, typed));
    check('mất mạng hẳn: nói là chưa biết', m2.includes('chưa biết') && untouched(unknown), m2);
  }
  {
    const asked: string[] = [];
    const adapter = (result: 'ok' | 'cancel'): OidcAdapter => ({
      isAvailable: p => p === 'apple',
      signIn: async provider => {
        asked.push(provider);
        return result === 'ok' ? { provider, idToken: 'jwt', nonce: 'n1', name: 'Tên' } : null;
      },
    });
    const x = setup(() => new Reply(204), { oidc: adapter('ok') });
    await deleteAccount(x.deps, byApple, typed);
    check('tài khoản Apple: đăng nhập lại rồi gửi ID token kèm nonce', asked.join() === 'apple' && JSON.stringify(x.calls[0]!.body) === '{"provider":"apple","idToken":"jwt","nonce":"n1"}', x.calls[0]);
    const y = setup(() => new Reply(204), { oidc: adapter('cancel') });
    check('đóng hộp thoại Apple thì không có gì xảy ra', !(await deleteAccount(y.deps, byApple, typed)) && y.calls.length === 0 && untouched(y));
    const z = setup(() => new Reply(204));
    check('bản dựng không có Apple: nói rõ, không gửi gì', (await messageOf(deleteAccount(z.deps, byApple, typed))).includes('cập nhật ứng dụng') && z.calls.length === 0);
  }
  {
    const x = setup(() => new Reply(204), { wipeFiles: async () => Promise.reject(new Error('đĩa hỏng')) });
    await deleteAccount(x.deps, byPassword, typed);
    check('dọn file hỏng: vẫn rời tài khoản và nói thật', x.client.tokens.get() === null && x.log.at(-1)!.includes('gỡ ứng dụng'), x.log);
  }
  {
    const x = setup(() => fail(401, 'unauthorized'));
    check('hỏi phiên còn sống không thì không đá ra ngoài', !(await x.client.sessionAlive()) && x.kicked() === 0 && x.client.tokens.get() === 'tok');
    const got: string[] = [];
    const exporter = new DeviceExporter({
      client: x.client,
      files: {
        download: async (url: string, headers: Record<string, string>, name: string) => {
          got.push(url, headers.Authorization!, name);
          return 'file:///d.json';
        },
        remove: async (uri: string) => void got.push(`xoá ${uri}`),
      },
      share: async (uri: string) => void got.push(`chia sẻ ${uri}`),
    } as unknown as DeviceExportDeps);
    await exporter.saveAccountData();
    check('dữ liệu tải thẳng thành file, chia sẻ xong thì xoá', got.join('|') === 'http://x/v1/me/export|Bearer tok|hfoto-du-lieu.json|chia sẻ file:///d.json|xoá file:///d.json', got);
  }
}

async function main() {
  console.log('Kiểm thử logic ứng dụng');
  await syncTests();
  await clientTests();
  await listTests();
  await presetTests();
  await basicPresetTests();
  await deviceExportTests();
  await previewTests();
  await lookTests();
  await hslStateTests();
  await newShotsTests();
  await batchTests();
  await toolTests();
  await historyTests();
  await restTests();
  await nativeSignInTests();
  await totpTests();
  await deletionTests();
  await recoveryTests();
  sourceTests();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed === 0 ? 0 : 1);
}

main().catch(e => {
  console.error('\nLỗi không mong đợi:', e);
  process.exit(1);
});
