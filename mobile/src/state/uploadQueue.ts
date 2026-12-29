import { t } from '../i18n';
import type {
  AssetTicket,
  AssetTier,
  BatchImagesResponse,
  ConfirmAssetRequest,
  ImageInput,
  RegisterCameraRequest,
} from '../api/client';
import type { StorageProvider } from '../account/types';
import type { CameraInfo, CaptureItemRef, ImageHandle } from '../capture/types';
import {
  DurableRecords,
  isBool,
  isNum,
  isObject,
  isStr,
  recordName,
  type QueueStorage,
  type StorageWarning,
} from './durableStore';

/**
 * Hàng đợi đẩy ảnh vừa chụp lên máy chủ, cho MỘT buổi chụp.
 *
 * Không phụ thuộc React: thứ cần kiểm thử ở đây là thứ tự và thời điểm (rớt mạng
 * giữa chừng, đóng màn hình giữa chừng), và dựng lại chúng qua hook vừa chậm vừa
 * không lặp lại được.
 *
 * Hai luồng tách rời, và sự tách rời đó là có chủ ý:
 *
 *   1. METADATA — vài trăm byte mỗi ảnh, gửi theo lô. Đây là thứ khiến ảnh "tồn
 *      tại" trên các thiết bị khác, nên không gì được phép chặn nó.
 *   2. FILE PREVIEW — vài trăm KB, chỉ khi người dùng chọn nơi lưu trữ nhận được
 *      upload. Hỏng thì chỉ thiếu ảnh xem trước, không mất bản ghi.
 *
 * File RAW KHÔNG BAO GIỜ tự lên từ đây: một buổi chụp là 100GB+, xem
 * docs/adr/0001-capture-strategy.md.
 */

// ---------------------------------------------------------------------------
// Ranh giới với bên ngoài
// ---------------------------------------------------------------------------

/**
 * Phần `ApiClient` mà hàng đợi thật sự dùng.
 *
 * Khai hẹp để test truyền được client giả, và để hàng đợi không thể vô tình gọi
 * thứ khác của API.
 */
export interface UploadClient {
  batchImages(sessionId: string, images: ImageInput[]): Promise<Pick<BatchImagesResponse, 'ids'>>;
  storageOptions(): Promise<{ selected: StorageProvider }>;
  requestUpload(imageId: string, req: { tier: AssetTier; byteSize: number }): Promise<AssetTicket>;
  confirmAsset(imageId: string, asset: ConfirmAssetRequest): Promise<void>;
  registerCamera(req: RegisterCameraRequest): Promise<{ ID: string }>;
}

export interface PutResult {
  status: number;
  /** Thân trả lời dạng chữ. Drive trả `{"id": ...}` ở đây. */
  body: string;
}

/** Đẩy file tại `uri` tới `target`. Ném lỗi nghĩa là lỗi mạng. */
export type PutFile = (uri: string, target: AssetTicket) => Promise<PutResult>;

export interface Clock {
  setTimeout(fn: () => void, ms: number): unknown;
  clearTimeout(handle: unknown): void;
}

const PUT_TIMEOUT_MS = 120_000;

export const systemClock: Clock = {
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: handle => clearTimeout(handle as ReturnType<typeof setTimeout>),
};

/**
 * Bản mặc định: đọc file bằng URI native rồi PUT nguyên blob.
 *
 * Trong React Native, `blob()` chỉ trả về một THAM CHIẾU — bytes nằm phía native
 * suốt quá trình, không đi qua cầu JavaScript.
 */
export const putFileByFetch: PutFile = async (uri, target) => {
  const blob = await readLocal(uri);
  // fetch không có hạn chờ. Wi-Fi của máy ảnh thường "có sóng" mà không có
  // Internet, và một PUT treo vô hạn sẽ chiếm luôn suất tải song song.
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), PUT_TIMEOUT_MS);
  try {
    const res = await fetch(target.url, {
      method: target.method || 'PUT',
      headers: target.headers,
      body: blob,
      signal: abort.signal,
    });
    return { status: res.status, body: await res.text() };
  } finally {
    clearTimeout(timer);
  }
};

const measureByFetch = async (uri: string): Promise<number> => (await readLocal(uri)).size;

/**
 * Đọc file cục bộ, và KHÔNG để lỗi đọc trông giống lỗi mạng.
 *
 * iOS được quyền dọn thư mục tạm bất cứ lúc nào. Nếu coi "file đã biến mất" là
 * mất mạng thì hàng đợi sẽ thử lại vô hạn và chặn luôn mọi file sau nó.
 */
async function readLocal(uri: string): Promise<Blob> {
  try {
    const res = await fetch(uri);
    // status 0 là bình thường với file:// trên một số bản React Native.
    if (!res.ok && res.status !== 0) throw new Error(`HTTP ${res.status}`);
    return await res.blob();
  } catch (e) {
    throw Object.assign(new Error(t('could_not_read_preview_file_p0', { p0: errorInfo(e).message })), {
      status: 410,
      fromStorage: true,
    });
  }
}

// ---------------------------------------------------------------------------
// Sổ ghi của buổi chụp
// ---------------------------------------------------------------------------

