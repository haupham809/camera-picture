import {
  CaptureError,
  type CameraCapability,
  type CameraInfo,
  type CaptureEvent,
  type CaptureItemRef,
  type CaptureSource,
  type ImageHandle,
} from './types';

/**
 * Máy ảnh giả viết bằng JavaScript, cho bản xem trước trên trình duyệt và test.
 *
 * KHÔNG phải tính năng của sản phẩm: app thật không được tự rơi về nó khi thiếu
 * module native, vì người dùng sẽ tưởng máy ảnh của họ đã kết nối. Trên thiết bị
 * iOS, vai trò tương ứng là MockBackend.swift.
 *
 * Bám sát hành vi của native, kể cả phần khó chịu: báo cú bấm máy trước rồi mới
 * gửi preview (tức là báo HAI lần cho một tấm), và ảnh chụp lúc mất kết nối chỉ
 * tìm lại được bằng cách duyệt thẻ.
 */

export interface DemoCaptureOptions {
  capabilities?: readonly CameraCapability[];
  /** Tự bấm máy đều đặn khi đang kết nối. 0 = chỉ chụp khi được bảo. */
  autoShootMs?: number;
  /** Trễ của tìm máy, kết nối và preview. 0 = trả lời ngay trong microtask. */
  latencyMs?: number;
  /** Mức pin; `null` = máy không báo pin. */
  battery?: number | null;
  /** Số ảnh có sẵn trên thẻ từ trước buổi chụp. */
  existingItems?: number;
  /** `false`: không tự gửi preview theo sau cú bấm máy. */
  pushPreview?: boolean;
  /** Giờ của máy ảnh, để test ra kết quả cố định. */
  now?: () => number;
}

export interface DemoCaptureSource extends CaptureSource {
  /**
   * Người dùng bấm nút trên thân máy. Chụp được cả khi mất kết nối — lúc đó ảnh
   * chỉ nằm trên thẻ, không có sự kiện nào.
   */
  shoot(): CaptureItemRef;
  /** Rớt kết nối đột ngột, như khi rút cáp. */
  drop(reason?: string): void;
  /** Số listener còn sống, để test phát hiện rò rỉ. */
  readonly listenerCount: number;
  readonly discovering: boolean;
}

const ALL: readonly CameraCapability[] = [
  'remoteShutter',
  'settingsRead',
  'tetheredEvents',
  'storageBrowse',
  'previewWithoutFullDownload',
];

const SHOT_IMAGES = 12;
let created = 0;

