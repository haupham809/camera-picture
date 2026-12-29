/**
 * Kiểm thử khớp màu theo ảnh mẫu phía ứng dụng: ApiClient.createReferenceLookPreset,
 * ReferenceLookController (chọn ảnh → cường độ → gửi → kết quả) và việc đưa preset
 * vừa tạo vào PresetStore để áp ngay / dùng cho ảnh chụp tiếp.
 *
 * Chạy:
 *   cd preview && npx tsx reference-look-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore, type PresetRecord, type ReferenceLookResult } from '@app/api/client';
import { NEUTRAL } from '@app/color/adjust';
import { toSessionLook } from '@app/state/look';
import { PresetStore } from '@app/state/presets';
import {
  DEFAULT_REFERENCE_STRENGTH,
  IDLE_REFERENCE_LOOK,
  ReferenceLookController,
  type ReferenceLookState,
} from '@app/state/referenceLook';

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

const PRESET: PresetRecord = {
  id: '11111111-1111-4111-8111-111111111111',
  name: 'Màu mẫu 10:30',
  version: 1,
  createdAt: '2026-12-29T10:30:00Z',
  updatedAt: '2026-12-29T10:30:00Z',
};
const RESULT: ReferenceLookResult = {
  preset: PRESET,
  metrics: { before: 0.024, after: 0.016, reduced: 0.008 },
};
const INITIAL: ReferenceLookState = IDLE_REFERENCE_LOOK;

function err(code: string, message: string, status: number) {
  return new ApiError(code as never, message, status);
}

console.log('\nApiClient.createReferenceLookPreset');
{
  const calls: { method: string; path: string; body: unknown; auth: string | null }[] = [];
  const client = new ApiClient({
    baseUrl: 'http://x/',
    tokens: memoryTokenStore('tok'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      calls.push({
        method: init.method!,
        path: url.replace('http://x', ''),
        body: init.body ? JSON.parse(String(init.body)) : undefined,
        auth: (init.headers as Record<string, string>).Authorization ?? null,
      });
      return new Response(JSON.stringify(RESULT), { status: 201 });
    }) as unknown as typeof fetch,
  });
  const body = {
    name: 'Màu mẫu',
    sourceImageBase64: 'SRC',
    referenceImageBase64: 'REF',
    strength: 0.7,
  };
  const res = await client.createReferenceLookPreset(body);
  eq('gửi đúng method/path', [calls[0]?.method, calls[0]?.path], ['POST', '/v1/presets/reference-look']);
  eq('gửi đúng body', calls[0]?.body, body);
  eq('có token', calls[0]?.auth, 'Bearer tok');
  eq('đọc đúng preset + metrics', res, RESULT);
}

console.log('\nReferenceLookController: chọn ảnh và cường độ');
{
  const picks: ({ imageBase64: string } | null | Error)[] = [
    { imageBase64: 'SRC' },
    { imageBase64: 'REF' },
    null,
    new Error('Ảnh phải là JPEG hoặc PNG.'),
    { imageBase64: '' },
    { imageBase64: 'SRC2' },
  ];
  const c = new ReferenceLookController(async () => RESULT, async () => {
    const next = picks.shift();
    if (next instanceof Error) throw next;
    return next ?? null;
  });
  eq('mặc định', [c.getSnapshot().strength, c.getSnapshot().busy, c.getSnapshot().available], [DEFAULT_REFERENCE_STRENGTH, false, true]);
  await c.pickSource();
  eq('chọn ảnh nguồn', c.getSnapshot().source, 'SRC');
  await c.pickReference();
  eq('chọn ảnh tham chiếu', [c.getSnapshot().source, c.getSnapshot().reference], ['SRC', 'REF']);
  await c.pickSource();
  eq('huỷ chọn ảnh: giữ ảnh cũ, không lỗi', [c.getSnapshot().source, c.getSnapshot().error], ['SRC', null]);
  await c.pickSource();
  eq('lỗi hộp chọn ảnh hiện nguyên câu', c.getSnapshot().error, 'Ảnh phải là JPEG hoặc PNG.');
  await c.pickSource();
  eq('ảnh rỗng: không nhận, báo rõ', [c.getSnapshot().source, c.getSnapshot().error], ['SRC', 'Không đọc được ảnh đã chọn.']);

  c.setStrength(1.5);
  eq('kẹp cường độ trên', c.getSnapshot().strength, 1);
  c.setStrength(-0.2);
  eq('kẹp cường độ dưới', c.getSnapshot().strength, 0);
  c.setStrength(0.4);
  c.setStrength(Number.NaN);
  eq('NaN bị bỏ qua', c.getSnapshot().strength, 0.4);
}

console.log('\nReferenceLookController: gửi và kết quả');
{
  let submitted: unknown = null;
  let created: ReferenceLookResult | null = null;
  const events: ReferenceLookState[] = [];
  const c = new ReferenceLookController(
    async req => {
      submitted = req;
      return RESULT;
    },
    async () => ({ imageBase64: 'X' }),
    res => {
      created = res;
    },
  );
  c.subscribe(() => events.push(c.getSnapshot()));
  await c.pickSource();
  await c.pickReference();
  c.setStrength(0.9);
  const done = c.submit('  Khớp mẫu  ');
  // Gọi chồng trong lúc đang bận không gửi lần hai.
  const again = c.submit('Lần hai');
  await Promise.all([done, again, settle()]);
  eq('gửi đúng tên đã cắt và cường độ', submitted, {
    name: 'Khớp mẫu',
    sourceImageBase64: 'X',
    referenceImageBase64: 'X',
    strength: 0.9,
  });
  eq('kết quả và onCreated', [c.getSnapshot().busy, c.getSnapshot().result, created], [false, RESULT, RESULT]);
  check('có lúc busy', events.some(e => e.busy));

  c.reset();
  eq('reset xoá ảnh và kết quả', [c.getSnapshot().source, c.getSnapshot().reference, c.getSnapshot().result, c.getSnapshot().error], [null, null, null, null]);

  const empty = new ReferenceLookController(async () => RESULT, async () => ({ imageBase64: 'X' }));
  await empty.pickSource();
  await empty.submit('Tên');
  eq('thiếu ảnh tham chiếu: báo lỗi, không gửi', [empty.getSnapshot().error, empty.getSnapshot().busy], ['Hãy chọn đủ ảnh nguồn và ảnh tham chiếu.', false]);
  await empty.pickReference();
  let calls = 0;
  const noName = new ReferenceLookController(async () => {
    calls++;
    return RESULT;
  }, async () => ({ imageBase64: 'X' }));
  await noName.pickSource();
  await noName.pickReference();
  await noName.submit('   ');
  eq('tên rỗng: báo lỗi, không gửi', [noName.getSnapshot().error, calls], ['Hãy đặt tên cho preset.', 0]);
}

console.log('\nReferenceLookController: lỗi máy chủ');
{
  const off = new ReferenceLookController(
    async () => {
      throw err('not_configured', 'chưa bật', 501);
    },
    async () => ({ imageBase64: 'X' }),
  );
  await off.pickSource();
  await off.pickReference();
  await off.submit('Tên');
  eq('501: ẩn cả mục', [off.getSnapshot().available, off.getSnapshot().error, off.getSnapshot().busy], [false, null, false]);

  const bad = new ReferenceLookController(
    async () => {
      throw err('invalid_input', 'ảnh quá trơn (gần một màu), không đủ thông tin màu', 400);
    },
    async () => ({ imageBase64: 'X' }),
  );
  await bad.pickSource();
  await bad.pickReference();
  await bad.submit('Tên');
  const msg = bad.getSnapshot().error ?? '';
  check('400: hiện câu của máy chủ', msg.includes('ảnh quá trơn') && bad.getSnapshot().available, msg);
  check('không giữ kết quả khi lỗi', bad.getSnapshot().result === null && bad.getSnapshot().busy === false);

  const net = new ReferenceLookController(
    async () => {
      throw new ApiError('network', 'mất mạng');
    },
    async () => ({ imageBase64: 'X' }),
  );
  await net.pickSource();
  await net.pickReference();
  await net.submit('Tên');
  check('lỗi mạng có câu rõ và vẫn thử lại được', (net.getSnapshot().error ?? '').includes('Không kết nối') && net.getSnapshot().available);

  const slow = new ReferenceLookController(
    async () => new Promise<ReferenceLookResult>(() => {}),
    async () => ({ imageBase64: 'X' }),
  );
  await slow.pickSource();
  await slow.pickReference();
  void slow.submit('Tên');
  const snapshot = slow.getSnapshot();
  eq('đang chờ: busy và không có kết quả', [snapshot.busy, snapshot.result, snapshot.error], [true, null, null]);
}

console.log('\nPresetStore.adopt: preset khớp màu vào danh sách ngay');
{
  let lutCalls = 0;
  const stub = {
    listPresets: async () => [PRESET],
    presetLutDataUri: async (id: string) => {
      lutCalls++;
      return `data:image/png;base64,${id.slice(0, 4)}`;
    },
  } as unknown as ApiClient;
  const store = new PresetStore(stub);
  await store.reload();
  await settle();
  const before = store.getSnapshot();
  check('tải sẵn: Gốc + preset', before.presets.length === 2 && before.presets[1]!.lutUri === 'data:image/png;base64,1111');
  const adopted: PresetRecord = {
    ...PRESET,
    id: '22222222-2222-4222-8222-222222222222',
    name: 'Màu mẫu mới',
  };
  store.adopt(adopted);
  await settle();
  const snap = store.getSnapshot();
  const got = snap.presets.find(p => p.id === adopted.id);
  check('adopt: có ngay trong danh sách và tải LUT', got?.name === 'Màu mẫu mới' && got.lutUri === 'data:image/png;base64,2222' && lutCalls === 2, JSON.stringify(snap.presets.map(p => [p.id, p.name, p.lutUri])));
  check('luôn có Gốc đứng đầu', snap.presets[0]!.id === '');
  // Dùng ngay cho ảnh chụp tiếp: preset không phải dựng sẵn nên qua được toSessionLook.
  const look = toSessionLook({ ...NEUTRAL, presetId: adopted.id, amount: 1 }, snap.presets);
  check('áp cho ảnh chụp tiếp', look?.presetId === adopted.id && look.overrides?.amount === 1, JSON.stringify(look));
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
