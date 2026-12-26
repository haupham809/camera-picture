/**
 * Kiểm thử adapter capture — chạy trong Node, không cần máy ảnh.
 *
 * Đây là bộ test có tỷ lệ "giá trị trên công sức" cao nhất của tầng capture:
 * thứ hỏng ở ranh giới native không phải logic phức tạp mà là sự trôi dạt giữa
 * hai bên — Swift đổi tên trường, thêm một loại sự kiện, đổi kiểu số. Loại lỗi
 * đó không làm gãy build, không crash, và chỉ lộ ra khi có máy ảnh cắm vào.
 *
 * Vì `createNativeCaptureSource` nhận `Spec` và emitter qua tham số, toàn bộ
 * logic đóng/mở gói kiểm thử được bằng đồ giả — không cần thiết bị iOS, không
 * cần license CascableCore.
 *
 * Chạy:
 *   cd preview && npx tsx capture-test.ts
 */

import {
  CAPTURE_EVENT_NAME,
  createNativeCaptureSource,
  decodeCameraInfo,
  decodeEvent,
  decodeItem,
  type NativeEventEmitterLike,
} from '@app/capture/createNativeCaptureSource';
import { readFileSync } from 'node:fs';
import { can, type CaptureErrorCode, type CaptureEvent } from '@app/capture/types';
import type { Spec } from '@app/capture/NativeCaptureSource';

let passed = 0;
let failed = 0;

/**
 * Mã lỗi của một `CaptureError`, hoặc `null` nếu đây là lỗi khác.
 *
 * Kiểm tra theo hình dạng chứ không bằng `instanceof` là chủ ý, và là hạn chế
 * của bộ chạy test chứ không phải của sản phẩm: `tsx` nạp `mobile/src` hai lần
 * — một bản ESM cho file test, một bản CJS cho cây phụ thuộc của adapter — nên
 * có hai lớp `CaptureError` khác nhau và `instanceof` luôn sai. Metro (app thật)
 * và Vite (bản xem trước) đều gói mỗi file đúng một lần, ở đó `instanceof` chạy
 * bình thường. Điều bộ test này cần khẳng định vẫn nguyên vẹn: lỗi ném ra mang
 * đúng `code` ổn định để giao diện rẽ nhánh.
 */
function captureCode(e: unknown): CaptureErrorCode | null {
  const o = e as { name?: unknown; code?: unknown } | null;
  if (!o || o.name !== 'CaptureError' || typeof o.code !== 'string') return null;
  return o.code as CaptureErrorCode;
}

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function expectThrows(name: string, fn: () => unknown, codeWanted: CaptureErrorCode = 'unknown') {
  try {
    fn();
    check(name, false, 'không ném lỗi');
  } catch (e) {
    const got = captureCode(e) ?? `không phải CaptureError: ${String(e)}`;
    check(name, got === codeWanted, `nhận ${got}, mong đợi ${codeWanted}`);
  }
}

async function expectRejects(
  name: string,
  fn: () => Promise<unknown>,
  codeWanted: CaptureErrorCode,
) {
  try {
    await fn();
    check(name, false, 'không ném lỗi');
  } catch (e) {
    const got = captureCode(e) ?? `không phải CaptureError: ${String(e)}`;
    check(name, got === codeWanted, `nhận ${got}, mong đợi ${codeWanted}`);
  }
}

// --- Đồ giả -----------------------------------------------------------------

/**
 * Emitter giả, ghi lại số đăng ký đang mở.
 *
 * Số đăng ký là thứ đáng kiểm tra chứ không phải chi tiết cài đặt: phía Swift
 * `startObserving`/`stopObserving` đếm theo nó, và một đăng ký bị rò sẽ giữ máy
 * ảnh ở trạng thái đang gửi sự kiện sau khi màn hình đã đóng.
 */
class FakeEmitter implements NativeEventEmitterLike {
  subscriptions = 0;
  private listeners = new Set<(payload: unknown) => void>();

  addListener(eventName: string, listener: (payload: unknown) => void) {
    if (eventName !== CAPTURE_EVENT_NAME) throw new Error(`tên sự kiện lạ: ${eventName}`);
    this.listeners.add(listener);
    this.subscriptions++;
    return {
      remove: () => {
        if (this.listeners.delete(listener)) this.subscriptions--;
      },
    };
  }

