/**
 * Kiểm thử theo dõi buổi chụp trực tiếp cho thành viên studio — chạy trong Node,
 * không cần React hay backend.
 *
 * Ghép EventFeed (kênh SSE) với SessionSync (lưới ảnh) để kiểm tra đúng phần dễ
 * sai: tín hiệu tới thì lưới tự cập nhật, không trùng ảnh, ảnh đang xem không bị
 * đụng, rớt kênh thì kéo bù rồi nối lại, và bị gỡ khỏi studio thì dừng hẳn.
 *
 * Chạy:
 *   cd preview && npx tsx studio-live-test.ts
 */

import { ApiClient, memoryTokenStore, type EditRecord, type ImageRecord } from '@app/api/client';
import type { XhrLike } from '@app/api/eventStream';
import { EventFeed, type HintKind } from '@app/state/eventFeed';
import { SessionSync } from '@app/state/sessionSync';
import { canEditStudio } from '@app/state/studio';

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
    return name.toLowerCase() === 'content-type' ? 'text/event-stream; charset=utf-8' : null;
  }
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

function image(id: string, revision: number, capturedAt: string, over: Partial<ImageRecord> = {}): ImageRecord {
  return {
    id,
    clientId: `c-${id}`,
    filename: `${id}.NEF`,
    format: 'NEF',
    byteSize: 1,
    capturedAt,
    isRaw: true,
    revision,
    deleted: false,
    updatedAt: '',
    ...over,
  };
}

/** Buổi chụp giả giữ revision như server thật: mọi thay đổi tăng một revision. */
class LiveServer {
  rev = 0;
  images = new Map<string, ImageRecord>();
  edits: EditRecord[] = [];

  addImage(id: string, at = '2026-08-26T09:00:00Z') {
    this.images.set(id, image(id, ++this.rev, at));
  }
  edit(imageId: string, rating: number) {
    this.edits.push({
      imageId,
      rating,
      flagged: false,
      rejected: false,
      revision: ++this.rev,
      updatedAt: '',
    });
  }
  deleteImage(imageId: string) {
    const cur = this.images.get(imageId);
    if (cur) this.images.set(imageId, { ...cur, deleted: true, revision: ++this.rev });
  }
  changes(since: number) {
    return {
      images: [...this.images.values()].filter(i => i.revision > since),
      edits: this.edits.filter(e => e.revision > since),
      revision: this.rev,
      hasMore: false,
    };
  }
}

function liveClient(servers: Record<string, LiveServer>): ApiClient {
  return new ApiClient({
    baseUrl: 'http://test/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string) => {
      const path = url.replace('http://test', '');
      const m = /^\/v1\/sessions\/([^/]+)\/changes\?since=(\d+)/.exec(path);
      const server = m ? servers[decodeURIComponent(m[1]!)] : undefined;
      if (!server) return new Response(JSON.stringify({ code: 'not_found' }), { status: 404 });
      return new Response(JSON.stringify(server.changes(Number(m![2]))), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    }) as unknown as typeof fetch,
  });
}

/** Kênh SSE giả đẩy tín hiệu thẳng vào SessionSync như useSessionSync ở app. */
function harness(sync: SessionSync) {
  const clock = new Clock();
  const xhrs: FakeXhr[] = [];
  const hints: HintKind[] = [];
  let lastSync: Promise<void> = Promise.resolve();
  const feed = new EventFeed({
    endpoint: () => ({ url: '/v1/sessions/s/events', headers: { Authorization: 'Bearer tok' } }),
    onHint: kind => {
      hints.push(kind);
      lastSync = sync.sync();
    },
    makeXhr: () => {
      const x = new FakeXhr();
      xhrs.push(x);
      return x;
    },
    setTimer: clock.setTimer,
    random: () => 0,
  });
  return { clock, xhrs, hints, feed, last: () => lastSync };
}

