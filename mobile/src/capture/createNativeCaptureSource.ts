import type { Spec } from './NativeCaptureSource';
import {
  CaptureError,
  type CameraCapability,
  type CameraInfo,
  type CaptureErrorCode,
  type CaptureEvent,
  type CaptureItemRef,
  type CaptureSource,
  type ImageFormat,
  type ImageHandle,
  type Transport,
} from './types';

/**
 * Adapter giữa Turbo Module (kiểu nghèo) và `CaptureSource` (kiểu giàu).
 *
 * Tầng này tồn tại vì codegen của React Native chỉ cho phép `Object` và
 * `Object[]` đi qua cầu: mọi thứ tới từ native thực chất là `unknown` ở đây, kể
 * cả khi spec ghi là `Object`. Nếu ép kiểu thẳng bằng `as CameraInfo`, một sai
 * lệch giữa Swift và TypeScript — đổi tên trường, thiếu trường, số thành chuỗi —
 * sẽ không lộ ra tại ranh giới mà lộ ra sau đó vài màn hình, dưới dạng
 * `undefined` rất khó truy. Ranh giới này là chỗ DUY NHẤT kiểm tra, nên ở đây
 * kiểm tra thật chứ không đoán.
 *
 * Ba nguyên tắc, theo đúng thứ tự ưu tiên:
 *
 *   1. Trường sai hoặc thiếu là LỖI của native, ném ra ngay. Cho một
 *      `CaptureItemRef` không có `id` chạy tiếp chỉ dời sự cố đi chỗ khác.
 *   2. Giá trị enum LẠ thì bỏ qua, không ném — bản native mới hơn bundle
 *      JavaScript là chuyện bình thường, và một capability chưa biết chỉ đơn giản
 *      là tính năng mà bundle này không dùng được.
 *   3. Sự kiện hỏng biến thành sự kiện `error`, không im lặng bỏ đi. Một tấm ảnh
 *      biến mất không lời giải thích là thứ tệ nhất có thể xảy ra giữa buổi chụp.
 */

/** Tên sự kiện native. Phải khớp `supportedEvents()` trong CaptureSourceModule.swift. */
export const CAPTURE_EVENT_NAME = 'captureEvent';

export interface EventSubscription {
  remove(): void;
}

/**
 * Phần `NativeEventEmitter` mà adapter thật sự dùng.
 *
 * Khai báo hẹp như vậy để test chạy được trong Node mà không cần React Native:
 * bộ kiểm thử truyền vào một emitter giả và một `Spec` giả, nên toàn bộ logic
 * đóng/mở gói kiểm thử được không cần thiết bị, không cần máy ảnh, không cần
 * license SDK.
 */
export interface NativeEventEmitterLike {
  addListener(eventName: string, listener: (payload: unknown) => void): EventSubscription;
}

/**
 * Số mục lấy mỗi lần duyệt thẻ khi phía gọi không nói rõ.
 *
 * 200 là thoả hiệp: đủ lớn để lấp đầy vài màn hình lưới trong một vòng, đủ nhỏ
 * để chuyến đi đầu tiên tới máy ảnh không mất vài giây trên WiFi.
 */
const DEFAULT_PAGE_SIZE = 200;

const CAPABILITIES: ReadonlySet<string> = new Set<CameraCapability>([
  'remoteShutter',
  'liveView',
  'settingsRead',
  'settingsWrite',
  'tetheredEvents',
  'storageBrowse',
  'previewWithoutFullDownload',
  'videoRecord',
]);

const FORMATS: ReadonlySet<string> = new Set<ImageFormat>([
  'NEF',
  'NRW',
  'JPEG',
  'HEIF',
  'TIFF',
  'MOV',
  'MP4',
]);

const ERROR_CODES: ReadonlySet<string> = new Set<CaptureErrorCode>([
  'permissionDenied',
  'cameraBusy',
  'connectionLost',
  'unsupportedOperation',
  'storageReadFailed',
  'transferFailed',
  'licenseInvalid',
  'localNetworkDenied',
  'cameraUnreachable',
  'pairingRejected',
  'deviceStorageFull',
  'unknown',
]);

