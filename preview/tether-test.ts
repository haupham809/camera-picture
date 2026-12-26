/**
 * Kiểm thử hàng đợi tải lên và bộ điều phối tether — chạy trong Node.
 *
 * Những lỗi tệ nhất của tether chỉ xảy ra khi mọi thứ KHÔNG suôn sẻ: rớt mạng
 * giữa lô, rút cáp giữa buổi, đổi buổi chụp khi lời gọi còn đang bay. Ở đây các
 * tình huống đó được dựng bằng đồng hồ giả nên lần chạy nào cũng giống nhau.
 *
 * Chạy:
 *   cd preview && npx tsx tether-test.ts
 */

import { createDemoCaptureSource, type DemoCaptureOptions } from '@app/capture/demoCaptureSource';
import type { RegisterCameraRequest } from '@app/api/client';
import {
  CaptureError,
  type CameraInfo,
  type CaptureEvent,
  type CaptureItemRef,
  type CaptureSource,
  type ImageHandle,
} from '@app/capture/types';
import { TetherController, type TetherControllerOptions } from '@app/state/tetherController';
import {
  UploadQueue,
  createSessionLedger,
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

// --- Đồ giả -----------------------------------------------------------------

/** Để mọi promise đang chờ chạy hết. Đồ giả không dùng timer thật. */
async function flush() {
  for (let i = 0; i < 5; i++) await new Promise(r => setImmediate(r));
}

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
  async advance(ms: number) {
    const end = this.now + ms;
    await flush();
    for (;;) {
      const next = [...this.timers].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
      if (!next) break;
      this.timers.delete(next[0]);
      this.now = next[1].at;
      next[1].fn();
      await flush();
    }
    this.now = end;
  }
}

function apiError(status: number, code: string, message = code) {
  return Object.assign(new Error(message), { name: 'ApiError', code, status });
}
const offline = () => apiError(0, 'network');

/** Máy chủ giả, idempotent theo clientId như bản thật. */
class FakeServer implements UploadClient {
  images = new Map<string, Map<string, string>>();
  batches: string[][] = [];
  /** cameraId nhận được theo clientId, lấy bản gửi sau cùng. */
  cameraIds = new Map<string, string | undefined>();
  registered: RegisterCameraRequest[] = [];
  register: () => Promise<{ ID: string }> = async () => ({ ID: 'srv-cam' });
  requested: Array<{ imageId: string; tier: string; byteSize: number }> = [];
  confirmed: Array<{ imageId: string; storageKey: string; tier: string; byteSize: number }> = [];
  selected: 'device' | 'managed' | 'google_drive' = 'device';

  /** Ném lỗi trước khi xử lý. */
  failBatch: ((ids: string[]) => unknown) | null = null;
  /** Xử lý xong rồi mới rớt: client không biết là đã tới nơi. */
  loseReply = false;
  failOptions: (() => unknown) | null = null;
  failRequest: (() => unknown) | null = null;
  failConfirm: (() => unknown) | null = null;

  ids(session: string) {
    return [...(this.images.get(session)?.keys() ?? [])];
  }

  async batchImages(sessionId: string, images: Array<{ clientId: string; cameraId?: string }>) {
    const ids = images.map(i => i.clientId);
    this.batches.push(ids);
    for (const i of images) this.cameraIds.set(i.clientId, i.cameraId);
    const err = this.failBatch?.(ids);
    if (err) throw err;
    const table = this.images.get(sessionId) ?? new Map<string, string>();
    this.images.set(sessionId, table);
    for (const id of ids) if (!table.has(id)) table.set(id, `srv-${sessionId}-${id}`);
    if (this.loseReply) {
      this.loseReply = false;
      throw offline();
    }
    return { ids: Object.fromEntries(ids.map(id => [id, table.get(id)!])) };
  }
  registerCamera(req: RegisterCameraRequest) {
    this.registered.push(req);
    return this.register();
  }
  async storageOptions() {
    const err = this.failOptions?.();
    if (err) throw err;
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
      storageKey: this.selected === 'google_drive' ? '' : `key/${imageId}/preview.jpg`,
      expiresAt: '2030-01-01T00:00:00Z',
    };
  }
  async confirmAsset(imageId: string, a: { tier: string; storageKey: string; byteSize: number }) {
    const err = this.failConfirm?.();
    if (err) throw err;
    this.confirmed.push({ imageId, tier: a.tier, storageKey: a.storageKey, byteSize: a.byteSize });
  }
}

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
const handle = (n: number | string): ImageHandle => ({
  uri: `file:///tmp/${n}.jpg`,
  width: 1620,
  height: 1080,
  byteSize: 1000,
});

