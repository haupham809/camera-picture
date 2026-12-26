/**
 * Thẻ ảnh (photo tags) — chuẩn hoá, đồng bộ và lọc.
 *
 * Ba phần:
 *   1. Luật chuẩn hoá TS phải khớp Go, kiểm bằng ĐÚNG file golden mà
 *      `backend/internal/tags` dùng (không phải bản chép tay).
 *   2. SessionSync gửi/đọc/giữ thẻ đúng qua PUT edit, /changes và khôi phục.
 *   3. Lọc theo thẻ trong CullFilter/tagCounts, và thao tác hàng loạt không xoá thẻ.
 *
 * Chạy:
 *   cd preview && npx tsx tags-test.ts
 */

import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import {
  ApiClient,
  memoryTokenStore,
  type EditHistoryEntry,
  type EditRecord,
  type ImageRecord,
  type PutEditRequest,
} from '@app/api/client';
import {
  applyFilter,
  countByShow,
  DEFAULT_FILTER,
  isFiltering,
  matches,
  tagCounts,
  type Cullable,
  updateFilter,
} from '@app/features/cull/filter';
import { planCull, toPatch, toRequest } from '@app/features/cull/selection';
import { toShotView } from '@app/screens/types';
import { SessionSync } from '@app/state/sessionSync';
import {
  addTag,
  MAX_TAGS,
  normalizeTag,
  normalizeTags,
  removeTag,
  sameTags,
} from '@app/tags/normalize';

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

/** Đợi mọi việc đã sẵn sàng chạy xong. Không dựa vào thời gian thật. */
async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

function gate<T = void>() {
  let open!: (v: T) => void;
  const wait = new Promise<T>(r => (open = r));
  return { wait, open };
}

interface Call {
  method: string;
  path: string;
  body: unknown;
}
type Handler = (c: Call) => unknown | Promise<unknown>;

class Reply {
  constructor(
    readonly status: number,
    readonly body?: unknown,
  ) {}
}
const fail = (status: number, code: string, message = '') => new Reply(status, { code, message });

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
      const out = await handler(c);
      const r = out instanceof Reply ? out : new Reply(200, out);
      return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status });
    }) as unknown as typeof fetch,
  });
  return { client, calls };
}

const here = dirname(fileURLToPath(import.meta.url));

// ---------------------------------------------------------------------------
// 1. Luật chuẩn hoá — đối chiếu golden với Go
// ---------------------------------------------------------------------------

interface GoldenCase {
  name: string;
  in: string[];
  want?: string[];
  error?: boolean;
}

console.log('\nLuật chuẩn hoá thẻ (golden với Go)');
{
  const golden: GoldenCase[] = JSON.parse(
    readFileSync(resolve(here, '../backend/internal/tags/testdata/golden.json'), 'utf8'),
  );
  check('golden có ca để kiểm', golden.length > 10, golden.length);
  for (const c of golden) {
    const res = normalizeTags(c.in);
    if (c.error) {
      check(`${c.name}: bị từ chối`, !res.ok && res.error.length > 0, JSON.stringify(res));
    } else {
      const want = c.want ?? [];
      check(`${c.name}: chuẩn hoá khớp Go`, res.ok && JSON.stringify(res.tags) === JSON.stringify(want), JSON.stringify(res));
    }
  }
}

console.log('\nÔ nhập thẻ và thông báo');
{
  eq('chữ thường, cắt khoảng trắng', normalizeTag('  Cưới  '), { ok: true, tag: 'cưới' });
  eq('gộp khoảng trắng giữa', normalizeTag('Tiệc   CƯỚI'), { ok: true, tag: 'tiệc cưới' });

  const empty = normalizeTag('   ');
  check('thẻ rỗng có câu riêng', !empty.ok && empty.error.includes('trống'), JSON.stringify(empty));
  const bad = normalizeTag('cưới/ảnh');
  check('ký tự lạ có câu riêng', !bad.ok && bad.error.includes('chữ, số'), JSON.stringify(bad));
  const long = normalizeTag('a'.repeat(33));
  check('quá dài có câu riêng', !long.ok && long.error.includes('32'), JSON.stringify(long));

  const added = addTag(['cưới'], 'CHỌN');
  eq('thêm thẻ giữ thứ tự chuẩn', [added.added, added.error, added.tags], [true, null, ['chọn', 'cưới']]);
  const dup = addTag(['cưới'], '  CƯỚI ');
  check('trùng sau chuẩn hoá nói rõ', !dup.added && !!dup.error?.includes('đã có') && dup.tags.length === 1, JSON.stringify(dup));

  let many: string[] = [];
  for (let i = 0; i < MAX_TAGS; i++) {
    const r = addTag(many, `thẻ${i}`);
    check(`thêm thẻ ${i + 1}`, r.added, JSON.stringify(r));
    many = r.tags;
  }
  const over = addTag(many, 'thẻ cuối');
  check('quá 16 thẻ nói rõ', !over.added && !!over.error?.includes('16') && over.tags.length === MAX_TAGS, JSON.stringify(over));

  eq('xoá thẻ', removeTag(['chọn', 'cưới'], 'chọn'), ['cưới']);
  check('so tập thẻ không phụ thuộc thứ tự', sameTags(['a', 'b'], ['b', 'a']) && sameTags(undefined, []) && !sameTags(['a'], ['a', 'b']));
}