const TRANSPORTS: ReadonlySet<string> = new Set<Transport>(['usb', 'wifi']);

// MARK: - Giải mã

/**
 * Lỗi giải mã mang mã `unknown`.
 *
 * Cố ý không thêm mã riêng kiểu `decodeFailed`: `CaptureErrorCode` là hợp đồng
 * để GIAO DIỆN rẽ nhánh, mà giao diện không làm gì khác được với một payload
 * hỏng ngoài việc báo lỗi. Chi tiết dành cho lập trình viên nằm ở `message`.
 */
function bad(path: string, detail: string): never {
  throw new CaptureError('unknown', `payload native không hợp lệ tại ${path}: ${detail}`);
}

function describe(v: unknown): string {
  if (v === null) return 'null';
  if (Array.isArray(v)) return 'array';
  return typeof v;
}

function asObject(value: unknown, path: string): Record<string, unknown> {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    bad(path, `mong đợi object, nhận ${describe(value)}`);
  }
  return value as Record<string, unknown>;
}

function asArray(value: unknown, path: string): unknown[] {
  if (!Array.isArray(value)) bad(path, `mong đợi mảng, nhận ${describe(value)}`);
  return value;
}

function str(o: Record<string, unknown>, key: string, path: string): string {
  const v = o[key];
  if (typeof v !== 'string' || v === '') {
    bad(`${path}.${key}`, `mong đợi chuỗi khác rỗng, nhận ${describe(v)}`);
  }
  return v;
}

function optStr(o: Record<string, unknown>, key: string, path: string): string | undefined {
  const v = o[key];
  if (v === undefined || v === null) return undefined;
  if (typeof v !== 'string') bad(`${path}.${key}`, `mong đợi chuỗi, nhận ${describe(v)}`);
  return v;
}

/**
 * Số hữu hạn, không âm.
 *
 * Dùng `Number.isFinite` chứ không chỉ `typeof === 'number'`: `NaN` lọt qua phép
 * thử typeof rồi lan vào mọi phép tính tiến độ tải, biến thanh progress thành
 * `NaN%` mà không ai lần ra được nó bắt đầu từ đâu.
 */
function num(o: Record<string, unknown>, key: string, path: string): number {
  const v = o[key];
  if (typeof v !== 'number' || !Number.isFinite(v) || v < 0) {
    bad(`${path}.${key}`, `mong đợi số không âm, nhận ${describe(v)}`);
  }
  return v;
}

function bool(o: Record<string, unknown>, key: string, path: string): boolean {
  const v = o[key];
  if (typeof v !== 'boolean') bad(`${path}.${key}`, `mong đợi boolean, nhận ${describe(v)}`);
  return v;
}

export function decodeCameraInfo(value: unknown, path = 'camera'): CameraInfo {
  const o = asObject(value, path);
  const transport = str(o, 'transport', path);
  if (!TRANSPORTS.has(transport)) {
    // Transport lạ KHÔNG được bỏ qua như capability lạ: nó quyết định ứng xử về
    // tốc độ ở tầng trên (qua WiFi thì phải cảnh báo trước khi tải nguyên bản),
    // và đoán sai còn tệ hơn là không kết nối được.
    bad(`${path}.transport`, `giá trị lạ ${JSON.stringify(transport)}`);
  }

  return {
    id: str(o, 'id', path),
    manufacturer: str(o, 'manufacturer', path),
    model: str(o, 'model', path),
    firmwareVersion: optStr(o, 'firmwareVersion', path),
    transport: transport as Transport,
    capabilities: decodeCapabilities(o.capabilities, `${path}.capabilities`),
  };
}

function decodeCapabilities(value: unknown, path: string): readonly CameraCapability[] {
  const raw = asArray(value, path);
  const out: CameraCapability[] = [];
  for (const entry of raw) {
    // Capability lạ bị bỏ qua chứ không làm hỏng cả lần kết nối: xem nguyên tắc 2
    // ở đầu file. Làm ngược lại nghĩa là một bản native mới hơn sẽ khiến app cũ
    // không kết nối được máy ảnh — hỏng nặng hơn nhiều so với thiếu một nút bấm.
    if (typeof entry === 'string' && CAPABILITIES.has(entry)) out.push(entry as CameraCapability);
  }
  return out;
}

