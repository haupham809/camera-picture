import { CaptureError, can } from '../capture/types';
import type {
  CameraInfo,
  CaptureErrorCode,
  CaptureEvent,
  CaptureItemRef,
  CaptureSource,
  DiscoveryOptions,
  ImageHandle,
} from '../capture/types';
import {
  UploadQueue,
  createSessionLedger,
  systemClock,
  type Clock,
  type PutFile,
  type SessionLedger,
  type UploadClient,
} from './uploadQueue';
import type { QueueStorage } from './durableStore';

/**
 * Điều phối tether cho MỘT buổi chụp: tìm máy → kết nối → nhận ảnh → gửi đi.
 *
 * Không phụ thuộc React, cùng lý do với `UploadQueue`. Mỗi buổi chụp một thể
 * hiện, và `dispose()` là điểm cắt: mọi kết quả về sau thời điểm đó bị bỏ. Đó là
 * cách ảnh của khách này không lọt sang buổi chụp của khách kia.
 *
 * Mọi rẽ nhánh theo `capabilities`, không theo hãng máy — xem capture/types.ts.
 */

export interface TetherSnapshot {
  discovering: boolean;
  cameras: CameraInfo[];
  camera: CameraInfo | null;
  /** Id máy đang kết nối dở. */
  connectingId: string | null;
  /** Đã từng nối và đang tự tìm lại máy cũ. */
  reconnecting: boolean;
  /** Đang đối chiếu thẻ để tìm ảnh chụp lúc mất kết nối. */
  recovering: boolean;
  /** Không có khi máy không báo mức pin. */
  battery?: number;
  error: string | null;
  localPreviews: ReadonlyMap<string, string>;
  /** Mới nhất trước, gồm cả ảnh chưa lên server. */
  captured: readonly CaptureItemRef[];
  /**
   * Máy này phải tải CẢ file RAW mới có preview. App không tự làm việc đó; giao
   * diện phải nói rõ vì sao ô ảnh trống.
   */
  previewNeedsFullDownload: boolean;
  /** Ảnh server chưa nhận metadata, gồm cả `rejectedCount`. */
  pendingCount: number;
  rejectedCount: number;
  uploadingCount: number;
  /** Không tới được máy chủ; đang tự thử lại. */
  offline: boolean;
  /** Hàng đợi ghi đĩa báo lỗi (file hỏng, đĩa đầy...). `null` khi bình thường. */
  storageError: string | null;
  syncTick: number;
  /** Đường capture cho nhập địa chỉ máy ảnh bằng tay. */
  manualAddress: boolean;
  /** Có nhật ký kết nối để chia sẻ. */
  debugLog: boolean;
}

/** Một ảnh trên thẻ, trong danh sách để người dùng tự chọn nhập. */
export interface CardItem {
  item: CaptureItemRef;
  /** `here`: buổi này đã có. `elsewhere`: đã vào một buổi khác từ lúc mở app. */
  status: 'new' | 'here' | 'elsewhere';
}

export interface TetherControllerOptions {
  source: CaptureSource;
  /** null: vẫn nhận và hiện ảnh, chỉ chưa gửi đi đâu. */
  client: UploadClient | null;
  sessionId: string;
  ledger?: SessionLedger;
  clock?: Clock;
  putFile?: PutFile;
  alreadyUploaded?: (clientId: string) => boolean;
  /** Cú bấm máy này đã thuộc về một buổi chụp khác. */
  isForeign?: (item: CaptureItemRef) => boolean;
  onChange?: (snapshot: TetherSnapshot) => void;
  /** Hàng đợi bền của buổi chụp, tách theo tài khoản. */
  storage?: QueueStorage | null;
  accountId?: string | null;
}

const PAGE_SIZE = 200;
const PREVIEW_CONCURRENCY = 2;
const PREVIEW_MAX_ATTEMPTS = 3;
/**
 * Chờ một nhịp trước khi tự đi lấy preview: native thường báo cú bấm máy trước
 * rồi gửi preview ngay sau, và lấy thêm lần nữa là chiếm băng thông của chính máy
 * ảnh đang chụp.
 */
const PREVIEW_GRACE_MS = 800;
const BATTERY_POLL_MS = 60_000;
const LIST_MAX_ATTEMPTS = 4;

function backoff(attempt: number): number {
  return Math.min(30_000, 1000 * 2 ** (attempt - 1));
}

/**
 * Bản controller đang giữ mỗi nguồn capture.
 *
 * Một lời gọi `connect` về MUỘN, sau khi buổi chụp đã đóng, để lại máy ảnh bị giữ
 * mà không ai dùng — phải ngắt. Nhưng nếu buổi chụp mới đã tiếp quản thì ngắt lúc
 * đó lại là cắt kết nối của người khác.
 */