export interface LedgerEntry {
  readonly item: CaptureItemRef;
  /** Id của SDK, chỉ có nghĩa trên máy này. Id gửi lên server nằm ở `cameras`. */
  cameraId?: string;
  /** Người dùng tự chọn từ thẻ, không phải ảnh vừa bấm máy trong buổi này. */
  imported?: boolean;
  meta: 'pending' | 'accepted' | 'failed';
  metaError?: string;
  /** Id do server cấp, có sau khi metadata được nhận. */
  imageId?: string;
  preview?: ImageHandle;
  asset: 'waiting' | 'done' | 'skipped' | 'failed';
  assetRejections: number;
  /** File đã PUT xong nhưng chưa confirm. */
  uploaded?: ConfirmAssetRequest;
}

/**
 * Những gì đã biết về một buổi chụp, sống lâu hơn cả màn hình lẫn hàng đợi.
 *
 * Tách khỏi `UploadQueue` vì người dùng rời màn hình tether liên tục (mở ảnh, vào
 * cài đặt lưu trữ) kể cả khi đang mất mạng. Nếu danh sách chờ gửi chết theo màn
 * hình thì những ảnh đó không bao giờ lên server mà không ai hay biết.
 */
export interface LedgerCamera {
  readonly info: CameraInfo;
  /** Id do server cấp. Vắng khi chưa đăng ký được. */
  serverId?: string;
  /** Server từ chối hẳn: đừng hỏi lại trước mỗi lô ảnh. */
  refused?: boolean;
}

export interface SessionLedger {
  readonly entries: Map<string, LedgerEntry>;
  /** Theo id của SDK. */
  readonly cameras: Map<string, LedgerCamera>;
  /** Mọi id từng thấy trên thẻ, KỂ CẢ ảnh có từ trước buổi chụp. */
  readonly seen: Set<string>;
  /** Máy ảnh đã duyệt hết thẻ ít nhất một lần trong buổi này. */
  readonly baselined: Set<string>;
  /** Máy đã từng nối thành công trong buổi này, dù chưa kịp duyệt thẻ. */
  readonly connected: Set<string>;
  /** Máy cần tự nối lại. null khi chưa từng nối, hoặc người dùng chủ động ngắt. */
  wantedCameraId: string | null;
}

export function createSessionLedger(): SessionLedger {
  return {
    entries: new Map(),
    cameras: new Map(),
    seen: new Set(),
    baselined: new Set(),
    connected: new Set(),
    wantedCameraId: null,
  };
}

// ---------------------------------------------------------------------------
// Phân loại lỗi
// ---------------------------------------------------------------------------

/**
 * Đọc lỗi theo HÌNH DẠNG chứ không `instanceof ApiError`: file này chỉ import
 * kiểu từ client, nhờ vậy test không kéo theo cả tầng mạng.
 */
function errorInfo(e: unknown): { code: string; status: number; message: string } {
  const o = typeof e === 'object' && e !== null ? (e as Record<string, unknown>) : {};
  return {
    code: typeof o.code === 'string' ? o.code : '',
    status: typeof o.status === 'number' ? o.status : 0,
    message: typeof o.message === 'string' && o.message !== '' ? o.message : String(e),
  };
}

/**
 * Lỗi mà gửi lại y nguyên có thể thành công.
 *
 * 501 và 507 là 5xx nhưng KHÔNG tạm thời: tính năng chưa bật và hết dung lượng
 * không tự khỏi, thử lại mãi chỉ tốn pin.
 */
function isTransient(e: unknown): boolean {
  const { status } = errorInfo(e);
  if (status === 501 || status === 507) return false;
  return status === 0 || status === 408 || status === 429 || status >= 500;
}

/** Lỗi của cả buổi chụp hoặc cả tài khoản, không phải của riêng tấm ảnh nào. */
function isSessionWide(e: unknown): boolean {
  const { status } = errorInfo(e);
  return status === 401 || status === 403 || status === 404 || status === 501;
}

// ---------------------------------------------------------------------------
// Hàng đợi
// ---------------------------------------------------------------------------

export interface UploadQueueOptions {
  sessionId: string;
  client: UploadClient;
  ledger?: SessionLedger;
  putFile?: PutFile;
  /** Đo file khi native không biết kích thước. */
  measureFile?: (uri: string) => Promise<number>;
  clock?: Clock;
  batchSize?: number;
  uploadConcurrency?: number;
  /** Ảnh mà server đã có preview — khỏi tải lại sau khi khởi động lại app. */
  alreadyUploaded?: (clientId: string) => boolean;
  onChange?: () => void;
  /** Một lô vừa được nhận: phía gọi nên kéo delta. */
  onAccepted?: () => void;
  /** Nơi ghi hàng đợi xuống đĩa. Thiếu thì hàng đợi chỉ sống trong RAM. */
  storage?: QueueStorage | null;
  /** Chủ của hàng đợi. Bắt buộc cùng `storage`: đổi tài khoản không gửi nhầm. */
  accountId?: string | null;
  maxStorageBytes?: number;
  onStorageWarning?: (warning: StorageWarning) => void;
}

export interface UploadQueueState {
  /** Ảnh mà server CHƯA nhận metadata, gồm cả ảnh bị từ chối. */
  pendingCount: number;
  /** Trong số đó, ảnh bị server từ chối và sẽ không tự gửi lại. */
  rejectedCount: number;
  /** Preview đang chờ hoặc đang tải lên. */
  uploadingCount: number;
  /** Lần gọi gần nhất hỏng vì mạng; hàng đợi đang chờ để tự thử lại. */
  offline: boolean;
  error: string | null;
  /** Cảnh báo ghi/đọc hàng đợi trên đĩa (file hỏng, đĩa đầy...). `null` khi bình thường. */
  storageError: string | null;
}