// ---------------------------------------------------------------------------
// 2. Đồng bộ qua SessionSync
// ---------------------------------------------------------------------------

function image(id: string, revision: number): ImageRecord {
  return {
    id,
    clientId: `c-${id}`,
    filename: `${id}.NEF`,
    format: 'NEF',
    byteSize: 1,
    capturedAt: '2026-08-26T09:00:00Z',
    isRaw: true,
    revision,
    deleted: false,
    updatedAt: '',
  };
}

/** Buổi chụp giả có thẻ, lịch sử và khôi phục — PUT ghi đè cả bản ghi như server thật. */
class FakeTagSession {
  rev = 0;
  images: ImageRecord[] = [];
  edits = new Map<string, EditRecord>();
  history = new Map<string, EditHistoryEntry[]>();

  addImage(id: string) {
    this.images.push(image(id, ++this.rev));
  }

  put(imageId: string, r: PutEditRequest): EditRecord {
    const tags = r.tags && r.tags.length > 0 ? [...r.tags] : undefined;
    const e: EditRecord = {
      imageId,
      rating: r.rating,
      flagged: r.flagged,
      rejected: r.rejected,
      presetId: r.presetId || undefined,
      overrides: r.overrides,
      ...(tags ? { tags } : {}),
      revision: ++this.rev,
      updatedAt: '',
    };
    const prev = this.edits.get(imageId);
    const same =
      !!prev &&
      prev.rating === e.rating &&
      prev.flagged === e.flagged &&
      prev.rejected === e.rejected &&
      (prev.presetId ?? '') === (e.presetId ?? '') &&
      JSON.stringify(prev.tags ?? []) === JSON.stringify(e.tags ?? []);
    if (!same) {
      const entry: EditHistoryEntry = {
        id: `h-${e.revision}`,
        imageId,
        revision: e.revision,
        presetId: e.presetId,
        overrides: e.overrides,
        rating: e.rating,
        flagged: e.flagged,
        rejected: e.rejected,
        ...(tags ? { tags: [...tags] } : {}),
        recordedAt: '',
      };
      this.history.set(imageId, [entry, ...(this.history.get(imageId) ?? [])]);
    }
    this.edits.set(imageId, e);
    return e;
  }

  restore(imageId: string, entryId: string): EditRecord | null {
    const entry = (this.history.get(imageId) ?? []).find(h => h.id === entryId);
    if (!entry) return null;
    return this.put(imageId, {
      presetId: entry.presetId ?? '',
      overrides: entry.overrides,
      rating: entry.rating,
      flagged: entry.flagged,
      rejected: entry.rejected,
      tags: entry.tags ?? [],
    });
  }

  changes(since: number) {
    return {
      images: this.images.filter(i => i.revision > since),
      edits: [...this.edits.values()].filter(e => e.revision > since),
      revision: this.rev,
      hasMore: false,
    };
  }

  handle: Handler = c => {
    const parts = c.path.split('?')[0]!.split('/').filter(Boolean);
    if (c.method === 'PUT' && parts[1] === 'images' && parts[3] === 'edit') {
      return this.put(parts[2]!, c.body as PutEditRequest);
    }
    if (c.method === 'POST' && parts[1] === 'images' && parts[5] === 'restore') {
      const rec = this.restore(parts[2]!, parts[4]!);
      return rec ?? fail(404, 'not_found');
    }
    if (c.method === 'GET' && parts[1] === 'images' && parts[3] === 'edits') {
      return { entries: this.history.get(parts[2]!) ?? [] };
    }
    if (c.method === 'GET' && parts[1] === 'sessions' && parts[3] === 'changes') {
      return this.changes(Number(/since=(\d+)/.exec(c.path)![1]));
    }
    return fail(404, 'not_found');
  };
}