const owners = new WeakMap<CaptureSource, TetherController>();

const ERROR_TEXT: Record<CaptureErrorCode, string> = {
  permissionDenied: 'Chưa được cấp quyền truy cập máy ảnh. Mở Cài đặt để cho phép.',
  cameraBusy: 'Máy ảnh đang bận. Đóng menu trên thân máy rồi thử lại.',
  connectionLost: 'Mất kết nối với máy ảnh.',
  unsupportedOperation: 'Máy ảnh không hỗ trợ thao tác này.',
  storageReadFailed: 'Không đọc được thẻ nhớ.',
  transferFailed: 'Truyền ảnh từ máy ảnh bị lỗi.',
  licenseInvalid: 'Thành phần kết nối máy ảnh chưa được kích hoạt.',
  localNetworkDenied:
    'App chưa được phép dùng mạng cục bộ nên không thấy máy ảnh. Mở Cài đặt > Quyền riêng tư & Bảo mật > Mạng cục bộ, bật hfoto rồi thử lại.',
  cameraUnreachable:
    'Không nối được tới máy ảnh. Kiểm tra điện thoại và máy ảnh cùng một mạng Wi-Fi, máy ảnh đang chờ kết nối và địa chỉ đúng.',
  pairingRejected:
    'Máy ảnh từ chối điện thoại này. Tạo lại hồ sơ kết nối trên máy ảnh rồi nối lại khi máy đang chờ ghép đôi.',
  deviceStorageFull: 'Điện thoại không đủ chỗ trống để tải ảnh gốc.',
  unknown: 'Lỗi máy ảnh không xác định.',
};

/** Đọc `code` theo hình dạng: xem chú thích `captureCode` trong capture-test.ts. */
function codeOf(e: unknown): CaptureErrorCode {
  const code = (e as { code?: unknown } | null)?.code;
  return typeof code === 'string' && Object.keys(ERROR_TEXT).includes(code)
    ? (code as CaptureErrorCode)
    : 'unknown';
}

function describe(code: CaptureErrorCode, message: string): string {
  // Mã `unknown` không nói lên điều gì, nên kèm chi tiết để còn có cái mà báo lại.
  return code === 'unknown' && message ? `${ERROR_TEXT.unknown} (${message})` : ERROR_TEXT[code];
}

export function captureErrorText(e: unknown): string {
  return describe(codeOf(e), e instanceof Error ? e.message : String(e));
}

export function idleSnapshot(): TetherSnapshot {
  return {
    discovering: false,
    cameras: [],
    camera: null,
    connectingId: null,
    reconnecting: false,
    recovering: false,
    battery: undefined,
    error: null,
    localPreviews: new Map(),
    captured: [],
    previewNeedsFullDownload: false,
    pendingCount: 0,
    rejectedCount: 0,
    uploadingCount: 0,
    offline: false,
    storageError: null,
    syncTick: 0,
    manualAddress: false,
    debugLog: false,
  };
}

export class TetherController {
  private readonly source: CaptureSource;
  private readonly clock: Clock;
  private readonly ledger: SessionLedger;
  private readonly queue: UploadQueue;
  private readonly opts: TetherControllerOptions;

  private disposed = false;
  private started = false;
  /**
   * Tăng ở mỗi lần nối, rớt, ngắt. Kết quả bất đồng bộ mang số cũ là kết quả của
   * một kết nối không còn tồn tại.
   */
  private epoch = 0;

  private stopEvents: (() => void) | null = null;
  private stopDiscovery: (() => void) | null = null;
  private found = new Map<string, CameraInfo>();
  private camera: CameraInfo | null = null;
  private connectingId: string | null = null;
  private reconnectAttempts = 0;
  private reconnectTimer: unknown = null;

  /** Lần duyệt thẻ gần nhất do người dùng mở. Chỉ nhập được thứ nằm trong đây. */
  private browsed: { epoch: number; items: Map<string, CaptureItemRef> } | null = null;
  /** Đang nhận cả loạt: mỗi tấm một lần dựng lại danh sách là O(n²). */
  private quiet = false;

  private battery: number | undefined;
  private batteryTimer: unknown = null;

  private recovering = false;
  private listFailed = false;
  private listTimer: unknown = null;

  private previewWaiting: string[] = [];
  private previewActive = new Set<string>();
  private previewAttempts = new Map<string, number>();
  private previewTimers = new Map<string, unknown>();

  private captureError: string | null = null;
  private syncTick = 0;

  private captured: readonly CaptureItemRef[] = [];
  private localPreviews: ReadonlyMap<string, string> = new Map();
  /** Chỉ để hiện: không bao giờ vào hàng đợi tải lên. */
  private thumbnails = new Map<string, string>();
  private options: DiscoveryOptions = { manualAddress: false, debugLog: false };
  private listsDirty = true;