const BASE_DELAY_MS = 1000;
const MAX_DELAY_MS = 30_000;
/** Lô ảnh chờ id máy ảnh lâu nhất chừng này rồi đi không kèm id. */
const CAMERA_WAIT_MS = 3000;
/**
 * Số lần nơi lưu trữ được phép từ chối một file trước khi bỏ cuộc. Hơn một vì
 * link đã ký có thể hết hạn trong lúc chờ mạng, và lần sau xin link mới là xong.
 */
const MAX_ASSET_REJECTIONS = 3;

function backoff(attempt: number): number {
  return Math.min(MAX_DELAY_MS, BASE_DELAY_MS * 2 ** (attempt - 1));
}

export class UploadQueue {
  readonly ledger: SessionLedger;

  private readonly sessionId: string;
  private readonly client: UploadClient;
  private readonly putFile: PutFile;
  private readonly measureFile: (uri: string) => Promise<number>;
  private readonly clock: Clock;
  private readonly batchSize: number;
  private readonly uploadConcurrency: number;
  private readonly opts: UploadQueueOptions;

  private disposed = false;

  private sending = false;
  private metaTimer: unknown = null;
  private metaAttempts = 0;
  /** Lỗi chung khiến ngừng gửi metadata cho tới khi `retry()`. */
  private metaHalt: string | null = null;

  private readonly registering = new Map<LedgerCamera, Promise<void>>();

  private readonly uploading = new Set<string>();
  private readonly records: DurableRecords | null;
  private readonly storageName: string | null;
  private hydrated = false;
  private readonly hydratePromise: Promise<void>;
  private persistTail: Promise<void> = Promise.resolve();
  private persistQueued = false;
  private storageError: string | null = null;
  private assetTimer: unknown = null;
  private assetAttempts = 0;
  private assetHalt: string | null = null;
  private assetError: string | null = null;
  /** null = chưa biết, phải hỏi server. */
  private storage: StorageProvider | null = null;
  private askingStorage = false;
  /** Tăng mỗi lần lựa chọn cũ mất hiệu lực, để trả lời đang bay không ghi đè. */
  private storageEpoch = 0;

  constructor(opts: UploadQueueOptions) {
    this.opts = opts;
    this.sessionId = opts.sessionId;
    this.client = opts.client;
    this.ledger = opts.ledger ?? createSessionLedger();
    this.putFile = opts.putFile ?? putFileByFetch;
    this.measureFile = opts.measureFile ?? measureByFetch;
    this.clock = opts.clock ?? systemClock;
    this.batchSize = Math.max(1, opts.batchSize ?? 200);
    this.uploadConcurrency = Math.max(1, opts.uploadConcurrency ?? 2);

    if (opts.storage && opts.accountId) {
      this.records = new DurableRecords(opts.storage, {
        maxBytes: opts.maxStorageBytes,
        onWarning: w => this.noteStorageWarning(w),
      });
      this.storageName = recordName(opts.accountId, 'uploads', opts.sessionId);
      // Nạp xong mới gửi: thao tác cũ trên đĩa phải đi trước và không bị ghi đè.
      this.hydratePromise = this.hydrate();
    } else {
      this.records = null;
      this.storageName = null;
      this.hydrated = true;
      this.hydratePromise = Promise.resolve();
    }

    // Mở lại buổi chụp: người dùng có thể vừa đổi nơi lưu trữ, nên ảnh từng bị
    // bỏ qua được xét lại. Nếu vẫn là "chỉ trên máy" thì chúng lại được bỏ qua.
    this.unskip();
  }

  /** Bắt đầu gửi những gì còn sót lại từ lần mở trước. */
  start(): void {
    this.kick();
  }

  /** Trả `false` nếu ảnh đã có — cùng một cú bấm máy có thể báo về nhiều lần. */
  add(item: CaptureItemRef, cameraId?: string): boolean {
    if (this.disposed || this.ledger.entries.has(item.id)) return false;
    this.ledger.entries.set(item.id, {
      item,
      cameraId,
      meta: 'pending',
      asset: this.opts.alreadyUploaded?.(item.id) ? 'done' : 'waiting',
      assetRejections: 0,
    });
    this.changed();
    this.kick();
    return true;
  }

  /**
   * Máy ảnh vừa nối. Đăng ký với server để ảnh biết mình từ thân máy nào.
   *
   * Id của SDK KHÔNG gửi lên được: nó chỉ ổn định trong một phiên kết nối, và server
   * từ chối cả lô nếu gặp id máy ảnh lạ.
   */
  cameraConnected(info: CameraInfo): void {
    if (this.disposed) return;
    const have = this.ledger.cameras.get(info.id);
    const same =
      have?.info.manufacturer === info.manufacturer && have.info.model === info.model;
    const cam: LedgerCamera = same ? have : { info };
    this.ledger.cameras.set(info.id, cam);
    // Nối lại là dịp thử lần nữa, kể cả khi lần trước bị từ chối.
    cam.refused = false;
    if (!cam.serverId) void this.register(cam);
  }