const full = (over: Partial<PutEditRequest> = {}): PutEditRequest => ({
  rating: 0,
  flagged: false,
  rejected: false,
  ...over,
});

async function syncTests() {
  console.log('\nĐồng bộ thẻ qua SessionSync');
  const s = new FakeTagSession();
  s.addImage('a');
  s.addImage('b');
  s.put('a', full({ rating: 2, tags: ['chọn'] }));
  const { client, calls } = fakeClient(s.handle);
  const sync = new SessionSync(client, 's');
  await sync.sync();

  eq('đọc thẻ từ lần đồng bộ đầu', sync.getSnapshot().edits.get('a')?.tags, ['chọn']);

  await sync.putEdit('a', { tags: ['chọn', 'cưới'] });
  eq('lưu thẻ mới lên máy chủ', s.edits.get('a')?.tags, ['chọn', 'cưới']);
  eq('giao diện thấy ngay thẻ vừa lưu', sync.getSnapshot().edits.get('a')?.tags, ['chọn', 'cưới']);
  const put = calls.filter(c => c.method === 'PUT').at(-1);
  eq('PUT gửi kèm mảng tags', (put?.body as PutEditRequest).tags, ['chọn', 'cưới']);

  // Bất biến quan trọng: PUT ghi đè cả bản ghi, nên chấm sao KHÔNG được xoá thẻ.
  await sync.putEdit('a', { rating: 5 });
  eq('chấm sao giữ nguyên thẻ', s.edits.get('a')?.tags, ['chọn', 'cưới']);
  eq('… và những trường khác', [s.edits.get('a')?.rating, sync.getSnapshot().edits.get('a')?.tags], [5, ['chọn', 'cưới']]);


  // Máy khác đồng bộ về thấy thẻ qua /changes.
  const other = new SessionSync(client, 's');
  await other.sync();
  eq('máy khác thấy thẻ', other.getSnapshot().edits.get('a')?.tags, ['chọn', 'cưới']);

  // Xoá hết thẻ.
  await sync.putEdit('a', { tags: [] });
  eq('xoá hết thẻ trên máy chủ', s.edits.get('a')?.tags, undefined);
  eq('… và trên giao diện', sync.getSnapshot().edits.get('a')?.tags ?? [], []);
  await other.sync();
  eq('máy khác nhận trạng thái xoá thẻ', other.getSnapshot().edits.get('a')?.tags ?? [], []);

  // Khôi phục phiên bản cũ mang thẻ quay lại.
  const entry = (s.history.get('a') ?? []).find(h => (h.tags ?? []).includes('cưới'));
  check('lịch sử có phiên bản kèm thẻ', !!entry, JSON.stringify(s.history.get('a')));
  const ok = await sync.restoreEdit('a', entry!.id);
  check('khôi phục thành công', ok === null, JSON.stringify(ok));
  eq('khôi phục mang lại thẻ', sync.getSnapshot().edits.get('a')?.tags, ['chọn', 'cưới']);
  eq('máy chủ cũng nhận thẻ khôi phục', s.edits.get('a')?.tags, ['chọn', 'cưới']);

  // Lạc quan: giao diện thấy thẻ ngay cả khi máy chủ chưa trả lời.
  const g = gate();
  const gated = fakeClient(async c => {
    if (c.method === 'PUT') await g.wait;
    return s.handle(c);
  });
  const opt = new SessionSync(gated.client, 's');
  await opt.sync();
  const p = opt.putEdit('a', { tags: ['mới'] });
  await settle();
  eq('giao diện thấy thẻ trước khi máy chủ trả lời', opt.getSnapshot().edits.get('a')?.tags, ['mới']);
  g.open();
  await p;
  eq('rồi máy chủ xác nhận thẻ', opt.getSnapshot().edits.get('a')?.tags, ['mới']);

  // Ảnh hiển thị nhận thẻ.
  const shot = toShotView(s.images.find(i => i.id === 'a')!, sync.getSnapshot().edits.get('a'), '');
  eq('ShotView mang thẻ', shot.tags, ['chọn', 'cưới']);
}