  constructor(opts: TetherControllerOptions) {
    this.opts = opts;
    this.source = opts.source;
    this.clock = opts.clock ?? systemClock;
    this.ledger = opts.ledger ?? createSessionLedger();
    this.queue = new UploadQueue({
      sessionId: opts.sessionId,
      client: opts.client ?? HOLD_CLIENT,
      ledger: this.ledger,
      clock: this.clock,
      putFile: opts.putFile,
      alreadyUploaded: opts.alreadyUploaded,
      storage: opts.storage,
      accountId: opts.accountId,
      onChange: () => this.emit(),
      onAccepted: () => {
        this.syncTick++;
      },
    });
  }

  start(): void {
    if (this.started || this.disposed) return;
    this.started = true;
    owners.set(this.source, this);
    this.stopEvents = this.source.subscribe(e => this.onEvent(e));
    this.beginDiscovery();
    void this.readOptions();
    this.queue.start();
    this.emit();
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    const id = this.camera?.id;
    this.dropConnection();
    this.endDiscovery();
    this.reconnectTimer = this.cancel(this.reconnectTimer);
    this.stopEvents?.();
    this.stopEvents = null;
    this.queue.dispose();
    // Nhả máy ảnh ra, nếu không buổi chụp kế tiếp sẽ không tìm thấy nó. Lỗi ở đây
    // không còn ai để báo.
    if (id) void this.source.disconnect(id).catch(() => {});
  }

  // --- thao tác của người dùng ---------------------------------------------
  //
  // Không hàm nào reject: nơi gọi là nút bấm, và một promise bị reject mà không ai
  // bắt thì người dùng chẳng thấy gì. Lỗi đi ra qua `error`.

  async connect(cameraId: string): Promise<void> {
    if (this.disposed || this.connectingId === cameraId || this.camera?.id === cameraId) return;
    this.reconnectTimer = this.cancel(this.reconnectTimer);
    this.reconnectAttempts = 0;

    const previous = this.camera?.id;
    // Đang nối dở máy khác thì chỉ cần bỏ: `openConnection` tự ngắt máy về muộn.
    this.dropConnection();
    if (previous) {
      const epoch = this.epoch;
      await this.source.disconnect(previous).catch(() => {});
      if (this.disposed || epoch !== this.epoch) return;
    }
    await this.openConnection(cameraId, false);
  }

  private async readOptions(): Promise<void> {
    try {
      const options = await this.source.discoveryOptions?.();
      if (!options || this.disposed) return;
      this.options = options;
      this.emit();
    } catch {
      // Không hỏi được thì hai nút phụ không hiện; tìm máy tự động vẫn chạy.
    }
  }

  /** Nối tới địa chỉ người dùng tự nhập. */
  async connectAddress(address: string): Promise<void> {
    if (this.disposed || !this.source.addCamera) return;
    this.captureError = null;
    let camera: CameraInfo;
    try {
      camera = await this.source.addCamera(address);
    } catch (e) {
      if (!this.disposed) this.fail(e);
      return;
    }
    if (this.disposed) return;
    await this.connect(camera.id);
  }

  /** URI file nhật ký, `null` khi không lấy được (lý do nằm ở `error`). */
  async exportDebugLog(): Promise<string | null> {
    try {
      return (await this.source.exportDebugLog?.()) ?? null;
    } catch (e) {
      if (!this.disposed) this.fail(e);
      return null;
    }
  }

  async disconnect(): Promise<void> {
    if (this.disposed) return;
    const id = this.camera?.id;
    // Xoá TRƯỚC khi gọi native: sự kiện `cameraDisconnected` do chính lời gọi này
    // sinh ra không được phép kích hoạt việc tự nối lại.
    this.ledger.wantedCameraId = null;
    this.reconnectTimer = this.cancel(this.reconnectTimer);
    this.captureError = null;
    this.dropConnection();
    this.emit();
    if (id) {
      try {
        await this.source.disconnect(id);
      } catch (e) {
        if (!this.disposed) this.captureError = captureErrorText(e);
      }
    }
    if (this.disposed || this.camera || this.connectingId) return;
    this.restartDiscovery();
  }

  async triggerShutter(): Promise<void> {
    const camera = this.camera;
    if (this.disposed || !camera) return;
    if (!can(camera, 'remoteShutter')) {
      this.fail(new CaptureError('unsupportedOperation', 'thiếu remoteShutter'));
      return;
    }
    const epoch = this.epoch;
    try {
      const item = await this.source.triggerShutter(camera.id);
      // Cú bấm này thuộc buổi chụp đã đóng, hoặc sẽ được nhặt lại khi nối lại.
      if (this.disposed || epoch !== this.epoch) return;
      this.ingest(item, camera.id);
      this.emit();
    } catch (e) {
      if (!this.disposed && epoch === this.epoch) this.fail(e);
    }
  }