  setPreview(clientId: string, preview: ImageHandle): void {
    const entry = this.ledger.entries.get(clientId);
    if (this.disposed || !entry) return;
    entry.preview = preview;
    this.changed();
    this.kick();
  }

  /** Thử lại ngay, kể cả những ảnh từng bị từ chối. Dành cho nút bấm. */
  retry(): void {
    if (this.disposed) return;
    for (const e of this.ledger.entries.values()) {
      if (e.meta === 'failed') {
        e.meta = 'pending';
        e.metaError = undefined;
      }
      if (e.asset === 'failed') {
        e.asset = 'waiting';
        e.assetRejections = 0;
      }
    }
    this.metaHalt = null;
    this.metaAttempts = 0;
    this.metaTimer = this.cancel(this.metaTimer);
    this.resetAssets();
    this.changed();
    this.kick();
  }

  /** Người dùng vừa đổi nơi lưu trữ. */
  storageChanged(): void {
    if (this.disposed) return;
    this.resetAssets();
    this.changed();
    this.kick();
  }

  getState(): UploadQueueState {
    let pendingCount = 0;
    let rejectedCount = 0;
    let uploadingCount = 0;
    let firstRejection: string | null = null;
    for (const e of this.ledger.entries.values()) {
      if (e.meta !== 'accepted') pendingCount++;
      if (e.meta === 'failed') {
        rejectedCount++;
        firstRejection ??= t('server_rejected_p0_p1', { p0: e.item.filename, p1: e.metaError ?? t('unknown_reason') });
      }
      if (this.isUploadable(e)) uploadingCount++;
    }
    return {
      pendingCount,
      rejectedCount,
      uploadingCount,
      offline: this.metaAttempts > 0 || this.assetAttempts > 0,
      error: this.metaHalt ?? firstRejection ?? this.assetHalt ?? this.assetError,
      storageError: this.storageError,
    };
  }

  /**
   * Dừng hẳn. Lời gọi đang bay không huỷ được, nhưng kết quả của nó bị bỏ qua;
   * mục đó vẫn "chờ gửi" trong sổ, và gửi lại là an toàn vì server idempotent.
   */
  dispose(): void {
    this.disposed = true;
    this.metaTimer = this.cancel(this.metaTimer);
    this.assetTimer = this.cancel(this.assetTimer);
    // Giữ lại trạng thái mới nhất ngay cả khi màn hình vừa đóng.
    this.persistSoon();
  }

  // --- metadata -------------------------------------------------------------

  private kick(): void {
    if (!this.hydrated || this.disposed) return;
    void this.drainMeta();
    this.drainAssets();
  }

  private async drainMeta(): Promise<void> {
    if (!this.hydrated || this.disposed || this.sending || this.metaTimer !== null || this.metaHalt) return;

    this.sending = true;
    try {
      for (;;) {
        const batch = this.nextBatch();
        if (batch.length === 0) break;
        const cameras = this.unregistered(batch);
        if (cameras.length > 0) await this.awaitCameras(cameras);
        if (this.disposed) return;
        await this.sendIsolating(batch);
        if (this.disposed) return;
      }
    } catch (e) {
      if (this.disposed) return;
      if (isTransient(e)) {
        this.metaAttempts++;
        this.metaTimer = this.clock.setTimeout(() => {
          this.metaTimer = null;
          void this.drainMeta();
        }, backoff(this.metaAttempts));
      } else {
        this.metaHalt = t('could_not_send_photo_list_p0', { p0: errorInfo(e).message });
      }
      this.changed();
    } finally {
      this.sending = false;
    }
  }

  private unregistered(batch: readonly LedgerEntry[]): LedgerCamera[] {
    const out = new Set<LedgerCamera>();
    for (const e of batch) {
      const cam = this.ledger.cameras.get(e.cameraId ?? '');
      if (cam && !cam.serverId && !cam.refused) out.add(cam);
    }
    return [...out];
  }

  /**
   * Chờ id máy ảnh, nhưng có hạn và không bao giờ ném lỗi: thiếu id chỉ mất một thông
   * tin phụ, còn chặn lô ảnh là ảnh không tới được các thiết bị khác.
   */
  private async awaitCameras(cameras: readonly LedgerCamera[]): Promise<void> {
    let timer: unknown = null;
    const giveUp = new Promise<void>(resolve => {
      timer = this.clock.setTimeout(resolve, CAMERA_WAIT_MS);
    });
    await Promise.race([Promise.all(cameras.map(c => this.register(c))), giveUp]);
    this.cancel(timer);
  }

  private register(cam: LedgerCamera): Promise<void> {
    const running = this.registering.get(cam);
    if (running) return running;
    const { manufacturer, model, firmwareVersion, transport, capabilities } = cam.info;
    const p = this.client
      .registerCamera({ manufacturer, model, firmware: firmwareVersion, transport, capabilities: [...capabilities] })
      .then(
        res => {
          cam.serverId = res.ID;
          this.persistSoon();
        },
        e => {
          if (!isTransient(e)) {
            cam.refused = true;
            this.persistSoon();
          }
        },
      )
      .finally(() => this.registering.delete(cam));
    this.registering.set(cam, p);
    return p;
  }

  private nextBatch(): LedgerEntry[] {
    const out: LedgerEntry[] = [];
    for (const e of this.ledger.entries.values()) {
      if (e.meta !== 'pending') continue;
      out.push(e);
      if (out.length >= this.batchSize) break;
    }
    return out;
  }