console.log('\nĐồng bộ lưới khi nhận tín hiệu trực tiếp');
{
  const server = new LiveServer();
  server.addImage('a');
  server.edit('a', 3);
  const sync = new SessionSync(liveClient({ s: server }), 's');
  await sync.sync();
  eq('lần đồng bộ đầu có đúng một ảnh', sync.getSnapshot().images.map(i => i.id), ['a']);
  const opened = sync.getSnapshot().images[0]!;
  check('bản ghi đang mở đã có chỉnh sửa', sync.getSnapshot().edits.get('a')?.rating === 3);

  const h = harness(sync);
  h.feed.start();
  eq('chưa mở được luồng thì đang kết nối', h.feed.getSnapshot().status, 'connecting');
  h.xhrs[0]!.ok();
  eq('luồng mở thì báo trực tiếp', h.feed.getSnapshot().status, 'live');

  // Ảnh mới tới từ máy khác: tín hiệu revision kéo lưới về, ảnh mới lên đầu.
  server.addImage('b', '2026-08-26T09:00:05Z');
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  eq('ảnh mới lên đầu lưới', sync.getSnapshot().images.map(i => i.id), ['b', 'a']);
  const afterB = sync.getSnapshot();
  check('ảnh đang xem vẫn nguyên vẹn, không bị dựng lại', afterB.images.find(i => i.id === 'a') === opened);

  // Tín hiệu trùng lặp không tạo ảnh trùng.
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  const ids = sync.getSnapshot().images.map(i => i.id);
  check('tín hiệu lặp không nhân đôi ảnh', ids.join() === 'b,a' && new Set(ids).size === ids.length, ids.join());

  // Ảnh khác bị chấm sao: lưới cập nhật điểm nhưng không đụng ảnh đang xem.
  server.edit('b', 4);
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  const afterEdit = sync.getSnapshot();
  check('chỉnh sửa của ảnh khác không đụng ảnh đang xem', afterEdit.images.find(i => i.id === 'a') === opened);
  check('chỉnh sửa của ảnh khác hiện ngay trên lưới', afterEdit.edits.get('b')?.rating === 4);

  // Nhiều tín hiệu dồn dập: gộp thành một lượt kéo, vẫn không trùng.
  server.addImage('c', '2026-08-26T09:00:10Z');
  const revC = server.rev;
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${revC}}\n\n`);
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${revC}}\n\n`);
  server.addImage('d', '2026-08-26T09:00:15Z');
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  await sync.sync();
  eq('dồn dập vẫn không trùng và đủ ảnh', sync.getSnapshot().images.map(i => i.id), ['d', 'c', 'b', 'a']);

  // Ảnh đang xem bị xoá ở nơi khác: gỡ đúng ảnh đó, giữ ảnh khác.
  server.deleteImage('a');
  h.xhrs[0]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  eq('ảnh bị xoá biến mất, ảnh khác còn nguyên', sync.getSnapshot().images.map(i => i.id), ['d', 'c', 'b']);

  console.log('\nMất kết nối và nối lại');
  const beforeDrop = sync.getSnapshot().revision;
  // Rớt kênh giữa chừng: kéo bù ngay (resync) để không bỏ lỡ ảnh sinh ra lúc đứt.
  server.addImage('e', '2026-08-26T09:00:20Z');
  h.xhrs[0]!.finish(0);
  eq('rớt kênh thì chuyển sang nối lại', h.feed.getSnapshot().status, 'retrying');
  eq('rớt kênh thì kéo bù ngay', h.hints.at(-1), 'resync');
  await h.last();
  check('ảnh sinh ra lúc đứt đã về qua resync', sync.getSnapshot().images.some(i => i.id === 'e'));
  check('con trỏ đã tiến sau resync', sync.getSnapshot().revision > beforeDrop);
  eq('hẹn nối lại sau 1 giây', h.clock.pending(), [1_000]);
  h.clock.advance(1_000);
  eq('hết hẹn thì mở kết nối mới', [h.feed.getSnapshot().status, h.xhrs.length], ['connecting', 2]);
  h.xhrs[1]!.ok();
  eq('nối lại được thì trực tiếp lại', h.feed.getSnapshot().status, 'live');
  server.addImage('f', '2026-08-26T09:00:25Z');
  h.xhrs[1]!.chunk(`event: revision\ndata: {"revision":${server.rev}}\n\n`);
  await h.last();
  eq('sau khi nối lại vẫn cập nhật không trùng', sync.getSnapshot().images.map(i => i.id), ['f', 'e', 'd', 'c', 'b']);

  // Bị gỡ khỏi studio: máy chủ trả 404 khi nối lại -> dừng hẳn, không quay vòng.
  h.xhrs[1]!.finish(404);
  eq('bị từ chối thì dừng hẳn', h.feed.getSnapshot().status, 'off');
  eq('dừng hẳn thì không hẹn nối lại', h.clock.pending(), []);
  h.clock.advance(120_000);
  eq('không thử lại khi đã dừng', h.xhrs.length, 2);
  h.feed.stop();
}

console.log('\nQuyền trên màn hình buổi chụp');
{
  check('chủ và editor có thao tác sửa', canEditStudio('owner') && canEditStudio('editor'));
  check('viewer chỉ xem, không có thao tác sửa', !canEditStudio('viewer') && !canEditStudio(null));
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
