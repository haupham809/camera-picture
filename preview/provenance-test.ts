/**
 * Kiểm thử phần chữ ký nguồn gốc ở phía ứng dụng: kiểu/nhãn kết quả, trường
 * provenance của hồ sơ giao ảnh, ApiClient.verifyProvenance và
 * ProvenanceController (chọn ảnh → gửi → kết quả/lý do).
 *
 * Chạy:
 *   cd preview && npx tsx provenance-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore } from '@app/api/client';
import {
  EMPTY_DELIVERY_PROFILE,
  DELIVERY_FIELDS,
  embedJpegMeta,
  normalizeDeliveryProfile,
  profileIsEmpty,
} from '@app/export/jpegMeta';
import {
  formatProvenanceTime,
  normalizeProvenanceResult,
  provenanceReasonLabel,
  type ProvenanceManifest,
  type ProvenanceVerifyResult,
} from '@app/export/provenance';
import {
  IDLE_PROVENANCE,
  ProvenanceController,
  type ProvenanceState,
} from '@app/state/provenance';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail: unknown = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail === '' ? '' : ' — ' + JSON.stringify(detail)}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

async function settle() {
  for (let i = 0; i < 5; i++) await new Promise<void>(r => setImmediate(r));
}

const MANIFEST: ProvenanceManifest = {
  version: 1,
  algorithm: 'HMAC-SHA256',
  keyId: '1a2b3c4d',
  studio: 'Studio Ảnh Việt',
  session: 'a1b2c3d4',
  image: 'e5f6a7b8',
  exportedAt: '2026-12-28T08:00:00Z',
  digestKind: 'pixels-rgb8-v1',
  digest: 'ab'.repeat(32),
};

const VALID: ProvenanceVerifyResult = {
  valid: true,
  reason: 'ok',
  message: 'Ảnh hợp lệ',
  manifest: MANIFEST,
};

function err(code: string, message: string, status: number) {
  return new ApiError(code as never, message, status);
}

console.log('\nNhãn và chuẩn hoá kết quả');
{
  eq('nhãn ok', provenanceReasonLabel('ok'), 'Hợp lệ');
  eq('nhãn no_signature', provenanceReasonLabel('no_signature'), 'Không có chữ ký');
  eq('nhãn bad_signature', provenanceReasonLabel('bad_signature'), 'Chữ ký sai');
  eq('nhãn modified', provenanceReasonLabel('modified'), 'Ảnh bị sửa sau khi xuất');
  eq('nhãn corrupt', provenanceReasonLabel('corrupt'), 'Không đọc được ảnh');
  eq('lý do lạ giữ nguyên', provenanceReasonLabel('la'), 'la');
  eq('thời điểm xuất dễ đọc', formatProvenanceTime('2026-12-28T08:00:00Z'), '2026-12-28 08:00:00 UTC');
  eq('thời điểm rỗng', formatProvenanceTime(''), '');

  eq('kết quả null thành không hợp lệ', normalizeProvenanceResult(null), {
    valid: false,
    reason: 'unknown',
    message: '',
    manifest: null,
  });
  const partial = normalizeProvenanceResult({
    valid: true,
    reason: 'ok',
    message: 'ok',
    manifest: { ...MANIFEST, extra: 'bỏ', version: 'x' },
  });
  eq('manifest bỏ trường lạ, version sai thành 0', partial.manifest, { ...MANIFEST, version: 0 });
  const invalid = normalizeProvenanceResult({ valid: false, reason: 'modified', message: 'sửa rồi', manifest: MANIFEST });
  eq('kết quả không hợp lệ không giữ manifest', [invalid.valid, invalid.reason, invalid.manifest], [false, 'modified', null]);
  eq('valid không phải boolean true thì là false', normalizeProvenanceResult({ valid: 'yes' }).valid, false);
}

console.log('\nHồ sơ giao ảnh: cờ provenance');
{
  eq('mặc định tắt', EMPTY_DELIVERY_PROFILE.provenance, false);
  eq('vẫn 8 trường chữ', DELIVERY_FIELDS.length, 8);
  eq('đọc cờ provenance', normalizeDeliveryProfile({ creator: 'A', provenance: true }), {
    ...EMPTY_DELIVERY_PROFILE,
    creator: 'A',
    provenance: true,
  });
  eq('cờ sai kiểu bị bỏ', normalizeDeliveryProfile({ provenance: 'yes' }).provenance, false);
  check('chỉ bật cờ: hồ sơ chữ vẫn rỗng (xuất trên máy không nhúng gì)', profileIsEmpty({ ...EMPTY_DELIVERY_PROFILE, provenance: true }));
  const TINY =
    '/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAUEBAUEAwUFBQYFBgcHCAoJCQgICQsNDAoODw4PDw4NEA8QEhUTExEPExgYFxccHhwbHCEhIScnJwAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA/8QAFQABAQAAAAAAAAAAAAAAAAAAAAf/xAAUEAEAAAAAAAAAAAAAAAAAAAAA/9oADAMBAAIQAxAAAAF//8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABBQJ//8QAFBEBAAAAAAAAAAAAAAAAAAAAAP/aAAgBAwEBPwF//8QAFBEBAAAAAAAAAAAAAAAAAAAAAP/aAAgBAgEBPwF//8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQAGPwJ//8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPyF//9oADAMBAAIAAwAAABD/xAAUEQEAAAAAAAAAAAAAAAAAAAAA/9oACAEDAQE/EB//xAAUEQEAAAAAAAAAAAAAAAAAAAAA/9oACAECAQE/EB//xAAUEAEAAAAAAAAAAAAAAAAAAAAA/9oACAEBAAE/EB//2Q==';
  eq(
    'bật cờ nhưng không có chữ: không chèn metadata, giữ nguyên byte',
    embedJpegMeta(TINY, { ...EMPTY_DELIVERY_PROFILE, provenance: true }),
    TINY,
  );
}

console.log('\nApiClient.verifyProvenance');
{
  const calls: { method: string; path: string; body: unknown; auth: string | null }[] = [];
  let reply: unknown = VALID;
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
      return new Response(JSON.stringify(reply), { status: 200 });
    }) as unknown as typeof fetch,
  });
  const res = await client.verifyProvenance('YW5oLWJhc2U2NA==');
  eq('gửi đúng method/path', [calls[0]?.method, calls[0]?.path], ['POST', '/v1/provenance/verify']);
  eq('gửi ảnh base64', calls[0]?.body, { imageBase64: 'YW5oLWJhc2U2NA==' });
  eq('gửi token', calls[0]?.auth, 'Bearer tok');
  eq('trả nguyên kết quả hợp lệ', res.valid, true);
  reply = { valid: false, reason: 'no_signature', message: 'Ảnh không có chữ ký nguồn gốc.' };
  const noSig = await client.verifyProvenance('eA==');
  eq('trả kết quả không có chữ ký', [noSig.valid, noSig.reason], [false, 'no_signature']);
}

console.log('\nProvenanceController');
{
  const events: ProvenanceState[] = [];
  const c = new ProvenanceController(async () => VALID, async () => ({ imageBase64: 'ANH' }));
  c.subscribe(() => events.push(c.getSnapshot()));
  const done = c.run();
  const again = c.run();
  await Promise.all([done, again, settle()]);
  const s = c.getSnapshot();
  check('đã bật busy khi chạy', events.some(e => e.busy));
  eq('hợp lệ: busy tắt, kết quả đủ', [s.busy, s.error, s.result?.valid, s.result?.manifest?.studio], [false, null, true, MANIFEST.studio]);
  check('mở rồi đóng busy', events[0]?.busy === true && events.at(-1)?.busy === false);
  c.clear();
  eq('clear xoá kết quả', c.getSnapshot().result, null);
}

{
  let sent = '';
  const c = new ProvenanceController(
    async image => {
      sent = image;
      return { valid: false, reason: 'modified', message: 'Ảnh đã bị sửa sau khi xuất.' };
    },
    async () => ({ imageBase64: 'ANH-GOC' }),
  );
  await c.run();
  eq('truyền đúng nội dung ảnh đã chọn', sent, 'ANH-GOC');
  eq(
    'kết quả không hợp lệ là câu trả lời, không phải lỗi',
    [c.getSnapshot().result?.valid, c.getSnapshot().result?.reason, c.getSnapshot().error],
    [false, 'modified', null],
  );
}

{
  // Sửa 1 pixel → reason modified; không có chữ ký → reason no_signature; ảnh hỏng → corrupt.
  for (const [reason, label] of [
    ['no_signature', 'Không có chữ ký'],
    ['bad_signature', 'Chữ ký sai'],
    ['corrupt', 'Không đọc được ảnh'],
  ] as const) {
    const c = new ProvenanceController(
      async () => ({ valid: false, reason, message: `${label}.` }),
      async () => ({ imageBase64: 'x' }),
    );
    await c.run();
    const r = c.getSnapshot().result;
    check(`lý do ${reason} tới giao diện`, r?.valid === false && r.reason === reason && provenanceReasonLabel(r.reason) === label);
  }
}

{
  let called = 0;
  const c = new ProvenanceController(
    async () => {
      called++;
      return VALID;
    },
    async () => null,
  );
  await c.run();
  eq('huỷ chọn ảnh: không gửi', [called, c.getSnapshot().busy, c.getSnapshot().result, c.getSnapshot().error], [0, false, null, null]);
}

{
  const c = new ProvenanceController(async () => VALID, async () => {
    throw new Error('Ảnh lớn hơn 32 MB. Hãy chọn ảnh nhỏ hơn.');
  });
  await c.run();
  eq('lỗi chọn ảnh hiện nguyên câu', c.getSnapshot().error, 'Ảnh lớn hơn 32 MB. Hãy chọn ảnh nhỏ hơn.');
}

{
  let called = 0;
  const c = new ProvenanceController(
    async () => {
      called++;
      return VALID;
    },
    async () => ({ imageBase64: '' }),
  );
  await c.run();
  eq('ảnh rỗng: không gửi, báo rõ', [called, c.getSnapshot().error], [0, 'Không đọc được ảnh đã chọn.']);
}

{
  const c = new ProvenanceController(
    async () => {
      throw err('not_configured', 'chữ ký nguồn gốc chưa được cấu hình', 501);
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  eq('máy chủ chưa bật: ẩn cả phần, không báo lỗi', [c.getSnapshot().available, c.getSnapshot().error, c.getSnapshot().busy], [false, null, false]);
}

{
  const c = new ProvenanceController(
    async () => {
      throw new ApiError('network', 'mất mạng');
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  check(
    'lỗi mạng: câu rõ, vẫn cho thử lại',
    (c.getSnapshot().error ?? '').includes('Không kết nối') && c.getSnapshot().available,
    c.getSnapshot().error,
  );
}

{
  const c = new ProvenanceController(
    async () => {
      throw err('invalid_input', 'ảnh lớn hơn 32 MB', 413);
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  check('lỗi máy chủ thành câu cho người dùng', (c.getSnapshot().error ?? '').includes('ảnh lớn hơn 32 MB'), c.getSnapshot().error ?? '');
  eq('không ghi kết quả khi lỗi', c.getSnapshot().result, null);
}

{
  // Lần chạy sau xoá kết quả cũ trước khi hỏi; đang bận thì clear không xoá.
  let n = 0;
  let release: (r: ProvenanceVerifyResult) => void = () => {};
  const c = new ProvenanceController(
    () => {
      n++;
      if (n === 1) return Promise.resolve(VALID);
      return new Promise<ProvenanceVerifyResult>(r => (release = r));
    },
    async () => ({ imageBase64: 'x' }),
  );
  await c.run();
  const first = c.getSnapshot().result;
  const second = c.run();
  eq('đang chạy: xoá kết quả cũ', [first?.valid, c.getSnapshot().result, c.getSnapshot().busy], [true, null, true]);
  c.clear();
  eq('clear khi đang bận không xoá gì thêm', c.getSnapshot().busy, true);
  await settle();
  release({ valid: false, reason: 'no_signature', message: 'không dấu' });
  await second;
  eq('lần hai: kết quả mới', [c.getSnapshot().result?.reason, c.getSnapshot().busy], ['no_signature', false]);
}

eq('IDLE chưa có kết quả', [IDLE_PROVENANCE.available, IDLE_PROVENANCE.busy, IDLE_PROVENANCE.result], [true, false, null]);

console.log(`\n${passed} đạt, ${failed} hỏng`);
if (failed > 0) process.exit(1);
