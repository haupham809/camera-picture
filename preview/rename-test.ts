/**
 * Kiểm thử đổi tên hàng loạt phía ứng dụng: quy tắc mẫu (phải khớp
 * backend/internal/rename), ApiClient.renameImages và SessionSync nhận tên mới.
 *
 * Chạy:
 *   cd preview && npx tsx rename-test.ts
 */

import {
  ApiClient,
  ApiError,
  memoryTokenStore,
  type ImageRecord,
  type RenameImagesResponse,
} from '@app/api/client';
import {
  DEFAULT_START,
  MAX_NAME_LENGTH,
  MAX_START,
  evaluatePattern,
  slugifySessionName,
  splitFilename,
  type RenameCandidate,
} from '@app/state/renamePattern';
import { SessionSync } from '@app/state/sessionSync';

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

function cand(id: string, filename: string, capturedAt: string): RenameCandidate {
  return { id, filename, capturedAt };
}

/** Bản server giả: đủ để kiểm tra ApiClient gửi đúng gì và SessionSync nhận tên mới. */
interface Call {
  method: string;
  path: string;
  body: unknown;
}
type Handler = (c: Call) => { status?: number; body: unknown };

function fakeClient(handler: Handler) {
  const calls: Call[] = [];
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      const c: Call = {
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      };
      calls.push(c);
      const out = handler(c);
      return new Response(JSON.stringify(out.body), { status: out.status ?? 200 });
    }) as unknown as typeof fetch,
  });
  return { client, calls };
}

const BASE_TIME = '2026-08-24T09:00:00Z';
const mkImages = (): RenameCandidate[] => [
  cand('b', 'DSC_0002.NEF', '2026-08-24T09:00:02Z'),
  cand('a', 'DSC_0001.NEF', BASE_TIME),
];

async function rejects(p: Promise<unknown>): Promise<ApiError | null> {
  try {
    await p;
    return null;
  } catch (e) {
    return e as ApiError;
  }
}

console.log('\nSlug tên buổi chụp');
{
  const cases: [string, string][] = [
    ['Đám cưới Minh & Lan', 'dam-cuoi-minh-lan'],
    ['Kỷ yếu 12A', 'ky-yeu-12a'],
    ['  Tiệc Cưới — 2026!! ', 'tiec-cuoi-2026'],
    ['ĐỨC & HẠNH', 'duc-hanh'],
    ['Đà Lạt', 'da-lat'],
    ['___', ''],
    ['日本語', ''],
    ['Studio A--B', 'studio-a-b'],
    ['', ''],
  ];
  for (const [input, want] of cases) {
    eq(`slug ${JSON.stringify(input)}`, slugifySessionName(input), want);
  }
  eq('tách phần mở rộng .NEF', splitFilename('DSC_0001.NEF'), { base: 'DSC_0001', ext: '.NEF' });
  eq('tách phần mở rộng không có', splitFilename('DSC_0001'), { base: 'DSC_0001', ext: '' });
  eq('tách phần mở rộng nhiều dấu chấm', splitFilename('a.tar.gz'), { base: 'a.tar', ext: '.gz' });
  eq('tách file ẩn', splitFilename('.hidden'), { base: '.hidden', ext: '' });
  eq('tách dấu chấm cuối', splitFilename('foo.'), { base: 'foo.', ext: '' });
}

