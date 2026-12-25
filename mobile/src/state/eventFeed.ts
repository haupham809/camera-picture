import {
  openEventStream,
  realTimer,
  type SseEvent,
  type StreamEnd,
  type XhrLike,
} from '../api/eventStream';
import { Observable } from './observable';

/** Loại lời nhắc máy chủ gửi; chỉ là gợi ý để kéo lại, không mang dữ liệu. */
export type HintKind = 'revision' | 'feedback' | 'job' | 'resync';

export type FeedStatus = 'idle' | 'connecting' | 'live' | 'retrying' | 'off' | 'paused';

export interface FeedState {
  status: FeedStatus;
}

/**
 * Nhịp hỏi định kỳ khi KHÔNG có luồng trực tiếp, và khi đang có.
 *
 * Luồng trực tiếp đã báo thay đổi ngay khi chúng xảy ra; lượt hỏi kéo giãn chỉ còn
 * là lưới an toàn cho lời nhắc bị mất (máy chủ khởi động lại, mạng chập chờn kéo
 * dài). Rớt luồng là quay ngay về nhịp cũ.
 */
export const POLL_MS = 20_000;
export const LIVE_POLL_MS = 5 * 60_000;

export function pollDelayMs(status: FeedStatus): number {
  return status === 'live' ? LIVE_POLL_MS : POLL_MS;
}

const MIN_DELAY = 1_000;
const MAX_DELAY = 60_000;
/** Rải lên tới +50% để nhiều máy không cùng nối lại một lúc khi máy chủ vừa sống lại. */
const JITTER = 0.5;

export interface FeedOptions {
  /** Gọi lại MỖI lần nối: token có thể đã đổi, và địa chỉ không bao giờ chứa token. */
  endpoint: () => { url: string; headers: Record<string, string> };
  onHint: (kind: HintKind) => void;
  makeXhr?: () => XhrLike;
  setTimer?: (fn: () => void, ms: number) => () => void;
  random?: () => number;
}

/**
 * Giữ một luồng lời nhắc cho buổi chụp đang mở: nối lại có giãn cách khi rớt,
 * dừng hẳn khi máy chủ không có endpoint, và nhường chỗ khi app vào nền.
 *
 * Không dùng EventSource vì nó không gửi được header, tức là phải đưa token vào URL.
 */
export class EventFeed extends Observable<FeedState> {
  private readonly setTimer: (fn: () => void, ms: number) => () => void;
  private readonly random: () => number;
  private wanted = false;
  private foreground = true;
  /** Tăng mỗi lần mở/đóng để bỏ qua callback của luồng cũ. */
  private gen = 0;
  private closeStream: (() => void) | null = null;
  private cancelTimer: (() => void) | null = null;
  private backoff = MIN_DELAY;

  constructor(private readonly opts: FeedOptions) {
    super({ status: 'idle' });
    this.setTimer = opts.setTimer ?? realTimer;
    this.random = opts.random ?? Math.random;
  }

  /** Bắt đầu khi màn hình buổi chụp mở. */
  start(): void {
    if (this.wanted) return;
    this.wanted = true;
    if (this.foreground) this.open();
    else this.set({ status: 'paused' });
  }

  /** Dừng khi rời màn hình hoặc đăng xuất. */
  stop(): void {
    this.wanted = false;
    this.gen++;
    this.cancelTimer?.();
    this.cancelTimer = null;
    const close = this.closeStream;
    this.closeStream = null;
    close?.();
    this.set({ status: 'idle' });
  }

  /** App vào nền thì đóng luồng; quay lại thì nối ngay và kéo bù. */
  setForeground(active: boolean): void {
    if (this.foreground === active) return;
    this.foreground = active;
    if (!this.wanted) return;
    if (!active) {
      this.gen++;
      this.cancelTimer?.();
      this.cancelTimer = null;
      const close = this.closeStream;
      this.closeStream = null;
      close?.();
      this.set({ status: 'paused' });
      return;
    }
    // Trong lúc chạy nền có thể đã lỡ lời nhắc; kiểm tra lại ngay rồi mới nghe tiếp.
    this.backoff = MIN_DELAY;
    this.opts.onHint('resync');
    this.open();
  }

  private open(): void {
    this.cancelTimer?.();
    this.cancelTimer = null;
    if (!this.wanted || !this.foreground) return;
    const gen = ++this.gen;
    this.closeStream = null;
    this.set({ status: 'connecting' });
    let ep: { url: string; headers: Record<string, string> };
    try {
      ep = this.opts.endpoint();
    } catch {
      this.ended({ status: 0, rotate: false, retryMs: null });
      return;
    }
    const close = openEventStream({
      url: ep.url,
      headers: ep.headers,
      onOpen: () => {
        if (gen !== this.gen) return;
        this.backoff = MIN_DELAY;
        this.set({ status: 'live' });
      },
      onEvent: e => {
        if (gen === this.gen) this.hinted(e);
      },
      onEnd: end => {
        if (gen === this.gen) this.ended(end);
      },
      makeXhr: this.opts.makeXhr,
      setTimer: this.setTimer,
    });
    if (gen === this.gen) this.closeStream = close;
  }

  private hinted(e: SseEvent): void {
    switch (e.event) {
      case 'revision':
      case 'feedback':
      case 'job':
      case 'resync':
        this.opts.onHint(e.event);
        break;
    }
  }

  private ended(end: StreamEnd): void {
    this.gen++;
    this.closeStream = null;
    if (!this.wanted || !this.foreground) return;
    // 501: máy chủ cũ hoặc chưa bật; 404: buổi chụp đã xoá (hoặc không phải của ta);
    // 401/403: token đã bị thu hồi. Nối lại chỉ lặp đúng câu trả lời đó.
    if (end.status === 401 || end.status === 403 || end.status === 404 || end.status === 501) {
      this.set({ status: 'off' });
      return;
    }
    if (end.rotate) {
      // Chạm trần responseText: thay kết nối mới ngay, chuyện bình thường.
      this.backoff = MIN_DELAY;
      this.set({ status: 'retrying' });
      this.schedule(0);
      return;
    }
    if (this.getSnapshot().status === 'live') {
      // Rớt giữa chừng: có thể đã lỡ lời nhắc, kéo bù một lần trong lúc chờ nối lại.
      this.opts.onHint('resync');
    }
    let delay: number;
    if (end.retryMs !== null && end.retryMs > 0) {
      // Máy chủ bảo chờ (thường là bị ngắt vì mở quá nhiều kết nối): phải nghe.
      delay = Math.max(end.retryMs, MIN_DELAY);
      this.backoff = MIN_DELAY;
    } else {
      const base = this.backoff;
      delay = Math.min(MAX_DELAY, base + Math.floor(this.random() * base * JITTER));
      this.backoff = Math.min(MAX_DELAY, base * 2);
    }
    this.set({ status: 'retrying' });
    this.schedule(delay);
  }

  private schedule(ms: number): void {
    this.cancelTimer?.();
    this.cancelTimer = this.setTimer(() => {
      this.cancelTimer = null;
      this.open();
    }, ms);
  }
}
