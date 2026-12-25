/**
 * Kiểm thử luồng cập nhật trực tiếp — chạy trong Node, không cần backend.
 *
 * XMLHttpRequest được thay bằng đồ giả và thời gian bằng đồng hồ giả: phần dễ sai
 * nhất ở đây là các mốc nối lại, việc đóng khi vào nền, và cách cắt chữ nhận dần
 * của SSE, chứ không phải mạng thật. Việc khớp với server thật là của itest.ts.
 *
 * Chạy:
 *   cd preview && npx tsx events-test.ts
 */

import { ApiClient, memoryTokenStore } from '@app/api/client';
import {
  MAX_TEXT,
  SILENCE_MS,
  SseParser,
  openEventStream,
  type SseEvent,
  type StreamEnd,
  type XhrLike,
} from '@app/api/eventStream';
import {
  EventFeed,
  LIVE_POLL_MS,
  POLL_MS,
  pollDelayMs,
  type FeedStatus,
  type HintKind,
} from '@app/state/eventFeed';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

/** Đồng hồ giả: chỉ chạy khi được đẩy tới, và thấy đúng những hẹn giờ nào đang chờ. */
class Clock {
  now = 0;
  private seq = 0;
  private timers = new Map<number, { at: number; fn: () => void }>();

  setTimer = (fn: () => void, ms: number): (() => void) => {
    const id = ++this.seq;
    this.timers.set(id, { at: this.now + ms, fn });
    return () => {
      this.timers.delete(id);
    };
  };

  /** Các mốc còn chờ, tính từ bây giờ. */
  pending(): number[] {
    return [...this.timers.values()].map(t => t.at - this.now).sort((a, b) => a - b);
  }

  advance(ms: number) {
    const target = this.now + ms;
    for (;;) {
      let best: { id: number; at: number; fn: () => void } | null = null;
      for (const [id, t] of this.timers) {
        if (t.at <= target && (!best || t.at < best.at)) best = { id, at: t.at, fn: t.fn };
      }
      if (!best) break;
      this.timers.delete(best.id);
      this.now = best.at;
      best.fn();
    }
    this.now = target;
  }
}

/** XMLHttpRequest tối thiểu: mở, gửi, nhận chữ từng phần, kết thúc. */
class FakeXhr implements XhrLike {
  readyState = 0;
  status = 0;
  responseText = '';
  onreadystatechange: (() => void) | null = null;
  onprogress: (() => void) | null = null;

  method = '';
  url = '';
  headers: Record<string, string> = {};
  sent = false;
  aborted = false;
  contentType: string | null = 'text/event-stream; charset=utf-8';

  open(method: string, url: string) {
    this.method = method;
    this.url = url;
    this.readyState = 1;
  }
  setRequestHeader(k: string, v: string) {
    this.headers[k] = v;
  }
  send() {
    this.sent = true;
  }
  abort() {
    this.aborted = true;
  }
  getResponseHeader(name: string): string | null {
    return name.toLowerCase() === 'content-type' ? this.contentType : null;
  }

  /** Máy chủ nhận request, trả 200 kèm header (chưa có chữ nào). */
  ok() {
    this.status = 200;
    this.readyState = 3;
    this.onreadystatechange?.();
  }
  chunk(text: string) {
    this.responseText += text;
    this.readyState = 3;
    this.onreadystatechange?.();
    this.onprogress?.();
  }
  finish(status = 200) {
    this.status = status;
    this.readyState = 4;
    this.onreadystatechange?.();
  }
}

function streamOf(clock: Clock) {
  const xhr = new FakeXhr();
  const events: SseEvent[] = [];
  const ends: StreamEnd[] = [];
  const opened: number[] = [];
  const close = openEventStream({
    url: '/v1/sessions/s/events',
    headers: { Authorization: 'Bearer tok' },
    onOpen: () => opened.push(1),
    onEvent: e => events.push(e),
    onEnd: end => ends.push(end),
    makeXhr: () => xhr,
    setTimer: clock.setTimer,
  });
  return { xhr, events, ends, opened, close };
}