  /**
   * Gửi một lô; nếu server từ chối NỘI DUNG thì chia đôi để cô lập tấm hỏng.
   *
   * Server từ chối cả lô mà không nói tấm nào sai. Không cô lập thì một bản ghi
   * hỏng (ngày chụp méo chẳng hạn) giữ 199 tấm còn lại khỏi server mãi mãi. Chia
   * đôi tốn cỡ log2(n) lời gọi cho mỗi tấm hỏng.
   */
  private async sendIsolating(batch: LedgerEntry[]): Promise<void> {
    if (this.disposed) return;
    let ids: Record<string, string>;
    try {
      ids = (await this.client.batchImages(this.sessionId, batch.map(e => this.toInput(e)))).ids;
    } catch (e) {
      if (this.disposed) return;
      if (isTransient(e) || isSessionWide(e)) throw e;
      if (batch.length === 1) {
        batch[0]!.meta = 'failed';
        batch[0]!.metaError = errorInfo(e).message;
        this.changed();
        return;
      }
      const mid = Math.ceil(batch.length / 2);
      await this.sendIsolating(batch.slice(0, mid));
      await this.sendIsolating(batch.slice(mid));
      return;
    }

    if (this.disposed) return;
    this.metaAttempts = 0;
    let accepted = 0;
    for (const e of batch) {
      const id = ids[e.item.id];
      if (id) {
        e.imageId = id;
        e.meta = 'accepted';
        accepted++;
      } else {
        // Không có id thì mọi bước sau đều vô nghĩa; để "pending" sẽ gửi lại vô hạn.
        e.meta = 'failed';
        e.metaError = t('server_did_not_return_an_id');
      }
    }
    if (accepted > 0) this.opts.onAccepted?.();
    this.changed();
    this.drainAssets();
  }

  // --- file preview ---------------------------------------------------------

  private isUploadable(e: LedgerEntry): boolean {
    return e.meta === 'accepted' && e.asset === 'waiting' && e.preview !== undefined;
  }

  private drainAssets(): void {
    if (!this.hydrated || this.disposed || this.assetTimer !== null || this.assetHalt) return;

    const ready: LedgerEntry[] = [];
    let skipped = false;
    for (const e of this.ledger.entries.values()) {
      if (!this.isUploadable(e) || this.uploading.has(e.item.id)) continue;
      // Máy chủ đã có preview (kể cả nhận ra sau khi khôi phục hàng đợi): khỏi tải lại.
      if (this.opts.alreadyUploaded?.(e.item.id)) {
        e.asset = 'done';
        skipped = true;
        continue;
      }
      ready.push(e);
    }
    if (skipped) this.changed();
    if (ready.length === 0) return;

    if (this.storage === null) {
      void this.askStorage();
      return;
    }
    if (this.storage === 'device') {
      for (const e of ready) e.asset = 'skipped';
      this.changed();
      return;
    }

    for (const e of ready) {
      if (this.uploading.size >= this.uploadConcurrency) break;
      void this.runUpload(e);
    }
  }

  private async askStorage(): Promise<void> {
    if (this.askingStorage) return;
    this.askingStorage = true;
    const epoch = this.storageEpoch;
    try {
      const { selected } = await this.client.storageOptions();
      if (this.disposed) return;
      if (epoch === this.storageEpoch) this.storage = selected;
      this.assetAttempts = 0;
    } catch (e) {
      if (this.disposed) return;
      this.failAssetsGlobally(e);
    } finally {
      this.askingStorage = false;
    }
    this.changed();
    this.drainAssets();
  }

  private async runUpload(entry: LedgerEntry): Promise<void> {
    const id = entry.item.id;
    this.uploading.add(id);
    try {
      await this.uploadOne(entry);
    } catch (e) {
      if (!this.disposed) this.onUploadError(entry, e);
    } finally {
      this.uploading.delete(id);
    }
    if (this.disposed) return;
    this.changed();
    this.drainAssets();
  }

  private async uploadOne(entry: LedgerEntry): Promise<void> {
    const imageId = entry.imageId!;
    const preview = entry.preview!;

    // File đã lên mà chỉ bước xác nhận hỏng thì KHÔNG tải lại: với Drive, mỗi lần
    // PUT tạo thêm một file trùng trong Drive của người dùng.
    if (!entry.uploaded) {
      const byteSize = preview.byteSize > 0 ? preview.byteSize : await this.measureFile(preview.uri);
      if (this.disposed) return;
      const target = await this.client.requestUpload(imageId, { tier: 'preview', byteSize });
      if (this.disposed) return;

      const res = await this.putFile(preview.uri, target);
      if (res.status < 200 || res.status >= 300) {
        throw Object.assign(new Error(t('storage_returned_http_p0', { p0: res.status })), {
          status: res.status,
          fromStorage: true,
        });
      }
      entry.uploaded = {
        tier: 'preview',
        storageKey: target.provider === 'google_drive' ? driveFileId(res.body) : target.storageKey,
        byteSize,
        width: preview.width,
        height: preview.height,
      };
      // Ghi ngay lên đĩa trước khi confirm: app bị tắt ở đây thì lần sau chỉ
      // confirm lại, không PUT lần nữa (Drive sẽ tạo file trùng).
      await this.persistNow();
      if (this.disposed) return;
    }

    await this.client.confirmAsset(imageId, entry.uploaded);
    if (this.disposed) return;
    entry.uploaded = undefined;
    entry.asset = 'done';
    this.assetAttempts = 0;
    this.assetError = null;
    this.persistSoon();
    this.opts.onAccepted?.();
  }