function newQueue(opts: Partial<UploadQueueOptions> = {}) {
  const server = new FakeServer();
  const clock = new FakeClock();
  const puts: string[] = [];
  let accepted = 0;
  const putFile: PutFile = async uri => {
    puts.push(uri);
    return { status: 200, body: '' };
  };
  const queue = new UploadQueue({
    sessionId: 's1',
    client: server,
    clock,
    putFile,
    onAccepted: () => void accepted++,
    ...opts,
  });
  return { server, clock, puts, queue, accepted: () => accepted };
}

// --- Hàng đợi ---------------------------------------------------------------

async function queueTests() {
  console.log('Hàng đợi: metadata');
  {
    const { server, queue, accepted } = newQueue();
    for (let i = 0; i < 450; i++) queue.add(shot(i));
    await flush();
    check('mọi ảnh tới server', server.ids('s1').length === 450);
    check('không lô nào quá 200', server.batches.every(b => b.length <= 200));
    check('gộp lô chứ không gửi từng tấm', server.batches.length <= 4, server.batches.length);
    check('báo để kéo delta', accepted() > 0);
    check('ảnh trùng không gửi lại', queue.add(shot(1)) === false);
  }
  {
    const { server, clock, queue } = newQueue();
    server.failBatch = offline;
    queue.add(shot(1));
    await flush();
    check('mất mạng: vẫn chờ, có cờ offline', queue.getState().pendingCount === 1 && queue.getState().offline);
    check('mất mạng không phải lỗi cần xử lý', queue.getState().error === null);
    await clock.advance(120_000);
    const tries = server.batches.length;
    check('thử lại có giãn cách', tries >= 5 && tries <= 12, tries);
    server.failBatch = null;
    await clock.advance(31_000);
    check('có mạng lại thì tự gửi', queue.getState().pendingCount === 0 && !queue.getState().offline);
  }
  {
    const { server, clock, queue } = newQueue();
    server.failBatch = () => apiError(503, 'internal');
    queue.add(shot(1));
    await flush();
    server.failBatch = null;
    const before = clock.now;
    queue.retry();
    await flush();
    check('bấm thử lại thì gửi ngay, không chờ', queue.getState().pendingCount === 0 && clock.now === before);
    check('bấm thử lại huỷ hẹn giờ cũ', clock.size === 0);
  }
  {
    const { server, clock, queue } = newQueue();
    server.loseReply = true;
    queue.add(shot(1));
    await clock.advance(2000);
    check('mất trả lời: gửi lại mù, không trùng', server.batches.length === 2 && server.ids('s1').length === 1);
    check('mất trả lời: vẫn nhận được id', queue.ledger.entries.get('i1')?.imageId === 'srv-s1-i1');
  }
  {
    const { server, clock, queue } = newQueue();
    server.failBatch = ids => (ids.includes('i77') ? apiError(400, 'invalid_input', 'ngày hỏng') : null);
    for (let i = 0; i < 200; i++) queue.add(shot(i));
    await flush();
    const st = queue.getState();
    check('một ảnh hỏng không chặn 199 ảnh kia', server.ids('s1').length === 199, server.ids('s1').length);
    check('ảnh hỏng được chỉ đích danh', st.rejectedCount === 1 && !!st.error?.includes('DSC_77.NEF'), st);
    const n = server.batches.length;
    await clock.advance(600_000);
    check('4xx không thử lại vô hạn', server.batches.length === n && n < 25, n);
    server.failBatch = null;
    queue.retry();
    await flush();
    check('thử lại thủ công gửi cả ảnh từng bị từ chối', queue.getState().pendingCount === 0);
  }
  {
    const { server, clock, queue } = newQueue();
    server.failBatch = () => apiError(404, 'not_found');
    for (let i = 0; i < 50; i++) queue.add(shot(i));
    await clock.advance(600_000);
    check('buổi chụp không còn: dừng, không dò từng ảnh', server.batches.length <= 2, server.batches.length);
    check('buổi chụp không còn: có báo lỗi', queue.getState().error !== null);
  }
  {
    const ledger = createSessionLedger();
    const a = newQueue({ ledger });
    a.server.failBatch = offline;
    a.queue.add(shot(1));
    await flush();
    a.queue.dispose();
    check('đóng thì không còn hẹn giờ', a.clock.size === 0);
    const b = newQueue({ ledger });
    b.queue.start();
    await flush();
    check('mở lại buổi chụp: ảnh chờ gửi còn nguyên', b.server.ids('s1').length === 1);
  }

  console.log('\nHàng đợi: preview');
  {
    const { server, puts, queue } = newQueue();
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('chọn "chỉ trên máy" thì không tải gì', puts.length === 0 && server.requested.length === 0);
    check('metadata vẫn lên', queue.getState().pendingCount === 0);
    server.selected = 'managed';
    queue.storageChanged();
    await flush();
    check('đổi nơi lưu trữ thì tải bù', puts.length === 1 && server.confirmed.length === 1);
  }
  {
    const { server, puts, queue } = newQueue();
    server.selected = 'managed';
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('chỉ tải tier preview', server.requested.length === 1 && server.requested[0]!.tier === 'preview');
    check('tải file preview, không phải RAW', puts[0] === 'file:///tmp/1.jpg');
    check('kích thước là của preview', server.requested[0]!.byteSize === 1000);
    check('managed: confirm bằng khoá của server', server.confirmed[0]?.storageKey === 'key/srv-s1-i1/preview.jpg');
    queue.setPreview('i1', handle(1));
    await flush();
    check('không tải hai lần', puts.length === 1);
  }
  {
    const { server, queue } = newQueue({ putFile: async () => ({ status: 200, body: '{"id":"drive-abc"}' }) });
    server.selected = 'google_drive';
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('Drive: confirm bằng id Google trả về', server.confirmed[0]?.storageKey === 'drive-abc', server.confirmed);
  }
  {
    const { server, queue } = newQueue({ putFile: async () => ({ status: 200, body: '' }) });
    server.selected = 'google_drive';
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('Drive không trả id: không confirm bừa', server.confirmed.length === 0 && queue.getState().error !== null);
  }
  {
    let active = 0;
    let peak = 0;
    const release: Array<() => void> = [];
    const { server, queue } = newQueue({
      putFile: async () => {
        peak = Math.max(peak, ++active);
        await new Promise<void>(r => release.push(r));
        active--;
        return { status: 200, body: '' };
      },
    });
    server.selected = 'managed';
    for (let i = 0; i < 6; i++) {
      queue.add(shot(i));
      queue.setPreview(`i${i}`, handle(i));
    }
    await flush();
    queue.add(shot('moi'));
    await flush();
    check('file đang tải không chặn metadata', server.ids('s1').includes('imoi'));
    while (release.length > 0) {
      release.shift()!();
      await flush();
    }
    check('song song tối đa 2', peak === 2, peak);
    check('mọi preview đều lên', server.confirmed.length === 6);
  }
  {
    const { server, clock, puts, queue } = newQueue();
    server.selected = 'managed';
    let fail = true;
    server.failConfirm = () => (fail ? offline() : null);
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    fail = false;
    await clock.advance(2000);
    check('confirm hỏng thì chỉ confirm lại, không PUT lại', puts.length === 1 && server.confirmed.length === 1, puts);
  }
  {
    let n = 0;
    const { server, clock, queue } = newQueue({
      putFile: async uri => {
        if (uri.includes('/1.')) {
          n++;
          return { status: 403, body: '' };
        }
        return { status: 200, body: '' };
      },
    });
    server.selected = 'managed';
    for (const i of [1, 2]) {
      queue.add(shot(i));
      queue.setPreview(`i${i}`, handle(i));
    }
    await clock.advance(600_000);
    check('nơi lưu trữ từ chối: thử vài lần rồi thôi', n === 3, n);
    check('file hỏng không chặn file khác', server.confirmed.length === 1);
    check('có báo lỗi', !!queue.getState().error?.includes('DSC_1.NEF'));
  }
  {
    const { server, clock, queue } = newQueue();
    server.selected = 'managed';
    let asked = 0;
    server.failRequest = () => (asked++, apiError(507, 'quota_exceeded'));
    for (const i of [1, 2, 3]) {
      queue.add(shot(i));
      queue.setPreview(`i${i}`, handle(i));
    }
    await clock.advance(600_000);
    check('hết dung lượng: ngừng, không dội server', asked <= 2, asked);
    check('hết dung lượng: metadata vẫn đủ', server.ids('s1').length === 3 && queue.getState().pendingCount === 0);
    check('hết dung lượng: có báo', !!queue.getState().error?.includes('dung lượng'));
  }
  {
    const { server, queue } = newQueue();
    server.failOptions = () => apiError(501, 'not_configured');
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('server chưa bật lưu trữ: im lặng bỏ qua', queue.getState().error === null && queue.getState().uploadingCount === 0);
  }
  {
    const { server, puts, queue } = newQueue({ alreadyUploaded: id => id === 'i1' });
    server.selected = 'managed';
    queue.add(shot(1));
    queue.setPreview('i1', handle(1));
    await flush();
    check('server đã có preview thì không tải lại', puts.length === 0);
  }
}