console.log('\nThao tác hàng loạt giữ thẻ');
{
  const edits = new Map<string, EditRecord>([
    ['a', { imageId: 'a', rating: 3, flagged: false, rejected: false, tags: ['chọn', 'cưới'], revision: 1, updatedAt: '' }],
  ]);
  const req = toRequest(edits.get('a'));
  eq('toRequest gửi lại thẻ', req.tags, ['chọn', 'cưới']);
  const [plan] = planCull(['a'], edits, { type: 'rate', rating: 5 });
  const patch = toPatch(plan!);
  check('patch chấm sao không đụng tới thẻ', !('tags' in patch), JSON.stringify(patch));
  eq('bản "sau" vẫn mang thẻ', plan!.after.tags, ['chọn', 'cưới']);

  // Nếu thẻ khác nhau thì toPatch phải gửi thẻ (hoàn tác khôi phục đúng).
  const changed = toPatch({ imageId: 'a', before: req, after: { ...req, tags: ['gia đình'] } });
  eq('thẻ khác thì patch mang theo', changed.tags, ['gia đình']);
  eq('thẻ giống nhau theo thứ tự khác không gửi', toPatch({ imageId: 'a', before: { ...req, tags: ['a', 'b'] }, after: { ...req, tags: ['b', 'a'] } }).tags, undefined);
}

// ---------------------------------------------------------------------------
// 3. Lọc theo thẻ
// ---------------------------------------------------------------------------

console.log('\nLọc theo thẻ');
{
  const it = (id: string, p: Partial<Cullable> = {}): Cullable => ({
    id,
    filename: `${id}.NEF`,
    rating: 0,
    flagged: false,
    rejected: false,
    ...p,
  });
  const items = [
    it('a', { rating: 5, flagged: true, tags: ['chọn', 'cưới'] }),
    it('b', { tags: ['cưới'] }),
    it('c', { rejected: true, tags: ['gia đình'] }),
    it('d'),
  ];
  const ids = (f: Partial<typeof DEFAULT_FILTER>) =>
    applyFilter(items, { ...DEFAULT_FILTER, ...f }).map(i => i.id);

  eq('không lọc theo thẻ thì thấy hết', ids({}), ['a', 'b', 'c', 'd']);
  eq('lọc theo thẻ', ids({ tag: 'cưới' }), ['a', 'b']);
  eq('thẻ và số sao cộng dồn', ids({ tag: 'cưới', minRating: 4 }), ['a']);
  eq('thẻ và cờ cộng dồn', ids({ tag: 'cưới', show: 'flagged' }), ['a']);
  eq('thẻ không có ai dùng ra rỗng', ids({ tag: 'không có' }), []);
  eq('thẻ cộng sắp xếp', ids({ tag: 'cưới', sort: 'rating' }), ['a', 'b']);

  check('bộ lọc có thẻ được tính là đang lọc', isFiltering({ ...DEFAULT_FILTER, tag: 'cưới' }));
  check('tag rỗng không tính là đang lọc', !isFiltering({ ...DEFAULT_FILTER, tag: '' }));
  eq('đặt rồi bỏ thẻ', updateFilter({ ...DEFAULT_FILTER, tag: 'cưới' }, { tag: '' }).tag, '');
  eq('đổi thẻ giữ số sao', updateFilter({ ...DEFAULT_FILTER, minRating: 3 }, { tag: 'cưới' }), {
    show: 'all',
    minRating: 3,
    sort: 'newest',
    tag: 'cưới',
  });
  eq('số trên nút khớp số ảnh khi lọc thẻ', countByShow(items, 4, { tag: 'cưới' }), {
    all: 1,
    kept: 1,
    flagged: 1,
    unrated: 1,
    rejected: 0,
  });
  eq('lọc thẻ dùng chung với danh sách khách chốt', matches(items[0]!, { ...DEFAULT_FILTER, tag: 'cưới', only: { label: '', ids: new Set() } }), false);
  eq('đếm thẻ: nhiều ảnh trước, rồi theo tên', tagCounts(items), [
    { tag: 'cưới', count: 2 },
    { tag: 'chọn', count: 1 },
    { tag: 'gia đình', count: 1 },
  ]);
  eq('chưa có thẻ nào', tagCounts([it('x')]), []);
}

await syncTests();

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