export function decodeItem(value: unknown, path = 'item'): CaptureItemRef {
  const o = asObject(value, path);
  const format = str(o, 'format', path);
  return {
    id: str(o, 'id', path),
    filename: str(o, 'filename', path),
    // Đuôi file lạ là chuyện bình thường — Nikon thêm định dạng mới theo từng
    // đời máy. `unknown` là giá trị hợp lệ của `ImageFormat` đúng vì lý do này.
    format: (FORMATS.has(format) ? format : 'unknown') as ImageFormat,
    byteSize: num(o, 'byteSize', path),
    capturedAt: str(o, 'capturedAt', path),
    isRaw: bool(o, 'isRaw', path),
    hasEmbeddedPreview: bool(o, 'hasEmbeddedPreview', path),
  };
}

export function decodeHandle(value: unknown, path = 'handle'): ImageHandle {
  const o = asObject(value, path);
  return {
    uri: str(o, 'uri', path),
    width: num(o, 'width', path),
    height: num(o, 'height', path),
    byteSize: num(o, 'byteSize', path),
  };
}

/**
 * Giải mã một payload sự kiện.
 *
 * Trả `null` cho `cameraDiscovered`: sự kiện đó đi ra bằng callback của
 * `startDiscovery`, không phải bằng `subscribe`. Lý do là ngữ nghĩa — "đang tìm
 * máy" là thao tác có bắt đầu và kết thúc, còn `subscribe` là dòng sự kiện của
 * cả phiên làm việc. Trộn hai thứ buộc mọi listener phải lọc bỏ sự kiện của
 * người khác.
 */
export function decodeEvent(value: unknown): CaptureEvent | null {
  const o = asObject(value, 'event');
  const type = str(o, 'type', 'event');

  switch (type) {
    case 'cameraDiscovered':
      // Vẫn giải mã để payload hỏng lộ ra thành lỗi, rồi mới bỏ đi.
      decodeCameraInfo(o.camera, 'event.camera');
      return null;

    case 'cameraConnected':
      return { type, camera: decodeCameraInfo(o.camera, 'event.camera') };

    case 'cameraDisconnected':
      return {
        type,
        cameraId: str(o, 'cameraId', 'event'),
        reason: optStr(o, 'reason', 'event') ?? 'không rõ',
      };

    case 'itemCaptured':
      return {
        type,
        item: decodeItem(o.item, 'event.item'),
        // Preview tới sau là luồng bình thường, không phải lỗi: xem chú thích
        // `didCapture` trong CameraBackend.swift.
        preview:
          o.preview === undefined || o.preview === null
            ? undefined
            : decodeHandle(o.preview, 'event.preview'),
      };

    case 'itemThumbnail':
      return {
        type,
        itemId: str(o, 'itemId', 'event'),
        handle: decodeHandle(o.handle, 'event.handle'),
      };

    case 'transferProgress':
      return {
        type,
        itemId: str(o, 'itemId', 'event'),
        bytesTransferred: num(o, 'bytesTransferred', 'event'),
        bytesTotal: num(o, 'bytesTotal', 'event'),
      };

    case 'liveViewFrame':
      return { type, handle: decodeHandle(o.handle, 'event.handle') };

    case 'settingsChanged':
      return { type, changed: asObject(o.changed, 'event.changed') };

    case 'error':
      return {
        type,
        code: toErrorCode(o.code),
        message: optStr(o, 'message', 'event') ?? 'lỗi không rõ',
        itemId: optStr(o, 'itemId', 'event'),
      };

    default:
      bad('event.type', `loại sự kiện lạ ${JSON.stringify(type)}`);
  }
}

function toErrorCode(value: unknown): CaptureErrorCode {
  return typeof value === 'string' && ERROR_CODES.has(value)
    ? (value as CaptureErrorCode)
    : 'unknown';
}

