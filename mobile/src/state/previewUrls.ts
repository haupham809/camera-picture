import { toApiError, type ApiClient, type AssetTier, type ImageRecord } from '../api/client';

const SCHEME = 'asset://';

/** Hết hạn sớm hơn thật một chút, để URL không chết giữa lúc đang tải. */
const EXPIRY_MARGIN_MS = 60_000;
/** Lượt hỏng được nhớ ngắn: cuộn qua lại không dội vào một server đang lỗi. */
const FAILURE_TTL_MS = 15_000;
const MAX_CONCURRENT = 6;
/** Số file tạm giữ trên máy. Ô ảnh đã vẽ xong không cần file nữa. */
const MAX_FILES = 80;

/** Tải một ảnh cần header về thành thứ mở được bằng địa chỉ trần. Bytes không qua JS. */
export interface PreviewFiles {
  download(url: string, headers: Record<string, string>, filename: string): Promise<string>;
  remove(uri: string): Promise<void>;
}

/**
 * Chọn nguồn hiển thị cho một ảnh.
 *
 * Bản cục bộ đứng trước: nó có ngay sau khi bấm máy, không cần mạng. Bản trên
 * server chỉ trả một địa chỉ `asset://`, GradedImage đổi ra URL thật khi ô ảnh
 * THỰC SỰ hiện ra — buổi chụp 2000 tấm mà xin 2000 URL lúc mở là quá đắt.
 */
export function previewUriFor(
  img: ImageRecord,
  localPreviews: ReadonlyMap<string, string>,
): string {
  const local = localPreviews.get(img.clientId);
  if (local) return local;
  const tiers: AssetTier[] = ['preview', 'thumb', 'proxy'];
  // Bản gốc chỉ xem được khi nó là JPEG; điện thoại không decode RAW (ADR 0001).
  if (!img.isRaw && img.format === 'JPEG') tiers.push('original');
  const tier = tiers.find(t => img.assets?.[t]);
  if (!tier) return '';
  // Kèm khoá lưu trữ để thay preview mới là thành địa chỉ mới, không dính cache.
  return `${SCHEME}${img.id}/${tier}?k=${encodeURIComponent(img.assets![tier]!.storageKey)}`;
}

export function isAssetUri(uri: string): boolean {
  return uri.startsWith(SCHEME);
}

interface Entry {
  url: string | null;
  until: number;
  /** `url` là file tạm của ta, phải xoá khi bỏ. */
  file?: boolean;
  /** Ảnh vẫn còn, nhưng máy chủ mất quyền mở nơi lưu của người dùng. */
  unlinked?: boolean;
}

/** Đổi `asset://` thành URL tải thật, nhớ tới khi hết hạn. */
export class PreviewUrls {
  private readonly cache = new Map<string, Entry>();
  private readonly inflight = new Map<string, Promise<string | null>>();
  private active = 0;
  private seq = 0;
  private epoch = 0;
  private readonly waiting: Array<() => void> = [];

  constructor(
    private readonly client: ApiClient,
    private readonly now: () => number = Date.now,
    private readonly files: PreviewFiles | null = null,
  ) {}

  /** URL đang còn hạn, `null` nếu biết chắc không xem được, `undefined` nếu chưa biết. */
  peek(uri: string): string | null | undefined {
    const e = this.cache.get(uri);
    return e && e.until > this.now() ? e.url : undefined;
  }

  /** Lượt hỏng gần nhất là do cần liên kết lại nơi lưu trữ, không phải do mất ảnh. */
  needsRelink(uri: string): boolean {
    return this.cache.get(uri)?.unlinked === true;
  }

  /** Xoá mọi file tạm: đổi tài khoản thì ảnh của người trước không được ở lại máy. */
  dispose(): void {
    this.epoch++;
    const old = [...this.cache.values()];
    this.cache.clear();
    for (const e of old) this.discard(e);
  }