// --- bộ đọc SSE ---
console.log('\nBộ đọc SSE');
{
  const p = new SseParser();
  eq('mẩu chưa xong dòng thì chưa phát gì', p.push('event: revi'), []);
  eq('ghép dòng bị cắt', p.push('sion\r'), []);
  eq('dòng trống kết thúc sự kiện', p.push('\ndata: {"revision":1}\r\n\r'), [
    { event: 'revision', data: '{"revision":1}' },
  ]);
  eq('LF đi sau CR không tạo thêm dòng trống', p.push('\n'), []);

  eq('chú thích là nhịp tim, không phải sự kiện', p.push(': ping\n\n'), []);
  p.push('retry: 60000\n\n');
  eq('đọc số retry', p.retryMs, 60000);
  eq('retry sai định dạng bị bỏ qua', (p.push('retry: muoi\n\n'), p.retryMs), 60000);

  eq('nhiều dòng data ghép bằng xuống dòng', p.push('data: a\ndata:b\ndata: c\n\n'), [
    { event: 'message', data: 'a\nb\nc' },
  ]);
  eq('xuống dòng đơn CR cũng tách dòng', p.push('event: x\rdata: 1\r\r'), [{ event: 'x', data: '1' }]);
  eq('dòng không có dấu hai chấm là tên trường, giá trị rỗng', p.push('data\n\n'), [
    { event: 'message', data: '' },
  ]);
  eq('tên trường lạ bị bỏ qua', p.push('id: 7\nevent: y\ndata: ok\n\n'), [
    { event: 'y', data: 'ok' },
  ]);

  const bom = new SseParser();
  eq('bỏ BOM ở đầu luồng', bom.push('\uFEFFevent: z\ndata: 1\n\n'), [{ event: 'z', data: '1' }]);
}

// --- openEventStream ---
console.log('\nMột kết nối XHR');
{
  const clock = new Clock();
  const s = streamOf(clock);
  check('dùng GET và gửi header Authorization', s.xhr.sent && s.xhr.method === 'GET' &&
    s.xhr.headers.Authorization === 'Bearer tok');
  s.xhr.ok();
  eq('mở luồng khi máy chủ trả 200', s.opened.length, 1);
  s.xhr.chunk('event: revision\ndata: {"revision":1}\n\n');
  eq('phát sự kiện đã ghép', s.events, [{ event: 'revision', data: '{"revision":1}' }]);
  s.xhr.finish(200);
  eq('kết thúc bình thường báo đúng mã', s.ends, [{ status: 200, rotate: false, retryMs: null }]);

  const once = streamOf(clock);
  once.close();
  check('bên gọi tự đóng thì abort và không báo kết thúc', once.xhr.aborted && once.ends.length === 0);
}

{
  const clock = new Clock();
  const s = streamOf(clock);
  s.xhr.contentType = 'text/html';
  s.xhr.ok(); // trang đăng nhập của Wi-Fi khách sạn cũng trả 200
  eq('200 nhưng không phải text/event-stream thì cắt và coi như mất mạng', s.ends, [
    { status: 0, rotate: false, retryMs: null },
  ]);
  check('đã abort kết nối giả', s.xhr.aborted);
}

{
  const clock = new Clock();
  const s = streamOf(clock);
  s.xhr.status = 401;
  s.xhr.finish(401);
  eq('401 tới thẳng bên gọi', s.ends, [{ status: 401, rotate: false, retryMs: null }]);
}

{
  const clock = new Clock();
  const s = streamOf(clock);
  s.xhr.ok();
  eq('im lặng thì có hẹn giờ', clock.pending(), [SILENCE_MS]);
  clock.advance(SILENCE_MS - 1);
  eq('chưa tới hạn im lặng thì vẫn mở', s.ends.length, 0);
  s.xhr.chunk(': ping\n\n');
  eq('có chữ về thì hẹn giờ im lặng được tính lại', clock.pending(), [SILENCE_MS]);
  clock.advance(SILENCE_MS);
  eq('im lặng quá lâu thì kết thúc như mất mạng', s.ends, [{ status: 0, rotate: false, retryMs: null }]);
}