  emit(payload: unknown) {
    for (const l of [...this.listeners]) l(payload);
  }
}

const CAMERA = {
  id: 'cam-1',
  manufacturer: 'Nikon',
  model: 'Z6III',
  firmwareVersion: '1.10',
  transport: 'usb',
  capabilities: ['remoteShutter', 'liveView', 'previewWithoutFullDownload'],
};

const ITEM = {
  id: 'DSC_0001',
  filename: 'DSC_0001.NEF',
  format: 'NEF',
  byteSize: 55 * 1024 * 1024,
  capturedAt: '2026-09-08T09:00:00Z',
  isRaw: true,
  hasEmbeddedPreview: true,
};

const HANDLE = { uri: 'file:///tmp/DSC_0001.jpg', width: 1620, height: 1080, byteSize: 240_000 };

/** `Spec` giả: ghi lại lời gọi và trả sẵn kết quả. */
class FakeSpec {
  calls: Array<{ name: string; args: unknown[] }> = [];
  results: Record<string, unknown> = {};
  rejectWith: Record<string, unknown> = {};

  private record(name: string, ...args: unknown[]) {
    this.calls.push({ name, args });
  }

  private settle(name: string): Promise<never> | Promise<unknown> {
    const rejection = this.rejectWith[name];
    if (rejection !== undefined) return Promise.reject(rejection);
    return Promise.resolve(this.results[name]);
  }

  argsOf(name: string): unknown[] | null {
    return this.calls.find((c) => c.name === name)?.args ?? null;
  }

  countOf(name: string): number {
    return this.calls.filter((c) => c.name === name).length;
  }

  startDiscovery() {
    this.record('startDiscovery');
  }
  stopDiscovery() {
    this.record('stopDiscovery');
  }
  connect(cameraId: string) {
    this.record('connect', cameraId);
    return this.settle('connect') as Promise<Object>;
  }
  disconnect(cameraId: string) {
    this.record('disconnect', cameraId);
    return this.settle('disconnect') as Promise<void>;
  }
  listItems(cameraId: string, after: string, limit: number) {
    this.record('listItems', cameraId, after, limit);
    return this.settle('listItems') as Promise<Object[]>;
  }
  discoveryOptions() {
    this.record('discoveryOptions');
    return this.settle('discoveryOptions') as Promise<Object>;
  }
  addCamera(address: string) {
    this.record('addCamera', address);
    return this.settle('addCamera') as Promise<Object>;
  }
  exportDebugLog() {
    this.record('exportDebugLog');
    return this.settle('exportDebugLog') as Promise<string>;
  }
  fetchPreview(cameraId: string, itemId: string) {
    this.record('fetchPreview', cameraId, itemId);
    return this.settle('fetchPreview') as Promise<Object>;
  }
  fetchOriginal(cameraId: string, itemId: string) {
    this.record('fetchOriginal', cameraId, itemId);
    return this.settle('fetchOriginal') as Promise<Object>;
  }
  triggerShutter(cameraId: string) {
    this.record('triggerShutter', cameraId);
    return this.settle('triggerShutter') as Promise<Object>;
  }
  startLiveView(cameraId: string) {
    this.record('startLiveView', cameraId);
    return this.settle('startLiveView') as Promise<void>;
  }
  stopLiveView(cameraId: string) {
    this.record('stopLiveView', cameraId);
    return this.settle('stopLiveView') as Promise<void>;
  }
  readSettings(cameraId: string) {
    this.record('readSettings', cameraId);
    return this.settle('readSettings') as Promise<Object>;
  }
  writeSetting(cameraId: string, key: string, valueJson: string) {
    this.record('writeSetting', cameraId, key, valueJson);
    return this.settle('writeSetting') as Promise<void>;
  }
  addListener() {}
  removeListeners() {}
}

function newSource() {
  const spec = new FakeSpec();
  const emitter = new FakeEmitter();
  // `as unknown as Spec`: FakeSpec cài đủ bề mặt được dùng, chỉ thiếu phần
  // TurboModule mà adapter không đụng tới.
  return { spec, emitter, src: createNativeCaptureSource(spec as unknown as Spec, emitter) };
}

