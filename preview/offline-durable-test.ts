/**
 * Kiểm thử hàng đợi bền (TN-09) — chạy trong Node, không cần thiết bị.
 *
 * Dựng lại đúng những lúc app bị iOS tắt giữa chừng: request còn treo, tệp
 * hàng đợi hỏng, đĩa đầy, đổi tài khoản. Cùng một kho đĩa giả được dùng lại
 * cho một đối tượng mới để mô phỏng mở lại app.
 *
 * Chạy:
 *   cd preview && npx tsx offline-durable-test.ts
 */

import { ApiClient, memoryTokenStore, type EditRecord, type ImageRecord, type PutEditRequest } from '@app/api/client';
import type { CaptureItemRef, ImageHandle } from '@app/capture/types';
import {
  DEFAULT_MAX_RECORD_BYTES,
  recordName,
  type QueueStorage,
  type StorageWarning,
} from '@app/state/durableStore';
import { SessionSync } from '@app/state/sessionSync';
import {
  UploadQueue,
  type Clock,
  type PutFile,
  type UploadClient,
  type UploadQueueOptions,
} from '@app/state/uploadQueue';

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

async function settle(rounds = 8) {
  for (let i = 0; i < rounds; i++) await new Promise(r => setImmediate(r));
}

async function waitFor(what: string, test: () => boolean, rounds = 200) {
  for (let i = 0; i < rounds; i++) {
    if (test()) return;
    await new Promise(r => setImmediate(r));
  }
  throw new Error(`Hết lượt chờ: ${what}`);
}

interface Call {
  method: string;
  path: string;
  body: unknown;
}

type Handler = (c: Call) => unknown | Promise<unknown>;

function editClient(handler: Handler) {
  const calls: Call[] = [];
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      const c: Call = {
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      };
      calls.push(c);
      const out = await handler(c);
      return new Response(out === undefined ? null : JSON.stringify(out), { status: 200 });
    }) as unknown as typeof fetch,
  });
  return { client, calls };
}

function image(id: string, revision = 1): ImageRecord {
  return {
    id,
    clientId: `c-${id}`,
    filename: `${id}.NEF`,
    format: 'NEF',
    byteSize: 1,
    capturedAt: '2026-09-08T09:00:00Z',
    isRaw: true,
    revision,
    deleted: false,
    updatedAt: '',
  };
}

class EditServer {
  rev = 1;
  edits = new Map<string, EditRecord>();
  puts: Array<{ kind: 'put'; imageId: string; body: PutEditRequest } | { kind: 'restore'; imageId: string; entryId: string }> = [];
  restoreStates = new Map<string, PutEditRequest>();

  initial(imageId: string, state: Partial<PutEditRequest> = {}) {
    this.edits.set(imageId, {
      imageId,
      rating: state.rating ?? 0,
      flagged: state.flagged ?? false,
      rejected: state.rejected ?? false,
      presetId: state.presetId,
      overrides: state.overrides,
      tags: state.tags,
      revision: ++this.rev,
      updatedAt: '',
    });
  }

  record(imageId: string, body: PutEditRequest): EditRecord {
    const rec: EditRecord = {
      imageId,
      rating: body.rating,
      flagged: body.flagged,
      rejected: body.rejected,
      presetId: body.presetId || undefined,
      overrides: body.overrides,
      tags: body.tags,
      revision: ++this.rev,
      updatedAt: '',
    };
    this.edits.set(imageId, rec);
    return rec;
  }

  handle: Handler = c => {
    if (c.method === 'GET') {
      return {
        images: [image('a')],
        edits: [...this.edits.values()],
        revision: this.rev,
        hasMore: false,
      };
    }
    if (c.method === 'PUT') {
      const body = c.body as PutEditRequest;
      this.puts.push({ kind: 'put', imageId: 'a', body });
      return this.record('a', body);
    }
    if (c.method === 'POST' && c.path.endsWith('/restore')) {
      const parts = c.path.split('/');
      const entryId = parts[5]!;
      this.puts.push({ kind: 'restore', imageId: 'a', entryId });
      const state = this.restoreStates.get(entryId) ?? { rating: 0, flagged: false, rejected: false };
      return this.record('a', state);
    }
    throw new Error(`không hỗ trợ ${c.method} ${c.path}`);
  };
}