{
  const clock = new Clock();
  const s = streamOf(clock);
  s.xhr.ok();
  s.xhr.chunk('x'.repeat(MAX_TEXT + 1));
  eq('responseText chạm trần thì xoay kết nối', s.ends, [{ status: 200, rotate: true, retryMs: null }]);
  check('xoay kết nối cũng abort kết nối cũ', s.xhr.aborted);
  eq('xoay kết nối thì dọn hẹn giờ', clock.pending(), []);
}

{
  const clock = new Clock();
  const s = streamOf(clock);
  s.xhr.ok();
  s.xhr.chunk('retry: 45000\n\n');
  s.xhr.finish(200);
  eq('mang theo retry máy chủ gửi', s.ends, [{ status: 200, rotate: false, retryMs: 45000 }]);
}

{
  const clock = new Clock();
  const xhr = new FakeXhr();
  xhr.open = () => {
    throw new Error('URL hỏng');
  };
  const ends: StreamEnd[] = [];
  openEventStream({
    url: '/x',
    headers: {},
    onEvent: () => {},
    onEnd: end => ends.push(end),
    makeXhr: () => xhr,
    setTimer: clock.setTimer,
  });
  eq('open ném lỗi thì báo bất đồng bộ, không ném ra ngoài', ends, []);
  clock.advance(0);
  eq('open ném lỗi thì coi như mất mạng', ends, [{ status: 0, rotate: false, retryMs: null }]);
}

// --- EventFeed ---
console.log('\nVòng nối lại và trạng thái');

function harness(token = 'tok', random = () => 0) {
  const clock = new Clock();
  const xhrs: FakeXhr[] = [];
  const hints: HintKind[] = [];
  const seen: Array<{ url: string; headers: Record<string, string> }> = [];
  let current = token;
  const feed = new EventFeed({
    endpoint: () => {
      const ep = {
        url: `/v1/sessions/s1/events?lan=${seen.length}`,
        headers: current ? { Authorization: `Bearer ${current}` } : {},
      };
      seen.push(ep);
      return ep;
    },
    onHint: k => hints.push(k),
    makeXhr: () => {
      const x = new FakeXhr();
      xhrs.push(x);
      return x;
    },
    setTimer: clock.setTimer,
    random,
  });
  return {
    clock,
    xhrs,
    hints,
    seen,
    feed,
    status: (): FeedStatus => feed.getSnapshot().status,
    setToken: (t: string) => {
      current = t;
    },
  };
}

{
  const h = harness();
  eq('chưa bắt đầu thì đứng yên', h.status(), 'idle');
  h.feed.start();
  eq('bắt đầu thì mở kết nối', [h.status(), h.xhrs.length], ['connecting', 1]);
  eq('không bao giờ có token trong URL', h.seen[0]!.url.includes('tok'), false);
  eq('token nằm trong header', h.seen[0]!.headers, { Authorization: 'Bearer tok' });
  h.xhrs[0]!.ok();
  eq('thấy luồng thật thì báo trực tiếp', h.status(), 'live');
  h.xhrs[0]!.chunk(
    'event: revision\ndata: {"revision":2}\n\nevent: feedback\ndata: {"shareId":"a"}\n\n' +
      'event: job\ndata: {}\n\nevent: resync\ndata: {}\n\nevent: la\ndata: x\n\n',
  );
  eq('mọi lời nhắc đều tới bên nhận, loại lạ bị bỏ', h.hints, ['revision', 'feedback', 'job', 'resync']);
  eq('đang trực tiếp thì không có hẹn giờ nối lại (chỉ có nhịp tim)', h.clock.pending(), [SILENCE_MS]);

  h.setToken('moi');
  h.xhrs[0]!.finish(0);
  eq('rớt khi đang trực tiếp thì chuyển sang thử lại', h.status(), 'retrying');
  eq('rớt thì kéo bù một lần', h.hints.at(-1), 'resync');
  eq('chờ 1 giây trước khi nối lại', h.clock.pending(), [1_000]);
  h.clock.advance(1_000);
  eq('hết hạn thì mở kết nối mới', [h.status(), h.xhrs.length], ['connecting', 2]);
  eq('mỗi lần nối đọc lại token', h.xhrs[1]!.headers.Authorization, 'Bearer moi');
  h.xhrs[1]!.ok();
  eq('nối lại xong thì trực tiếp lại', h.status(), 'live');
  h.feed.stop();
  eq('dừng thì đóng và về idle', [h.status(), h.xhrs[1]!.aborted], ['idle', true]);
}