  private onUploadError(entry: LedgerEntry, e: unknown): void {
    const { status, message } = errorInfo(e);
    const fromStorage = (e as { fromStorage?: unknown }).fromStorage === true;

    if (isTransient(e)) {
      this.failAssetsGlobally(e);
      return;
    }
    if (!fromStorage && [401, 409, 501, 507].includes(status)) {
      this.failAssetsGlobally(e);
      return;
    }

    entry.uploaded = undefined;
    entry.assetRejections++;
    // Server từ chối vì người dùng vừa chuyển sang "chỉ lưu trên máy" ở thiết bị
    // khác cũng ra 400 — hỏi lại nơi lưu trữ trước khi thử lần nữa.
    if (!fromStorage) this.storage = null;
    if (entry.assetRejections >= MAX_ASSET_REJECTIONS) {
      entry.asset = 'failed';
      this.assetError = t('could_not_download_preview_of_p0_p1', { p0: entry.item.filename, p1: message });
    }
  }

  /** Lỗi không phải của riêng file nào: chờ rồi thử lại, hoặc ngừng hẳn. */
  private failAssetsGlobally(e: unknown): void {
    const { status, message } = errorInfo(e);
    if (isTransient(e)) {
      if (this.assetTimer !== null) return;
      this.assetAttempts++;
      this.assetTimer = this.clock.setTimeout(() => {
        this.assetTimer = null;
        this.drainAssets();
      }, backoff(this.assetAttempts));
      return;
    }
    if (status === 501) {
      // Máy chủ chưa bật lưu trữ: trạng thái bình thường của bản triển khai đó,
      // không phải lỗi để báo người dùng.
      this.storage = 'device';
      return;
    }
    this.assetHalt =
      status === 507
        ? t('storage_is_full_photos_are_still_safe_on_the_car')
        : t('stopped_uploading_previews_p0', { p0: message });
  }

  private resetAssets(): void {
    this.storage = null;
    this.storageEpoch++;
    this.assetHalt = null;
    this.assetError = null;
    this.assetAttempts = 0;
    this.assetTimer = this.cancel(this.assetTimer);
    this.unskip();
  }

  private unskip(): void {
    for (const e of this.ledger.entries.values()) if (e.asset === 'skipped') e.asset = 'waiting';
  }

  private toInput({ item, cameraId }: LedgerEntry): ImageInput {
    return {
      clientId: item.id,
      filename: item.filename,
      format: item.format,
      byteSize: item.byteSize,
      capturedAt: item.capturedAt,
      isRaw: item.isRaw,
      cameraId: this.ledger.cameras.get(cameraId ?? '')?.serverId,
    };
  }

  // --- trợ giúp -------------------------------------------------------------

  private cancel(handle: unknown): null {
    if (handle !== null) this.clock.clearTimeout(handle);
    return null;
  }

  private changed(): void {
    if (!this.disposed) {
      this.persistSoon();
      this.opts.onChange?.();
    }
  }

  // --- hàng đợi bền ---------------------------------------------------------

  private noteStorageWarning(w: StorageWarning): void {
    this.storageError = w.message;
    this.opts.onStorageWarning?.(w);
    if (!this.disposed) this.opts.onChange?.();
  }

  private clearStorageWarning(): void {
    if (this.storageError === null) return;
    this.storageError = null;
    if (!this.disposed) this.opts.onChange?.();
  }

  private async hydrate(): Promise<void> {
    let restored = false;
    try {
      if (this.records && this.storageName) {
        const saved = await this.records.read(this.storageName, parseUploadRecord);
        if (saved) {
          this.applyRestored(saved);
          restored = true;
        }
      }
    } finally {
      this.hydrated = true;
      this.unskip();
      if (restored) this.changed();
      if (!this.disposed) this.kick();
    }
  }

  private applyRestored(saved: PersistedUpload) {
    const current = [...this.ledger.entries];
    const merged = new Map<string, LedgerEntry>();
    const restored = new Set<string>();
    for (const row of saved.entries) {
      restored.add(row.item.id);
      const have = this.ledger.entries.get(row.item.id);
      if (have) {
        merged.set(row.item.id, have);
        continue;
      }
      const entry: LedgerEntry = {
        item: row.item,
        cameraId: row.cameraId,
        imported: row.imported,
        meta: row.meta,
        metaError: row.metaError,
        imageId: row.imageId,
        preview: row.preview,
        asset: this.opts.alreadyUploaded?.(row.item.id) ? 'done' : row.asset,
        assetRejections: row.assetRejections,
        uploaded: row.uploaded,
      };
      merged.set(row.item.id, entry);
      this.ledger.seen.add(row.item.id);
    }
    // Ảnh mới thêm trong lúc đọc đĩa đứng SAU ảnh cũ để giữ đúng thứ tự.
    for (const [id, entry] of current) if (!merged.has(id) && !restored.has(id)) merged.set(id, entry);
    this.ledger.entries.clear();
    for (const [id, entry] of merged) this.ledger.entries.set(id, entry);
    for (const cam of saved.cameras) {
      if (!this.ledger.cameras.has(cam.id)) {
        this.ledger.cameras.set(cam.id, { info: cam.info, serverId: cam.serverId, refused: cam.refused });
      }
    }
  }