function gate<T = void>() {
  let open!: (v: T) => void;
  const wait = new Promise<T>(r => (open = r));
  return { wait, open };
}

/** Kho đĩa giả có chèn lỗi; `write` hai pha như file tạm rồi đổi tên. */
class TestDisk implements QueueStorage {
  files = new Map<string, string>();
  writes = 0;
  failWrite: Error | null = null;
  failRead: Error | null = null;
  failRemove: Error | null = null;
  /** Ghi xong vào file tạm rồi mới đổi tên; tắt giữa chừng để lại file tạm bỏ đi. */
  crashMidWrite = false;

  async read(name: string): Promise<string | null> {
    if (this.failRead) throw this.failRead;
    return this.files.get(name) ?? null;
  }

  async write(name: string, data: string): Promise<void> {
    if (this.failWrite) throw this.failWrite;
    const tmp = `${name}.tmp`;
    this.files.set(tmp, data);
    if (this.crashMidWrite) {
      this.crashMidWrite = false;
      throw new Error('app bị tắt giữa lúc ghi');
    }
    this.files.delete(tmp);
    this.files.set(name, data);
    this.writes++;
  }

  async remove(name: string): Promise<void> {
    if (this.failRemove) throw this.failRemove;
    this.files.delete(name);
  }

  async list(prefix: string): Promise<string[]> {
    return [...this.files.keys()].filter(k => k.startsWith(prefix)).sort();
  }
}

function bytesOf(text: string): number {
  return new TextEncoder().encode(text).length;
}

// ---------------------------------------------------------------------------
// SessionSync
// ---------------------------------------------------------------------------