{
  // Giãn cách tăng gấp đôi, có trần, và về mức đầu sau khi nối lại được.
  const h = harness('tok', () => 0.5);
  h.feed.start();
  const delays: number[] = [];
  for (let i = 0; i < 8; i++) {
    h.xhrs.at(-1)!.finish(0);
    const next = h.clock.pending()[0]!;
    delays.push(next);
    h.clock.advance(next - 1);
    eq(`chưa tới hẹn (${i}) thì chưa nối`, h.xhrs.length, i + 1);
    h.clock.advance(1);
  }
  eq('giãn cách 1s, 2s, 4s... có rải jitter và trần 60s', delays, [
    1_250, 2_500, 5_000, 10_000, 20_000, 40_000, 60_000, 60_000,
  ]);
  h.xhrs.at(-1)!.ok();
  eq('nối được thì trực tiếp', h.status(), 'live');
  h.xhrs.at(-1)!.finish(0);
  eq('sau khi nối lại được, rớt lần nữa lại bắt đầu từ 1s', h.clock.pending()[0], 1_250);
  h.feed.stop();
}

{
  // Bị ngắt vì mở quá nhiều kết nối: máy chủ gửi retry: 60000 rồi đóng.
  const h = harness();
  h.feed.start();
  h.xhrs[0]!.ok();
  h.xhrs[0]!.chunk('retry: 60000\n\n');
  h.xhrs[0]!.finish(200);
  eq('máy chủ bảo chờ thì chờ đúng bấy nhiêu', h.clock.pending(), [60_000]);
  h.clock.advance(60_000);
  check('hết 60 giây mới nối lại', h.xhrs.length === 2);
  h.feed.stop();
}

{
  // Chạm trần responseText là chuyện bình thường: nối lại ngay, không giãn cách.
  const h = harness();
  h.feed.start();
  h.xhrs[0]!.ok();
  h.xhrs[0]!.chunk('x'.repeat(MAX_TEXT + 1));
  eq('xoay kết nối thì đứng chờ 0ms', [h.status(), h.clock.pending()], ['retrying', [0]]);
  h.clock.advance(0);
  eq('xoay xong thì mở kết nối mới ngay', [h.status(), h.xhrs.length], ['connecting', 2]);
  h.feed.stop();
}

{
  for (const status of [401, 403, 404, 501]) {
    const h = harness();
    h.feed.start();
    h.xhrs[0]!.finish(status);
    eq(`${status}: dừng hẳn, không thử lại`, [h.status(), h.clock.pending(), h.xhrs.length], [
      'off',
      [],
      1,
    ]);
    h.clock.advance(120_000);
    eq(`${status}: vẫn không nối lại`, h.xhrs.length, 1);
    h.feed.stop();
  }
}