// --- Điều phối --------------------------------------------------------------

function newTether(demo: DemoCaptureOptions = {}, opts: Partial<TetherControllerOptions> = {}) {
  let time = Date.parse('2026-09-08T09:00:00Z');
  const source = createDemoCaptureSource({ latencyMs: 0, now: () => (time += 1000), ...demo });
  const server = new FakeServer();
  const clock = new FakeClock();
  const make = (over: Partial<TetherControllerOptions> = {}) =>
    new TetherController({
      source,
      client: server,
      sessionId: 's1',
      clock,
      putFile: async () => ({ status: 200, body: '' }),
      ...opts,
      ...over,
    });
  return { source, server, clock, make };
}

const CAM = 'demo-camera';

async function controllerTests() {
  console.log('\nTether: kết nối và nhận ảnh');
  {
    const { source, server, clock, make } = newTether({ existingItems: 3 });
    const t = make();
    t.start();
    await flush();
    check('tìm thấy máy, không tự nối', t.getSnapshot().cameras.length === 1 && t.getSnapshot().camera === null);
    await t.connect(CAM);
    await flush();
    const s = t.getSnapshot();
    check('nối xong thì thôi quét', s.camera?.id === CAM && !s.discovering && !source.discovering);
    check('đọc được pin', s.battery === 78);
    check('ảnh có sẵn trên thẻ KHÔNG bị nhập vào', s.captured.length === 0 && server.ids('s1').length === 0);

    server.failBatch = offline;
    const a = source.shoot();
    check('ảnh hiện ngay, kể cả khi mất mạng', t.getSnapshot().captured[0]?.id === a.id);
    await flush();
    check('preview điền vào sau', t.getSnapshot().localPreviews.get(a.id)?.startsWith('/shot-') === true);
    check('báo hai lần vẫn là một ảnh', t.getSnapshot().captured.length === 1);
    check('đếm ảnh chờ gửi', t.getSnapshot().pendingCount === 1);

    server.failBatch = null;
    const tick = t.getSnapshot().syncTick;
    await clock.advance(5000);
    check('có mạng lại: syncTick tăng', t.getSnapshot().syncTick > tick && t.getSnapshot().pendingCount === 0);

    await t.triggerShutter();
    await flush();
    check('bấm chụp từ app: đúng một ảnh, mới nhất trước', t.getSnapshot().captured.length === 2 && t.getSnapshot().captured[1]!.id === a.id);
    t.dispose();
  }
  console.log('\nTether: thay thẻ lúc mất kết nối');
  {
    const { source, clock, make } = newTether({ existingItems: 2, pushPreview: false });
    const listItems = source.listItems;
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    await flush();
    const live = source.shoot();
    const at = (id: string, ms: number) => ({ ...live, id, capturedAt: new Date(Date.parse(live.capturedAt) + ms).toISOString() });
    // Thẻ mới: một tấm của khách tuần trước, một tấm chụp sau khi thay thẻ.
    source.listItems = async (_id, page = {}) => (page.after ? [] : [at('khach-khac', -7 * 86_400_000), at('vua-chup', 60_000)]);
    source.drop();
    await clock.advance(2000);
    const ids = t.getSnapshot().captured.map(i => i.id);
    check('ảnh khách khác trên thẻ mới KHÔNG bị nhập', t.getSnapshot().camera !== null && !ids.includes('khach-khac'), ids);
    check('ảnh chụp sau khi thay thẻ vẫn về', ids.includes('vua-chup') && ids.includes(live.id), ids);
    source.listItems = listItems;
    t.dispose();
  }

  console.log('\nTether: ảnh thu nhỏ và địa chỉ nhập tay');
  {
    const { source, server, clock, make } = newTether({ pushPreview: false });
    server.selected = 'managed';
    let emit: (e: CaptureEvent) => void = () => {};
    const subscribe = source.subscribe;
    source.subscribe = l => {
      emit = l;
      return subscribe(l);
    };
    source.discoveryOptions = async () => ({ manualAddress: true, debugLog: true });
    source.exportDebugLog = async () => 'file:///log.txt';
    const typed: string[] = [];
    source.addCamera = async a => {
      typed.push(a);
      if (a !== '192.168.1.1') throw new CaptureError('cameraUnreachable', 'x');
      return { id: CAM, manufacturer: 'Máy ảnh', model: a, transport: 'wifi', capabilities: [] };
    };
    const t = make();
    t.start();
    await flush();
    check('khả năng của đường capture ra tới giao diện', t.getSnapshot().manualAddress && t.getSnapshot().debugLog);
    await t.connectAddress('sai');
    check('địa chỉ hỏng: báo lỗi có hướng xử lý, không nối', t.getSnapshot().error?.includes('Wi-Fi') === true && !t.getSnapshot().camera);
    await t.connectAddress('192.168.1.1');
    await flush();
    check('địa chỉ đúng: nối luôn', t.getSnapshot().camera?.id === CAM && t.getSnapshot().error === null, typed);
    check('lấy được nhật ký', (await t.exportDebugLog()) === 'file:///log.txt');

    const a = source.shoot();
    emit({ type: 'itemThumbnail', itemId: a.id, handle: { uri: 'file:///thumb.jpg', width: 160, height: 120, byteSize: 9 } });
    check('ảnh thu nhỏ lấp ô ngay', t.getSnapshot().localPreviews.get(a.id) === 'file:///thumb.jpg');
    await flush();
    check('ảnh thu nhỏ KHÔNG bị gửi lên máy chủ', server.requested.length === 0, server.requested);
    await clock.advance(1000);
    check('preview thật thay ảnh thu nhỏ', t.getSnapshot().localPreviews.get(a.id)?.startsWith('/shot-') === true);
    emit({ type: 'itemThumbnail', itemId: a.id, handle: { uri: 'file:///late.jpg', width: 160, height: 120, byteSize: 9 } });
    check('ảnh thu nhỏ về muộn không đè preview', t.getSnapshot().localPreviews.get(a.id)?.startsWith('/shot-') === true);
    t.dispose();
  }

  console.log('\nTether: nhập ảnh có sẵn trên thẻ');
  {
    const { source, server, clock, make } = newTether({ existingItems: 5, pushPreview: false });
    // Biết sẵn kích thước thì hàng đợi không phải đo file, thứ không có trong Node.
    const fetchPreview = source.fetchPreview;
    source.fetchPreview = async (...x) => ({ ...(await fetchPreview(...x)), byteSize: 1000 });
    server.selected = 'managed';
    const ledger = createSessionLedger();
    let emits = 0;
    const t = make({ ledger, onChange: () => void emits++, isForeign: i => i.id.endsWith('-4') });
    t.start();
    await flush();
    check('chưa nối máy: báo lỗi chứ không trả thẻ trống',
      (await t.browseCard().then(() => '', e => (e as { code: string }).code)) === 'connectionLost');
    await t.connect(CAM);
    await flush();
    const live = source.shoot();
    await clock.advance(1000);

    const card = await t.browseCard();
    check('liệt kê đủ, mới nhất trước', card.length === 6 && card[0]!.item.id === live.id, card.map(c => c.item.id));
    check('nói rõ ảnh nào đã có, ảnh nào của buổi khác', card.map(c => c.status).join() === 'here,elsewhere,new,new,new,new');
    check('chỉ xem thôi thì chưa nhập gì', server.ids('s1').length === 1);

    const [a, b] = card.filter(c => c.status === 'new').map(c => c.item.id) as [string, string];
    emits = 0;
    check('nhập đúng số đã chọn, bỏ id lạ', t.importItems([a, b, live.id, 'khong-co']) === 2);
    const quiet = emits;
    await flush();
    await clock.advance(1000);
    check('chỉ ảnh đã chọn lên máy chủ', server.ids('s1').sort().join() === [a, b, live.id].sort().join());
    check('ảnh nhập có preview và được tải lên', t.getSnapshot().localPreviews.has(a) && server.confirmed.length === 3);
    check('nhập cả loạt không vẽ lại từng tấm', quiet <= 4, quiet);
    check('nhập lại không nhân đôi', t.importItems([a]) === 0);

    source.drop();
    check('mất kết nối: danh sách cũ không dùng được nữa', t.importItems([card[4]!.item.id]) === 0);
    await flush();
    await clock.advance(5000);
    check('nối lại: ảnh KHÔNG chọn vẫn ở ngoài', server.ids('s1').length === 3, server.ids('s1'));
    t.dispose();
  }
  {
    // Rớt khi thẻ chưa duyệt xong lần đầu, sau khi đã nhập một tấm từ hôm qua: tấm đó
    // không được thành mốc để kéo cả ảnh hôm qua của khách khác vào.
    const { source, server, clock, make } = newTether({ existingItems: 4 });
    const real = source.listItems;
    const t = make();
    t.start();
    await flush();
    source.listItems = async () => {
      throw Object.assign(new Error('x'), { code: 'storageReadFailed' });
    };
    await t.connect(CAM);
    await flush();
    source.listItems = real;
    const oldest = (await t.browseCard()).at(-1)!.item.id;
    t.importItems([oldest]);
    source.drop();
    const live = source.shoot();
    await flush();
    await clock.advance(5000);
    check('ảnh nhập tay không thành mốc thời gian để nhặt ảnh', server.ids('s1').join() === oldest, server.ids('s1'));
    check('không đoán được thì nói ra', !!t.getSnapshot().error?.includes('thẻ'), { live: live.id, e: t.getSnapshot().error });
    t.dispose();
  }
  {
    const { make } = newTether({ capabilities: ['tetheredEvents'], existingItems: 2 });
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    check('máy không cho duyệt thẻ', (await t.browseCard().then(() => '', e => (e as { code: string }).code)) === 'unsupportedOperation');
    t.dispose();
  }
  {
    const { source, clock, make } = newTether({ pushPreview: false, battery: null });
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    const a = source.shoot();
    await flush();
    check('chưa có preview: chờ một nhịp', !t.getSnapshot().localPreviews.has(a.id));
    await clock.advance(1000);
    check('native không gửi thì tự đi lấy', t.getSnapshot().localPreviews.has(a.id));
    check('máy không báo pin thì để trống', t.getSnapshot().battery === undefined);
    t.dispose();
  }
  {
    const { source, clock, make } = newTether({ capabilities: ['tetheredEvents', 'storageBrowse'] });
    let fetched = 0;
    const real = source.fetchPreview;
    source.fetchPreview = (...a) => (fetched++, real(...a));
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    source.shoot();
    await clock.advance(60_000);
    check('phải tải cả RAW: không lén tải', fetched === 0);
    check('phải tải cả RAW: có báo cho giao diện', t.getSnapshot().previewNeedsFullDownload);
    await t.triggerShutter();
    check('không có remoteShutter: báo lỗi, không ném', t.getSnapshot().error !== null);
    t.dispose();
  }
  {
    const { source, clock, make } = newTether({ pushPreview: false });
    let fetched = 0;
    source.fetchPreview = async () => {
      fetched++;
      throw Object.assign(new Error('x'), { code: 'transferFailed' });
    };
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    source.shoot();
    await clock.advance(120_000);
    check('preview hỏng: thử vài lần rồi báo', fetched === 3 && t.getSnapshot().error !== null, fetched);
    t.dispose();
  }

  console.log('\nTether: mất kết nối');
  {
    const { source, server, clock, make } = newTether({ existingItems: 450 });
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    await flush();
    const first = source.shoot();
    await flush();

    source.drop('rút cáp');
    const lost = t.getSnapshot();
    check('mất kết nối: xoá trạng thái máy', lost.camera === null && lost.battery === undefined && lost.reconnecting);
    check('mất kết nối: nói rõ lý do', !!lost.error?.includes('rút cáp'));
    check('mất kết nối: ảnh đã có vẫn còn', lost.captured.length === 1);
    const missed = [source.shoot(), source.shoot()];

    await clock.advance(1000);
    const back = t.getSnapshot();
    check('tự nối lại', back.camera?.id === CAM && back.error === null);
    check(
      'nhặt lại đúng ảnh chụp lúc mất kết nối, qua nhiều trang',
      back.captured.map(i => i.id).join() === [missed[1]!.id, missed[0]!.id, first.id].join(),
      back.captured.map(i => i.id),
    );
    check('ảnh nhặt lại có preview', missed.every(m => back.localPreviews.has(m.id)));
    check('không ảnh nào trùng trên server', server.ids('s1').length === 3);

    source.drop();
    await clock.advance(1000);
    check('rớt lần nữa không nhân đôi ảnh', t.getSnapshot().captured.length === 3);
    t.dispose();
  }
  {
    const { source, clock, make } = newTether();
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    await flush();
    const real = source.connect;
    let tries = 0;
    source.connect = async () => {
      tries++;
      throw Object.assign(new Error('bận'), { code: 'cameraBusy' });
    };
    source.drop();
    await clock.advance(60_000);
    check('nối lại hỏng: thử tiếp có giãn cách', tries >= 4 && tries <= 9, tries);
    source.connect = real;
    await clock.advance(31_000);
    check('máy rảnh thì nối lại được', t.getSnapshot().camera?.id === CAM);

    await t.disconnect();
    await clock.advance(60_000);
    const s = t.getSnapshot();
    check('chủ động ngắt thì không tự nối lại', s.camera === null && !s.reconnecting && s.cameras.length === 1);
    t.dispose();
  }
  {
    // Rớt trước khi duyệt xong thẻ lần đầu: không được nhập nhầm ảnh cũ.
    const { source, clock, make } = newTether({ existingItems: 5 });
    const real = source.listItems;
    source.listItems = () => new Promise(() => {});
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    const live = source.shoot();
    source.drop();
    const missed = source.shoot();
    source.listItems = real;
    await clock.advance(1000);
    check(
      'chưa duyệt xong đã rớt: chỉ nhận ảnh sau mốc',
      t.getSnapshot().captured.map(i => i.id).join() === [missed.id, live.id].join(),
      t.getSnapshot().captured.map(i => i.id),
    );
    t.dispose();
  }
  {
    const { source, clock, make } = newTether({ capabilities: ['tetheredEvents'] });
    const t = make();
    t.start();
    await flush();
    await t.connect(CAM);
    await flush();
    check('không duyệt được thẻ: lần đầu im lặng', t.getSnapshot().error === null);
    source.drop();
    await clock.advance(1000);
    check('không duyệt được thẻ: nối lại thì nói rõ', !!t.getSnapshot().error?.includes('duyệt thẻ'));
    t.dispose();
  }

  console.log('\nTether: đổi buổi chụp và dọn dẹp');
  {
    const { source, server, clock, make } = newTether({ pushPreview: false });
    const l1 = createSessionLedger();
    const a = make({ ledger: l1 });
    a.start();
    await flush();
    await a.connect(CAM);
    await flush();

    // Để một lời gọi đang bay đúng lúc đổi buổi chụp.
    let release: (h: ImageHandle) => void = () => {};
    source.fetchPreview = () => new Promise(r => (release = r));
    const mine = source.shoot();
    await clock.advance(1000);
    let late = 0;
    a.dispose();
    const b = make({
      sessionId: 's2',
      isForeign: i => l1.entries.has(i.id),
      onChange: () => void late++,
    });
    b.start();
    release(handle('muon'));
    await clock.advance(1000);
    check('buổi mới trống', b.getSnapshot().captured.length === 0 && server.ids('s2').length === 0);
    check('buổi mới không tự nối máy của buổi cũ', b.getSnapshot().camera === null);
    check('kết quả về muộn bị bỏ', !l1.entries.get(mine.id)!.preview);

    await b.connect(CAM);
    await flush();
    const theirs = source.shoot();
    await flush();
    check('ảnh mới chỉ vào buổi mới', server.ids('s2').join() === theirs.id && server.ids('s1').join() === mine.id);
    b.dispose();
    check('không sót listener', source.listenerCount === 0, source.listenerCount);
    check('không sót lượt quét', !source.discovering);
    check('không sót hẹn giờ', clock.size === 0, clock.size);
    const n = late;
    source.shoot();
    await clock.advance(120_000);
    check('đóng rồi thì không còn cập nhật', late === n);
  }
  {
    // Đóng trong lúc đang nối dở: máy ảnh không được bị giữ lại.
    const { source, make } = newTether();
    let done: () => void = () => {};
    const released: string[] = [];
    const info = { id: CAM, capabilities: [] } as unknown as CameraInfo;
    source.connect = () => new Promise(r => (done = () => r(info)));
    source.disconnect = async id => void released.push(id);
    const a = make();
    a.start();
    await flush();
    void a.connect(CAM);
    a.dispose();
    done();
    await flush();
    check('nối xong sau khi đóng: nhả máy ra', released.length === 1);

    const b = make();
    b.start();
    void b.connect(CAM);
    b.dispose();
    const c = make({ sessionId: 's2' });
    c.start();
    done();
    await flush();
    check('buổi khác đã tiếp quản: không ngắt nhầm', released.length === 1);
    c.dispose();
  }
  {
    const { source, clock, make } = newTether();
    const ledger = createSessionLedger();
    const a = make({ ledger });
    a.start();
    await flush();
    await a.connect(CAM);
    await flush();
    a.dispose();
    const missed = source.shoot();
    const b = make({ ledger });
    b.start();
    await clock.advance(1000);
    check('quay lại buổi chụp: tự nối và nhặt ảnh bỏ lỡ', b.getSnapshot().captured[0]?.id === missed.id);
    b.dispose();
  }
  {
    const broken: CaptureSource = {
      ...createDemoCaptureSource({ latencyMs: 0 }),
      connect: async () => {
        throw Object.assign(new Error('Camera is busy'), { code: 'cameraBusy' });
      },
    };
    const { make, clock } = newTether();
    const t = make({ source: broken });
    t.start();
    await flush();
    await t.connect(CAM);
    const s = t.getSnapshot();
    check('lỗi hiện bằng tiếng Việt, không phải chuỗi SDK', !!s.error && !s.error.includes('busy'), s.error);
    check('nối hỏng lần đầu: vẫn chọn lại được', s.cameras.length === 1 && !s.reconnecting && clock.size === 0);
    t.dispose();
  }
}