console.log('\nMở rộng mẫu');
{
  const res = evaluatePattern('{ten}-{ngay}-{so}', 'Đám cưới Minh & Lan', mkImages());
  check('mẫu đầy đủ hợp lệ', res.ok);
  if (res.ok) {
    eq('sắp theo CapturedAt, giữ đuôi .NEF', res.names, [
      { id: 'a', oldFilename: 'DSC_0001.NEF', newFilename: 'dam-cuoi-minh-lan-20260824-0001.NEF' },
      { id: 'b', oldFilename: 'DSC_0002.NEF', newFilename: 'dam-cuoi-minh-lan-20260824-0002.NEF' },
    ]);
  }

  const pad = evaluatePattern('{so}', 'x', mkImages().map((x, i) => ({ ...x, capturedAt: `2026-08-24T09:00:0${i}Z` })), 98);
  check('start=98 -> 0098, 0099', pad.ok && pad.names[0]!.newFilename === '0098.NEF' && pad.names[1]!.newFilename === '0099.NEF', pad.ok ? pad.names : pad.error);

  const three = [
    cand('1', 'a.NEF', '2026-01-01T00:00:01Z'),
    cand('2', 'b.NEF', '2026-01-01T00:00:02Z'),
    cand('3', 'c.NEF', '2026-01-01T00:00:03Z'),
  ];
  const widen = evaluatePattern('{so}', 'x', three, 9999);
  check('số thứ tự tự nới rộng: 9999, 10000, 10001', widen.ok && widen.names.map(x => x.newFilename).join(',') === '9999.NEF,10000.NEF,10001.NEF', widen.ok ? widen.names : widen.error);

  const tz = evaluatePattern('{ngay}', 'x', [cand('1', 'a.NEF', '2026-08-24T23:30:00-04:00')]);
  check('{ngay} dùng UTC: -04:00 23:30 là ngày hôm sau', tz.ok && tz.names[0]!.newFilename === '20260825.NEF', tz.ok ? tz.names : tz.error);

  const goc = evaluatePattern('{ten}_{goc}', 'Đà Lạt', [
    cand('1', 'IMG_1234.CR3', '2026-01-01T00:00:01Z'),
    cand('2', 'DSC_0002', '2026-01-01T00:00:02Z'),
  ]);
  check('{goc} giữ tên gốc, giữ đuôi hoặc không thêm đuôi', goc.ok && goc.names[0]!.newFilename === 'da-lat_IMG_1234.CR3' && goc.names[1]!.newFilename === 'da-lat_DSC_0002', goc.ok ? goc.names : goc.error);

  const explicitExt = evaluatePattern('{goc}.jpg', 'x', [cand('1', 'IMG_1234.CR3', '2026-01-01T00:00:00Z')]);
  check('mẫu có đuôi riêng vẫn ghép đuôi gốc', explicitExt.ok && explicitExt.names[0]!.newFilename === 'IMG_1234.jpg.CR3', explicitExt.ok ? explicitExt.names : explicitExt.error);

  const defaultStart = evaluatePattern('{so}', 'x', [cand('1', 'a.NEF', '2026-01-01T00:00:00Z')]);
  check('start mặc định = 1', DEFAULT_START === 1 && defaultStart.ok && defaultStart.names[0]!.newFilename === '0001.NEF');

  const zeroImages = evaluatePattern('{ten}-{so}', 'x', []);
  check('chưa có ảnh: mẫu hợp lệ trả danh sách rỗng', zeroImages.ok && zeroImages.names.length === 0);

  eq('{{ten}}-{so} -> chữ {ten} rồi số', (() => {
    const r = evaluatePattern('{{ten}}-{so}', 'x', [cand('1', 'a.NEF', '2026-01-01T00:00:00Z')]);
    return r.ok ? r.names[0]!.newFilename : r.error;
  })(), '{ten}-0001.NEF');
  eq('a}}b -> chữ }', (() => {
    const r = evaluatePattern('a}}b', 'x', [cand('1', 'a.NEF', '2026-01-01T00:00:00Z')]);
    return r.ok ? r.names[0]!.newFilename : r.error;
  })(), 'a}b.NEF');
  eq('{{{so}}} -> {0001}', (() => {
    const r = evaluatePattern('{{{so}}}', 'x', [cand('1', 'a.NEF', '2026-01-01T00:00:00Z')]);
    return r.ok ? r.names[0]!.newFilename : r.error;
  })(), '{0001}.NEF');

  const order = evaluatePattern('{goc}-{ngay}-{so}', 's', [
    cand('z', 'b.NEF', '2026-08-25T03:30:00Z'),
    cand('y', 'a.NEF', '2026-08-25T03:30:00Z'),
    cand('x', 'a.NEF', '2026-08-25T03:30:00Z'),
  ]);
  check(
    'cùng giờ: theo Filename rồi ID',
    order.ok &&
      order.names.map(x => x.id).join(',') === 'x,y,z' &&
      order.names.map(x => x.newFilename).join(',') === 'a-20260825-0001.NEF,a-20260825-0002.NEF,b-20260825-0003.NEF',
    order.ok ? order.names : order.error,
  );
}

console.log('\nLỗi mẫu và giới hạn');
{
  const one = [cand('1', 'a.NEF', '2026-01-01T00:00:00Z')];
  const bad = [
    '{tacgia}',
    '{TEN}',
    '{ten',
    'ten}',
    '{}',
    '{a{b}',
    '',
    '   ',
    'a/b',
    'a\\b',
    'a\u0000b',
    'a\u0001b',
    'a\u0085b',
    '{ten}/x',
  ];
  for (const pat of bad) {
    const r = evaluatePattern(pat, 'x', one);
    check(`từ chối mẫu ${JSON.stringify(pat)}`, !r.ok);
  }
  check('từ chối mẫu sai kể cả khi chưa có ảnh', !evaluatePattern('{tacgia}', 'x', []).ok);
  check('từ chối {ten} khi slug rỗng', !evaluatePattern('{ten}', '日本語', one).ok);
  check('từ chối {goc} khi tên file rỗng', !evaluatePattern('{goc}', 'x', [cand('1', '', '2026-01-01T00:00:00Z')]).ok);

  const ok200 = evaluatePattern('ệ'.repeat(MAX_NAME_LENGTH), 'x', [cand('1', 'x', '2026-01-01T00:00:00Z')]);
  check('200 ký tự Unicode (nhiều byte) hợp lệ', ok200.ok, ok200.ok ? '' : ok200.error);
  check('201 ký tự bị từ chối', !evaluatePattern('ệ'.repeat(MAX_NAME_LENGTH + 1), 'x', [cand('1', 'x', '2026-01-01T00:00:00Z')]).ok);
  check('200 ký tự + .NEF vượt giới hạn', !evaluatePattern('a'.repeat(MAX_NAME_LENGTH), 'x', one).ok);

  check('trùng tên trong lô bị từ chối', !evaluatePattern('cung-ten', 'x', mkImages()).ok);
  const sameBase = [cand('1', 'A.NEF', '2026-01-01T00:00:00Z'), cand('2', 'A.NEF', '2026-01-01T00:00:01Z')];
  check('{goc} trùng tên bị từ chối', !evaluatePattern('{goc}', 'x', sameBase).ok);
  const diffExt = evaluatePattern('cung-ten', 'x', [cand('1', 'A.NEF', '2026-01-01T00:00:00Z'), cand('2', 'A.JPG', '2026-01-01T00:00:01Z')]);
  check('khác đuôi thì không trùng', diffExt.ok && diffExt.names[0]!.newFilename === 'cung-ten.NEF' && diffExt.names[1]!.newFilename === 'cung-ten.JPG', diffExt.ok ? diffExt.names : diffExt.error);

  for (const start of [0, -1, 1.5, MAX_START + 1, NaN]) {
    check(`từ chối start=${String(start)}`, !evaluatePattern('{so}', 'x', one, start).ok);
  }
  check('start=MAX_START hợp lệ', evaluatePattern('{so}', 'x', one, MAX_START).ok);
}