async function editTests() {
  console.log('\nChỉnh sửa: tắt app giữa chừng');
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'edits', 's1');
    const server = new EditServer();
    server.initial('a', { rating: 1 });
    const stuck = gate();
    let firstPut = true;
    const old = editClient(async c => {
      if (c.method === 'PUT' && firstPut) {
        firstPut = false;
        await stuck.wait; // app bị tắt trong lúc lời gọi còn treo
        return server.handle(c);
      }
      return server.handle(c);
    });
    const oldSync = new SessionSync(old.client, 's1', { storage: disk, accountId: 'user-a' });
    await oldSync.sync();
    void oldSync.putEdit('a', { rating: 2 });
    void oldSync.putEdit('a', { flagged: true });
    void oldSync.putEdit('a', { rating: 4 });
    await waitFor('ghi hàng đợi chỉnh sửa', () => {
      const raw = disk.files.get(name);
      if (!raw) return false;
      try {
        return JSON.parse(raw).ops.length === 2;
      } catch {
        return false;
      }
    });
    const saved = JSON.parse(disk.files.get(name)!);
    check('đĩa giữ cả thao tác đang bay lẫn thao tác chờ', saved.ops.length === 2, saved);
    check('patch liền nhau gộp nhưng vẫn tách khỏi thao tác đang bay', saved.ops[0].patch.rating === 2 && saved.ops[1].patch.rating === 4 && saved.ops[1].patch.flagged === true, saved.ops);
    check('thứ tự thao tác tăng dần', saved.ops[0].seq < saved.ops[1].seq);

    // Mở lại app: đối tượng mới, cùng đĩa, mạng đã có.
    const fresh = editClient(server.handle);
    const reopened = new SessionSync(fresh.client, 's1', { storage: disk, accountId: 'user-a' });
    await reopened.flush();
    await settle();
    const puts = server.puts.filter(p => p.kind === 'put') as Array<{ kind: 'put'; body: PutEditRequest }>;
    check('gửi lại đúng hai lệnh của người dùng', puts.length === 2, server.puts);
    check('đúng thứ tự: trước tiên điểm 2 rồi mới tới 4 + cờ', puts[0]!.body.rating === 2 && !puts[0]!.body.flagged && puts[1]!.body.rating === 4 && puts[1]!.body.flagged === true, puts);
    check('máy chủ nhận trạng thái cuối đúng', server.edits.get('a')!.rating === 4 && server.edits.get('a')!.flagged === true);
    check('không gửi trùng', server.puts.length === 2, server.puts.length);
    check('xong thì xoá bản ghi đã hoàn tất', !disk.files.has(name), [...disk.files.keys()]);
    check('lỗi cũ không còn', reopened.getSnapshot().storageError === null);
  }

  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'edits', 's1');
    const server = new EditServer();
    server.initial('a', { rating: 5 });
    server.restoreStates.set('h1', { rating: 3, flagged: true, rejected: false, presetId: '', overrides: {} });
    const stuck = gate();
    let firstPut = true;
    const old = editClient(async c => {
      if (c.method === 'PUT' && firstPut) {
        firstPut = false;
        await stuck.wait;
        return server.handle(c);
      }
      return server.handle(c);
    });
    const oldSync = new SessionSync(old.client, 's1', { storage: disk, accountId: 'user-a' });
    await oldSync.sync();
    void oldSync.putEdit('a', { rating: 1 });
    void oldSync.restoreEdit('a', 'h1');
    await waitFor('ghi cả khôi phục', () => {
      const raw = disk.files.get(name);
      return !!raw && JSON.parse(raw).ops.length === 2;
    });

    const fresh = editClient(server.handle);
    const reopened = new SessionSync(fresh.client, 's1', { storage: disk, accountId: 'user-a' });
    await reopened.flush();
    await settle();
    const kinds = server.puts.map(p => p.kind);
    check('khôi phục vẫn đi sau lệnh ghi trước nó', kinds.join() === 'put,restore', kinds);
    check('trạng thái cuối là bản khôi phục', server.edits.get('a')!.rating === 3 && server.edits.get('a')!.flagged === true);
  }

  console.log('\nChỉnh sửa: tệp hỏng, đĩa lỗi, giới hạn');
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'edits', 's1');
    disk.files.set(name, '{"v":1,"ops":[{"imageId":"a","seq":1,"kind":"patch"');
    const warnings: StorageWarning[] = [];
    const server = new EditServer();
    server.initial('a');
    const env = editClient(server.handle);
    const sync = new SessionSync(env.client, 's1', {
      storage: disk,
      accountId: 'user-a',
      onStorageWarning: w => warnings.push(w),
    });
    await waitFor('cảnh báo tệp hỏng', () => warnings.length > 0);
    check('tệp hỏng được cảnh báo rõ', warnings[0]!.kind === 'corrupt' && warnings[0]!.message.includes('hỏng'), warnings);
    check('tệp hỏng bị bỏ, app không kẹt', !disk.files.has(name));
    check('trạng thái có cảnh báo cho giao diện', !!sync.getSnapshot().storageError?.includes('hỏng'));
    await sync.sync();
    const err = await sync.putEdit('a', { rating: 3 });
    check('vẫn ghi chỉnh sửa mới bình thường', err === null && server.edits.get('a')!.rating === 3);
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'edits', 's1');
    disk.files.set(name, JSON.stringify({ v: 1, ops: [{ imageId: 'a', seq: 1, kind: 'patch', patch: { rating: 'sai' } }] }));
    const warnings: StorageWarning[] = [];
    const server = new EditServer();
    const env = editClient(server.handle);
    new SessionSync(env.client, 's1', { storage: disk, accountId: 'user-a', onStorageWarning: w => warnings.push(w) });
    await waitFor('cảnh báo sai định dạng', () => warnings.length > 0);
    check('JSON hợp lệ nhưng sai lược đồ cũng bị bỏ kèm cảnh báo', warnings[0]!.kind === 'corrupt' && !disk.files.has(name));
  }
  {
    const disk = new TestDisk();
    const server = new EditServer();
    server.initial('a');
    const warnings: StorageWarning[] = [];
    disk.failWrite = new Error('ENOSPC: hết chỗ');
    const stuck = gate();
    let hold = true;
    const env = editClient(async c => {
      if (c.method === 'PUT' && hold) {
        hold = false;
        await stuck.wait;
      }
      return server.handle(c);
    });
    const sync = new SessionSync(env.client, 's1', {
      storage: disk,
      accountId: 'user-a',
      onStorageWarning: w => warnings.push(w),
    });
    await sync.sync();
    const pending = sync.putEdit('a', { rating: 2 });
    await waitFor('cảnh báo đĩa đầy', () => warnings.some(w => w.kind === 'write_failed'));
    check('đĩa đầy được báo rõ', warnings.some(w => w.kind === 'write_failed' && w.message.includes('đĩa')), warnings);
    check('giao diện thấy lỗi lưu đĩa', !!sync.getSnapshot().storageError?.includes('đĩa'));
    disk.failWrite = null;
    stuck.open();
    const err = await pending;
    check('đĩa đầy không chặn việc gửi', err === null && server.edits.get('a')!.rating === 2, err);
    await sync.putEdit('a', { rating: 3 });
    check('đĩa hết lỗi thì cảnh báo biến mất', sync.getSnapshot().storageError === null);
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'edits', 's1');
    const server = new EditServer();
    server.initial('a');
    const stuck = gate();
    let held = true;
    const env = editClient(async c => {
      if (c.method === 'PUT' && held) {
        held = false;
        await stuck.wait;
      }
      return server.handle(c);
    });
    const warnings: StorageWarning[] = [];
    const sync = new SessionSync(env.client, 's1', {
      storage: disk,
      accountId: 'user-a',
      maxStorageBytes: 1024,
      onStorageWarning: w => warnings.push(w),
    });
    await sync.sync();
    void sync.putEdit('a', { rating: 2, overrides: { blob: 'x'.repeat(3000) } });
    await waitFor('cảnh báo quá lớn', () => warnings.some(w => w.kind === 'too_large'));
    check('vượt giới hạn bị báo, không ghi file dở', warnings.some(w => w.kind === 'too_large') && !disk.files.has(name));
    check('vẫn giữ thao tác trong bộ nhớ', sync.getSnapshot().edits.get('a')?.rating === 2);
  }

  console.log('\nChỉnh sửa: đổi tài khoản');
  {
    const disk = new TestDisk();
    const nameA = recordName('user-a', 'edits', 's1');
    const nameB = recordName('user-b', 'edits', 's1');
    const serverA = new EditServer();
    serverA.initial('a');
    const serverB = new EditServer();
    serverB.initial('a');
    const stuck = gate();
    const envA = editClient(async c => {
      if (c.method === 'PUT') {
        await stuck.wait;
        return serverA.handle(c);
      }
      return serverA.handle(c);
    });
    const syncA = new SessionSync(envA.client, 's1', { storage: disk, accountId: 'user-a' });
    await syncA.sync();
    void syncA.putEdit('a', { rating: 5 });
    await waitFor('hàng đợi A', () => disk.files.has(nameA));

    const envB = editClient(serverB.handle);
    const syncB = new SessionSync(envB.client, 's1', { storage: disk, accountId: 'user-b' });
    await syncB.sync();
    await settle();
    check('tài khoản B không gửi thay A', serverB.puts.length === 0 && envB.calls.every(c => c.method === 'GET'), envB.calls);
    check('hàng đợi A còn nguyên trên đĩa', disk.files.has(nameA));
    await syncB.putEdit('a', { flagged: true });
    check('B chỉ ghi của B', serverB.puts.length === 1 && serverB.edits.get('a')!.flagged === true && serverA.puts.length === 0);
    check('hai tài khoản dùng hai file riêng', nameA !== nameB && !disk.files.has(nameB));

    stuck.open(); // A có mạng trở lại trong đối tượng cũ (hoặc mở lại app)
    const envA2 = editClient(serverA.handle);
    const reopenedA = new SessionSync(envA2.client, 's1', { storage: disk, accountId: 'user-a' });
    await reopenedA.flush();
    await waitFor('A xong', () => serverA.puts.length >= 1);
    // Đối tượng A cũ có thể cũng vừa tỉnh và gửi; chỉ cần trạng thái cuối đúng là điểm 5.
    check('quay lại A thì gửi tiếp đúng của A', serverA.edits.get('a')!.rating === 5, serverA.edits.get('a'));
  }
}