  /**
   * Danh sách ảnh trên thẻ, mới nhất trước, để người dùng tự chọn.
   *
   * Ngoại lệ của quy ước ở trên: hàm này NÉM lỗi, vì nó trả dữ liệu cho một màn hình
   * riêng và màn hình đó phải phân biệt được "thẻ trống" với "không đọc được thẻ".
   */
  async browseCard(): Promise<CardItem[]> {
    const camera = this.camera;
    if (this.disposed || !camera) throw new CaptureError('connectionLost', 'chưa nối máy ảnh');
    if (!can(camera, 'storageBrowse')) {
      throw new CaptureError('unsupportedOperation', 'thiếu storageBrowse');
    }
    const epoch = this.epoch;
    const items = await this.listCard(camera.id, epoch);
    // `listCard` trả rỗng khi rớt giữa chừng; đó không phải là thẻ trống.
    if (this.disposed || epoch !== this.epoch) {
      throw new CaptureError('connectionLost', 'mất kết nối khi đang duyệt thẻ');
    }
    this.browsed = { epoch, items: new Map(items.map(i => [i.id, i])) };
    return byNewest(items).map(item => ({ item, status: this.statusOf(item) }));
  }

  /**
   * Nhập đúng những ảnh người dùng đã chọn từ `browseCard`. Trả về số ảnh nhận mới.
   *
   * Không đụng tới `seen` hay `baselined` của phần còn lại trên thẻ: chọn vài tấm
   * không có nghĩa là các tấm kia thuộc buổi này.
   */
  importItems(ids: readonly string[]): number {
    const camera = this.camera;
    if (this.disposed || !camera || this.browsed?.epoch !== this.epoch) {
      this.fail(new CaptureError('connectionLost', 'danh sách thẻ đã cũ'));
      return 0;
    }
    const picked: CaptureItemRef[] = [];
    for (const id of ids) {
      const item = this.browsed.items.get(id);
      if (item && !this.ledger.entries.has(id)) picked.push(item);
    }
    this.adoptAll(picked, camera.id);
    for (const item of picked) this.ledger.entries.get(item.id)!.imported = true;
    this.requestMissingPreviews(new Set(picked.map(i => i.id)));
    this.emit();
    return picked.length;
  }

  private statusOf(item: CaptureItemRef): CardItem['status'] {
    if (this.ledger.entries.has(item.id) || this.opts.alreadyUploaded?.(item.id)) return 'here';
    return this.opts.isForeign?.(item) ? 'elsewhere' : 'new';
  }

  /** Thử lại mọi thứ đang hỏng: gửi lên server, tìm máy, đối chiếu thẻ. */
  retry(): void {
    if (this.disposed) return;
    this.captureError = null;
    this.previewAttempts.clear();
    if (this.camera) {
      if (this.listFailed) {
        this.listTimer = this.cancel(this.listTimer);
        void this.reconcileCard();
      } else {
        this.requestMissingPreviews();
      }
    } else if (!this.connectingId) {
      this.reconnectTimer = this.cancel(this.reconnectTimer);
      this.reconnectAttempts = 0;
      this.restartDiscovery();
    }
    this.queue.retry();
    this.emit();
  }

  /** Gọi khi người dùng vừa đổi nơi lưu trữ trong lúc buổi chụp vẫn mở. */
  storageChanged(): void {
    this.queue.storageChanged();
  }

  // --- tìm máy --------------------------------------------------------------

  private beginDiscovery(): void {
    if (this.stopDiscovery || this.disposed) return;
    this.found.clear();
    // Trạng thái riêng của lần quét này: `onFound` có thể được gọi ngay bên trong
    // `startDiscovery`, trước khi hàm huỷ kịp trả về.
    const scan: { active: boolean; stop: (() => void) | null } = { active: true, stop: null };
    this.stopDiscovery = () => {
      scan.active = false;
      scan.stop?.();
    };
    try {
      scan.stop = this.source.startDiscovery(camera => {
        if (!scan.active || this.disposed) return;
        this.found.set(camera.id, camera);
        if (camera.id === this.ledger.wantedCameraId && this.reconnectTimer === null) {
          void this.openConnection(camera.id, true);
        }
        this.emit();
      });
      if (!scan.active) scan.stop();
    } catch (e) {
      this.stopDiscovery = null;
      this.captureError = captureErrorText(e);
    }
  }

