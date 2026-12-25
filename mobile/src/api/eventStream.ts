/**
 * Client server-sent events trên XMLHttpRequest.
 *
 * Vì sao không dùng thứ có sẵn: `fetch` của React Native đợi đủ thân mới trả lời, còn
 * EventSource (chỉ có trên trình duyệt) không gửi được header, tức là phải đưa token vào
 * URL và để nó nằm lại trong log của mọi proxy. XHR của React Native thì giao từng phần
 * thân qua `readyState === 3`, miễn là đã gắn `onreadystatechange` TRƯỚC `send`.
 */

export interface SseEvent {
  event: string;
  data: string;
}

/** Bộ đọc text/event-stream, nhận chữ theo từng mẩu cắt ở bất kỳ đâu. */
export class SseParser {
  /** Phần dòng chưa kết thúc. */
  private rest = '';
  private started = false;
  /** Mẩu trước kết thúc bằng CR: LF đứng đầu mẩu này là nửa sau của cùng một dấu xuống dòng. */
  private afterCr = false;
  private event = '';
  private data: string[] = [];

  /** `retry:` gần nhất máy chủ gửi, mili giây. */
  retryMs: number | null = null;

  push(chunk: string): SseEvent[] {
    let text = chunk;
    if (!text) return [];
    if (!this.started) {
      this.started = true;
      if (text.startsWith('\uFEFF')) text = text.slice(1);
    }
    if (this.afterCr && text.startsWith('\n')) text = text.slice(1);
    this.afterCr = chunk.endsWith('\r');

    const lines = (this.rest + text).split(/\r\n|\r|\n/);
    this.rest = lines.pop()!;
    const out: SseEvent[] = [];
    for (const line of lines) {
      if (line === '') {
        if (this.data.length > 0) out.push({ event: this.event || 'message', data: this.data.join('\n') });
        this.event = '';
        this.data = [];
      } else this.field(line);
    }
    return out;
  }

  private field(line: string): void {
    const colon = line.indexOf(':');
    if (colon === 0) return; // chú thích, máy chủ dùng làm nhịp tim
    const name = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
    if (name === 'event') this.event = value;
    else if (name === 'data') this.data.push(value);
    else if (name === 'retry' && /^\d+$/.test(value)) this.retryMs = Number(value);
  }
}

/** Phần của XMLHttpRequest dùng tới, để test thay bằng đồ giả. */
export type XhrLike = Pick<
  XMLHttpRequest,
  'open' | 'setRequestHeader' | 'send' | 'abort' | 'getResponseHeader'
> & {
  readonly readyState: number;
  readonly status: number;
  readonly responseText: string;
  onreadystatechange: (() => void) | null;
  onprogress: (() => void) | null;
};

export interface StreamEnd {
  /** Mã HTTP. 0 là mất mạng, im lặng quá lâu, hoặc thứ trả lời không phải máy chủ của ta. */
  status: number;
  /** Chủ động ngắt vì `responseText` đã lớn; nối lại ngay là đúng. */
  rotate: boolean;
  /** Máy chủ yêu cầu chờ bấy nhiêu rồi mới nối lại. */
  retryMs: number | null;
}

export interface StreamOptions {
  url: string;
  headers: Record<string, string>;
  onEvent: (e: SseEvent) => void;
  /** Gọi đúng một lần khi thấy phản hồi thật sự là luồng sự kiện (200 + đúng loại). */
  onOpen?: () => void;
  /** Gọi đúng một lần, trừ khi bên gọi tự đóng. */
  onEnd: (end: StreamEnd) => void;
  makeXhr?: () => XhrLike;
  setTimer?: (fn: () => void, ms: number) => () => void;
}

/** Máy chủ gửi nhịp tim mỗi 20 giây; lỡ hai nhịp là kết nối đã chết hoặc bị giữ lại giữa đường. */
export const SILENCE_MS = 50_000;

/** XHR giữ TOÀN BỘ chữ đã nhận cho tới khi đóng, nên phải thay kết nối trước khi nó phình. */
export const MAX_TEXT = 256 * 1024;

export const realTimer = (fn: () => void, ms: number): (() => void) => {
  const t = setTimeout(fn, ms);
  return () => clearTimeout(t);
};

/** Mở luồng; trả hàm đóng. */
export function openEventStream(opts: StreamOptions): () => void {
  const setTimer = opts.setTimer ?? realTimer;
  const xhr = opts.makeXhr ? opts.makeXhr() : (new XMLHttpRequest() as unknown as XhrLike);
  const parser = new SseParser();
  let seen = 0;
  let opened = false;
  let ended = false;
  let cancelSilence = () => {};

  const close = () => {
    ended = true;
    cancelSilence();
    // Gỡ trước khi huỷ: abort() tự bắn thêm một readystatechange.
    xhr.onreadystatechange = null;
    xhr.onprogress = null;
    xhr.abort();
  };
  const end = (status: number, rotate = false) => {
    if (ended) return;
    close();
    opts.onEnd({ status, rotate, retryMs: parser.retryMs });
  };
  const listen = () => {
    cancelSilence();
    cancelSilence = setTimer(() => end(0), SILENCE_MS);
  };

  const read = () => {
    if (ended || xhr.readyState < 3 || xhr.status !== 200) return;
    // Trang đăng nhập của Wi-Fi khách sạn cũng trả 200.
    if (!(xhr.getResponseHeader('Content-Type') ?? '').startsWith('text/event-stream')) {
      end(0);
      return;
    }
    if (!opened) {
      opened = true;
      opts.onOpen?.();
      if (ended) return;
    }
    const text = xhr.responseText;
    if (text.length === seen) return;
    const fresh = text.slice(seen);
    seen = text.length;
    listen();
    for (const e of parser.push(fresh)) {
      opts.onEvent(e);
      if (ended) return;
    }
    if (seen > MAX_TEXT) end(200, true);
  };

  xhr.onreadystatechange = () => {
    read();
    if (!ended && xhr.readyState === 4) end(xhr.status);
  };
  xhr.onprogress = read;
  listen();
  try {
    xhr.open('GET', opts.url);
    for (const [k, v] of Object.entries(opts.headers)) xhr.setRequestHeader(k, v);
    xhr.send();
  } catch {
    // Báo sau khi hàm này trả về, để bên gọi kịp giữ hàm đóng.
    cancelSilence();
    cancelSilence = setTimer(() => end(0), 0);
  }
  return () => {
    if (!ended) close();
  };
}