// ---------------------------------------------------------------------------
// UploadQueue
// ---------------------------------------------------------------------------

class FakeClock implements Clock {
  now = 0;
  private seq = 0;
  private timers = new Map<number, { at: number; fn: () => void }>();
  setTimeout(fn: () => void, ms: number) {
    this.timers.set(++this.seq, { at: this.now + ms, fn });
    return this.seq;
  }
  clearTimeout(h: unknown) {
    this.timers.delete(h as number);
  }
  get size() {
    return this.timers.size;
  }
}

class FakeUploadServer implements UploadClient {
  images = new Map<string, Map<string, string>>();
  batches: string[][] = [];
  requested: Array<{ imageId: string; tier: string; byteSize: number }> = [];
  confirmed: Array<{ imageId: string; storageKey: string; tier: string; byteSize: number }> = [];
  selected: 'device' | 'managed' | 'google_drive' = 'managed';
  failBatch: (() => unknown) | null = null;
  loseReply = false;
  failRequest: (() => unknown) | null = null;
  failConfirm: (() => unknown) | null = null;

  ids(session: string) {
    return [...(this.images.get(session)?.keys() ?? [])];
  }

  async batchImages(sessionId: string, images: Array<{ clientId: string; cameraId?: string }>) {
    const ids = images.map(i => i.clientId);
    this.batches.push(ids);
    const err = this.failBatch?.();
    if (err) throw err;
    const table = this.images.get(sessionId) ?? new Map<string, string>();
    this.images.set(sessionId, table);
    for (const id of ids) if (!table.has(id)) table.set(id, `srv-${sessionId}-${id}`);
    if (this.loseReply) {
      this.loseReply = false;
      throw Object.assign(new Error('mất trả lời'), { name: 'ApiError', code: 'network', status: 0 });
    }
    return { ids: Object.fromEntries(ids.map(id => [id, table.get(id)!])) };
  }
  async registerCamera() {
    return { ID: 'srv-cam' };
  }
  async storageOptions() {
    return { selected: this.selected };
  }
  async requestUpload(imageId: string, req: { tier: string; byteSize: number }) {
    const err = this.failRequest?.();
    if (err) throw err;
    this.requested.push({ imageId, ...req });
    return {
      provider: this.selected,
      url: `https://store/${imageId}`,
      method: 'PUT',
      storageKey: `key/${imageId}/preview.jpg`,
      expiresAt: '2030-01-01T00:00:00Z',
    };
  }
  async confirmAsset(
    imageId: string,
    a: { tier: string; storageKey: string; byteSize: number },
  ) {
    const err = this.failConfirm?.();
    if (err) throw err;
    this.confirmed.push({ imageId, tier: a.tier, storageKey: a.storageKey, byteSize: a.byteSize });
  }
}