/**
 * Lỗi giống hệt thứ `RCTPromiseRejectBlock` dựng lên phía React Native: một
 * `Error` thường, có thêm trường `code` là chuỗi.
 */
function nativeReject(code: string, message: string) {
  return Object.assign(new Error(message), { code });
}

// --- Test -------------------------------------------------------------------

async function main() {
  console.log('Giải mã');

  const cam = decodeCameraInfo(CAMERA);
  check('giải mã camera giữ nguyên model', cam.model === 'Z6III', cam.model);
  check('firmwareVersion tuỳ chọn được giữ', cam.firmwareVersion === '1.10');
  check('capability đọc được bằng can()', can(cam, 'liveView'));

  const camNoFirmware = decodeCameraInfo({ ...CAMERA, firmwareVersion: undefined });
  check('thiếu firmwareVersion là hợp lệ', camNoFirmware.firmwareVersion === undefined);

  // Bản native mới hơn bundle JavaScript là chuyện bình thường. Nếu capability lạ
  // làm hỏng giải mã, app cũ sẽ không kết nối được máy ảnh sau khi cập nhật native.
  const camNewer = decodeCameraInfo({
    ...CAMERA,
    capabilities: [...CAMERA.capabilities, 'focusStacking'],
  });
  check('capability lạ bị bỏ qua, không ném', camNewer.capabilities.length === 3);

  expectThrows('transport lạ thì ném', () => decodeCameraInfo({ ...CAMERA, transport: 'bluetooth' }));
  expectThrows('thiếu id thì ném', () => decodeCameraInfo({ ...CAMERA, id: undefined }));
  expectThrows('camera không phải object thì ném', () => decodeCameraInfo(null));

  try {
    decodeCameraInfo({ ...CAMERA, model: 42 });
    check('thông báo lỗi chỉ đúng trường', false, 'không ném lỗi');
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    check('thông báo lỗi chỉ đúng trường', msg.includes('camera.model'), msg);
  }

  const item = decodeItem(ITEM);
  check('giải mã item giữ nguyên byteSize', item.byteSize === ITEM.byteSize);

  // Nikon thêm định dạng theo từng đời máy — đuôi lạ phải rơi về `unknown` chứ
  // không được làm hỏng cả lượt duyệt thẻ.
  const odd = decodeItem({ ...ITEM, format: 'NRW2' });
  check('định dạng lạ thành unknown', odd.format === 'unknown', odd.format);

  expectThrows('byteSize là NaN thì ném', () => decodeItem({ ...ITEM, byteSize: NaN }));
  expectThrows('byteSize âm thì ném', () => decodeItem({ ...ITEM, byteSize: -1 }));
  expectThrows('byteSize dạng chuỗi thì ném', () => decodeItem({ ...ITEM, byteSize: '55' }));
  expectThrows('isRaw dạng chuỗi thì ném', () => decodeItem({ ...ITEM, isRaw: 'true' }));

  console.log('\nGiải mã sự kiện');

  const connected = decodeEvent({ type: 'cameraConnected', camera: CAMERA });
  check('cameraConnected mang camera', connected?.type === 'cameraConnected');

  const captured = decodeEvent({ type: 'itemCaptured', item: ITEM, preview: HANDLE });
  check(
    'itemCaptured mang preview',
    captured?.type === 'itemCaptured' && captured.preview?.uri === HANDLE.uri,
  );

  // Preview tới sau là luồng bình thường: giao diện hiện chỗ trống rồi điền sau.
  const capturedBare = decodeEvent({ type: 'itemCaptured', item: ITEM });
  check(
    'itemCaptured không preview vẫn hợp lệ',
    capturedBare?.type === 'itemCaptured' && capturedBare.preview === undefined,
  );

  check('cameraDiscovered không đi qua subscribe', decodeEvent({ type: 'cameraDiscovered', camera: CAMERA }) === null);
  expectThrows('cameraDiscovered hỏng vẫn ném', () =>
    decodeEvent({ type: 'cameraDiscovered', camera: { ...CAMERA, transport: 'ir' } }),
  );

  const errEvent = decodeEvent({ type: 'error', code: 'khong-ton-tai', message: 'x' });
  check('mã lỗi lạ rơi về unknown', errEvent?.type === 'error' && errEvent.code === 'unknown');

  const progress = decodeEvent({
    type: 'transferProgress',
    itemId: 'i1',
    bytesTransferred: 10,
    bytesTotal: 100,
  });
  check('transferProgress giữ số', progress?.type === 'transferProgress' && progress.bytesTotal === 100);

  const thumb = decodeEvent({ type: 'itemThumbnail', itemId: 'i1', handle: HANDLE });
  check('itemThumbnail mang ảnh', thumb?.type === 'itemThumbnail' && thumb.handle.uri === HANDLE.uri);

  // Mã Swift gửi mà TypeScript không biết sẽ thành "lỗi không xác định" mà không ai hay.
  const swift = readFileSync(new URL('../mobile/ios/CaptureSource/CameraBackend.swift', import.meta.url), 'utf8');
  const codes = [...swift.split('enum CaptureErrorCode')[1]!.split('\n}')[0]!.matchAll(/^ {4}case (\w+)$/gm)].map((m) => m[1]!);
  const lost = codes.filter((code) => {
    const e = decodeEvent({ type: 'error', code, message: 'x' });
    return e?.type !== 'error' || e.code !== code;
  });
  check('mọi mã lỗi của Swift đều có bên TypeScript', codes.length >= 12 && lost.length === 0, `${codes.length} mã, thiếu ${lost}`);

  expectThrows('loại sự kiện lạ thì ném', () => decodeEvent({ type: 'somethingNew' }));

  console.log('\nĐăng ký sự kiện');

  {
    const { emitter, src } = newSource();
    const seen: CaptureEvent[] = [];
    const off1 = src.subscribe((e) => seen.push(e));
    const off2 = src.subscribe((e) => seen.push(e));

    check('nhiều listener chỉ mở một đăng ký native', emitter.subscriptions === 1, `${emitter.subscriptions}`);

    emitter.emit({ type: 'cameraConnected', camera: CAMERA });
    check('mọi listener đều nhận sự kiện', seen.length === 2, `${seen.length}`);

    off1();
    check('gỡ một listener chưa đóng đăng ký native', emitter.subscriptions === 1);
    off1();
    check('gỡ hai lần không ảnh hưởng listener còn lại', emitter.subscriptions === 1);

    off2();
    check('listener cuối rời đi thì đóng đăng ký native', emitter.subscriptions === 0);
  }

  {
    // Màn hình tự đóng khi nhận `cameraDisconnected` — tức là listener huỷ đăng
    // ký ngay trong lúc đang phát sự kiện. Sửa Set đang lặp là lỗi rất khó tái hiện.
    const { emitter, src } = newSource();
    let count = 0;
    const off = src.subscribe(() => {
      count++;
      off();
    });
    src.subscribe(() => {
      count++;
    });
    emitter.emit({ type: 'cameraDisconnected', cameraId: 'cam-1', reason: 'rút cáp' });
    check('huỷ đăng ký giữa lúc phát sự kiện không mất listener', count === 2, `${count}`);
  }

  {
    // Nguyên tắc 3: sự kiện hỏng phải nhìn thấy được. Bỏ im lặng nghĩa là một
    // tấm ảnh biến mất giữa buổi chụp mà không ai biết vì sao.
    const { emitter, src } = newSource();
    const seen: CaptureEvent[] = [];
    src.subscribe((e) => seen.push(e));
    emitter.emit({ type: 'itemCaptured', item: { ...ITEM, id: undefined } });
    check(
      'sự kiện hỏng thành sự kiện error',
      seen.length === 1 && seen[0].type === 'error',
      JSON.stringify(seen),
    );
  }

  console.log('\nTìm máy ảnh');

  {
    const { spec, emitter, src } = newSource();
    const found: string[] = [];
    const stop = src.startDiscovery((c) => found.push(c.id));

    check('startDiscovery gọi xuống native', spec.countOf('startDiscovery') === 1);

    emitter.emit({ type: 'cameraDiscovered', camera: CAMERA });
    check('máy ảnh tìm thấy đi ra qua callback', found.length === 1 && found[0] === 'cam-1');

    // Sự kiện của phiên làm việc không được lọt vào callback tìm máy.
    emitter.emit({ type: 'cameraConnected', camera: CAMERA });
    check('sự kiện khác không lọt vào callback tìm máy', found.length === 1);

    // Một máy ảnh có payload hỏng không được làm chết cả vòng quét.
    emitter.emit({ type: 'cameraDiscovered', camera: { ...CAMERA, id: undefined } });
    emitter.emit({ type: 'cameraDiscovered', camera: { ...CAMERA, id: 'cam-2' } });
    check('máy hỏng payload không chặn máy sau', found.length === 2 && found[1] === 'cam-2');

    stop();
    check('huỷ gọi stopDiscovery', spec.countOf('stopDiscovery') === 1);
    check('huỷ đóng đăng ký native', emitter.subscriptions === 0);
    stop();
    check('huỷ hai lần không gọi stopDiscovery hai lần', spec.countOf('stopDiscovery') === 1);
  }

  console.log('\nGọi phương thức');

  {
    const { spec, src } = newSource();
    spec.results.connect = CAMERA;
    const c = await src.connect('cam-1');
    check('connect giải mã CameraInfo', c.id === 'cam-1' && c.transport === 'usb');

    spec.results.listItems = [ITEM, { ...ITEM, id: 'DSC_0002' }];
    const items = await src.listItems('cam-1');
    check('listItems giải mã cả mảng', items.length === 2 && items[1].id === 'DSC_0002');

    // Một trang có thể dài 200 ảnh: lỗi không nói ảnh thứ mấy thì không lần ra được.
    spec.results.listItems = [ITEM, { ...ITEM, filename: 7 }];
    const broken = await src.listItems('cam-1').then(
      () => '',
      (e: unknown) => String((e as Error).message),
    );
    check('phần tử hỏng trong listItems được chỉ đúng vị trí', broken.includes('items[1].filename'), broken);
    check(
      'không truyền con trỏ thì gửi chuỗi rỗng và cỡ trang mặc định',
      JSON.stringify(spec.argsOf('listItems')) === JSON.stringify(['cam-1', '', 200]),
      JSON.stringify(spec.argsOf('listItems')),
    );

    spec.results.triggerShutter = ITEM;
    const shot = await src.triggerShutter('cam-1');
    check('triggerShutter giải mã item', shot.filename === 'DSC_0001.NEF');

    spec.results.readSettings = { iso: 400, aperture: 'f/1.8' };
    const settings = await src.readSettings('cam-1');
    check('readSettings trả object nguyên vẹn', settings.iso === 400);

    await src.writeSetting('cam-1', 'iso', 800);
    check(
      'writeSetting mã hoá giá trị thành JSON',
      JSON.stringify(spec.argsOf('writeSetting')) === JSON.stringify(['cam-1', 'iso', '800']),
      JSON.stringify(spec.argsOf('writeSetting')),
    );

    await expectRejects(
      'giá trị không mã hoá được JSON bị chặn tại chỗ',
      () => src.writeSetting('cam-1', 'iso', () => 1),
      'unsupportedOperation',
    );
    check('giá trị hỏng không gửi xuống native', spec.countOf('writeSetting') === 1);
  }

  {
    const { spec, src } = newSource();

    // Mã lỗi của SDK phải tới giao diện nguyên vẹn: giao diện rẽ nhánh theo mã,
    // không bao giờ theo chuỗi tiếng Anh.
    spec.rejectWith.connect = nativeReject('cameraBusy', 'Camera is busy');
    await expectRejects('lỗi native giữ nguyên mã', () => src.connect('cam-1'), 'cameraBusy');

    spec.rejectWith.disconnect = nativeReject('connectionLost', 'gone');
    await expectRejects('lỗi của promise void cũng được ánh xạ', () => src.disconnect('cam-1'), 'connectionLost');

    spec.rejectWith.startLiveView = nativeReject('unsupportedOperation', 'no live view');
    await expectRejects('startLiveView ánh xạ lỗi', () => src.startLiveView('cam-1'), 'unsupportedOperation');

    spec.rejectWith.fetchPreview = nativeReject('storageReadFailed', 'card error');
    try {
      await src.fetchPreview('cam-1', 'DSC_0001');
      check('lỗi tải preview mang theo itemId', false, 'không ném lỗi');
    } catch (e) {
      const itemId = (e as { itemId?: unknown }).itemId;
      check(
        'lỗi tải preview mang theo itemId',
        captureCode(e) === 'storageReadFailed' && itemId === 'DSC_0001',
        `code=${captureCode(e)} itemId=${String(itemId)}`,
      );
    }

    // Lỗi không phải của SDK (JS ném ở đâu đó trong cầu) vẫn phải là CaptureError.
    spec.rejectWith.triggerShutter = new Error('lỗi trần');
    await expectRejects('lỗi không có mã rơi về unknown', () => src.triggerShutter('cam-1'), 'unknown');

    // Native trả đúng promise nhưng payload sai — vẫn phải là CaptureError chứ
    // không phải TypeError ở màn hình nào đó phía sau.
    spec.results.fetchOriginal = { uri: 'file:///x', width: 'to' };
    await expectRejects('payload trả về sai kiểu thành CaptureError', () => src.fetchOriginal('cam-1', 'i1'), 'unknown');
  }

  console.log('\nNhập địa chỉ và nhật ký');

  {
    const { spec, src } = newSource();
    spec.results.discoveryOptions = { manualAddress: true, debugLog: false };
    check('đọc được khả năng của đường capture', (await src.discoveryOptions!()).manualAddress === true);
    spec.results.addCamera = { ...CAMERA, id: 'ptpip:host:192.168.1.1:15740', capabilities: [] };
    const added = await src.addCamera!('192.168.1.1');
    check('addCamera trả máy để nối', added.id.endsWith('192.168.1.1:15740') && spec.argsOf('addCamera')?.[0] === '192.168.1.1');
    spec.rejectWith.addCamera = Object.assign(new Error('x'), { code: 'cameraUnreachable' });
    await expectRejects('địa chỉ hỏng giữ nguyên mã lỗi', () => src.addCamera!('x'), 'cameraUnreachable');
    spec.results.exportDebugLog = 'file:///tmp/log.txt';
    check('nhật ký là một URI', (await src.exportDebugLog!()) === 'file:///tmp/log.txt');
  }

  console.log('\nTiến độ tải');

  {
    const { spec, emitter, src } = newSource();
    let resolveFetch: ((v: unknown) => void) | null = null;
    spec.results.fetchOriginal = new Promise((r) => {
      resolveFetch = r;
    });

    const seen: number[] = [];
    const pending = src.fetchOriginal('cam-1', 'i1', {
      onProgress: (done) => seen.push(done),
    });

    emitter.emit({ type: 'transferProgress', itemId: 'i1', bytesTransferred: 10, bytesTotal: 100 });
    // Hai file tải song song sẽ trộn lẫn tiến độ nếu không lọc theo itemId.
    emitter.emit({ type: 'transferProgress', itemId: 'i2', bytesTransferred: 50, bytesTotal: 100 });
    emitter.emit({ type: 'transferProgress', itemId: 'i1', bytesTransferred: 90, bytesTotal: 100 });

    check('chỉ nhận tiến độ của đúng file', JSON.stringify(seen) === JSON.stringify([10, 90]), JSON.stringify(seen));

    resolveFetch!(HANDLE);
    const handle = await pending;
    check('fetchOriginal giải mã handle', handle.uri === HANDLE.uri);
    check('tải xong thì gỡ đăng ký tiến độ', emitter.subscriptions === 0, `${emitter.subscriptions}`);
  }

  {
    // Tải hỏng cũng phải gỡ đăng ký — nếu không, mỗi lần thử lại sẽ để lại một
    // listener, và sau vài lần thất bại thanh tiến độ nhảy loạn.
    const { spec, emitter, src } = newSource();
    spec.rejectWith.fetchOriginal = nativeReject('transferFailed', 'timeout');
    await expectRejects(
      'tải hỏng ném lỗi đúng mã',
      () => src.fetchOriginal('cam-1', 'i1', { onProgress: () => {} }),
      'transferFailed',
    );
    check('tải hỏng vẫn gỡ đăng ký tiến độ', emitter.subscriptions === 0, `${emitter.subscriptions}`);
  }

  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed === 0 ? 0 : 1);
}

main().catch((e) => {
  console.error('\nLỗi không mong đợi:', e);
  process.exit(1);
});