/**
 * Đưa lỗi bị promise native reject về `CaptureError`.
 *
 * `RCTPromiseRejectBlock` dựng một `Error` với trường `code` là chuỗi truyền từ
 * Swift — đó chính là `CaptureErrorCode.rawValue`. Ánh xạ ở đây nghĩa là toàn bộ
 * tầng trên chỉ gặp `CaptureError`, không bao giờ phải đọc `err.code` của React
 * Native hay so khớp chuỗi tiếng Anh của SDK.
 */
export function toCaptureError(err: unknown, itemId?: string): CaptureError {
  if (err instanceof CaptureError) return err;

  const o = typeof err === 'object' && err !== null ? (err as Record<string, unknown>) : {};
  const message = typeof o.message === 'string' && o.message !== '' ? o.message : String(err);
  return new CaptureError(toErrorCode(o.code), message, itemId);
}

// MARK: - Adapter

export function createNativeCaptureSource(
  spec: Spec,
  emitter: NativeEventEmitterLike,
): CaptureSource {
  /**
   * Một đăng ký native duy nhất, phát tán cho nhiều listener JavaScript.
   *
   * Không để mỗi listener tự `addListener` vào emitter, vì `startObserving` /
   * `stopObserving` phía Swift đếm theo số đăng ký: mở màn hình tether trong khi
   * lưới ảnh vẫn mở sẽ khiến cùng một cú bấm máy được xử lý hai lần, và mỗi khung
   * live view bị giải mã hai lần.
   */
  const listeners = new Set<(payload: unknown) => void>();
  let nativeSub: EventSubscription | null = null;

  function attach(listener: (payload: unknown) => void): () => void {
    listeners.add(listener);
    if (!nativeSub) {
      nativeSub = emitter.addListener(CAPTURE_EVENT_NAME, (payload) => {
        // Chụp lại danh sách trước khi lặp: một listener có quyền tự huỷ đăng ký
        // ngay trong lúc xử lý sự kiện (màn hình đóng khi nhận `cameraDisconnected`),
        // và sửa Set đang lặp là loại lỗi rất khó tái hiện.
        for (const l of [...listeners]) l(payload);
      });
    }

    let detached = false;
    return () => {
      // Huỷ hai lần phải vô hại: React gọi lại hàm dọn dẹp của effect khi
      // StrictMode bật, và một lần huỷ thừa sẽ gỡ nhầm đăng ký của người khác.
      if (detached) return;
      detached = true;
      listeners.delete(listener);
      if (listeners.size === 0 && nativeSub) {
        nativeSub.remove();
        nativeSub = null;
      }
    };
  }

  function subscribe(listener: (event: CaptureEvent) => void): () => void {
    return attach((payload) => {
      let event: CaptureEvent | null;
      try {
        event = decodeEvent(payload);
      } catch (err) {
        // Nguyên tắc 3: sự kiện hỏng vẫn phải nhìn thấy được. Ném ra ở đây sẽ nổ
        // trong lòng bộ phát sự kiện của React Native, nơi không ai bắt.
        event = { type: 'error', code: 'unknown', message: toCaptureError(err).message };
      }
      if (event) listener(event);
    });
  }

  async function call<T>(
    run: () => Promise<unknown>,
    decode: (raw: unknown) => T,
    itemId?: string,
  ): Promise<T> {
    let raw: unknown;
    try {
      raw = await run();
    } catch (err) {
      throw toCaptureError(err, itemId);
    }
    return decode(raw);
  }

  async function callVoid(run: () => Promise<void>): Promise<void> {
    try {
      await run();
    } catch (err) {
      throw toCaptureError(err);
    }
  }

  return {
    startDiscovery(onFound) {
      const detach = attach((payload) => {
        // Bọc trong try: một máy ảnh có payload hỏng không được làm chết cả vòng
        // quét, vì thường vẫn còn máy khác trong danh sách.
        try {
          const o = asObject(payload, 'event');
          if (o.type !== 'cameraDiscovered') return;
          onFound(decodeCameraInfo(o.camera, 'event.camera'));
        } catch {
          // Vẫn thấy được: cùng payload đó cũng đi qua `subscribe`, nơi nó trở
          // thành sự kiện `error`.
        }
      });

      spec.startDiscovery();

      let stopped = false;
      return () => {
        if (stopped) return;
        stopped = true;
        detach();
        spec.stopDiscovery();
      };
    },

    subscribe,

    connect(cameraId) {
      return call(() => spec.connect(cameraId), (raw) => decodeCameraInfo(raw));
    },

    disconnect(cameraId) {
      return callVoid(() => spec.disconnect(cameraId));
    },

    listItems(cameraId, opts) {
      // Chuỗi rỗng nghĩa là "từ đầu": codegen không nhận tham số chuỗi nullable.
      // Xem chú thích cùng nội dung trong CaptureSourceModule.swift.
      const after = opts?.after ?? '';
      const limit = opts?.limit ?? DEFAULT_PAGE_SIZE;
      return call(
        () => spec.listItems(cameraId, after, limit),
        (raw) => asArray(raw, 'items').map((entry, i) => decodeItem(entry, `items[${i}]`)),
      );
    },

    fetchPreview(cameraId, itemId) {
      return call(() => spec.fetchPreview(cameraId, itemId), (raw) => decodeHandle(raw), itemId);
    },

    fetchOriginal(cameraId, itemId, opts) {
      const onProgress = opts?.onProgress;
      // Tiến độ tới bằng SỰ KIỆN chứ không qua promise, nên phải nghe dòng sự
      // kiện trong lúc chờ và lọc đúng `itemId` — hai file tải song song sẽ trộn
      // lẫn tiến độ nếu không lọc.
      const detach = onProgress
        ? subscribe((event) => {
            if (event.type === 'transferProgress' && event.itemId === itemId) {
              onProgress(event.bytesTransferred, event.bytesTotal);
            }
          })
        : null;

      return call(
        () => spec.fetchOriginal(cameraId, itemId),
        (raw) => decodeHandle(raw),
        itemId,
      ).finally(() => detach?.());
    },

    triggerShutter(cameraId) {
      return call(() => spec.triggerShutter(cameraId), (raw) => decodeItem(raw));
    },

    startLiveView(cameraId) {
      return callVoid(() => spec.startLiveView(cameraId));
    },

    stopLiveView(cameraId) {
      return callVoid(() => spec.stopLiveView(cameraId));
    },

    readSettings(cameraId) {
      // Không kiểm tra từng khoá: tập thông số khác nhau giữa từng body và từng
      // SDK, nên ở đây chỉ khẳng định "là object". Màn hình nào dùng thông số nào
      // thì tự kiểm tra thông số đó.
      return call(() => spec.readSettings(cameraId), (raw) => asObject(raw, 'settings'));
    },

    async writeSetting(cameraId, key, value) {
      let json: string | undefined;
      try {
        json = JSON.stringify(value ?? null);
      } catch {
        json = undefined;
      }
      // Hai đường hỏng khác nhau, cùng một kết cục: cấu trúc vòng và BigInt thì
      // `JSON.stringify` NÉM, còn hàm và `symbol` thì nó trả về `undefined` một
      // cách lặng lẽ. Bỏ sót nhánh thứ hai sẽ gửi chuỗi "undefined" xuống native.
      if (typeof json !== 'string') {
        throw new CaptureError('unsupportedOperation', `giá trị của ${key} không mã hoá được JSON`);
      }
      await callVoid(() => spec.writeSetting(cameraId, key, json));
    },

    discoveryOptions() {
      return call(
        () => spec.discoveryOptions(),
        (raw) => {
          const o = asObject(raw, 'discoveryOptions');
          return {
            manualAddress: bool(o, 'manualAddress', 'discoveryOptions'),
            debugLog: bool(o, 'debugLog', 'discoveryOptions'),
          };
        },
      );
    },

    addCamera(address) {
      return call(() => spec.addCamera(address), (raw) => decodeCameraInfo(raw));
    },

    exportDebugLog() {
      return call(
        () => spec.exportDebugLog(),
        (raw) => str({ uri: raw }, 'uri', 'debugLog'),
      );
    },
  };
}