  private endDiscovery(): void {
    const stop = this.stopDiscovery;
    this.stopDiscovery = null;
    this.found.clear();
    stop?.();
  }

  private restartDiscovery(): void {
    this.endDiscovery();
    this.beginDiscovery();
    this.emit();
  }

  // --- kết nối --------------------------------------------------------------

  private async openConnection(cameraId: string, automatic: boolean): Promise<void> {
    if (this.disposed || this.connectingId || this.camera) return;
    const epoch = ++this.epoch;
    this.connectingId = cameraId;
    if (!automatic) this.captureError = null;
    this.emit();

    let camera: CameraInfo;
    try {
      camera = await this.source.connect(cameraId);
    } catch (e) {
      if (this.disposed || epoch !== this.epoch) return;
      this.connectingId = null;
      this.captureError = captureErrorText(e);
      // Chỉ tự thử lại khi đây là máy đang dùng dở; lần nối đầu hỏng thì để
      // người dùng quyết định, vì có thể họ bấm nhầm máy.
      if (this.ledger.wantedCameraId === cameraId) this.scheduleReconnect();
      this.beginDiscovery();
      this.emit();
      return;
    }

    if (this.disposed || epoch !== this.epoch) {
      this.releaseLate(cameraId);
      return;
    }

    this.connectingId = null;
    this.camera = camera;
    this.ledger.wantedCameraId = camera.id;
    this.reconnectAttempts = 0;
    this.captureError = null;
    this.previewAttempts.clear();
    this.endDiscovery();
    this.queue.cameraConnected(camera);
    this.emit();

    void this.pollBattery();
    void this.reconcileCard();
    this.ledger.connected.add(camera.id);
  }

  /** Kết nối thành công nhưng không còn ai cần: xem chú thích `owners`. */
  private releaseLate(cameraId: string): void {
    if (owners.get(this.source) !== this) return;
    if (this.connectingId === cameraId || this.camera?.id === cameraId) return;
    void this.source.disconnect(cameraId).catch(() => {});
  }

  /** Quên kết nối hiện tại. Không gọi xuống native. */
  private dropConnection(): void {
    this.epoch++;
    this.camera = null;
    this.connectingId = null;
    this.battery = undefined;
    this.batteryTimer = this.cancel(this.batteryTimer);
    this.recovering = false;
    this.listFailed = false;
    this.listTimer = this.cancel(this.listTimer);
    this.previewWaiting = [];
    this.previewActive.clear();
    for (const t of this.previewTimers.values()) this.clock.clearTimeout(t);
    this.previewTimers.clear();
  }

  private onLost(reason: string): void {
    this.dropConnection();
    this.captureError = reason ? `Mất kết nối máy ảnh: ${reason}` : ERROR_TEXT.connectionLost;
    this.restartDiscovery();
  }

  private scheduleReconnect(): void {
    this.reconnectAttempts++;
    this.cancel(this.reconnectTimer);
    this.reconnectTimer = this.clock.setTimeout(() => {
      this.reconnectTimer = null;
      // Quét lại từ đầu thay vì nối thẳng: native có thể chỉ báo mỗi máy một lần
      // trong một lượt quét, và lần báo đó đã dùng mất rồi.
      if (!this.camera && !this.connectingId) this.restartDiscovery();
    }, backoff(this.reconnectAttempts));
  }

  // --- sự kiện --------------------------------------------------------------

  private onEvent(e: CaptureEvent): void {
    if (this.disposed) return;
    switch (e.type) {
      case 'itemCaptured': {
        // Nhận cả khi vừa mất kết nối (`wantedCameraId` còn đó): cú bấm cuối cùng
        // có thể về ngay SAU sự kiện ngắt. Còn khi buổi này chưa từng nối máy nào
        // thì đó không phải ảnh của buổi này.
        const cameraId = this.camera?.id ?? this.connectingId ?? this.ledger.wantedCameraId;
        if (!cameraId) return;
        this.ingest(e.item, cameraId, e.preview);
        break;
      }
      case 'itemThumbnail': {
        const entry = this.ledger.entries.get(e.itemId);
        if (!entry || entry.preview) return;
        this.thumbnails.set(e.itemId, e.handle.uri);
        this.listsDirty = true;
        break;
      }
      case 'cameraDisconnected':
        if (e.cameraId !== this.camera?.id && e.cameraId !== this.connectingId) return;
        this.onLost(e.reason);
        return;
      case 'cameraConnected':
        // Kết quả của `connect()` mới là nguồn sự thật; sự kiện chỉ dùng để cập
        // nhật thông tin của đúng máy đang nối.
        if (e.camera.id !== this.camera?.id) return;
        this.camera = e.camera;
        break;
      case 'settingsChanged':
        if (!this.camera) return;
        this.battery = readBattery(e.changed) ?? this.battery;
        break;
      case 'error':
        if (e.code === 'connectionLost' && !e.itemId && (this.camera || this.connectingId)) {
          this.onLost('');
          return;
        }
        this.captureError = describe(e.code, e.message);
        break;
      default:
        return;
    }
    this.emit();
  }