  resolve(uri: string): Promise<string | null> {
    const cached = this.peek(uri);
    if (cached !== undefined) return Promise.resolve(cached);
    const running = this.inflight.get(uri);
    if (running) return running;
    const p = this.fetch(uri).finally(() => this.inflight.delete(uri));
    this.inflight.set(uri, p);
    return p;
  }

  private async fetch(uri: string): Promise<string | null> {
    const m = /^asset:\/\/([^/]+)\/([^?]+)/.exec(uri);
    if (!m) return null;
    const epoch = this.epoch;
    await this.acquire();
    try {
      const t = await this.client.downloadUrl(m[1]!, m[2] as AssetTier);
      const expires = Date.parse(t.expiresAt) - EXPIRY_MARGIN_MS;
      const until = Number.isFinite(expires) ? expires : 0;
      // Drive bắt gửi kèm Authorization, mà Skia chỉ tải được URL trần: để phía native
      // tải về file. Kéo bytes qua JS để lách là vi phạm luật số 2.
      if (t.headers && Object.keys(t.headers).length > 0) {
        return await this.fetchFile(uri, t.url, t.headers, until, epoch);
      }
      this.put(uri, { url: t.url, until }, epoch);
      return t.url;
    } catch (e) {
      // Mất phiên thì App đã lo; các lỗi khác chỉ khiến ô này hiện chỗ trống.
      const { code } = toApiError(e);
      if (code !== 'unauthorized') {
        const unlinked = code === 'not_linked';
        this.put(uri, { url: null, until: this.now() + FAILURE_TTL_MS, unlinked }, epoch);
      }
      return null;
    } finally {
      this.release();
    }
  }

  private async fetchFile(
    uri: string,
    url: string,
    headers: Record<string, string>,
    until: number,
    epoch: number,
  ): Promise<string | null> {
    let file: string | null = null;
    let unlinked = false;
    try {
      // Tên mới mỗi lần: ghi đè lên file mà một ô ảnh khác đang đọc là ra ảnh vỡ.
      file = (await this.files?.download(url, headers, `xem-${++this.seq}.jpg`)) ?? null;
    } catch (e) {
      // Quyền vừa bị gỡ thì vé máy chủ cấp vẫn trông hợp lệ, và Google mới là bên từ chối.
      unlinked = /\bHTTP 401\b/.test(e instanceof Error ? e.message : String(e));
    }
    if (!file) {
      this.put(uri, { url: null, until: this.now() + FAILURE_TTL_MS, unlinked }, epoch);
      return null;
    }
    return this.put(uri, { url: file, until, file: true }, epoch) ? file : null;
  }

  /** Trả false khi kết quả về sau `dispose`: file của nó cũng bị xoá luôn. */
  private put(uri: string, e: Entry, epoch: number): boolean {
    if (epoch !== this.epoch) {
      this.discard(e);
      return false;
    }
    const old = this.cache.get(uri);
    // Xoá trước để địa chỉ này đứng cuối thứ tự, tức là mới nhất.
    this.cache.delete(uri);
    this.cache.set(uri, e);
    if (old) this.discard(old);
    if (e.file) this.trimFiles();
    return true;
  }

  private trimFiles(): void {
    const kept = [...this.cache].filter(([, e]) => e.file);
    for (const [uri, e] of kept.slice(0, Math.max(0, kept.length - MAX_FILES))) {
      this.cache.delete(uri);
      this.discard(e);
    }
  }

  private discard(e: Entry): void {
    if (e.file && e.url) this.files?.remove(e.url).catch(() => {});
  }

  private async acquire(): Promise<void> {
    if (this.active < MAX_CONCURRENT) {
      this.active++;
      return;
    }
    // Lượt được đánh thức THỪA HƯỞNG suất của lượt vừa xong, nên không tăng đếm.
    await new Promise<void>(resolve => this.waiting.push(resolve));
  }

  private release(): void {
    const next = this.waiting.shift();
    if (next) next();
    else this.active--;
  }
}