  /** Đã xong hẳn thì không cần ghi lại: metadata đã lên và preview không còn chờ. */
  private isPersistedFinished(e: LedgerEntry): boolean {
    if (e.meta !== 'accepted') return false;
    if (e.asset === 'done' || e.asset === 'skipped') return true;
    // Đã nhận metadata mà mất preview sau khi tắt app thì không còn gì để tải lên.
    return e.asset === 'waiting' && e.preview === undefined && e.uploaded === undefined;
  }

  private snapshotRecord(): PersistedUpload | null {
    const entries: PersistedUploadEntry[] = [];
    for (const e of this.ledger.entries.values()) {
      if (this.isPersistedFinished(e)) continue;
      entries.push({
        item: e.item,
        ...(e.cameraId !== undefined ? { cameraId: e.cameraId } : {}),
        ...(e.imported !== undefined ? { imported: e.imported } : {}),
        meta: e.meta,
        ...(e.metaError !== undefined ? { metaError: e.metaError } : {}),
        ...(e.imageId !== undefined ? { imageId: e.imageId } : {}),
        ...(e.preview !== undefined ? { preview: e.preview } : {}),
        asset: e.asset,
        assetRejections: e.assetRejections,
        ...(e.uploaded !== undefined ? { uploaded: e.uploaded } : {}),
      });
    }
    if (entries.length === 0) return null;
    const cameras: PersistedUploadCamera[] = [];
    for (const [id, c] of this.ledger.cameras) {
      cameras.push({
        id,
        info: { ...c.info, capabilities: [...c.info.capabilities] },
        ...(c.serverId !== undefined ? { serverId: c.serverId } : {}),
        ...(c.refused !== undefined ? { refused: c.refused } : {}),
      });
    }
    return { v: 1, entries, cameras };
  }

  private async writeSnapshot(records: DurableRecords, name: string): Promise<void> {
    const snap = this.snapshotRecord();
    if (!snap) {
      const ok = await records.remove(name);
      if (ok) this.clearStorageWarning();
    } else {
      const ok = await records.write(name, snap);
      if (ok) this.clearStorageWarning();
    }
  }

  private persistSoon(): void {
    if (!this.records || !this.storageName || this.persistQueued) return;
    this.persistQueued = true;
    const records = this.records;
    const name = this.storageName;
    this.persistTail = this.persistTail
      .then(async () => {
        this.persistQueued = false;
        await this.hydratePromise;
        await this.writeSnapshot(records, name);
      })
      .catch(() => {});
  }

  private persistNow(): Promise<void> {
    if (!this.records || !this.storageName) return Promise.resolve();
    const records = this.records;
    const name = this.storageName;
    const task = this.persistTail
      .then(async () => {
        await this.hydratePromise;
        await this.writeSnapshot(records, name);
      })
      .catch(() => {});
    this.persistTail = task;
    return task;
  }

  /** Chờ mọi lượt ghi đã xếp hàng xong — test và lúc vào nền dùng. */
  async whenPersisted(): Promise<void> {
    await this.hydratePromise;
    for (let i = 0; i < 100; i++) {
      const tail = this.persistTail;
      await tail;
      if (tail === this.persistTail && !this.persistQueued) break;
    }
  }
}

// ---------------------------------------------------------------------------
// Bản ghi hàng đợi trên đĩa
// ---------------------------------------------------------------------------

interface PersistedUploadEntry {
  item: CaptureItemRef;
  cameraId?: string;
  imported?: boolean;
  meta: LedgerEntry['meta'];
  metaError?: string;
  imageId?: string;
  preview?: ImageHandle;
  asset: LedgerEntry['asset'];
  assetRejections: number;
  uploaded?: ConfirmAssetRequest;
}

interface PersistedUploadCamera {
  id: string;
  info: CameraInfo;
  serverId?: string;
  refused?: boolean;
}

interface PersistedUpload {
  v: 1;
  entries: PersistedUploadEntry[];
  cameras: PersistedUploadCamera[];
}

const IMAGE_FORMATS = ['NEF', 'NRW', 'JPEG', 'HEIF', 'TIFF', 'MOV', 'MP4', 'unknown'];
const ASSET_TIERS = ['thumb', 'preview', 'proxy', 'original', 'export'];
const CAPABILITIES = [
  'remoteShutter',
  'liveView',
  'settingsRead',
  'settingsWrite',
  'tetheredEvents',
  'storageBrowse',
  'previewWithoutFullDownload',
  'videoRecord',
];