  private ingest(item: CaptureItemRef, cameraId: string, preview?: ImageHandle): void {
    if (!this.ledger.entries.has(item.id)) {
      if (this.opts.isForeign?.(item)) return;
      this.adopt(item, cameraId);
    }
    if (preview) this.acceptPreview(item.id, preview);
    else this.schedulePreview(item.id, PREVIEW_GRACE_MS);
  }

  private adopt(item: CaptureItemRef, cameraId: string): void {
    this.ledger.seen.add(item.id);
    this.listsDirty = true;
    this.queue.add(item, cameraId);
  }

  private adoptAll(items: readonly CaptureItemRef[], cameraId: string): void {
    this.quiet = true;
    try {
      for (const item of items) this.adopt(item, cameraId);
    } finally {
      this.quiet = false;
    }
  }

  // --- đối chiếu thẻ --------------------------------------------------------

  /**
   * Duyệt thẻ để tìm ảnh chụp trong lúc mất kết nối.
   *
   * Lần nối ĐẦU TIÊN chỉ ghi nhớ thẻ đang có gì, không nhập ảnh nào: thẻ thường
   * còn ảnh của khách khác, và đẩy chúng vào buổi chụp này là lộ ảnh của họ. Từ
   * lần sau, thứ gì chưa từng thấy chính là ảnh chụp lúc mất kết nối.
   */
  private async reconcileCard(attempt = 1): Promise<void> {
    const camera = this.camera;
    if (!camera || this.recovering) return;
    // Đọc TRƯỚC khi duyệt: ảnh về trực tiếp trong lúc duyệt không được biến lần
    // nối đầu thành "nối lại".
    const returning = this.ledger.connected.has(camera.id);

    if (!can(camera, 'storageBrowse')) {
      if (returning) {
        this.captureError =
          'Máy ảnh không cho duyệt thẻ. Ảnh chụp lúc mất kết nối vẫn nằm trên thẻ nhưng không tự về đây.';
      }
      this.requestMissingPreviews();
      this.emit();
      return;
    }

    const epoch = this.epoch;
    this.recovering = true;
    this.listFailed = false;
    this.emit();

    let items: CaptureItemRef[];
    try {
      items = await this.listCard(camera.id, epoch);
    } catch (e) {
      if (this.disposed || epoch !== this.epoch) return;
      this.recovering = false;
      this.listFailed = true;
      if (attempt < LIST_MAX_ATTEMPTS && codeOf(e) !== 'unsupportedOperation') {
        this.listTimer = this.clock.setTimeout(() => {
          this.listTimer = null;
          void this.reconcileCard(attempt + 1);
        }, backoff(attempt));
      } else {
        this.captureError = `Chưa duyệt được thẻ nên có thể thiếu ảnh chụp lúc mất kết nối. ${captureErrorText(e)}`;
      }
      this.emit();
      return;
    }
    if (this.disposed || epoch !== this.epoch) return;

    this.recovering = false;
    this.adoptMissed(camera, items, returning);
    this.requestMissingPreviews(new Set(items.map(i => i.id)));
    this.emit();
  }

  private async listCard(cameraId: string, epoch: number): Promise<CaptureItemRef[]> {
    const byId = new Map<string, CaptureItemRef>();
    let after: string | undefined;
    for (;;) {
      const page = await this.source.listItems(cameraId, { after, limit: PAGE_SIZE });
      if (this.disposed || epoch !== this.epoch) return [];
      const before = byId.size;
      for (const item of page) byId.set(item.id, item);
      // Dừng theo "không có gì mới" chứ không theo "trang ngắn": có đường capture
      // trả trang thiếu ở ranh giới thư mục. Nó cũng chặn vòng lặp vô hạn khi
      // native lờ con trỏ đi.
      if (byId.size === before) return [...byId.values()];
      after = page[page.length - 1]!.id;
    }
  }