const offline = () => Object.assign(new Error('mất mạng'), { name: 'ApiError', code: 'network', status: 0 });

function shot(n: number | string): CaptureItemRef {
  return {
    id: `i${n}`,
    filename: `DSC_${n}.NEF`,
    format: 'NEF',
    byteSize: 55_000_000,
    capturedAt: '2026-09-08T09:00:00Z',
    isRaw: true,
    hasEmbeddedPreview: true,
  };
}

function handle(n: number | string): ImageHandle {
  return { uri: `file:///app/private/preview-${n}.jpg`, width: 1620, height: 1080, byteSize: 1000 };
}

interface QueueEnv {
  queue: UploadQueue;
  server: FakeUploadServer;
  clock: FakeClock;
  puts: string[];
  warnings: StorageWarning[];
}

function makeQueue(
  server: FakeUploadServer,
  opts: Partial<UploadQueueOptions> & { storage?: QueueStorage; accountId?: string } = {},
): QueueEnv {
  const clock = new FakeClock();
  const puts: string[] = [];
  const warnings: StorageWarning[] = [];
  const putFile: PutFile = async uri => {
    puts.push(uri);
    return { status: 200, body: '' };
  };
  const queue = new UploadQueue({
    sessionId: 's1',
    client: server,
    clock,
    putFile,
    onChange: () => {},
    onStorageWarning: w => warnings.push(w),
    ...opts,
  });
  return { queue, server, clock, puts, warnings };
}