async function cameraTests() {
  console.log('\nTether: đăng ký máy ảnh');
  const connected = async (register?: FakeServer['register']) => {
    const x = newTether();
    if (register) x.server.register = register;
    const ledger = createSessionLedger();
    const t = x.make({ ledger });
    t.start();
    await flush();
    await t.connect(CAM);
    await flush();
    return { ...x, t, ledger };
  };
  {
    const { source, server, t } = await connected();
    const a = source.shoot();
    await flush();
    const req = server.registered[0];
    check('nối máy là đăng ký, kèm khả năng', server.registered.length === 1 && !!req?.model && (req.capabilities?.length ?? 0) > 0, req);
    check('ảnh mang id do máy chủ cấp, không phải id của SDK', server.cameraIds.get(a.id) === 'srv-cam', server.cameraIds.get(a.id));
    await t.disconnect();
    await flush();
    await t.connect(CAM);
    await flush();
    check('nối lại cùng máy không đăng ký lại', server.registered.length === 1);
    t.dispose();
  }
  {
    const { source, server, t } = await connected(async () => {
      throw apiError(501, 'not_configured');
    });
    const a = source.shoot();
    await flush();
    check('đăng ký bị từ chối: ảnh vẫn lên, không kèm id', server.ids('s1').includes(a.id) && server.cameraIds.get(a.id) === undefined);
    source.shoot();
    await flush();
    check('bị từ chối thì không hỏi lại ở mỗi lô', server.registered.length === 1, server.registered.length);
    check('không báo lỗi cho người đang chụp', t.getSnapshot().error === null, t.getSnapshot().error);
    t.dispose();
  }
  {
    let up = false;
    const { source, server, t } = await connected(async () => {
      if (!up) throw offline();
      return { ID: 'srv-cam' };
    });
    up = true;
    const a = source.shoot();
    await flush();
    check('mất mạng lúc nối: lô ảnh kế tiếp đăng ký lại', server.cameraIds.get(a.id) === 'srv-cam', server.registered.length);
    t.dispose();
  }
  {
    const { source, server, clock, t } = await connected(() => new Promise(() => {}));
    const a = source.shoot();
    await flush();
    check('đang chờ id thì lô ảnh nán lại', !server.ids('s1').includes(a.id));
    await clock.advance(3000);
    check('đăng ký treo: ảnh vẫn lên sau vài giây', server.ids('s1').includes(a.id));
    t.dispose();
    check('không để sót hẹn giờ', clock.size === 0, clock.size);
  }
}

async function main() {
  await queueTests();
  await controllerTests();
  await cameraTests();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed === 0 ? 0 : 1);
}

main().catch(e => {
  console.error('\nLỗi không mong đợi:', e);
  process.exit(1);
});