  private adoptMissed(camera: CameraInfo, items: CaptureItemRef[], returning: boolean): void {
    const { seen, baselined, entries } = this.ledger;
    const unseen = items.filter(i => !seen.has(i.id));

    // Không còn tấm nào từng thấy: thẻ đã bị thay lúc mất kết nối, và thẻ mới có thể đầy ảnh của
    // khách khác. Lúc đó phải lọc theo giờ chụp như khi chưa từng duyệt thẻ.
    const swapped = seen.size > 0 && unseen.length === items.length;

    let missed: CaptureItemRef[] = [];
    if (baselined.has(camera.id) && !swapped) {
      missed = unseen;
    } else if (returning) {
      // Rớt trước khi kịp duyệt xong thẻ lần đầu: không biết chắc ảnh nào có sẵn,
      // nên lấy mốc là tấm sớm nhất đã nhận trực tiếp. Cả hai cùng là giờ MÁY ẢNH
      // nên so được với nhau.
      let since = Infinity;
      for (const e of entries.values()) {
        // Ảnh nhập tay có thể từ hôm trước. Lấy nó làm mốc là kéo theo mọi ảnh của
        // khách khác chụp từ đó tới nay.
        if (e.imported) continue;
        const t = Date.parse(e.item.capturedAt);
        if (e.cameraId === camera.id && t < since) since = t;
      }
      missed = unseen.filter(i => Date.parse(i.capturedAt) >= since);
      if (since === Infinity && unseen.length > 0) {
        this.captureError =
          'Không phân biệt được ảnh chụp lúc mất kết nối với ảnh có sẵn trên thẻ, nên chưa nhập ảnh nào. Ảnh vẫn nằm trên thẻ.';
      }
    } else {
      // `CameraInfo.id` chỉ ổn định trong một phiên kết nối. Máy mang id mới mà
      // thẻ chứa đúng ảnh máy cũ ĐÃ CHỤP trong buổi này thì vẫn là thẻ đó.
      const sameCard = items.some(i => {
        const e = entries.get(i.id);
        return e !== undefined && !e.imported && e.cameraId !== camera.id && sameShot(e.item, i);
      });
      if (sameCard && baselined.size > 0) missed = unseen;
    }

    for (const item of items) seen.add(item.id);
    baselined.add(camera.id);
    this.adoptAll(missed.filter(i => !this.opts.isForeign?.(i)), camera.id);
  }

  // --- preview --------------------------------------------------------------

  /** `onCard`: danh sách ảnh chắc chắn nằm trên thẻ của máy đang nối. */
  private requestMissingPreviews(onCard?: ReadonlySet<string>): void {
    const camera = this.camera;
    if (!camera) return;
    // Mới nhất trước: đó là tấm người dùng đang chờ nhìn thấy.
    for (const item of this.newestFirst()) {
      const e = this.ledger.entries.get(item.id)!;
      if (onCard?.has(item.id) || e.cameraId === camera.id) this.schedulePreview(item.id, 0);
    }
  }

  private schedulePreview(id: string, delay: number): void {
    const camera = this.camera;
    const entry = this.ledger.entries.get(id);
    if (!camera || !entry || entry.preview || !entry.item.hasEmbeddedPreview) return;
    // Không có khả năng này thì "lấy preview" nghĩa là tải cả file 55MB. Không
    // làm việc đó sau lưng người dùng.
    if (!can(camera, 'previewWithoutFullDownload')) return;
    if (this.previewActive.has(id) || this.previewTimers.has(id)) return;
    if (this.previewWaiting.includes(id)) return;
    if ((this.previewAttempts.get(id) ?? 0) >= PREVIEW_MAX_ATTEMPTS) return;

    if (delay === 0) {
      this.previewWaiting.push(id);
      this.pumpPreviews();
      return;
    }
    this.previewTimers.set(
      id,
      this.clock.setTimeout(() => {
        this.previewTimers.delete(id);
        // Ảnh vừa chụp chen lên đầu hàng, trước đám ảnh cũ đang được nhặt lại.
        this.previewWaiting.unshift(id);
        this.pumpPreviews();
      }, delay),
    );
  }

  private pumpPreviews(): void {
    while (this.camera && this.previewActive.size < PREVIEW_CONCURRENCY) {
      const id = this.previewWaiting.shift();
      if (id === undefined) return;
      if (this.ledger.entries.get(id)?.preview) continue;
      void this.loadPreview(this.camera.id, id);
    }
  }

  private async loadPreview(cameraId: string, id: string): Promise<void> {
    const epoch = this.epoch;
    this.previewActive.add(id);
    let handle: ImageHandle | null = null;
    let failure: unknown = null;
    try {
      handle = await this.source.fetchPreview(cameraId, id);
    } catch (e) {
      failure = e;
    }
    // Rớt kết nối giữa chừng: danh sách chờ đã bị xoá, và lần nối lại sẽ xin lại.
    if (this.disposed || epoch !== this.epoch) return;
    this.previewActive.delete(id);

    if (handle) {
      this.acceptPreview(id, handle);
    } else {
      const attempts = (this.previewAttempts.get(id) ?? 0) + 1;
      this.previewAttempts.set(id, attempts);
      if (attempts < PREVIEW_MAX_ATTEMPTS) this.schedulePreview(id, backoff(attempts));
      else this.captureError = `Không lấy được preview. ${captureErrorText(failure)}`;
    }
    this.pumpPreviews();
    this.emit();
  }