console.log('\nApiClient.renameImages');
{
  const made: RenameImagesResponse = {
    renamed: [{ id: 'a', oldFilename: 'DSC_0001.NEF', newFilename: 'dam-cuoi-0001.NEF' }],
    count: 1,
  };
  const { client, calls } = fakeClient(() => ({ body: made }));
  const res = await client.renameImages('s 1', { pattern: '{ten}-{so}', start: 5 });
  eq('trả kết quả server', res, made);
  eq('POST đúng đường, mã hoá sessionId', calls[0]?.method, 'POST');
  eq('path có encode', calls[0]?.path, '/v1/sessions/s%201/rename-images');
  eq('body gửi đúng', calls[0]?.body, { pattern: '{ten}-{so}', start: 5 });

  const empty = fakeClient(() => ({ body: {} }));
  eq('renamed null thành mảng rỗng', await empty.client.renameImages('s', { pattern: '{so}' }), { renamed: [], count: 0 });
}

console.log('\nSessionSync nhận tên mới và giữ đồng bộ');
{
  interface FakeState {
    rev: number;
    images: ImageRecord[];
  }
  const state: FakeState = {
    rev: 1,
    images: [
      {
        id: 'a',
        clientId: 'ca',
        filename: 'DSC_0001.NEF',
        format: 'NEF',
        byteSize: 1,
        capturedAt: BASE_TIME,
        isRaw: true,
        revision: 1,
        deleted: false,
        updatedAt: '',
      },
    ],
  };
  let failNext = false;
  const { client, calls } = fakeClient(c => {
    if (c.method === 'POST' && c.path.endsWith('/rename-images')) {
      if (failNext) return { status: 409, body: { code: 'conflict', message: 'trùng tên' } };
      const body = c.body as { pattern: string };
      state.rev++;
      const img = state.images[0]!;
      const old = img.filename;
      img.filename = body.pattern === '{ten}-{so}' ? 'dam-cuoi-0001.NEF' : 'khac-0001.NEF';
      img.revision = state.rev;
      return {
        body: {
          renamed: [{ id: img.id, oldFilename: old, newFilename: img.filename }],
          count: 1,
        },
      };
    }
    const since = Number(/since=(\d+)/.exec(c.path)![1]);
    return {
      body: {
        images: state.images.filter(i => i.revision > since),
        edits: [],
        revision: state.rev,
        hasMore: false,
      },
    };
  });

  const sync = new SessionSync(client, 's1');
  await sync.sync();
  eq('trước khi đổi tên', sync.getSnapshot().images[0]?.filename, 'DSC_0001.NEF');

  const res = await sync.renameImages({ pattern: '{ten}-{so}' });
  eq('trả số ảnh đã đổi', res.count, 1);
  eq('giao diện thấy tên mới ngay', sync.getSnapshot().images[0]?.filename, 'dam-cuoi-0001.NEF');
  const post = calls.find(c => c.method === 'POST')!;
  eq('gửi đúng mẫu', post.body, { pattern: '{ten}-{so}' });
  check('kéo /changes sau khi đổi tên', calls.some(c => c.method === 'GET' && c.path.includes('/changes')));

  failNext = true;
  const err = await rejects(sync.renameImages({ pattern: '{so}' }));
  check('xung đột trả lỗi conflict', err?.code === 'conflict', String(err?.code));
  eq('lỗi thì giữ nguyên tên cũ', sync.getSnapshot().images[0]?.filename, 'dam-cuoi-0001.NEF');
  check('ApiError đúng kiểu', err instanceof ApiError);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