export function createDemoCaptureSource(opts: DemoCaptureOptions = {}): DemoCaptureSource {
  const {
    capabilities = ALL,
    autoShootMs = 0,
    latencyMs = 300,
    battery = 78,
    existingItems = 0,
    pushPreview = true,
    now = Date.now,
  } = opts;

  // Mỗi "thẻ nhớ" một tiền tố riêng. Id này trở thành `clientId` trên máy chủ, nên
  // nếu lần tải trang nào cũng bắt đầu lại từ 0 thì ảnh mới sẽ ghi đè ảnh cũ.
  const card = `demo-${now().toString(36)}-${++created}`;
  const camera: CameraInfo = {
    id: 'demo-camera',
    manufacturer: 'Demo',
    model: 'Máy ảnh giả lập',
    transport: 'wifi',
    capabilities,
  };

  const items: CaptureItemRef[] = [];
  const listeners = new Set<(e: CaptureEvent) => void>();
  let scans = 0;
  let connected = false;
  let shooting: ReturnType<typeof setInterval> | null = null;

  const emit = (e: CaptureEvent) => {
    for (const l of [...listeners]) l(e);
  };
  const wait = () =>
    latencyMs > 0 ? new Promise<void>(r => setTimeout(r, latencyMs)) : Promise.resolve();

  function record(at = now()): CaptureItemRef {
    const n = items.length;
    const item: CaptureItemRef = {
      id: `${card}-${n}`,
      filename: `DSC_${String(4000 + n).padStart(4, '0')}.NEF`,
      format: 'NEF',
      byteSize: 55 * 1024 * 1024,
      capturedAt: new Date(at).toISOString(),
      isRaw: true,
      hasEmbeddedPreview: true,
    };
    items.push(item);
    return item;
  }

  function preview(itemId: string): ImageHandle {
    const n = items.findIndex(i => i.id === itemId);
    if (n < 0) throw new CaptureError('storageReadFailed', 'không có ảnh này trên thẻ', itemId);
    return {
      uri: `/shot-${String(n % SHOT_IMAGES).padStart(2, '0')}.jpg`,
      width: 1620,
      height: 1080,
      // 0 = không biết: hàng đợi sẽ tự đo file. Ghi một con số bịa thì link tải
      // lên bị ký sai kích thước.
      byteSize: 0,
    };
  }

  function requireConnected(): void {
    if (!connected) throw new CaptureError('connectionLost', 'chưa kết nối máy ảnh giả lập');
  }

  function requireCapability(c: CameraCapability): void {
    requireConnected();
    if (!capabilities.includes(c)) throw new CaptureError('unsupportedOperation', `thiếu ${c}`);
  }

  function stopShooting(): void {
    if (shooting) clearInterval(shooting);
    shooting = null;
  }

  function shoot(): CaptureItemRef {
    const item = record();
    if (!connected) return item;
    emit({ type: 'itemCaptured', item });
    if (pushPreview && capabilities.includes('previewWithoutFullDownload')) {
      void wait().then(() => {
        if (connected) emit({ type: 'itemCaptured', item, preview: preview(item.id) });
      });
    }
    return item;
  }

  for (let i = 0; i < existingItems; i++) {
    // Từ hôm trước: ảnh có sẵn trên thẻ thường là của buổi khác.
    record(now() - 86_400_000 + i * 60_000);
  }

  return {
    startDiscovery(onFound) {
      scans++;
      let active = true;
      void wait().then(() => {
        if (active) onFound(camera);
      });
      return () => {
        if (!active) return;
        active = false;
        scans--;
      };
    },

    async connect(cameraId) {
      await wait();
      if (cameraId !== camera.id) throw new CaptureError('connectionLost', 'không tìm thấy máy');
      connected = true;
      stopShooting();
      if (autoShootMs > 0) shooting = setInterval(shoot, autoShootMs);
      return camera;
    },

    async disconnect() {
      connected = false;
      stopShooting();
    },

    subscribe(listener) {
      // Bọc lại để cùng một hàm đăng ký hai lần vẫn là hai đăng ký, như bản native.
      const l = (e: CaptureEvent) => listener(e);
      listeners.add(l);
      return () => void listeners.delete(l);
    },

    async listItems(_cameraId, page = {}) {
      requireCapability('storageBrowse');
      await wait();
      const start = page.after ? items.findIndex(i => i.id === page.after) + 1 : 0;
      return items.slice(start, start + (page.limit ?? 200));
    },

    async fetchPreview(_cameraId, itemId) {
      requireConnected();
      await wait();
      return preview(itemId);
    },

    async fetchOriginal(_cameraId, itemId) {
      throw new CaptureError('unsupportedOperation', 'máy giả lập không có file RAW', itemId);
    },

    async triggerShutter() {
      requireCapability('remoteShutter');
      return shoot();
    },

    async startLiveView() {
      requireCapability('liveView');
    },
    async stopLiveView() {},

    async readSettings() {
      requireCapability('settingsRead');
      const settings = { iso: 400, aperture: 'f/1.8', shutter: '1/200', focal: '85mm' };
      return battery === null ? settings : { ...settings, battery };
    },
    async writeSetting() {
      requireCapability('settingsWrite');
    },

    shoot,
    drop(reason = 'Mất kết nối Wi-Fi (giả lập)') {
      if (!connected) return;
      connected = false;
      stopShooting();
      emit({ type: 'cameraDisconnected', cameraId: camera.id, reason });
    },
    get listenerCount() {
      return listeners.size;
    },
    get discovering() {
      return scans > 0;
    },
  };
}