  private acceptPreview(id: string, handle: ImageHandle): void {
    const entry = this.ledger.entries.get(id);
    if (!entry) return;
    const timer = this.previewTimers.get(id);
    if (timer !== undefined) {
      this.clock.clearTimeout(timer);
      this.previewTimers.delete(id);
    }
    if (entry.preview?.uri === handle.uri) return;
    this.listsDirty = true;
    this.queue.setPreview(id, handle);
  }

  // --- pin ------------------------------------------------------------------

  private async pollBattery(): Promise<void> {
    const camera = this.camera;
    if (!camera || !can(camera, 'settingsRead')) return;
    const epoch = this.epoch;
    let level: number | undefined;
    try {
      level = readBattery(await this.source.readSettings(camera.id));
    } catch {
      // Không đọc được pin không đáng làm phiền giữa buổi chụp: nhãn pin ẩn đi.
    }
    if (this.disposed || epoch !== this.epoch) return;
    this.battery = level;
    this.emit();
    this.batteryTimer = this.clock.setTimeout(() => {
      this.batteryTimer = null;
      void this.pollBattery();
    }, BATTERY_POLL_MS);
  }

  // --- trạng thái -----------------------------------------------------------

  private fail(e: unknown): void {
    this.captureError = captureErrorText(e);
    this.emit();
  }

  private cancel(handle: unknown): null {
    if (handle !== null) this.clock.clearTimeout(handle);
    return null;
  }

  private newestFirst(): CaptureItemRef[] {
    return byNewest([...this.ledger.entries.values()].map(e => e.item));
  }

  getSnapshot(): TetherSnapshot {
    if (this.listsDirty) {
      this.listsDirty = false;
      this.captured = this.newestFirst();
      const uris = new Map<string, string>();
      for (const [id, e] of this.ledger.entries) {
        const uri = e.preview?.uri ?? this.thumbnails.get(id);
        if (uri) uris.set(id, uri);
      }
      this.localPreviews = uris;
    }
    const q = this.queue.getState();
    return {
      discovering: this.stopDiscovery !== null,
      cameras: [...this.found.values()],
      camera: this.camera,
      connectingId: this.connectingId,
      reconnecting: this.camera === null && this.ledger.wantedCameraId !== null,
      recovering: this.recovering,
      battery: this.battery,
      error: this.captureError ?? q.error,
      localPreviews: this.localPreviews,
      captured: this.captured,
      previewNeedsFullDownload:
        this.camera !== null && !can(this.camera, 'previewWithoutFullDownload'),
      pendingCount: q.pendingCount,
      rejectedCount: q.rejectedCount,
      uploadingCount: q.uploadingCount,
      offline: q.offline,
      storageError: q.storageError,
      syncTick: this.syncTick,
      manualAddress: this.options.manualAddress,
      debugLog: this.options.debugLog,
    };
  }

  private emit(): void {
    if (!this.disposed && !this.quiet) this.opts.onChange?.(this.getSnapshot());
  }
}

/**
 * So theo thời điểm chứ không theo chuỗi: cùng một giờ có thể được ghi với múi giờ
 * khác nhau. Bằng nhau thì tấm nhận sau đứng trước.
 */
function byNewest(items: readonly CaptureItemRef[]): CaptureItemRef[] {
  return items
    .map((item, i) => ({ item, t: Date.parse(item.capturedAt) || 0, i }))
    .sort((a, b) => b.t - a.t || b.i - a.i)
    .map(x => x.item);
}

/** Khi chưa có client: lời gọi không bao giờ xong, nên không gì bị gửi hay bị mất. */
const HOLD_CLIENT: UploadClient = {
  batchImages: () => new Promise(() => {}),
  storageOptions: () => new Promise(() => {}),
  requestUpload: () => new Promise(() => {}),
  confirmAsset: () => new Promise(() => {}),
  registerCamera: () => new Promise(() => {}),
};

/** Máy ảnh đánh số lại sau 9999, nên trùng id chưa đủ để kết luận là cùng một tấm. */
export function sameShot(a: CaptureItemRef, b: CaptureItemRef): boolean {
  return a.id === b.id && a.capturedAt === b.capturedAt && a.filename === b.filename;
}

/** `undefined` khi không biết. Không đoán: hiện sai mức pin tệ hơn không hiện. */
function readBattery(settings: Readonly<Record<string, unknown>>): number | undefined {
  const v = settings.battery;
  return typeof v === 'number' && v >= 0 && v <= 100 ? Math.round(v) : undefined;
}
