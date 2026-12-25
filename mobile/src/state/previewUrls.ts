import { toApiError, type ApiClient, type AssetTier, type ImageRecord } from '../api/client';

const SCHEME = 'asset://';

/** Hết hạn sớm hơn thật một chút, để URL không chết giữa lúc đang tải. */
const EXPIRY_MARGIN_MS = 60_000;
/** Lượt hỏng được nhớ ngắn: cuộn qua lại không dội vào một server đang lỗi. */
const FAILURE_TTL_MS = 15_000;
const MAX_CONCURRENT = 6;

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
}

/** Đổi `asset://` thành URL tải thật, nhớ tới khi hết hạn. */
export class PreviewUrls {
  private readonly cache = new Map<string, Entry>();
  private readonly inflight = new Map<string, Promise<string | null>>();
  private active = 0;
  private readonly waiting: Array<() => void> = [];

  constructor(
    private readonly client: ApiClient,
    private readonly now: () => number = Date.now,
  ) {}

  /** URL đang còn hạn, `null` nếu biết chắc không xem được, `undefined` nếu chưa biết. */
  peek(uri: string): string | null | undefined {
    const e = this.cache.get(uri);
    return e && e.until > this.now() ? e.url : undefined;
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
    await this.acquire();
    try {
      const t = await this.client.downloadUrl(m[1]!, m[2] as AssetTier);
      // Drive bắt gửi kèm Authorization, mà Skia tải ảnh theo URL trần. Kéo bytes
      // qua JS để lách là vi phạm luật số 2, nên coi như không xem được.
      const needsHeaders = !!t.headers && Object.keys(t.headers).length > 0;
      const until = Date.parse(t.expiresAt) - EXPIRY_MARGIN_MS;
      const url = needsHeaders ? null : t.url;
      this.cache.set(uri, { url, until: Number.isFinite(until) ? until : 0 });
      return url;
    } catch (e) {
      // Mất phiên thì App đã lo; các lỗi khác chỉ khiến ô này hiện chỗ trống.
      if (toApiError(e).code !== 'unauthorized') {
        this.cache.set(uri, { url: null, until: this.now() + FAILURE_TTL_MS });
      }
      return null;
    } finally {
      this.release();
    }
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