async function uploadTests() {
  console.log('\nUpload: metadata sống qua lần tắt app');
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server1 = new FakeUploadServer();
    server1.failBatch = offline;
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    for (let i = 1; i <= 5; i++) first.queue.add(shot(i));
    await first.queue.whenPersisted();
    check('offline vẫn ghi đủ 5 ảnh xuống đĩa', disk.files.has(name) && JSON.parse(disk.files.get(name)!).entries.length === 5);
    first.queue.dispose();

    const server2 = new FakeUploadServer();
    const second = makeQueue(server2, { storage: disk, accountId: 'user-a' });
    await waitFor('gửi lại metadata', () => server2.ids('s1').length === 5);
    await second.queue.whenPersisted();
    check('mở lại app gửi bù đủ 5 ảnh', server2.ids('s1').length === 5, server2.ids('s1'));
    check('đúng thứ tự chụp', server2.batches.flat().join() === 'i1,i2,i3,i4,i5', server2.batches);
    check('không có ảnh trùng', new Set(server2.ids('s1')).size === 5);
    check('xong metadata thì dọn bản ghi', !disk.files.has(name), [...disk.files.keys()]);
  }
  {
    const disk = new TestDisk();
    const server1 = new FakeUploadServer();
    server1.loseReply = true; // máy chủ đã nhận nhưng trả lời rơi mất
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    first.queue.add(shot(1));
    await waitFor('lỗi mất trả lời', () => server1.ids('s1').length === 1);
    await first.queue.whenPersisted();
    first.queue.dispose();

    const server2 = new FakeUploadServer();
    const second = makeQueue(server2, { storage: disk, accountId: 'user-a' });
    await waitFor('gửi lại mù', () => server2.ids('s1').length === 1);
    await second.queue.whenPersisted();
    check('gửi lại mù theo clientId không tạo ảnh trùng', server2.ids('s1').length === 1 && server2.batches.length === 1);
    check('vẫn nhận được id máy chủ', second.queue.ledger.entries.get('i1')?.meta === 'accepted');
  }

  console.log('\nUpload: preview sống qua lần tắt app');
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server1 = new FakeUploadServer();
    server1.failRequest = offline;
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    for (let i = 1; i <= 3; i++) {
      first.queue.add(shot(i));
      first.queue.setPreview(`i${i}`, handle(i));
    }
    await waitFor('metadata xong', () => server1.ids('s1').length === 3);
    await first.queue.whenPersisted();
    check('metadata xong nhưng preview còn chờ thì vẫn lưu', disk.files.has(name));
    const raw = disk.files.get(name)!;
    check('chỉ lưu tham chiếu file, không lưu byte ảnh', raw.includes('file:///app/private/preview-1.jpg') && !raw.includes('base64') && raw.length < 20_000, raw.length);
    first.queue.dispose();

    const server2 = new FakeUploadServer();
    const second = makeQueue(server2, { storage: disk, accountId: 'user-a' });
    await waitFor('preview lên hết', () => server2.confirmed.length === 3);
    await second.queue.whenPersisted();
    check('metadata đã xong không gửi lại', server2.batches.length === 0, server2.batches);
    check('tải tiếp đủ 3 preview', server2.confirmed.length === 3 && second.puts.length === 3);
    check('xong hết thì xoá file hàng đợi', !disk.files.has(name));
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server1 = new FakeUploadServer();
    server1.failConfirm = offline;
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    first.queue.add(shot(1));
    first.queue.setPreview('i1', handle(1));
    await waitFor('đã PUT xong', () => first.puts.length === 1);
    await waitFor('ghi trạng thái uploaded', () => disk.files.get(name)?.includes('"uploaded"') === true);
    first.queue.dispose();
    check('đã PUT mà chưa confirm thì lưu lại để khỏi tải lại', JSON.parse(disk.files.get(name)!).entries[0].uploaded.storageKey === 'key/srv-s1-i1/preview.jpg');

    const server2 = new FakeUploadServer();
    const second = makeQueue(server2, { storage: disk, accountId: 'user-a' });
    await waitFor('confirm xong', () => server2.confirmed.length === 1);
    await second.queue.whenPersisted();
    check('lần mở lại chỉ confirm, KHÔNG PUT lần nữa', second.puts.length === 0 && server2.requested.length === 0 && server2.confirmed.length === 1);
    check('sau confirm thì dọn file', !disk.files.has(name));
  }
  {
    const disk = new TestDisk();
    const server1 = new FakeUploadServer();
    server1.selected = 'device';
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    first.queue.add(shot(1));
    first.queue.setPreview('i1', handle(1));
    await waitFor('metadata xong', () => server1.ids('s1').length === 1);
    await first.queue.whenPersisted();
    check('chỉ trên máy: xong metadata là xong, không giữ bản ghi', !disk.files.has(recordName('user-a', 'uploads', 's1')));
    first.queue.dispose();
  }
  {
    const disk = new TestDisk();
    const server1 = new FakeUploadServer();
    server1.selected = 'device';
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    first.queue.add(shot(1));
    await waitFor('metadata xong', () => server1.ids('s1').length === 1);
    await first.queue.whenPersisted();
    first.queue.dispose();

    // Máy chủ báo đã có preview (ví dụ máy khác vừa tải): khỏi tải lại.
    const server2 = new FakeUploadServer();
    const second = makeQueue(server2, {
      storage: disk,
      accountId: 'user-a',
      alreadyUploaded: id => id === 'i1',
    });
    await settle();
    check('alreadyUploaded bỏ qua preview đã có', second.puts.length === 0 && server2.requested.length === 0);
    await second.queue.whenPersisted();
  }

  console.log('\nUpload: tệp hỏng, dọn dẹp, đĩa lỗi, giới hạn');
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    disk.files.set(name, '\u0000không phải JSON');
    const server = new FakeUploadServer();
    const env = makeQueue(server, { storage: disk, accountId: 'user-a' });
    await waitFor('cảnh báo hỏng', () => env.warnings.length > 0);
    check('hàng đợi hỏng bị bỏ kèm cảnh báo', env.warnings[0]!.kind === 'corrupt' && !disk.files.has(name));
    env.queue.add(shot(1));
    await waitFor('vẫn gửi ảnh mới', () => server.ids('s1').length === 1);
    check('app không kẹt vì file hỏng', server.ids('s1').length === 1);
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server = new FakeUploadServer();
    server.failBatch = offline;
    disk.failWrite = new Error('ENOSPC: hết chỗ');
    const env = makeQueue(server, { storage: disk, accountId: 'user-a' });
    env.queue.add(shot(1));
    await env.queue.whenPersisted();
    check('đĩa đầy có cảnh báo rõ', env.warnings.some(w => w.kind === 'write_failed') && !!env.queue.getState().storageError?.includes('đĩa'), env.warnings);
    check('không chết, ảnh vẫn chờ trong bộ nhớ', env.queue.getState().pendingCount === 1);
    disk.failWrite = null;
    server.failBatch = null;
    env.queue.retry();
    await waitFor('gửi được sau khi đĩa hồi', () => server.ids('s1').length === 1);
    await env.queue.whenPersisted();
    await waitFor('xong thì cảnh báo biến mất', () => env.queue.getState().storageError === null);
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server = new FakeUploadServer();
    server.failBatch = offline;
    disk.failWrite = new Error('app bị tắt giữa lúc ghi');
    const env = makeQueue(server, { storage: disk, accountId: 'user-a' });
    env.queue.add(shot(1));
    await env.queue.whenPersisted();
    check('ghi hỏng giữa chừng không để lại file dở', !disk.files.has(name));
    env.queue.dispose();
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server = new FakeUploadServer();
    server.failBatch = offline;
    const env = makeQueue(server, {
      storage: disk,
      accountId: 'user-a',
      maxStorageBytes: 1200,
    });
    env.queue.add(shot(1));
    await env.queue.whenPersisted();
    const before = disk.files.get(name);
    check('một ảnh vừa giới hạn thì ghi được', !!before);
    for (let i = 2; i <= 30; i++) env.queue.add(shot(i));
    await env.queue.whenPersisted();
    check('vượt giới hạn có cảnh báo, không ghi file dở', env.warnings.some(w => w.kind === 'too_large'));
    check('bản ghi cũ còn nguyên (ghi nguyên tử)', disk.files.get(name) === before && JSON.parse(disk.files.get(name)!).entries.length === 1);
    check('bộ nhớ vẫn giữ đủ 30 ảnh', env.queue.getState().pendingCount === 30);
    env.queue.dispose();
  }
  {
    // Hàng đợi lớn: 1200 ảnh offline vẫn nằm gọn trong giới hạn và sống qua tắt app.
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server1 = new FakeUploadServer();
    server1.failBatch = offline;
    const first = makeQueue(server1, { storage: disk, accountId: 'user-a' });
    for (let i = 0; i < 1200; i++) {
      first.queue.add(shot(i));
      first.queue.setPreview(`i${i}`, handle(i));
    }
    await first.queue.whenPersisted();
    const raw = disk.files.get(name) ?? '';
    const count = raw ? JSON.parse(raw).entries.length : 0;
    check('hàng đợi 1200 ảnh ghi đủ xuống đĩa', count === 1200, count);
    check('file nằm trong giới hạn kích thước', bytesOf(raw) <= DEFAULT_MAX_RECORD_BYTES, bytesOf(raw));
    first.queue.dispose();

    const server2 = new FakeUploadServer();
    server2.selected = 'device';
    const clock2 = new FakeClock();
    const warnings: StorageWarning[] = [];
    const second = new UploadQueue({
      sessionId: 's1',
      client: server2,
      clock: clock2,
      storage: disk,
      accountId: 'user-a',
      onStorageWarning: w => warnings.push(w),
    });
    await waitFor('hàng đợi lớn gửi hết', () => server2.ids('s1').length === 1200);
    await second.whenPersisted();
    const flat = server2.batches.flat();
    check('gửi lại đúng thứ tự 1200 ảnh', flat.join() === Array.from({ length: 1200 }, (_, i) => `i${i}`).join(), flat.length);
    check('mỗi lô tối đa 200', server2.batches.every(b => b.length <= 200));
    check('xong thì xoá file', !disk.files.has(name));
    check('không có cảnh báo đĩa', warnings.length === 0, warnings);
  }
  {
    const disk = new TestDisk();
    const name = recordName('user-a', 'uploads', 's1');
    const server = new FakeUploadServer();
    server.failBatch = offline;
    const env = makeQueue(server, { storage: disk, accountId: 'user-a' });
    for (let i = 1; i <= 3; i++) {
      env.queue.add(shot(i));
      env.queue.setPreview(`i${i}`, handle(i));
    }
    await env.queue.whenPersisted();
    check('hàng đợi chưa xong không bị dọn', disk.files.has(name));
    env.queue.dispose();
  }

  console.log('\nUpload: đổi tài khoản');
  {
    const disk = new TestDisk();
    const nameA = recordName('acc-a', 'uploads', 's1');
    const nameB = recordName('acc-b', 'uploads', 's1');
    const serverA1 = new FakeUploadServer();
    serverA1.failBatch = offline;
    const a1 = makeQueue(serverA1, { storage: disk, accountId: 'acc-a' });
    for (let i = 1; i <= 3; i++) {
      a1.queue.add(shot(i));
      a1.queue.setPreview(`i${i}`, handle(i));
    }
    await a1.queue.whenPersisted();
    a1.queue.dispose();
    check('hàng đợi của A nằm dưới thư mục A', disk.files.has(nameA));

    const serverB = new FakeUploadServer();
    const b = makeQueue(serverB, { storage: disk, accountId: 'acc-b' });
    await settle();
    check('đăng nhập B không gửi gì của A', serverB.ids('s1').length === 0 && serverB.batches.length === 0);
    b.queue.add(shot(9));
    b.queue.setPreview('i9', handle(9));
    await waitFor('B gửi xong ảnh của B', () => serverB.confirmed.length === 1);
    await b.queue.whenPersisted();
    await waitFor('B dọn file', () => !disk.files.has(nameB));
    check('B chỉ gửi ảnh của B', serverB.ids('s1').join() === 'i9');
    check('hàng đợi A không bị đụng tới', disk.files.has(nameA) && !disk.files.has(nameB));
    b.queue.dispose();

    const serverA2 = new FakeUploadServer();
    const a2 = makeQueue(serverA2, { storage: disk, accountId: 'acc-a' });
    await waitFor('A quay lại gửi đủ', () => serverA2.ids('s1').length === 3);
    await a2.queue.whenPersisted();
    check('quay lại A thì gửi tiếp đúng 3 ảnh của A', serverA2.batches.flat().join() === 'i1,i2,i3');
    check('A xong thì file A mới bị xoá', !disk.files.has(nameA));
  }
}

async function main() {
  console.log('Hàng đợi bền (TN-09)');
  await editTests();
  await uploadTests();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  if (failed > 0) process.exit(1);
}

void main().catch(e => {
  console.error(e);
  process.exit(1);
});