function parseUploadRecord(raw: unknown): PersistedUpload | null {
  if (!isObject(raw) || raw.v !== 1 || !Array.isArray(raw.entries) || !Array.isArray(raw.cameras)) {
    return null;
  }
  if (raw.entries.length > 20_000 || raw.cameras.length > 2_000) return null;
  const entries: PersistedUploadEntry[] = [];
  for (const r of raw.entries) {
    const item = parseItem(r);
    if (!item) return null;
    if (!isObject(r)) return null;
    if (!['pending', 'accepted', 'failed'].includes(r.meta as string)) return null;
    if (!['waiting', 'done', 'skipped', 'failed'].includes(r.asset as string)) return null;
    if (!isNum(r.assetRejections) || r.assetRejections < 0) return null;
    if (r.cameraId !== undefined && !isStr(r.cameraId)) return null;
    if (r.imported !== undefined && !isBool(r.imported)) return null;
    if (r.metaError !== undefined && !isStr(r.metaError)) return null;
    if (r.imageId !== undefined && !isStr(r.imageId)) return null;
    if (r.preview !== undefined && !parseHandle(r.preview)) return null;
    if (r.uploaded !== undefined && !parseConfirm(r.uploaded)) return null;
    entries.push({
      item,
      ...(r.cameraId !== undefined ? { cameraId: r.cameraId } : {}),
      ...(r.imported !== undefined ? { imported: r.imported } : {}),
      meta: r.meta as LedgerEntry['meta'],
      ...(r.metaError !== undefined ? { metaError: r.metaError } : {}),
      ...(r.imageId !== undefined ? { imageId: r.imageId } : {}),
      ...(r.preview !== undefined ? { preview: r.preview as ImageHandle } : {}),
      asset: r.asset as LedgerEntry['asset'],
      assetRejections: r.assetRejections,
      ...(r.uploaded !== undefined ? { uploaded: r.uploaded as ConfirmAssetRequest } : {}),
    });
  }
  const cameras: PersistedUploadCamera[] = [];
  for (const c of raw.cameras) {
    if (!isObject(c) || !isStr(c.id) || !isObject(c.info)) return null;
    const info = c.info;
    if (
      !isStr(info.id) ||
      !isStr(info.manufacturer) ||
      !isStr(info.model) ||
      (info.transport !== 'usb' && info.transport !== 'wifi') ||
      !Array.isArray(info.capabilities) ||
      !info.capabilities.every(cap => isStr(cap) && CAPABILITIES.includes(cap))
    ) {
      return null;
    }
    if (info.firmwareVersion !== undefined && !isStr(info.firmwareVersion)) return null;
    if (c.serverId !== undefined && !isStr(c.serverId)) return null;
    if (c.refused !== undefined && !isBool(c.refused)) return null;
    cameras.push({
      id: c.id,
      info: {
        id: info.id,
        manufacturer: info.manufacturer,
        model: info.model,
        ...(info.firmwareVersion !== undefined ? { firmwareVersion: info.firmwareVersion } : {}),
        transport: info.transport,
        capabilities: info.capabilities as CameraInfo['capabilities'],
      },
      ...(c.serverId !== undefined ? { serverId: c.serverId } : {}),
      ...(c.refused !== undefined ? { refused: c.refused } : {}),
    });
  }
  return { v: 1, entries, cameras };
}

function parseItem(raw: Record<string, unknown> | unknown): CaptureItemRef | null {
  if (!isObject(raw)) return null;
  const i = raw.item;
  if (!isObject(i)) return null;
  if (
    !isStr(i.id) ||
    !isStr(i.filename) ||
    !isStr(i.format) ||
    !IMAGE_FORMATS.includes(i.format) ||
    !isNum(i.byteSize) ||
    i.byteSize < 0 ||
    !isStr(i.capturedAt) ||
    !isBool(i.isRaw) ||
    !isBool(i.hasEmbeddedPreview)
  ) {
    return null;
  }
  return {
    id: i.id,
    filename: i.filename,
    format: i.format as CaptureItemRef['format'],
    byteSize: i.byteSize,
    capturedAt: i.capturedAt,
    isRaw: i.isRaw,
    hasEmbeddedPreview: i.hasEmbeddedPreview,
  };
}

function parseHandle(raw: unknown): ImageHandle | null {
  if (!isObject(raw)) return null;
  if (!isStr(raw.uri) || !isNum(raw.width) || !isNum(raw.height) || !isNum(raw.byteSize)) return null;
  if (raw.width < 0 || raw.height < 0 || raw.byteSize < 0) return null;
  return { uri: raw.uri, width: raw.width, height: raw.height, byteSize: raw.byteSize };
}

function parseConfirm(raw: unknown): ConfirmAssetRequest | null {
  if (!isObject(raw)) return null;
  if (!isStr(raw.tier) || !ASSET_TIERS.includes(raw.tier)) return null;
  if (!isStr(raw.storageKey) || !isNum(raw.byteSize) || raw.byteSize < 0) return null;
  if (raw.width !== undefined && !isNum(raw.width)) return null;
  if (raw.height !== undefined && !isNum(raw.height)) return null;
  return {
    tier: raw.tier as ConfirmAssetRequest['tier'],
    storageKey: raw.storageKey,
    byteSize: raw.byteSize,
    ...(raw.width !== undefined ? { width: raw.width } : {}),
    ...(raw.height !== undefined ? { height: raw.height } : {}),
  };
}

/**
 * Với Drive, khoá lưu trữ là id file do GOOGLE cấp, chỉ có trong trả lời của lần
 * PUT cuối — server không thể biết trước.
 */
export function driveFileId(body: string): string {
  let id: unknown;
  try {
    id = (JSON.parse(body) as { id?: unknown } | null)?.id;
  } catch {
    id = undefined;
  }
  if (typeof id !== 'string' || id === '') {
    throw Object.assign(new Error(t('google_drive_did_not_return_a_file_id')), {
      status: 422,
      fromStorage: true,
    });
  }
  return id;
}