{
  // Vào nền: đóng luồng, không hẹn giờ, không nối lại. Quay lại: kéo bù rồi nối ngay.
  const h = harness();
  h.feed.start();
  h.xhrs[0]!.ok();
  h.feed.setForeground(false);
  eq('vào nền thì đóng luồng', [h.status(), h.xhrs[0]!.aborted], ['paused', true]);
  eq('vào nền thì dọn mọi hẹn giờ', h.clock.pending(), []);
  h.clock.advance(600_000);
  eq('nằm nền thì không nối lại', h.xhrs.length, 1);
  const before = h.hints.length;
  h.feed.setForeground(true);
  eq('ra lại thì kéo bù ngay', h.hints.slice(before), ['resync']);
  eq('ra lại thì nối lại ngay', [h.status(), h.xhrs.length], ['connecting', 2]);
  h.xhrs[1]!.ok();
  eq('nối lại được sau khi ra nền', h.status(), 'live');
  h.feed.stop();
}

{
  // Đang chờ nối lại mà vào nền: hẹn giờ bị huỷ; ra lại thì thử ngay với giãn cách mới.
  const h = harness();
  h.feed.start();
  h.xhrs[0]!.finish(0);
  h.xhrs[0]!.finish(0); // bỏ qua lần thứ hai
  eq('đang chờ 1s', h.clock.pending(), [1_000]);
  h.feed.setForeground(false);
  h.clock.advance(60_000);
  eq('hẹn giờ nối lại bị huỷ khi vào nền', h.xhrs.length, 1);
  const before = h.hints.length;
  h.feed.setForeground(true);
  eq('ra lại thì vẫn kéo bù', h.hints.length, before + 1);
  eq('ra lại thì thử ngay', h.xhrs.length, 2);
  h.xhrs[1]!.finish(0);
  eq('giãn cách được tính lại từ 1s', h.clock.pending(), [1_000]);
  h.feed.stop();
}

{
  const h = harness();
  h.feed.start();
  h.xhrs[0]!.finish(0);
  h.feed.stop();
  eq('dừng khi đang chờ thì dọn hẹn giờ', [h.status(), h.clock.pending()], ['idle', []]);
  h.clock.advance(120_000);
  eq('đã dừng thì không nối lại', h.xhrs.length, 1);
  h.feed.setForeground(false);
  h.feed.setForeground(true);
  eq('đã dừng thì ra nền rồi vào lại cũng không nối', h.xhrs.length, 1);
}

{
  // endpoint ném lỗi (chưa đăng nhập, cấu hình hỏng): thử lại theo giãn cách, không sập.
  const clock = new Clock();
  const hints: HintKind[] = [];
  const feed = new EventFeed({
    endpoint: () => {
      throw new Error('thiếu token');
    },
    onHint: k => hints.push(k),
    setTimer: clock.setTimer,
    random: () => 0,
  });
  feed.start();
  eq('endpoint hỏng thì vào nhịp thử lại', feed.getSnapshot().status, 'retrying');
  eq('vẫn giãn cách 1s', clock.pending(), [1_000]);
  feed.stop();
}

{
  eq('nhịp hỏi khi trực tiếp được giãn ra', pollDelayMs('live'), LIVE_POLL_MS);
  check('giãn ra rõ rệt so với 20 giây', LIVE_POLL_MS > POLL_MS * 4, `${LIVE_POLL_MS}`);
  for (const s of ['idle', 'connecting', 'retrying', 'off', 'paused'] as FeedStatus[]) {
    eq(`rớt (${s}) thì quay về 20 giây`, pollDelayMs(s), POLL_MS);
  }
}

// --- ApiClient.sessionEvents ---
console.log('\nĐịa chỉ và header');
{
  const tokens = memoryTokenStore('bi-mat');
  const c = new ApiClient({ baseUrl: 'http://may-chu:8080/', tokens });
  const ep = c.sessionEvents('buoi/1');
  check('URL mã hoá id buổi chụp', ep.url === 'http://may-chu:8080/v1/sessions/buoi%2F1/events', ep.url);
  check('URL không chứa token', !ep.url.includes('bi-mat'), ep.url);
  eq('token nằm trong header', ep.headers, { Authorization: 'Bearer bi-mat' });

  tokens.set(null);
  eq('chưa đăng nhập thì không gửi header rỗng', c.sessionEvents('x').headers, {});
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
