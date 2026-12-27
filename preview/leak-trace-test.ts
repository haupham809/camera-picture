/**
 * Kiểm thử phần truy vết ảnh rò rỉ phía ứng dụng: FeaturesApi.verifyLeak,
 * LeakTraceController (chọn ảnh → gửi → kết quả) và nhãn trạng thái link.
 *
 * Chạy:
 *   cd preview && npx tsx leak-trace-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore } from '@app/api/client';
import { createFeaturesApi, type LeakTraceResult, type LeakTraceShare } from '@app/features/api';
import { LeakTraceController, leakTraceStatusLabel, type LeakTraceState } from '@app/state/leakTrace';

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

async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

const SHARE: LeakTraceShare = {
  id: 'share-1',
  sessionId: 'sess-1',
  title: 'Minh & Lan — Tiệc cưới',
  status: 'active',
  expiresAt: '2026-12-31T00:00:00Z',
};

function err(code: string, message: string, status: number) {
  return new ApiError(code as never, message, status);
}

console.log('\nNhãn trạng thái');
{
  eq('active', leakTraceStatusLabel('active'), 'Đang hoạt động');
  eq('revoked', leakTraceStatusLabel('revoked'), 'Đã thu hồi');
  eq('expired', leakTraceStatusLabel('expired'), 'Đã hết hạn');
  eq('trạng thái lạ giữ nguyên', leakTraceStatusLabel('unknown'), 'unknown');
}

console.log('\nFeaturesApi.verifyLeak');
{
  const calls: { method: string; path: string; body: unknown }[] = [];
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      calls.push({
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      });
      return new Response(JSON.stringify({ found: true, share: SHARE }), { status: 200 });
    }) as unknown as typeof fetch,
  });
  const api = createFeaturesApi((m, p, b) => client.request(m, p, b));
  const res = await api.verifyLeak('YW5oLWJhc2U2NA==');
  eq('gửi đúng method/path', [calls[0]?.method, calls[0]?.path], ['POST', '/v1/leak-trace']);
  eq('gửi ảnh base64', calls[0]?.body, { imageBase64: 'YW5oLWJhc2U2NA==' });
  eq('đọc kết quả tìm thấy', res, { found: true, share: SHARE });
}

console.log('\nLeakTraceController');
{
  const events: LeakTraceState[] = [];
  const c = new LeakTraceController(async () => ({ found: true, share: SHARE }), async () => ({ imageBase64: 'abc' }));
  c.subscribe(() => events.push(c.getSnapshot()));
  const done = c.run();
  // Gọi chồng trong lúc đang bận không được gửi ảnh lần hai.
  const again = c.run();
  await Promise.all([done, again, settle()]);
  const s = c.getSnapshot();
  check('đã bật busy khi chạy', events.some(e => e.busy));
  eq('tìm thấy link: busy tắt, found đủ', [s.busy, s.found, s.notFound, s.error], [false, SHARE, false, null]);
  check('mở rồi đóng busy', events[0]?.busy === true && events.at(-1)?.busy === false);
  c.clear();
  eq('clear xoá kết quả', [c.getSnapshot().found, c.getSnapshot().notFound, c.getSnapshot().error], [null, false, null]);
}

{
  let got = '';
  const c = new LeakTraceController(
    async image => {
      got = image;
      return { found: false, message: 'không tìm thấy dấu truy vết trong ảnh này' };
    },
    async () => ({ imageBase64: 'ANH-THAT' }),
  );
  await c.run();
  const s = c.getSnapshot();
  eq('truyền đúng nội dung ảnh đã chọn', got, 'ANH-THAT');
  eq('không tìm thấy dấu', [s.notFound, s.found, s.busy, s.error], [true, null, false, null]);
}

{
  // found=true nhưng thiếu share: coi như không tìm thấy, không vẽ thẻ rỗng.
  const c = new LeakTraceController(async () => ({ found: true }), async () => ({ imageBase64: 'x' }));
  await c.run();
  eq('found thiếu share', [c.getSnapshot().found, c.getSnapshot().notFound], [null, true]);
}

{
  let called = 0;
  const c = new LeakTraceController(
    async () => {
      called++;
      return { found: false };
    },
    async () => null,
  );
  await c.run();
  eq('huỷ chọn ảnh: không gửi', [called, c.getSnapshot().busy, c.getSnapshot().found, c.getSnapshot().error], [0, false, null, null]);
}

{
  const c = new LeakTraceController(async () => ({ found: false }), async () => {
    throw new Error('Ảnh lớn hơn 8 MB. Hãy chọn ảnh nhỏ hơn.');
  });
  await c.run();
  eq('lỗi chọn ảnh hiện nguyên câu', c.getSnapshot().error, 'Ảnh lớn hơn 8 MB. Hãy chọn ảnh nhỏ hơn.');
}

{
  const c = new LeakTraceController(
    async () => {
      throw err('not_configured', 'truy vết ảnh chưa được cấu hình', 501);
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  eq('máy chủ chưa bật: ẩn cả phần', [c.getSnapshot().available, c.getSnapshot().error, c.getSnapshot().busy], [false, null, false]);
}

{
  const c = new LeakTraceController(
    async () => {
      throw err('invalid_input', 'ảnh lớn hơn 8 MB', 400);
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  check('lỗi máy chủ thành câu cho người dùng', (c.getSnapshot().error ?? '').includes('ảnh lớn hơn 8 MB'), c.getSnapshot().error ?? '');
  eq('không đánh dấu không tìm thấy khi hỏng', [c.getSnapshot().notFound, c.getSnapshot().found], [false, null]);
  c.clear();
  eq('clear xoá lỗi', c.getSnapshot().error, null);
}

{
  // Lỗi mạng: câu chung, vẫn cho thử lại (available giữ true).
  const c = new LeakTraceController(
    async () => {
      throw new ApiError('network', 'mất mạng');
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  check('lỗi mạng có câu rõ', (c.getSnapshot().error ?? '').includes('Không kết nối') && c.getSnapshot().available);
}

{
  // Lần chạy sau xoá kết quả cũ trước khi hỏi.
  let n = 0;
  const c = new LeakTraceController(
    async (): Promise<LeakTraceResult> => {
      n++;
      return n === 1 ? { found: true, share: SHARE } : { found: false };
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  const first = c.getSnapshot().found;
  const second = c.run();
  eq('đang chạy: xoá kết quả cũ', [first?.id, c.getSnapshot().found, c.getSnapshot().busy], ['share-1', null, true]);
  await second;
  eq('lần hai: không tìm thấy', [c.getSnapshot().found, c.getSnapshot().notFound], [null, true]);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
if (failed > 0) process.exit(1);
