/**
 * Kiểm thử tích hợp cho ApiClient, chạy với backend THẬT.
 *
 * Không mock fetch. Lý do: thứ dễ sai nhất ở tầng client không phải logic
 * JavaScript mà là chỗ nó khớp (hoặc không khớp) với server — tên trường JSON,
 * mã lỗi, mã trạng thái HTTP, ngữ nghĩa con trỏ đồng bộ. Mock chỉ khẳng định lại
 * giả định của chính mình, và giả định đó mới là chỗ có lỗi.
 *
 * Chạy:
 *   cd backend && go run ./cmd/api            (với DATABASE_URL trỏ Postgres)
 *   cd preview && npx tsx itest.ts
 *
 * Phần tải file thật cần MinIO (MINIO_* trong .env). Thiếu thì phần đó được BỎ QUA
 * và in rõ ra; đặt ITEST_STRICT=1 để coi việc bỏ qua là hỏng.
 *
 * Phần gửi email chỉ chạy khi có ITEST_SMTP_PORT: file này tự mở một hộp thư giả ở cổng
 * đó, và server phải chạy với SMTP_HOST=127.0.0.1 SMTP_PORT=<cổng đó> SMTP_TLS=none
 * SMTP_FROM=... Không đặt thì KHÔNG gửi gì: server có thể đang nối với hộp thư thật.
 */

import { ApiClient, pullAllChanges, toApiError, type ImageInput } from '@app/api/client';
import { isMfaChallenge } from '@app/account/types';
import type { XhrLike } from '@app/api/eventStream';
import { NEUTRAL } from '@app/color/adjust';
import { createFeaturesApi } from '@app/features/api';
import { pollJobs } from '@app/features/export/jobs';
import { CullingWatcher } from '@app/state/cullingReport';
import { probeFeatures } from '@app/state/features';
import { effectiveLook, photoLookPatch, toSessionLook } from '@app/state/look';
import { PresetStore } from '@app/state/presets';
import { deleteAccount } from '@app/state/accountDeletion';
import { ShareInbox } from '@app/state/shareInbox';
import { EventFeed, type HintKind } from '@app/state/eventFeed';
import { parseStudioInviteToken } from '@app/state/studio';
import { SessionSync } from '@app/state/sessionSync';
import { createHmac } from 'node:crypto';
import { readFileSync } from 'node:fs';
import * as http from 'node:http';
import * as https from 'node:https';
import * as net from 'node:net';

const BASE = process.env.API_BASE ?? 'http://127.0.0.1:8420';

let passed = 0;
let failed = 0;
let skipped = 0;

function skip(what: string) {
  skipped++;
  console.log(`  SKIP  ${what}`);
}

async function codeOf(p: Promise<unknown>): Promise<string> {
  try {
    await p;
    return '';
  } catch (e) {
    return toApiError(e).code;
  }
}

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

async function expectError(name: string, fn: () => Promise<unknown>, code: string) {
  try {
    await fn();
    check(name, false, `không ném lỗi, mong đợi ${code}`);
  } catch (e) {
    const got = toApiError(e).code;
    check(name, got === code, `nhận ${got}, mong đợi ${code}`);
  }
}

function newClient() {
  return new ApiClient({ baseUrl: BASE });
}

function uniqueEmail() {
  return `it-${Date.now()}-${Math.floor(Math.random() * 1e6)}@example.test`;
}

function shots(seq: number, n: number): ImageInput[] {
  const base = Date.UTC(2026, 7, 26, 9, 0, 0);
  return Array.from({ length: n }, (_, i) => ({
    clientId: `S${seq}_${String(i).padStart(5, '0')}`,
    filename: `DSC_${4000 + i}.NEF`,
    format: 'NEF' as const,
    byteSize: 55 * 1024 * 1024,
    capturedAt: new Date(base + i * 1000).toISOString(),
    isRaw: true,
  }));
}

/** Đọc kích thước từ khung SOF, để biết file tải về là ảnh thật và đúng cỡ. */
function jpegSize(b: Buffer): { width: number; height: number } | null {
  if (b[0] !== 0xff || b[1] !== 0xd8) return null;
  for (let i = 2; i + 9 < b.length; ) {
    const marker = b[i + 1]!;
    if (marker >= 0xc0 && marker <= 0xc2) {
      return { height: b.readUInt16BE(i + 5), width: b.readUInt16BE(i + 7) };
    }
    i += 2 + b.readUInt16BE(i + 2);
  }
  return null;
}


/** Tách các stream JPEG nhúng (DCTDecode) trong PDF do máy chủ dựng để giải mã thật. */
function pdfDctStreams(pdf: Buffer): Buffer[] {
  const out: Buffer[] = [];
  let at = 0;
  for (;;) {
    const i = pdf.indexOf('/DCTDecode', at, 'latin1');
    if (i < 0) break;
    const lenAt = pdf.indexOf('/Length ', i, 'latin1');
    if (lenAt < 0) throw new Error('PDF thiếu Length cho ảnh nhúng');
    const space = pdf.indexOf(' ', lenAt + 8, 'latin1');
    const size = Number(pdf.subarray(lenAt + 8, space).toString('latin1'));
    if (!Number.isInteger(size) || size <= 0) throw new Error('PDF Length ảnh hỏng');
    const streamAt = pdf.indexOf('stream\n', space, 'latin1');
    if (streamAt < 0) throw new Error('PDF thiếu stream ảnh');
    const start = streamAt + 'stream\n'.length;
    out.push(pdf.subarray(start, start + size));
    at = start + size;
  }
  return out;
}

/**
 * XMLHttpRequest tối thiểu trên node:http để openEventStream chạy với server thật
 * trong Node: giao responseText từng phần ở readyState 3 như XHR của React Native.
 */
function nodeXhr(): XhrLike {
  let req: http.ClientRequest | null = null;
  let res: http.IncomingMessage | null = null;
  let url: URL | null = null;
  let method = 'GET';
  const headers: Record<string, string> = {};
  let text = '';
  const x = {
    readyState: 0,
    status: 0,
    get responseText() {
      return text;
    },
    onreadystatechange: null as (() => void) | null,
    onprogress: null as (() => void) | null,
    open(m: string, u: string) {
      method = m;
      url = new URL(u);
      x.readyState = 1;
    },
    setRequestHeader(k: string, v: string) {
      headers[k] = v;
    },
    send() {
      if (!url) throw new Error('chưa open');
      const mod = url.protocol === 'https:' ? https : http;
      req = mod.request(url, { method, headers }, r => {
        res = r;
        x.status = r.statusCode ?? 0;
        x.readyState = 2;
        x.onreadystatechange?.();
        r.setEncoding('utf8');
        r.on('data', (chunk: string) => {
          text += chunk;
          x.readyState = 3;
          x.onreadystatechange?.();
          x.onprogress?.();
        });
        r.on('end', () => {
          x.readyState = 4;
          x.onreadystatechange?.();
        });
        r.on('error', () => {
          x.status = 0;
          x.readyState = 4;
          x.onreadystatechange?.();
        });
      });
      req.on('error', () => {
        x.status = 0;
        x.readyState = 4;
        x.onreadystatechange?.();
      });
      req.end();
    },
    abort() {
      req?.destroy();
    },
    getResponseHeader(name: string): string | null {
      const v = res?.headers[name.toLowerCase()];
      return Array.isArray(v) ? v.join(', ') : (v ?? null);
    },
  };
  return x as unknown as XhrLike;
}

async function waitFor(name: string, cond: () => boolean, ms = 5_000): Promise<boolean> {
  const deadline = Date.now() + ms;
  while (!cond()) {
    if (Date.now() > deadline) {
      check(name, false, 'quá thời gian');
      return false;
    }
    await new Promise(r => setTimeout(r, 20));
  }
  check(name, true);
  return true;
}

/** Vỏ TIFF tối thiểu như NEF: IFD0 ghi hướng ảnh và trỏ tới tấm JPEG nhúng. */
function fakeNef(jpeg: Buffer, orientation: number): Buffer {
  const head = Buffer.alloc(8 + 2 + 3 * 12 + 4);
  head.write('II*\0', 'latin1');
  head.writeUInt32LE(8, 4);
  head.writeUInt16LE(3, 8);
  [[0x0112, 3, orientation], [0x0201, 4, head.length], [0x0202, 4, jpeg.length]].forEach(([tag, type, value], i) => {
    head.writeUInt16LE(tag!, 10 + i * 12);
    head.writeUInt16LE(type!, 12 + i * 12);
    head.writeUInt32LE(1, 14 + i * 12);
    head.writeUInt32LE(value!, 18 + i * 12);
  });
  return Buffer.concat([head, jpeg]);
}

/** Hai khách mở cùng một link và chốt danh sách; chủ album nhận, mở lại, đọc lịch sử. */
async function submissionTests(
  c: ApiClient,
  api: ReturnType<typeof createFeaturesApi>,
  sessionId: string,
  photos: [string, string],
) {
  await expectError('số ảnh được chọn bằng 0 bị từ chối', () => api.createShare(sessionId, { selection: { limit: 0 } }), 'invalid_input');
  const link = await api.createShare(sessionId, { selection: { limit: 1 } });
  const inbox = new ShareInbox(api, sessionId);
  await inbox.reload();
  const hints: HintKind[] = [];
  const feed = new EventFeed({ endpoint: () => c.sessionEvents(sessionId), onHint: k => hints.push(k), makeXhr: nodeXhr });
  feed.start();

  const base = `${BASE}/g/${link.token}`;
  const guest = async () => {
    const Cookie = (await fetch(`${base}/info`)).headers.getSetCookie().map(x => x.split(';')[0]).join('; ');
    return {
      info: async () => (await fetch(`${base}/info`, { headers: { Cookie } })).json(),
      like: async (imageId: string, on = true) =>
        (await fetch(`${base}/photos/${imageId}/favourite`, { method: on ? 'PUT' : 'DELETE', headers: { Cookie } })).status,
      submit: async (count: number, note = '') => {
        const res = await fetch(`${base}/submission`, {
          method: 'POST', headers: { Cookie, 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'Lan', note, count }),
        });
        return res.status === 204 ? '' : (await res.json()).code;
      },
    };
  };
  const [bride, groom] = [await guest(), await guest()];
  await bride.like(photos[0]);
  await bride.like(photos[1]);
  await groom.like(photos[1]);
  check('vượt số ảnh bị chặn ở server', (await bride.submit(2)) === 'selection_over_limit');
  await bride.like(photos[1], false);
  const codes = (await Promise.all([bride.submit(1, 'in khổ lớn'), groom.submit(1, 'in khổ lớn')])).sort();
  check('hai khách chốt cùng lúc: đúng một người được', codes[0] === '' && codes[1] === 'selection_locked', JSON.stringify(codes));
  check('chốt rồi thì không đổi yêu thích được', (await groom.like(photos[0])) === 409);
  const seen = [await bride.info(), await groom.info()];
  check('cả hai máy đều thấy đã chốt, chỉ một máy là của mình',
    seen.every(x => x.submission?.count === 1) && seen.filter(x => x.submission.mine).length === 1, JSON.stringify(seen));
  check('lời nhắn không lộ cho người có link', !JSON.stringify(seen).includes('khổ lớn'));

  for (let i = 0; i < 50 && !hints.includes('feedback'); i++) await new Promise(r => setTimeout(r, 100));
  check('chủ album nhận lời nhắc ngay', hints.includes('feedback'), JSON.stringify(hints));
  feed.stop();
  await inbox.reload();
  const { arrived } = inbox.getSnapshot();
  check('app báo có bản chốt mới', arrived?.submission.count === 1 && arrived.limit === 1, JSON.stringify(arrived));

  const [first] = await api.listSubmissions(link.id);
  check('chủ album đọc được tên, lời nhắn và ảnh',
    first?.name === 'Lan' && first.note === 'in khổ lớn' && first.photos.length === 1 && first.photos[0]!.filename.endsWith('.NEF'),
    JSON.stringify(first));
  await api.reopenSubmission(link.id, first!.id);
  await inbox.reload();
  check('mở lại xong thì thông báo hết', inbox.getSnapshot().arrived === null);
  check('khách chốt lại được sau khi mở', (await groom.like(photos[1])) === 204 && (await groom.submit(1)) === '');
  const history = await api.listSubmissions(link.id);
  check('lịch sử còn bản chốt trước', history.length === 2 && !history[0]!.reopenedAt && history[1]!.id === first!.id && !!history[1]!.reopenedAt,
    JSON.stringify(history));
}

/** Đọc các mục của ZIP không nén (Method = Store) do máy chủ dựng. */
function storedZip(buf: Buffer): { name: string; data: Buffer }[] {
  const out: { name: string; data: Buffer }[] = [];
  let i = 0;
  while (i + 30 <= buf.length && buf.readUInt32LE(i) === 0x04034b50) {
    const method = buf.readUInt16LE(i + 8);
    const size = buf.readUInt32LE(i + 18);
    const nameLen = buf.readUInt16LE(i + 26);
    const extraLen = buf.readUInt16LE(i + 28);
    if (method !== 0) throw new Error(`ZIP nén kiểu ${method} — test chỉ đọc Store`);
    const name = buf.subarray(i + 30, i + 30 + nameLen).toString('utf8');
    const start = i + 30 + nameLen + extraLen;
    out.push({ name, data: buf.subarray(start, start + size) });
    i = start + size;
  }
  return out;
}

/** Xuất ảnh, gợi ý chọn ảnh và album cho khách, trên ảnh JPEG thật. */
async function featureTests(c: ApiClient) {
  const api = createFeaturesApi((m, p, b) => c.request(m, p, b));
  const off = await probeFeatures(api);
  const session = await c.createSession('Tính năng nâng cao');
  const made = await c.batchImages(session.ID, shots(9, 4));
  const id = (n: number) => made.ids[`S9_0000${n}`]!;
  const sync = new SessionSync(c, session.ID);
  await sync.sync();

  console.log('\nXuất ảnh');
  if (off.export) {
    skip('xuất ảnh, gợi ý, chia sẻ: máy chủ chưa bật lưu trữ managed');
    await expectError('xuất ảnh chưa bật trả not_configured', () => api.exportImage(id(0)), 'not_configured');
    return;
  }

  // Ảnh 0 và 1 có JPEG thật; ảnh 2 chỉ có RAW trên thẻ; ảnh 3 bị loại.
  const jpeg = readFileSync(new URL('./public/shot-00.jpg', import.meta.url).pathname);
  for (const imageId of [id(0), id(1)]) {
    const ticket = await c.requestUpload(imageId, { tier: 'preview', byteSize: jpeg.length });
    const put = await fetch(ticket.url, { method: ticket.method, headers: ticket.headers, body: new Uint8Array(jpeg) });
    if (!put.ok) throw new Error(`tải preview lên hỏng: HTTP ${put.status}`);
    const size = jpegSize(jpeg)!;
    await c.confirmAsset(imageId, { tier: 'preview', storageKey: ticket.storageKey, byteSize: jpeg.length, ...size });
  }
  await sync.putEdit(id(3), { rejected: true });

  const renderOf = async (imageId: string) => {
    const { jobId } = await api.exportImage(imageId, { longEdge: 400, quality: 85 });
    const res = await pollJobs(api.getJob, [jobId], { initialDelayMs: 100, stallTimeoutMs: 20_000 });
    const url = await c.downloadUrl(imageId, 'export');
    return {
      job: res.jobs[0]!,
      bytes: Buffer.from(await (await fetch(url.url, { headers: url.headers })).arrayBuffer()),
    };
  };
  const plain = await renderOf(id(0));
  check('xuất một ảnh chạy tới khi xong', plain.job.status === 'done', plain.job.error);
  const size = jpegSize(plain.bytes);
  check('file tải về là JPEG đúng cỡ đã xin', !!size && Math.max(size.width, size.height) === 400, JSON.stringify(size));

  const bright = await sync.putEdit(id(0), photoLookPatch({ ...NEUTRAL, presetId: '', exposure: 1.5 }));
  check('lưu chỉnh màu', bright === null, bright?.message);
  const edited = await renderOf(id(0));
  check('bản xuất mang chỉnh màu vừa lưu', edited.job.status === 'done' && !edited.bytes.equals(plain.bytes));

  // Tối góc và hạt phim đi hết đường xuất server; cùng ảnh, cùng chỉnh sửa thì
  // xuất lại phải ra đúng từng byte (seed hạt theo id ảnh, không theo thời gian).
  const vgEdit = await sync.putEdit(id(0), photoLookPatch({ ...NEUTRAL, presetId: '', vignetteAmount: 0.7, grainAmount: 0.5 }));
  check('lưu tối góc và hạt phim', vgEdit === null, vgEdit?.message);
  const vg = await renderOf(id(0));
  const vgAgain = await renderOf(id(0));
  check('bản xuất mang tối góc/hạt và xuất lại ra đúng ảnh cũ', vg.job.status === 'done' && !vg.bytes.equals(plain.bytes) && vg.bytes.equals(vgAgain.bytes));

  await expectError('ảnh chỉ có RAW báo conflict', () => api.exportImage(id(2)), 'conflict');

  const cube = ['LUT_3D_SIZE 2'];
  for (const b of [0, 1]) for (const g of [0, 1]) for (const r of [0, 1]) cube.push(`${1 - r} ${1 - g} ${1 - b}`);
  const invert = await c.createPreset('Đảo màu', cube.join('\n'));
  await sync.putEdit(id(1), photoLookPatch({ ...NEUTRAL, presetId: invert.id }));

  // Màu cho ảnh chụp tiếp: máy chủ gắn vào ảnh mới, và bản xuất phải mang đúng màu đó.
  const film = toSessionLook({ ...NEUTRAL, presetId: invert.id, exposure: 0.5 }, [{ id: invert.id, name: 'Đảo màu' }]);
  await sync.setSessionLook(film);
  const late = await c.batchImages(session.ID, shots(10, 1));
  const lateId = late.ids['S10_00000']!;
  await c.batchImages(session.ID, shots(9, 4));
  const otherDevice = new SessionSync(c, session.ID);
  await otherDevice.sync();
  const lookNow = (imageId: string) => {
    const st = otherDevice.getSnapshot();
    return effectiveLook(st.edits.get(imageId), st.images.find(i => i.id === imageId)?.look);
  };
  check('máy khác thấy màu đang đặt', otherDevice.getSnapshot().sessionLook?.presetId === invert.id);
  check('ảnh chụp sau khi đặt mang màu đó', lookNow(lateId).presetId === invert.id && lookNow(lateId).exposure === 0.5);
  check('ảnh có từ trước giữ màu gốc, kể cả khi gửi lại', lookNow(id(2)).presetId === '');
  await otherDevice.putEdit(lateId, { rating: 4 });
  check('chấm sao không làm mất màu của buổi', lookNow(lateId).presetId === invert.id);
  check('danh sách buổi chụp trả màu đang đặt',
    (await c.listSessions()).sessions.find(x => x.ID === session.ID)?.Look?.presetId === invert.id);
  await expectError('id preset dựng sẵn bị máy chủ từ chối', () => c.setSessionLook(session.ID, { presetId: 'warm' }), 'invalid_input');
  const ticket = await c.requestUpload(lateId, { tier: 'preview', byteSize: jpeg.length });
  await fetch(ticket.url, { method: ticket.method, headers: ticket.headers, body: new Uint8Array(jpeg) });
  await c.confirmAsset(lateId, { tier: 'preview', storageKey: ticket.storageKey, byteSize: jpeg.length });
  const inherited = await renderOf(lateId);
  await otherDevice.putEdit(lateId, photoLookPatch({ ...NEUTRAL, presetId: '' }));
  const neutral = await renderOf(lateId);
  check('bản xuất mang màu của buổi chụp', inherited.job.status === 'done' && !inherited.bytes.equals(neutral.bytes), inherited.job.error);
  check('chọn Gốc cho riêng tấm đó: bản xuất đúng là màu gốc', neutral.bytes.equals(plain.bytes));
  await sync.setSessionLook(null);
  await otherDevice.sync();
  check('tắt xong máy khác cũng biết', otherDevice.getSnapshot().sessionLook === null);
  await c.deleteImage(lateId);

  const all = await api.exportSession(session.ID, { longEdge: 400 });
  check('xuất cả buổi: bỏ ảnh đã loại, đếm ảnh chưa có JPEG', all.count === 2 && all.skipped === 1, JSON.stringify(all));
  const batch = await pollJobs(api.getJob, all.jobIds, { initialDelayMs: 100, stallTimeoutMs: 20_000 });
  check('mọi việc của buổi chụp đều xong', batch.outcome === 'finished' && batch.jobs.every(j => j.status === 'done'),
    JSON.stringify(batch.jobs));

  // RAW gốc đã lên máy chủ nhưng không có preview: dựng từ JPEG nhúng, xoay theo IFD0.
  const nef = fakeNef(jpeg, 6);
  const rawTicket = await c.requestUpload(id(2), { tier: 'original', byteSize: nef.length });
  const rawPut = await fetch(rawTicket.url, { method: rawTicket.method, headers: rawTicket.headers, body: new Uint8Array(nef) });
  if (!rawPut.ok) throw new Error(`tải RAW lên hỏng: HTTP ${rawPut.status}`);
  await c.confirmAsset(id(2), { tier: 'original', storageKey: rawTicket.storageKey, byteSize: nef.length });
  const fromRaw = await renderOf(id(2));
  const [stored, turned] = [jpegSize(jpeg)!, jpegSize(fromRaw.bytes)];
  check('ảnh chỉ có RAW xuất được từ JPEG nhúng, và ghi rõ nguồn',
    fromRaw.job.status === 'done' && fromRaw.job.result?.sourceTier === 'embedded', JSON.stringify(fromRaw.job));
  check('JPEG nhúng được xoay theo hướng ghi trong RAW',
    !!turned && (turned.width > turned.height) === (stored.height > stored.width), JSON.stringify({ stored, turned }));

  // Chữ ký nguồn gốc ảnh xuất: cần PROVENANCE_KEY trên máy chủ. Chưa cấu hình thì
  // endpoint phải trả 501 not_configured rõ ràng thay vì bịa chữ ký.
  console.log('\nChữ ký nguồn gốc');
  {
    const probe = await c.verifyProvenance(jpeg.toString('base64')).then(
      r => ({ ok: true as const, r }),
      e => ({ ok: false as const, err: toApiError(e) }),
    );
    if (!probe.ok && probe.err.code === 'not_configured') {
      check('máy chủ chưa cấu hình PROVENANCE_KEY — xác minh trả not_configured', true);
    } else {
      const provBase = await c.deliveryProfile();
      const provProfile = {
        ...provBase,
        creator: 'Studio Itest',
        email: 'itest@studio.vn',
        provenance: true,
      };
      const savedProv = await c.putDeliveryProfile(provProfile);
      check('lưu công tắc chữ ký vào hồ sơ giao ảnh', savedProv.provenance === true && savedProv.creator === 'Studio Itest', JSON.stringify(savedProv));
      check('đọc lại cờ chữ ký', (await c.deliveryProfile()).provenance === true);

      const signedExport = await renderOf(id(0));
      check('xuất ảnh có chữ ký xong', signedExport.job.status === 'done', signedExport.job.error);
      const verified = await c.verifyProvenance(signedExport.bytes.toString('base64'));
      check(
        'ảnh xuất → xác minh hợp lệ, kèm thông tin công khai',
        verified.valid && verified.reason === 'ok' &&
          verified.manifest?.studio === 'Studio Itest' &&
          !!verified.manifest?.exportedAt && /^[0-9a-f]{8}$/.test(verified.manifest?.session ?? '') &&
          /^[0-9a-f]{8}$/.test(verified.manifest?.image ?? ''),
        JSON.stringify(verified),
      );
      const verifiedJson = JSON.stringify(verified);
      check(
        'kết quả xác minh không lộ chữ ký thô hay email hồ sơ',
        !verifiedJson.includes('"sig"') && !verifiedJson.includes('itest@studio.vn'),
        verifiedJson,
      );

      // Ảnh không ký (bản gốc tải lên) → không có chữ ký.
      const noSig = await c.verifyProvenance(jpeg.toString('base64'));
      check('ảnh không dấu trả no_signature', !noSig.valid && noSig.reason === 'no_signature' && !!noSig.message, JSON.stringify(noSig));

      // Sửa metadata manifest sau khi xuất → chữ ký sai.
      const manifestAt = `"exportedAt":"${verified.manifest!.exportedAt}"`;
      const tamperedAt = manifestAt.replace(/"(\d{4})(?=-)/, (_, y: string) => `"${Number(y) - 1}`);
      const signedLatin = signedExport.bytes.toString('latin1');
      const tampered = Buffer.from(signedLatin.replace(manifestAt, tamperedAt), 'latin1');
      check('đã sửa một trường trong manifest', !tampered.equals(signedExport.bytes));
      const badSig = await c.verifyProvenance(tampered.toString('base64'));
      check('sửa metadata manifest → bad_signature', !badSig.valid && badSig.reason === 'bad_signature', JSON.stringify(badSig));

      // Sửa pixel: gắn manifest cũ lên ảnh khác pixel → digest không khớp.
      const prefix = Buffer.from('hfoto-provenance\u0000', 'latin1');
      const at = signedExport.bytes.indexOf(prefix);
      const segStart = at - 4;
      const segLen = signedExport.bytes.readUInt16BE(segStart + 2);
      const provSeg = signedExport.bytes.subarray(segStart, segStart + 2 + segLen);
      const modified = Buffer.concat([plain.bytes.subarray(0, 2), provSeg, plain.bytes.subarray(2)]);
      const changedPixels = await c.verifyProvenance(modified.toString('base64'));
      check('ảnh bị sửa sau khi xuất → modified', !changedPixels.valid && changedPixels.reason === 'modified', JSON.stringify(changedPixels));

      // Ảnh hỏng và sai định dạng.
      const corrupt = await c.verifyProvenance(Buffer.from([0xff, 0xd8, 0xff, 0x00, 0x01]).toString('base64'));
      check('ảnh hỏng → corrupt', !corrupt.valid && corrupt.reason === 'corrupt', JSON.stringify(corrupt));
      await expectError('ảnh không phải JPEG bị từ chối', () => c.verifyProvenance(Buffer.from('GIF89a').toString('base64')), 'invalid_input');
      await expectError('chưa đăng nhập không xác minh được', () => newClient().verifyProvenance('eA=='), 'unauthorized');

      // Người khác xác minh được ảnh đó nhưng chỉ thấy thông tin công khai trong manifest.
      const outsider = newClient();
      await outsider.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
      const outsiderRes = await outsider.verifyProvenance(signedExport.bytes.toString('base64'));
      check(
        'người khác thấy cùng kết quả công khai, không lộ dữ liệu tài khoản',
        outsiderRes.valid === verified.valid && JSON.stringify(outsiderRes) === verifiedJson,
        JSON.stringify(outsiderRes),
      );

      await c.putDeliveryProfile({ ...provBase, provenance: false });
      const offExport = await renderOf(id(0));
      const offVerify = await c.verifyProvenance(offExport.bytes.toString('base64'));
      check('tắt công tắc thì bản xuất sau không có chữ ký', !offVerify.valid && offVerify.reason === 'no_signature', JSON.stringify(offVerify));
    }
  }

  console.log('\nCông thức xuất');
  {
    const r1 = await c.createExportRecipe({
      name: 'Bản in', longEdge: 400, quality: 85, watermark: '© itest', filenamePattern: '{goc}',
    });
    const r2 = await c.createExportRecipe({
      name: 'bản in', longEdge: 200, quality: 70, filenamePattern: '{goc}-{ten}',
    });
    check('tạo và liệt kê công thức', (await c.listExportRecipes()).length === 2 && r1.quality === 85 && r1.longEdge === 400);
    await expectError('mẫu tên file có đường dẫn bị từ chối', () => c.createExportRecipe({ name: 'Xấu', filenamePattern: '../x' }), 'invalid_input');

    const run = await api.exportSessionRecipes(session.ID, [r1.id, r2.id]);
    check('xếp lượt theo công thức cho cả buổi chụp', run.runId !== '' && run.count === 6 && run.skipped === 0, JSON.stringify(run));
    const done = await pollJobs(api.getJob, run.jobIds, { initialDelayMs: 100, stallTimeoutMs: 30_000 });
    check('mọi bản của công thức đều xong', done.outcome === 'finished' && done.jobs.every(j => j.status === 'done'),
      JSON.stringify(done.jobs.map(j => [j.status, j.error])));
    const src = c.exportRunZipSource(run.runId);
    const res = await fetch(src.url, { headers: src.headers });
    const zipBuf = Buffer.from(await res.arrayBuffer());
    check('ZIP tải được bằng client', res.status === 200 && res.headers.get('content-type') === 'application/zip', `HTTP ${res.status}`);
    const upd = await c.updateExportRecipe(r2.id, { name: 'Bản Facebook', longEdge: 200, quality: 70, filenamePattern: '{goc}-{ten}' });
    check('sửa công thức sau khi đã xếp việc không đổi bản đang xuất', upd.name === 'Bản Facebook' && upd.quality === 70, upd);
    const entries = storedZip(zipBuf);
    const names = entries.map(e => e.name);
    check(
      'ZIP có thư mục riêng cho từng công thức, kể cả tên trùng',
      entries.length === 6 &&
        names.some(n => n.startsWith('Bản in/DSC_4000.jpg')) &&
        names.some(n => n.startsWith('bản in (2)/DSC_4000-tinh-nang-nang-cao.jpg')) &&
        new Set(names.map(n => n.toLowerCase())).size === names.length,
      JSON.stringify(names),
    );
    check('mọi bản trong ZIP là JPEG giải nén được',
      entries.every(e => e.data.length > 2 && e.data[0] === 0xff && e.data[1] === 0xd8) &&
        Math.max(...entries.map(e => jpegSize(e.data)?.width ?? 0)) === 400,
      JSON.stringify(entries.map(e => jpegSize(e.data))));
    await expectError('ZIP của lượt không có bị 404', () => c.request('GET', '/v1/export-runs/khong-co/zip'), 'not_found');
    const stranger = newClient();
    await stranger.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
    check('người khác không thấy công thức của tôi', (await stranger.listExportRecipes()).length === 0);
    await expectError('người khác không xoá được công thức', () => stranger.deleteExportRecipe(r1.id), 'not_found');
    await expectError('dùng công thức của người khác bị 404', () => stranger.request('POST', `/v1/sessions/${session.ID}/export-recipes`, { recipeIds: [r1.id] }), 'not_found');
    await expectError('ZIP của người khác bị 404', () => stranger.request('GET', `/v1/export-runs/${run.runId}/zip`), 'not_found');
    await c.deleteExportRecipe(r1.id);
    await c.deleteExportRecipe(r2.id);
    check('xoá công thức', (await c.listExportRecipes()).length === 0);
  }

  await c.deletePreset(invert.id);
  const rated = await sync.putEdit(id(1), { rating: 5 });
  check('chấm sao ảnh có preset đã xoá: máy chủ nhận, id còn nguyên',
    rated === null && sync.getSnapshot().edits.get(id(1))?.presetId === invert.id, rated?.message);
  const cleared = await sync.putEdit(id(1), { rating: 5, presetId: '' });
  check('gỡ preset đã xoá khỏi ảnh trước khi in album', cleared === null, cleared?.message);

  console.log('\nDàn trang album');
  {
    const spec = { size: '30x30' as const, cover: true, perPage: 2 };
    const prev = await api.previewAlbumLayout(session.ID, spec);
    check(
      'xem trước: 3 ảnh (bỏ ảnh loại), 1 ảnh RAW thiếu JPEG là khung giữ chỗ, 2 trang',
      prev.photoCount === 3 && prev.excluded === 1 && prev.pageCount === 2 && prev.physicalPages === 2 &&
        prev.cover && prev.perPage === 2 && prev.missing.length === 1 &&
        prev.missing[0]!.imageId === id(2) && prev.missing[0]!.code === 'no_source',
      JSON.stringify(prev),
    );
    const again = await api.previewAlbumLayout(session.ID, spec);
    check('tóm tắt bố cục tất định', JSON.stringify(again) === JSON.stringify(prev));
    const blank = await api.previewAlbumLayout(session.ID, { ...spec, blankPages: 1 });
    check('blankPages thêm trang trống', blank.pageCount === prev.pageCount + 1, `${blank.pageCount} vs ${prev.pageCount}`);
    const star = await api.previewAlbumLayout(session.ID, { minRating: 5 });
    check('lọc sao 5: chỉ còn ảnh 5 sao', star.photoCount === 1 && star.excluded === 3, JSON.stringify(star));
    const only = await api.previewAlbumLayout(session.ID, { imageIds: [id(1)] });
    check('lọc imageIds', only.photoCount === 1 && only.excluded === 3, JSON.stringify(only));
    await expectError('khổ lạ bị từ chối', () => api.previewAlbumLayout(session.ID, { size: '99x99' as never }), 'invalid_input');
    await expectError('coverImageId lạ bị từ chối',
      () => api.previewAlbumLayout(session.ID, { cover: true, coverImageId: 'khong-co' }), 'invalid_input');

    const made = await api.createAlbumLayout(session.ID, spec);
    check('tạo việc dàn trang', made.jobId !== '' && made.status === 'queued' && made.pageCount === 2, JSON.stringify(made));
    let job = await api.getAlbumLayoutJob(made.jobId);
    const deadline = Date.now() + 30_000;
    while ((job.status === 'queued' || job.status === 'running') && Date.now() < deadline) {
      await new Promise(r => setTimeout(r, 100));
      job = await api.getAlbumLayoutJob(made.jobId);
    }
    check('việc dàn trang chạy tới khi xong', job.status === 'done' && job.kind === 'album_layout', job.error ?? job.status);
    check(
      'result ghi storage, số trang và ảnh thiếu (không âm thầm bỏ)',
      !!job.result?.storageKey && job.result?.pageCount === 2 &&
        job.result?.missing?.length === 1 && job.result.missing[0]!.imageId === id(2),
      JSON.stringify(job.result),
    );

    const src = c.albumLayoutPdfSource(made.jobId);
    const res = await fetch(src.url, { headers: src.headers });
    const pdf = Buffer.from(await res.arrayBuffer());
    check('tải PDF bằng client', res.status === 200 && res.headers.get('content-type') === 'application/pdf', `HTTP ${res.status}`);
    const head = pdf.subarray(0, 8).toString('latin1');
    const tail = pdf.subarray(-6).toString('latin1');
    check('PDF có magic và dấu kết thúc', head === '%PDF-1.4' && tail.includes('%%EOF'), JSON.stringify({ head, tail }));
    const pageCount = (pdf.toString('latin1').match(/\/Type \/Page /g) ?? []).length;
    check('PDF đúng số trang', pageCount === 2, `đếm ${pageCount}`);
    const embeds = pdfDctStreams(pdf);
    const sizes = embeds.map(b => jpegSize(b));
    check(
      'hai ảnh JPEG nhúng giải mã được, ảnh thiếu thành khung giữ chỗ',
      embeds.length === 2 && sizes.every(s => !!s && s.width > 0 && s.height > 0) &&
        pdf.includes(Buffer.from('THIEU ANH')),
      JSON.stringify(sizes),
    );

    const stranger = newClient();
    await stranger.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
    await expectError('người ngoài xem trước bị 404',
      () => stranger.request('POST', `/v1/sessions/${session.ID}/album-layout/preview`, {}), 'not_found');
    await expectError('người ngoài tạo album bị 404',
      () => stranger.request('POST', `/v1/sessions/${session.ID}/album-layout`, {}), 'not_found');
    await expectError('người ngoài tải PDF bị 404',
      () => stranger.request('GET', `/v1/album-layouts/${made.jobId}/pdf`), 'not_found');
    await expectError('người ngoài xem trạng thái việc bị 404',
      () => stranger.request('GET', `/v1/album-layouts/${made.jobId}`), 'not_found');
  }

  console.log('\nGợi ý chọn ảnh');
  const w = new CullingWatcher(api, session.ID, ms => new Promise(r => setTimeout(r, Math.min(ms, 300))));
  await w.watch();
  check('chưa phân tích thì chưa có báo cáo', w.getSnapshot().report === null && w.getSnapshot().error === null);
  await w.analyze();
  const { report, error } = w.getSnapshot();
  check('phân tích xong hai ảnh có JPEG', report?.status.done === 2 && report.status.pending === 0, error ?? JSON.stringify(report?.status));
  check('ảnh chưa có JPEG được báo là bỏ qua', (report?.status.skipped ?? 0) >= 1);
  const group = report?.groups[0];
  check('hai ảnh giống hệt chụp sát nhau thành một loạt', group?.imageIds.length === 2 && group.reasons.length > 0,
    JSON.stringify(report?.groups));

  console.log('\nChia sẻ cho khách');
  if (off.shares) {
    skip('chia sẻ: máy chủ thiếu PUBLIC_BASE_URL');
    return;
  }
  const share = await api.createShare(session.ID, { title: 'Album thử', expiresInDays: 7 });
  const base = `${BASE}/g/${share.token}`;
  check('link trỏ tới trang album', share.url.endsWith(`/g/${share.token}`), share.url);
  check('khách mở được trang mà không cần đăng nhập', (await fetch(base)).ok);
  // Lượt thích gắn với cookie người xem mà API album cấp. fetch của Node không giữ
  // cookie như trình duyệt nên phải tự mang theo.
  const favUrl = `${base}/photos/${id(0)}/favourite`;
  check('không có cookie thì không ghi nhận lượt thích', (await fetch(favUrl, { method: 'PUT' })).status === 400);
  const cookie = (await fetch(`${base}/info`)).headers.getSetCookie().map((c) => c.split(';')[0]).join('; ');
  const fav = await fetch(favUrl, { method: 'PUT', headers: { Cookie: cookie } });
  const say = await fetch(`${base}/photos/${id(0)}/comments`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ author: 'Lan', text: 'Tấm này đẹp' }),
  });
  check('khách thích và góp ý được', fav.ok && say.ok, `HTTP ${fav.status}, ${say.status}`);
  const feedback = await api.getFeedback(share.id);
  check('chủ album đọc được góp ý',
    feedback.favourites[0]?.imageId === id(0) && feedback.comments[0]?.text === 'Tấm này đẹp', JSON.stringify(feedback));
  const usedBefore = (await c.storageUsage()).usedBytes;
  const listed = (await api.listShares(session.ID))[0];
  check('danh sách link có số liệu', listed?.id === share.id && listed.favouriteCount === 1 && listed.commentCount === 1,
    JSON.stringify(listed));

  // Thấu hiểu khách xem: trang khách gửi lô sự kiện + nhịp đang xem, chủ album đọc được.
  const insightPost = (path: string, body: unknown) =>
    fetch(`${base}/${path}`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
    });
  const viewBatch = await insightPost('insights', {
    events: [
      { imageId: id(0), reopen: false, dwellMs: 2500 },
      { imageId: id(1), reopen: false, dwellMs: 999999 },
    ],
  });
  const beat = await insightPost('presence', { viewer: 'khach-itest-1', imageId: id(0) });
  check('trang khách gửi được sự kiện xem và nhịp đang xem', viewBatch.status === 204 && beat.status === 204,
    `HTTP ${viewBatch.status}, ${beat.status}`);
  const stats = await api.getShareInsights(share.id);
  const watched = stats.photos.find(p => p.imageId === id(0));
  const capped = stats.photos.find(p => p.imageId === id(1));
  check('chủ album đọc được thống kê khách xem ảnh',
    watched?.opens === 1 && watched.dwellMs === 2500 && capped?.dwellMs === 120000 &&
      stats.totals.opens === 2 && stats.totals.dwellMs === 122500 &&
      stats.watching.count === 1 && stats.watching.images[0]?.imageId === id(0),
    JSON.stringify(stats));

  // Album có màu và đóng dấu: ảnh khách nhận phải KHÁC bản gốc, và khác nhau theo chỉnh sửa.
  const photo = async (token: string, imageId: string) => {
    const res = await fetch(`${BASE}/g/${token}/photos/${imageId}/image/preview`);
    return { status: res.status, bytes: Buffer.from(await res.arrayBuffer()) };
  };
  const original = await photo(share.token, id(0));
  const styled = await api.createShare(session.ID, { graded: true, watermark: '© Studio Thử' });
  const colour = await photo(styled.token, id(0));
  check('album có màu trả ảnh đã dựng, không phải bản gốc',
    original.status === 200 && colour.status === 200 && !!jpegSize(colour.bytes) && !colour.bytes.equals(original.bytes),
    `HTTP ${original.status}, ${colour.status}`);
  await sync.putEdit(id(0), photoLookPatch({ ...NEUTRAL, presetId: '', exposure: -1.5 }));
  const darker = await photo(styled.token, id(0));
  check('sửa màu sau khi gửi link: khách thấy bản mới', darker.status === 200 && !darker.bytes.equals(colour.bytes));
  const styledRow = (await api.listShares(session.ID)).find(x => x.id === styled.id);
  check('danh sách link nói rõ có màu và chữ đóng dấu', styledRow?.graded === true && styledRow.watermark === '© Studio Thử');
  await expectError('chữ đóng dấu quá dài bị từ chối',
    () => api.createShare(session.ID, { watermark: 'x'.repeat(61) }), 'invalid_input');

  // Logo studio: lưu theo tài khoản, chụp vào link lúc tạo.
  console.log('\nLogo studio');
  const RED_LOGO = 'iVBORw0KGgoAAAANSUhEUgAAAFAAAAAoCAIAAADmAupWAAAAU0lEQVR4nOzPAQ2AMBDAQELQ8f5FIWYutqS7U9B+/8xzk/d0wG6G6wzXGa4zXGe4znCd4TrDdYbrDNcZrjNcZ7jOcJ3hOsN1husM1xmuWwEAAP//qe8BawBUhs0AAAAASUVORK5CYII=';
  const DEMO_LOGO = 'iVBORw0KGgoAAAANSUhEUgAAAKAAAABQCAYAAACeXX40AAACmUlEQVR4nOzdMXLbOhSF4YiTJaTPDlOnSYqkUa0dutce7JE89HAkggQh4J4D8v/KJ1OPGf2+IDQS/f1boR+/f72XHov9uZ4vp5Ljsg4iNpTIiXLxBwgPNSyFOKQeID7UstTSbIDEh9pSTT0FSHxoZa6tYe0HgJoeGxtSDwCtTFtLbkKACPcAmX6INjbHBIQUAUKKACFFgJA6sQGBEhMQUgQIKQKEVLcBvv35pz4FVGC/CSkJ7ef/v03OBfVZBlhzuhGjN6sAWy6rhOjJ5hqw9TUd14yeLAKMioMI/UiXYGUQrZbk3H8TlwSfZBPw1fhefQGZhh6K74wQKRXb3H8nrL5IJuCWZWrrpNtyDLHqhQeY86KXhFf6HESoFRpgbnw1EaE3i7dhRq12huw4fYUFuDZlWkey9vxMQQ2rCYjjsQgwaolkKfYTEmAvy1sv57kn8gkYPZWYgl7kAeLYCBBSBAgpAoRU8wCXdpaqDcHS/5edcKzmATq+2I6/FEfFEgwpAoQUAUKKACElDzB6I8Iu10tIgL3sLHs5zz2x+FbcbSpFvPhO08/lXNS/dPIlGMcWFqD6I/HqrwRgntUEbBWhy3KHZ6EBKr4iqfgqKPKFT8DcCF8NMfc5iE9LsgRvuXXG1hC3HEN8ehZvw6yZC+oWD9d2/ZNtQtS3V2P6eZBOwDGCyElGeF5sblIeESHx+bF5H1B9bxho2EzAKf5OyHFYBjjFX0raN/sAU6I+QYO2ug0Q+2CzCcExESCkhuv5clKfBI7p1h4TEFIECCkChBQBQuoeIBsRRBubYwJC6itApiCiTFsbUg8ALTw29rQEEyFamWtr9hqQCFFbqqnkJoQIUctSS1mR8ZEtlMgZYsVTjigxVbpifgQAAP//vNT9RQaOiC4AAAAASUVORK5CYII=';
  check('chưa có logo thì tài khoản chưa thấy logo', (await api.getWatermarkLogo()) === null);
  await expectError('chưa có logo mà đòi đóng logo bị từ chối',
    () => api.createShare(session.ID, { watermarkLogo: { position: 'center', scale: 0.22, opacity: 0.85 } }), 'invalid_input');
  const redLogo = await api.putWatermarkLogo(RED_LOGO);
  check('tải logo lên: máy chủ chuẩn hoá và trả kích thước',
    redLogo.width === 80 && redLogo.height === 40 && redLogo.byteSize > 0 && redLogo.sha256.length === 64,
    JSON.stringify({ w: redLogo.width, h: redLogo.height, size: redLogo.byteSize }));
  const fetchedLogo = await api.getWatermarkLogo();
  check('đọc lại đúng logo đã tải', fetchedLogo?.sha256 === redLogo.sha256 && fetchedLogo.pngBase64 === redLogo.pngBase64);
  await expectError('tỉ lệ logo ngoài khoảng bị từ chối',
    () => api.createShare(session.ID, { watermarkLogo: { position: 'center', scale: 0.9, opacity: 0.5 } }), 'invalid_input');
  await expectError('vị trí logo lạ bị từ chối',
    () => api.createShare(session.ID, { watermarkLogo: { position: 'bottom' as never, scale: 0.2, opacity: 0.5 } }), 'invalid_input');
  const withLogo = await api.createShare(session.ID, {
    graded: true, watermark: '© Studio Thử',
    watermarkLogo: { position: 'bottom-left', scale: 0.4, opacity: 1 },
  });
  const boldRow = (await api.listShares(session.ID)).find(x => x.id === withLogo.id);
  check('link có logo ghi rõ vị trí, cỡ và SHA trong danh sách',
    boldRow?.hasLogo === true && boldRow.watermarkLogo?.position === 'bottom-left' &&
      boldRow.watermarkLogo.scale === 0.4 && boldRow.watermarkLogo.opacity === 1 && boldRow.watermarkLogo.sha256 === redLogo.sha256,
    JSON.stringify(boldRow));
  const logoPhoto = await photo(withLogo.token, id(0));
  check('album có logo trả ảnh đã đóng logo, khác bản không logo',
    logoPhoto.status === 200 && !!jpegSize(logoPhoto.bytes) && !logoPhoto.bytes.equals(darker.bytes),
    `HTTP ${logoPhoto.status}, ${logoPhoto.bytes.length} byte`);

  // Đổi logo tài khoản: link cũ giữ logo đã chụp, link mới dùng logo mới.
  const demoLogo = await api.putWatermarkLogo(DEMO_LOGO);
  const newerLogo = await api.createShare(session.ID, {
    graded: true, watermarkLogo: { position: 'top-right', scale: 0.3, opacity: 0.7 },
  });
  const [oldAgain, newPhoto] = [await photo(withLogo.token, id(0)), await photo(newerLogo.token, id(0))];
  check('đổi logo không làm đổi ảnh của link cũ', oldAgain.status === 200 && oldAgain.bytes.equals(logoPhoto.bytes));
  check('link mới dùng logo mới', newPhoto.status === 200 && !newPhoto.bytes.equals(logoPhoto.bytes) &&
    demoLogo.sha256 !== redLogo.sha256);
  const newerRow = (await api.listShares(session.ID)).find(x => x.id === newerLogo.id);
  check('link mới ghi SHA logo mới', newerRow?.watermarkLogo?.sha256 === demoLogo.sha256 && newerRow.watermarkLogo.position === 'top-right');
  await api.deleteWatermarkLogo();
  check('xoá logo xong tài khoản không còn logo', (await api.getWatermarkLogo()) === null);
  await expectError('xoá logo rồi tạo link đóng logo bị từ chối',
    () => api.createShare(session.ID, { watermarkLogo: { position: 'center', scale: 0.22, opacity: 0.85 } }), 'invalid_input');
  const afterDelete = await photo(withLogo.token, id(0));
  check('xoá logo tài khoản không làm mất logo của link cũ', afterDelete.status === 200 && afterDelete.bytes.equals(logoPhoto.bytes));

  // Tải về: phải bật riêng từng link, và ZIP chứa đúng ảnh khách đang xem.
  const zipOf = (token: string, q = '') => fetch(`${BASE}/g/${token}/download${q}`, { headers: { Cookie: cookie } });
  check('link không bật tải ảnh thì bị từ chối', (await zipOf(share.token)).status === 403);
  // Tái tải logo để link tải về có cả chữ lẫn logo.
  await api.putWatermarkLogo(RED_LOGO);
  const takeaway = await api.createShare(session.ID, {
    graded: true, watermark: '© Studio Thử',
    watermarkLogo: { position: 'bottom-left', scale: 0.4, opacity: 1 }, allowDownload: true,
  });
  const zip = await zipOf(takeaway.token);
  const zipBytes = Buffer.from(await zip.arrayBuffer());
  const shown = await photo(takeaway.token, id(0));
  check('ZIP chứa đúng ảnh đã chỉnh màu, đóng dấu và logo',
    zip.headers.get('content-type') === 'application/zip' && zipBytes.includes('PK\x05\x06', 0, 'latin1') &&
      zipBytes.includes(shown.bytes) && !zipBytes.includes(original.bytes) && !shown.bytes.equals(darker.bytes),
    `HTTP ${zip.status}, ${zipBytes.length} byte`);
  const one = await fetch(`${BASE}/g/${takeaway.token}/photos/${id(0)}/download`);
  check('tải một ảnh ra đúng ảnh đang xem', Buffer.from(await one.arrayBuffer()).equals(shown.bytes) &&
    (one.headers.get('content-disposition') ?? '').startsWith('attachment'));
  check('chưa thích ảnh nào thì không có ZIP yêu thích', (await zipOf(takeaway.token, '?favourites=1')).status === 400);
  const leak = await api.verifyLeak(original.bytes.toString('base64'));
  check('ảnh preview mang dấu chìm của đúng link',
    leak.found === true && leak.share?.id === share.id && leak.share.sessionId === session.ID &&
      leak.share.title === 'Album thử' && leak.share.status === 'active', JSON.stringify(leak));
  const leakTake = await api.verifyLeak(shown.bytes.toString('base64'));
  check('ảnh tải về mang dấu chìm của link tải về', leakTake.found === true && leakTake.share?.id === takeaway.id,
    JSON.stringify(leakTake));
  const leakNone = await api.verifyLeak(jpeg.toString('base64'));
  check('ảnh không có dấu báo không tìm thấy', leakNone.found === false && !!leakNone.message, JSON.stringify(leakNone));
  await api.revokeShare(takeaway.id);
  check('thu hồi xong không tải được nữa', (await zipOf(takeaway.token)).status === 404);

  await submissionTests(c, api, session.ID, [id(0), id(1)]);

  await api.revokeShare(share.id);
  check('thu hồi xong khách không vào được', !(await fetch(base)).ok);
  const deadBatch = await insightPost('insights', { events: [{ imageId: id(0), reopen: false, dwellMs: 10 }] });
  const deadBeat = await insightPost('presence', { viewer: 'khach-itest-1', imageId: id(0) });
  check('thu hồi xong không gửi được sự kiện xem hay nhịp đang xem',
    deadBatch.status === 404 && deadBeat.status === 404, `HTTP ${deadBatch.status}, ${deadBeat.status}`);
  check('link đã thu hồi hiện đúng trạng thái', !!(await api.listShares(session.ID)).find(x => x.id === share.id)?.revokedAt);

  console.log('\nAlbum trực tiếp');
  {
    const liveLink = await api.createShare(session.ID, { live: true });
    const plain = await api.createShare(session.ID, {});
    const rows = await api.listShares(session.ID);
    check('danh sách link hiện trạng thái live', rows.find(x => x.id === liveLink.id)?.live === true &&
      rows.find(x => x.id === plain.id)?.live === false, JSON.stringify(rows.map(x => ({ id: x.id, live: x.live }))));
    const liveBase = `${BASE}/g/${liveLink.token}`;
    const infoLive = await (await fetch(`${liveBase}/info`)).json();
    const infoPlain = await (await fetch(`${BASE}/g/${plain.token}/info`)).json();
    check('info nói rõ link có live hay không', infoLive.live === true && infoPlain.live === false,
      JSON.stringify({ infoLive, infoPlain }));
    check('link thường không mở endpoint live', (await fetch(`${BASE}/g/${plain.token}/live`)).status === 404);

    const snapRes = await fetch(`${liveBase}/live`);
    const snap = await snapRes.json();
    check('mốc ban đầu của album trực tiếp', snapRes.ok && snap.total === 2 && snap.photos.length === 0 &&
      typeof snap.cursor === 'string' && snap.cursor.length > 0, JSON.stringify(snap));
    const quiet = await (await fetch(`${liveBase}/live?after=${encodeURIComponent(snap.cursor)}`)).json();
    check('chưa có gì mới thì không trả ảnh nào', quiet.total === 2 && quiet.photos.length === 0 && quiet.cursor === snap.cursor,
      JSON.stringify(quiet));

    const uploadPreview = async (imageId: string) => {
      const t = await c.requestUpload(imageId, { tier: 'preview', byteSize: jpeg.length });
      const put = await fetch(t.url, { method: t.method, headers: t.headers, body: new Uint8Array(jpeg) });
      if (!put.ok) throw new Error(`tải preview lên hỏng: HTTP ${put.status}`);
      await c.confirmAsset(imageId, { tier: 'preview', storageKey: t.storageKey, byteSize: jpeg.length, ...jpegSize(jpeg)! });
    };
    const lateShot = (n: number, name: string) => ({
      ...shots(90 + n, 1)[0]!,
      clientId: `LIVE_${n}`,
      filename: name,
      capturedAt: new Date(Date.UTC(2026, 8, 1, 9, n)).toISOString(),
    });
    const madeLive = await c.batchImages(session.ID, [lateShot(0, 'LIVE_NEW.NEF'), lateShot(1, 'LIVE_REJECT.NEF')]);
    const freshId = madeLive.ids['LIVE_0']!;
    const rejectedId = madeLive.ids['LIVE_1']!;
    await uploadPreview(freshId);
    await uploadPreview(rejectedId);
    const rejErr = await sync.putEdit(rejectedId, { rejected: true });
    check('ảnh mới bị loại để thử bộ lọc', rejErr === null, rejErr?.message);
    const gotRes = await fetch(`${liveBase}/live?after=${encodeURIComponent(snap.cursor)}`);
    const got = await gotRes.json();
    check('ảnh vừa tải lên lọt vào album trực tiếp, ảnh bị loại thì không',
      gotRes.ok && got.total === 3 && got.photos.length === 1 && got.photos[0]?.id === freshId && !got.photos[0]?.filename,
      JSON.stringify(got));

    const strict = await api.createShare(session.ID, { live: true, minRating: 5, showFilenames: true });
    const strictBase = `${BASE}/g/${strict.token}`;
    const sSnap = await (await fetch(`${strictBase}/live`)).json();
    check('mốc ban đầu của link lọc 5 sao', sSnap.total === 1 && typeof sSnap.cursor === 'string' && sSnap.cursor.length > 0,
      JSON.stringify(sSnap));
    const beforeRate = await (await fetch(`${strictBase}/live?after=${encodeURIComponent(sSnap.cursor)}`)).json();
    check('ảnh mới chưa đủ sao không lọt link lọc', beforeRate.total === 1 && beforeRate.photos.length === 0, JSON.stringify(beforeRate));
    const rateErr = await sync.putEdit(freshId, { rating: 5 });
    check('chấm sao cho ảnh mới', rateErr === null, rateErr?.message);
    const afterRate = await (await fetch(`${strictBase}/live?after=${encodeURIComponent(sSnap.cursor)}`)).json();
    check('ảnh vừa lọt bộ lọc hiện sau mốc, có tên file khi link cho',
      afterRate.total === 2 && afterRate.photos.length === 1 && afterRate.photos[0].id === freshId &&
        afterRate.photos[0].filename === 'LIVE_NEW.NEF', JSON.stringify(afterRate));

    const pageRes = await fetch(liveBase);
    const pageHtml = await pageRes.text();
    const csp = pageRes.headers.get('content-security-policy') ?? '';
    check('trang live có nút trình chiếu, chỉ báo ảnh mới và dialog trình chiếu',
      pageHtml.includes('id="present"') && pageHtml.includes('id="present-photo"') &&
        pageHtml.includes('id="live-new"') && pageHtml.includes('id="live-tools"'));
    check('CSP vẫn bằng hash và Trusted Types, không unsafe',
      csp.includes("script-src 'sha256-") && csp.includes("style-src 'sha256-") && !csp.includes('unsafe') &&
        csp.includes("require-trusted-types-for 'script'") && csp.includes("trusted-types 'none'"), csp);

    const pw = await api.createShare(session.ID, { live: true, password: 'mat-khau-live-1' });
    const pwBase = `${BASE}/g/${pw.token}`;
    check('album trực tiếp có mật khẩu đòi mở khoá', (await fetch(`${pwBase}/live`)).status === 401);
    const unlock = await fetch(`${pwBase}/unlock`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: 'mat-khau-live-1' }),
    });
    const unlockCookie = unlock.headers.getSetCookie().map(x => x.split(';')[0]).join('; ');
    const pwLive = await fetch(`${pwBase}/live`, { headers: { Cookie: unlockCookie } });
    check('mở khoá xong mới hỏi được album trực tiếp', unlock.ok && pwLive.ok, `HTTP ${unlock.status}, ${pwLive.status}`);

    await api.revokeShare(liveLink.id);
    check('thu hồi link thì endpoint trực tiếp cũng đóng', (await fetch(`${liveBase}/live`)).status === 404);
  }

  await c.deleteSession(session.ID);
  check('xoá buổi chụp thì link của khách cũng chết', (await photo(styled.token, id(0))).status === 404);
  await expectError('buổi đã xoá không còn đồng bộ được', () => c.changes(session.ID, 0), 'not_found');
  check('xoá buổi chụp trả lại dung lượng', (await c.storageUsage()).usedBytes < usedBefore, `${usedBefore}`);
}

// --- TOTP (RFC 6238) tính phía client để kiểm thử với server thật ---

const BASE32 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';

function base32Decode(s: string): Buffer {
  let bits = 0;
  let value = 0;
  const out: number[] = [];
  for (const ch of s.toUpperCase().replace(/=+$/, '')) {
    const idx = BASE32.indexOf(ch);
    if (idx < 0) throw new Error(`ký tự base32 lạ: ${ch}`);
    value = (value << 5) | idx;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      out.push((value >>> bits) & 0xff);
    }
  }
  return Buffer.from(out);
}

function totpCode(secret: string, atMs: number): string {
  const counter = Math.floor(atMs / 1000 / 30);
  const msg = Buffer.alloc(8);
  msg.writeBigUInt64BE(BigInt(counter));
  const mac = createHmac('sha1', base32Decode(secret)).update(msg).digest();
  const off = mac[mac.length - 1]! & 0x0f;
  const bin =
    ((mac[off]! & 0x7f) << 24) | (mac[off + 1]! << 16) | (mac[off + 2]! << 8) | mac[off + 3]!;
  return String(bin % 1_000_000).padStart(6, '0');
}

async function totpTests() {
  console.log('\nXác thực hai lớp (TOTP)');
  const password = 'mat-khau-du-dai-12';
  const email = uniqueEmail();
  const c = newClient();
  await c.signUp(email, password, 'Người Dùng');

  const before = await c.totpStatus();
  check('TOTP ban đầu tắt', !before.enabled && before.backupCodesRemaining === 0);
  await expectError('bật TOTP cần đúng mật khẩu hiện tại', () => c.totpSetup('sai-mat-khau-dai'), 'unauthorized');
  const setup = await c.totpSetup(password);
  check(
    'setup trả bí mật base32 và liên kết otpauth',
    setup.secret.length === 32 &&
      !setup.secret.includes('=') &&
      setup.otpauthUri.startsWith('otpauth://totp/hfoto:') &&
      setup.otpauthUri.includes(`secret=${setup.secret}`),
    setup.otpauthUri,
  );
  const pending = await c.totpStatus();
  check('sau setup ở trạng thái chờ xác nhận', pending.pending === true && !pending.enabled);

  // Xác nhận bằng mã bước hiện tại (S). Bước S+1 được server chấp nhận nhờ cửa
  // sổ lệch ±1, nên đăng nhập ngay sau đó bằng mã S+1 mà không phải đợi 30 giây.
  const confirmCode = totpCode(setup.secret, Date.now());
  const confirmed = await c.totpConfirm(confirmCode);
  check('xác nhận trả 10 mã dự phòng một lần', confirmed.backupCodes.length === 10);
  check(
    'mã dự phòng định dạng 4-4-4-4',
    confirmed.backupCodes.every(x => /^[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}$/.test(x)),
  );
  const enabled = await c.totpStatus();
  check('TOTP đã bật, còn 10 mã dự phòng', enabled.enabled && !enabled.pending && enabled.backupCodesRemaining === 10);

  // Sai mật khẩu vẫn là 401 không nhắc gì tới TOTP.
  await expectError('sai mật khẩu với tài khoản bật TOTP vẫn 401', () => newClient().signIn(email, 'sai-mat-khau-dai'), 'unauthorized');

  // Đúng mật khẩu: mfaRequired, ticket, KHÔNG token.
  const fresh = newClient();
  const first = await fresh.signIn(email, password);
  check('đăng nhập đúng mật khẩu trả mfaRequired', isMfaChallenge(first) && first.mfaRequired && first.ticket.length > 20 && first.methods.includes('totp') && first.methods.includes('backup_code'));
  check('chưa có token khi còn thiếu mã', fresh.tokens.get() === null && !('token' in first));

  // Mã sai bị từ chối, không được kích hoạt onUnauthorized (không có phiên).
  const ticket = isMfaChallenge(first) ? first.ticket : '';
  const now = Date.now();
  let bad = '000000';
  while ([-1, 0, 1].some(d => totpCode(setup.secret, now + d * 30_000) === bad)) bad = String(Number(bad) + 1).padStart(6, '0');
  await expectError('mã TOTP sai bị từ chối', () => fresh.signInWithTOTP(ticket, { code: bad }), 'unauthorized');
  check('mã sai không lưu token', fresh.tokens.get() === null);
  await expectError('phiếu lạ bị từ chối chung một lỗi', () => fresh.signInWithTOTP('phieu-khong-ton-tai', { code: bad }), 'unauthorized');

  // Mã đúng (bước S+1) trên cùng phiếu (còn lượt thử) → token dùng được.
  const goodCode = totpCode(setup.secret, Date.now() + 30_000);
  const signed = await fresh.signInWithTOTP(ticket, { code: goodCode });
  check('mã TOTP đúng trả token', !!signed.token && fresh.tokens.get() === signed.token);
  const me = await fresh.me();
  check('token TOTP dùng được trên /v1/me', me.email === email.toLowerCase() && me.id === signed.user.id);

  // Phát lại cùng mã ở phiếu mới → 401.
  const again = newClient();
  const second = await again.signIn(email, password);
  const ticket2 = isMfaChallenge(second) ? second.ticket : '';
  await expectError('phát lại mã đã dùng bị từ chối', () => again.signInWithTOTP(ticket2, { code: goodCode }), 'unauthorized');
  // Phiếu đã dùng của lần thành công không dùng lại được.
  await expectError('phiếu đã dùng không dùng lại được', () => fresh.signInWithTOTP(ticket, { code: goodCode }), 'unauthorized');

  // Mã dự phòng dùng đúng một lần.
  const bk = newClient();
  const third = await bk.signIn(email, password);
  const ticket3 = isMfaChallenge(third) ? third.ticket : '';
  const viaBackup = await bk.signInWithTOTP(ticket3, { backupCode: confirmed.backupCodes[0]! });
  check('mã dự phòng đăng nhập được', !!viaBackup.token && (await bk.me()).id === signed.user.id);
  const bk2 = newClient();
  const fourth = await bk2.signIn(email, password);
  const ticket4 = isMfaChallenge(fourth) ? fourth.ticket : '';
  await expectError('mã dự phòng chỉ dùng một lần', () => bk2.signInWithTOTP(ticket4, { backupCode: confirmed.backupCodes[0]! }), 'unauthorized');
  const afterBackup = await c.totpStatus();
  check('số mã dự phòng giảm còn 9', afterBackup.backupCodesRemaining === 9);

  // Tắt TOTP bằng mật khẩu → đăng nhập mật khẩu thường lại trả token ngay.
  await expectError('tắt TOTP sai mật khẩu bị từ chối', () => c.totpDisable({ password: 'sai-mat-khau-dai' }), 'unauthorized');
  await c.totpDisable({ password });
  const after = await c.totpStatus();
  check('sau khi tắt TOTP tắt hẳn', !after.enabled && !after.pending && after.backupCodesRemaining === 0);
  const normal = await newClient().signIn(email, password);
  check('đăng nhập mật khẩu thường trở lại bình thường', !isMfaChallenge(normal) && !!normal.token);
}

async function deletionTests() {
  console.log('\nTải dữ liệu và xoá tài khoản');
  const password = 'mat-khau-du-dai-12';
  const email = uniqueEmail();
  const c = newClient();
  await c.signUp(email, password, 'Người Sắp Đi');
  const s = await c.createSession('Buổi sẽ mất', 'Cô dâu');
  await c.batchImages(s.ID, shots(91, 3));
  const image = (await pullAllChanges(c, s.ID, 0)).images[0]!;
  await c.putEdit(image.id, { rating: 5, flagged: true, rejected: false });

  const src = c.accountExportSource();
  const res = await fetch(src.url, { headers: src.headers });
  const text = await res.text();
  const data = JSON.parse(text) as {
    complete: boolean;
    account: { email: string };
    sessions: { name: string }[];
    images: { id: string; edit: { rating: number } | null }[];
  };
  check(
    'file dữ liệu đủ và đúng của mình',
    res.ok && data.complete && data.account.email === email.toLowerCase() && data.sessions[0]?.name === 'Buổi sẽ mất' &&
      data.images.length === 3 && data.images.find(i => i.id === image.id)?.edit?.rating === 5,
  );
  check('file dữ liệu không có hash hay token', !/hash|\$2a\$|secret/i.test(text) && !text.includes(c.tokens.get()!));
  const anon = await fetch(src.url);
  check('thiếu token không tải được dữ liệu', anon.status === 401, `HTTP ${anon.status}`);
  await anon.body?.cancel();

  const info = await c.deletionInfo();
  check('hỏi được cách xác nhận', info.password && !info.totp && !info.provider && !info.activePurchase);
  await expectError('chỉ có token thì không xoá được', () => c.deleteAccount({ password: '' }), 'invalid_input');
  await expectError('sai mật khẩu không xoá được', () => c.deleteAccount({ password: 'sai-mat-khau-dai' }), 'unauthorized');
  check('… và tài khoản còn nguyên', (await c.me()).email === email.toLowerCase());

  // Bật TOTP để đi đúng đường khó nhất.
  const setup = await c.totpSetup(password);
  const { backupCodes } = await c.totpConfirm(totpCode(setup.secret, Date.now()));
  await expectError('đã bật hai lớp thì mật khẩu là chưa đủ', () => c.deleteAccount({ password }), 'invalid_input');

  let link = '';
  try {
    link = (await createFeaturesApi((m, p, b) => c.request(m, p, b)).createShare(s.ID, { title: 'Album' })).url;
  } catch (e) {
    if (toApiError(e).code !== 'not_configured') throw e;
    skip('link chia sẻ sau khi xoá tài khoản (máy chủ chưa bật album)');
  }
  const linkStatus = async () => {
    const r = await fetch(link);
    await r.body?.cancel();
    return r.status;
  };
  if (link) check('link chia sẻ mở được trước khi xoá', (await linkStatus()) === 200);

  const otherDevice = newClient();
  const signedIn = await otherDevice.signIn(email, password);
  const mfa = isMfaChallenge(signedIn) ? signedIn.ticket : '';
  await otherDevice.signInWithTOTP(mfa, { backupCode: backupCodes[0]! });

  const stream = c.sessionEvents(s.ID);
  const feed = await fetch(stream.url, { headers: stream.headers });
  const reader = feed.body!.getReader();
  await reader.read();

  const steps: string[] = [];
  const done = await deleteAccount(
    {
      client: c,
      oidc: null,
      wipeFiles: async () => void steps.push('dọn'),
      onDeleted: () => steps.push('xong'),
    },
    await c.deletionInfo(),
    { password, code: backupCodes[1]!, useBackup: true },
  );
  check('xoá tài khoản xong, máy được dọn', done && steps.join() === 'dọn,xong' && c.tokens.get() === null, steps.join());

  const ended = await Promise.race([
    (async () => {
      for (;;) if ((await reader.read()).done) return true;
    })().catch(() => true),
    new Promise<boolean>(r => setTimeout(() => r(false), 5_000)),
  ]);
  check('luồng sự kiện đang mở bị ngắt ngay', ended);
  const old = new ApiClient({ baseUrl: BASE });
  old.tokens.set(stream.headers.Authorization!.slice('Bearer '.length));
  check('token cũ hết tác dụng', !(await old.sessionAlive()));
  check('máy khác cũng bị đăng xuất', !(await otherDevice.sessionAlive()));
  if (link) check('link chia sẻ chết ngay', (await linkStatus()) === 404, `HTTP ${await linkStatus()}`);
  await expectError('không đăng nhập lại được', () => newClient().signIn(email, password), 'unauthorized');
  const again = newClient();
  await again.signUp(email, password);
  check('đăng ký lại bằng email cũ là tài khoản trống', (await again.listSessions()).sessions.length === 0);
}

/** Hộp thư giả: đủ SMTP để nhận thư, giữ nguyên văn từng lá theo người nhận. */
async function openMailbox(port: number) {
  const mails: { to: string; raw: string }[] = [];
  const server = net.createServer(sock => {
    let buf = '';
    let to = '';
    let inData = false;
    sock.on('error', () => {});
    sock.write('220 itest\r\n');
    sock.on('data', chunk => {
      buf += chunk.toString('latin1');
      for (;;) {
        const mark = inData ? '\r\n.\r\n' : '\r\n';
        const at = buf.indexOf(mark);
        if (at < 0) return;
        const part = buf.slice(0, at);
        buf = buf.slice(at + mark.length);
        if (inData) {
          inData = false;
          mails.push({ to, raw: part });
          sock.write('250 ok\r\n');
        } else if (/^DATA/i.test(part)) {
          inData = true;
          sock.write('354 ok\r\n');
        } else if (/^QUIT/i.test(part)) {
          sock.end('221 ok\r\n');
        } else {
          to = /^RCPT TO:<(.*)>/i.exec(part)?.[1] ?? to;
          sock.write('250 ok\r\n');
        }
      }
    });
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, '127.0.0.1', resolve);
  });
  return {
    close: () => server.close(),
    /** Lá thứ n (từ 1) gửi tới địa chỉ này. */
    async wait(address: string, n: number): Promise<string> {
      const deadline = Date.now() + 15_000;
      for (;;) {
        const got = mails.filter(m => m.to === address);
        if (got.length >= n) return got[n - 1]!.raw;
        if (Date.now() > deadline) throw new Error(`chờ thư thứ ${n}, mới có ${got.length}`);
        await new Promise(r => setTimeout(r, 50));
      }
    },
    count: (address: string) => mails.filter(m => m.to === address).length,
  };
}

/** Giải mã thư thật (quoted-printable + tiêu đề RFC 2047) để kiểm nội dung. */
function decodeMail(raw: string): { subject: string; text: string; html: string } {
  const sep = raw.indexOf('\r\n\r\n');
  const head = sep >= 0 ? raw.slice(0, sep) : raw;
  const body = sep >= 0 ? raw.slice(sep + 4) : '';
  const bytesToUtf8 = (s: string) => Buffer.from(s, 'latin1').toString('utf8');
  const qp = (s: string) => bytesToUtf8(s.replace(/=\r?\n/g, '').replace(/=([0-9A-Fa-f]{2})/g, (_, h) => String.fromCharCode(parseInt(h, 16))));
  const qWord = (s: string) => qp(s.replace(/_/g, ' '));
  const decodeWords = (s: string) => s.replace(/=\?utf-8\?([bBqQ])\?([^?]*)\?=/g, (_, enc, data) =>
    enc.toLowerCase() === 'b' ? Buffer.from(data, 'base64').toString('utf8') : qWord(data));
  const m = /^Subject:\s*(.*(?:\r?\n[ \t].*)*)/mi.exec(head);
  const subject = decodeWords((m?.[1] ?? '').replace(/\r?\n[ \t]+/g, ' ').replace(/\?=\s+=\?/g, '?==?'));
  let text = '';
  let html = '';
  // Thêm xuống dòng đầu để tách được cả đường biên multipart đầu tiên.
  for (const part of ('\r\n' + body).split(/\r?\n--/).slice(1)) {
    const at = part.indexOf('\r\n\r\n');
    if (at < 0) continue;
    const content = qp(part.slice(at + 4));
    if (/Content-Type:\s*text\/html/i.test(part.slice(0, at))) html = content;
    else if (/Content-Type:\s*text\/plain/i.test(part.slice(0, at))) text = content;
  }
  return { subject, text, html };
}

function mailCode(raw: string): string {
  const code = /^(\d{8})$/m.exec(raw.replace(/\r/g, ''))?.[1];
  if (!code) throw new Error('thư không có mã');
  return code;
}

async function recoveryTests(mailEnabled: boolean) {
  console.log('\nQuên mật khẩu và xác minh email');
  const oldPassword = 'mat-khau-du-dai-12';
  const newPassword = 'mat-khau-moi-du-dai';
  const c = newClient();
  const email = uniqueEmail();
  await c.signUp(email, oldPassword);

  // Đổi mật khẩu không cần email.
  const elsewhere = newClient();
  await elsewhere.signIn(email, oldPassword);
  await expectError('đổi mật khẩu cần đúng mật khẩu hiện tại', () => c.changePassword('sai-mat-khau-dai', newPassword), 'unauthorized');
  check('/v1/me nói tài khoản có mật khẩu', (await c.me()).hasPassword === true);

  const port = Number(process.env.ITEST_SMTP_PORT ?? 0);
  if (!port) {
    if (mailEnabled) console.log('  (server có gửi email thật, thiếu ITEST_SMTP_PORT nên không thử)');
    else await expectError('chưa cấu hình email trả not_configured', () => newClient().forgotPassword(email), 'not_configured');
    await c.changePassword(oldPassword, newPassword);
  } else {
    check('server báo gửi được email', mailEnabled);
    if (!mailEnabled) return;
    const box = await openMailbox(port);
    try {
      await c.sendVerifyEmail();
      const verified = await c.verifyEmail(mailCode(await box.wait(email, 1)));
      check('xác minh email bằng mã trong thư', verified.emailVerified && (await c.me()).emailVerified);
      await expectError('xin mã khi đã xác minh', () => c.sendVerifyEmail(), 'conflict');

      await c.changePassword(oldPassword, newPassword);
      await box.wait(email, 2);
      check('đổi mật khẩu có thư báo', true);

      const stranger = uniqueEmail();
      await newClient().forgotPassword(stranger);
      await newClient().forgotPassword(email);
      const code = mailCode(await box.wait(email, 3));
      check('email không có tài khoản: trả lời như nhau, không gửi thư', box.count(stranger) === 0);
      const wrong = code === '00000000' ? '00000001' : '00000000';
      await expectError('mã sai', () => newClient().resetPassword(email, wrong, oldPassword), 'unauthorized');
      await newClient().resetPassword(email, code, oldPassword);
      await expectError('mã chỉ dùng một lần', () => newClient().resetPassword(email, code, oldPassword), 'unauthorized');
      await expectError('đặt lại mật khẩu thu hồi mọi phiên', () => c.me(), 'unauthorized');
      const back = await newClient().signIn(email, oldPassword);
      check('đăng nhập được bằng mật khẩu vừa đặt', !isMfaChallenge(back) && back.user.emailVerified);
      return;
    } finally {
      box.close();
    }
  }
  check('phiên đang dùng còn sống sau khi đổi mật khẩu', (await c.me()).id !== '');
  await expectError('phiên ở máy khác bị thu hồi', () => elsewhere.me(), 'unauthorized');
}

async function statsTests() {
  console.log('\nThống kê buổi chụp');
  const owner = newClient();
  const outsider = newClient();
  await owner.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await outsider.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const sess = await owner.createSession('Thống kê tích hợp');

  const empty = await owner.sessionStats(sess.ID);
  check('buổi rỗng: tổng 0, tỉ lệ giữ 0', empty.total === 0 && empty.kept === 0 && empty.keepRate === 0);
  check(
    'buổi rỗng: đủ khung 24 giờ và 6 sao',
    empty.byHour.length === 24 && empty.byRating.length === 6 && empty.byHour[0]?.value === '00',
  );
  check(
    'buổi rỗng: mảng bucket là [] chứ không null',
    Array.isArray(empty.byLens) && empty.byLens.length === 0 && Array.isArray(empty.byShutter),
  );

  const base = Date.UTC(2026, 7, 24, 9, 0, 0);
  const img = (clientId: string, offsetSec: number, exif?: Record<string, unknown>): ImageInput => ({
    clientId, filename: clientId + '.NEF', format: 'NEF' as const, byteSize: 1024,
    capturedAt: new Date(base + offsetSec * 1000).toISOString(), isRaw: true,
    ...(exif ? { exif } : {}),
  });
  const batch = await owner.batchImages(sess.ID, [
    img('st1', 600, { lens: 'NIKKOR Z 85mm f/1.8 S', focal: '85mm', iso: 400, shutter: '1/250' }),
    img('st2', 1200, { lens: 'NIKKOR Z 85mm f/1.8 S', focal: '85mm', iso: 400, shutter: '1/250' }),
    img('st3', 1800, { lens: 'NIKKOR Z 50mm f/1.8 S', focal: '50mm', iso: '400', shutter: '1/500' }),
    img('st4', 3600 + 60),
  ]);
  await owner.putEdit(batch.ids['st1']!, { rating: 5, flagged: true, rejected: false });
  await owner.putEdit(batch.ids['st2']!, { rating: 4, flagged: false, rejected: false });
  await owner.putEdit(batch.ids['st3']!, { rating: 0, flagged: false, rejected: true });

  const got = await owner.sessionStats(sess.ID);
  check(
    'đếm đủ ảnh, giữ = không bị loại, cờ độc lập',
    got.total === 4 && got.kept === 3 && got.rejected === 1 && got.flagged === 1 && got.keepRate === 0.75,
    JSON.stringify(got),
  );
  check(
    'missing EXIF đếm riêng; ISO dạng chuỗi không bị đoán',
    JSON.stringify(got.missing) === JSON.stringify({ noExif: 1, lens: 1, focal: 1, iso: 2, shutter: 1 }),
    JSON.stringify(got.missing),
  );
  check(
    'ống kính, tiêu cự, ISO, tốc đúng số và thứ tự',
    got.byLens[0]?.value === 'NIKKOR Z 85mm f/1.8 S' && got.byLens[0]?.count === 2 &&
      got.byLens[1]?.count === 1 && got.byFocal[0]?.value === '85mm' &&
      got.byISO.length === 1 && got.byISO[0]?.value === '400' && got.byISO[0]?.count === 2 &&
      got.byShutter[0]?.value === '1/250' && got.byShutter[0]?.count === 2,
    JSON.stringify({ lens: got.byLens, focal: got.byFocal, iso: got.byISO, shutter: got.byShutter }),
  );
  check(
    'giờ chụp theo UTC',
    got.byHour[9]?.count === 3 && got.byHour[10]?.count === 1,
    JSON.stringify(got.byHour),
  );
  check(
    'sao giữ đủ 6 bucket',
    got.byRating[0]?.count === 2 && got.byRating[1]?.count === 0 &&
      got.byRating[4]?.count === 1 && got.byRating[5]?.count === 1,
    JSON.stringify(got.byRating),
  );
  await expectError('người ngoài không đọc được thống kê', () => outsider.sessionStats(sess.ID), 'not_found');
}

async function studioTests() {
  console.log('\nStudio / nhóm');
  const owner = newClient();
  const guest = newClient();
  const outsider = newClient();
  await owner.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await guest.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await outsider.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const ownerMe = await owner.me();
  const guestMe = await guest.me();

  const info = await owner.studioInfo();
  check('studio cá nhân: chủ, một thành viên', info.role === 'owner' && info.members.length === 1 && info.studioOwnerId === ownerMe.id);

  const inv = await owner.createStudioInvite('viewer', { maxUses: 1, expiresInDays: 2 });
  check('link mời tách được token', parseStudioInviteToken(inv.url) === inv.token && inv.token.length === 43);
  const accepted = await guest.acceptStudioInvite(inv.token);
  check('nhận lời mời vào studio', accepted.studioOwnerId === ownerMe.id && accepted.role === 'viewer');
  await expectError('hết lượt lời mời', () => outsider.acceptStudioInvite(inv.token), 'conflict');

  const revoked = await owner.createStudioInvite('editor');
  await owner.revokeStudioInvite(revoked.id);
  await expectError('lời mời đã thu hồi', () => outsider.acceptStudioInvite(revoked.token), 'not_found');

  const guestInfo = await guest.studioInfo();
  check('viewer thấy thành viên nhưng không thấy lời mời', guestInfo.role === 'viewer' && guestInfo.members.length === 2 && !guestInfo.invites);

  const sess = await owner.createSession('Buổi của studio');
  const guestSessions = await guest.listSessions();
  check('viewer thấy buổi chụp của studio', guestSessions.sessions.some(s => s.ID === sess.ID));
  await expectError('viewer không tạo được buổi chụp', () => guest.createSession('Không được'), 'forbidden');
  await expectError('người ngoài không đọc được buổi chụp', () => outsider.changes(sess.ID, 0), 'not_found');

  const preset = await owner.createBasicPreset('Studio ấm', { exposure: 0.1 });
  const guestPresets = await guest.listPresets();
  check('viewer thấy preset của studio', guestPresets.some(p => p.id === preset.id));
  await expectError('viewer không tạo được preset', () => guest.createBasicPreset('Không được', { exposure: 0.1 }), 'forbidden');

  await owner.changeStudioMemberRole(guestMe.id, 'editor');
  const edited = await guest.createSession('Buổi do editor tạo');
  check('editor tạo được buổi chụp thuộc studio', edited.UserID === ownerMe.id, edited.UserID);
  await expectError('editor không quản lý được thành viên', () => guest.createStudioInvite('viewer'), 'forbidden');

  await owner.transferStudioOwnership(guestMe.id);
  const afterTransfer = await guest.studioInfo();
  const oldOwner = await owner.studioInfo();
  check('chuyển quyền chủ: chủ mới là guest, chủ cũ thành editor', afterTransfer.role === 'owner' && oldOwner.role === 'editor');
  await expectError('chủ cũ không mời được nữa', () => owner.createStudioInvite('viewer'), 'forbidden');
  await expectError('không xoá được tài khoản gốc của studio', () => guest.removeStudioMember(ownerMe.id), 'conflict');
}


/**
 * Preset/LUT dùng chung của studio: đăng, thấy, tải, áp vào ảnh và xuất ảnh thật.
 * Nhận sẵn ba tài khoản đã đăng ký ở main để không vượt hạn tốc độ đăng ký theo địa
 * chỉ (30 lượt/15 phút) của cả bộ itest; chỉ tạo thêm một studio khác.
 */
async function studioPresetTests(owner: ApiClient, editor: ApiClient, viewer: ApiClient) {
  console.log('\nPreset studio');
  const outsider = newClient();
  await outsider.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const editorId = (await editor.me()).id;
  const viewerId = (await viewer.me()).id;
  const invite = async (role: 'editor' | 'viewer') =>
    (await owner.createStudioInvite(role, { maxUses: 1 })).token;
  await editor.acceptStudioInvite(await invite('editor'));
  await viewer.acceptStudioInvite(await invite('viewer'));

  const cube = ['LUT_3D_SIZE 2'];
  for (const b of [0, 1]) for (const g of [0, 1]) for (const r of [0, 1]) cube.push(`${1 - r} ${1 - g} ${1 - b}`);
  const cubeText = cube.join('\n');

  const lut = await owner.createStudioPreset('Đảo màu studio', cubeText);
  check('chủ đăng preset LUT studio', !!lut.id && lut.scope === 'studio' && lut.name === 'Đảo màu studio', JSON.stringify(lut));
  const basic = await owner.createStudioBasicPreset('Ấm studio', { exposure: 0.2, temperature: 0.15 });
  check('chủ đăng preset Basic studio', !!basic.id && basic.basic?.exposure === 0.2 && basic.scope === 'studio', JSON.stringify(basic));

  const editorList = await editor.listStudioPresets();
  const viewerList = await viewer.listStudioPresets();
  check('editor thấy thư viện studio', editorList.some(p => p.id === lut.id) && editorList.some(p => p.id === basic.id));
  check('viewer thấy thư viện studio', viewerList.some(p => p.id === lut.id) && viewerList.some(p => p.id === basic.id));
  const outList = await outsider.listStudioPresets();
  check('người ngoài không thấy thư viện studio khác', outList.every(p => p.id !== lut.id && p.id !== basic.id));

  const viewerLut = await viewer.studioPresetLutDataUri(lut.id);
  const lutBytes = Buffer.from(viewerLut.split(',')[1] ?? '', 'base64');
  check('viewer tải được LUT studio', viewerLut.startsWith('data:image/png;base64,') && lutBytes.subarray(0, 4).equals(Buffer.from([0x89, 0x50, 0x4e, 0x47])));
  await expectError('viewer không tạo được preset studio', () => viewer.createStudioBasicPreset('Không được', { exposure: 0.1 }), 'forbidden');
  await expectError('viewer không đổi tên preset studio', () => viewer.renameStudioPreset(lut.id, 'x'), 'forbidden');
  await expectError('viewer không xoá preset studio', () => viewer.deleteStudioPreset(lut.id), 'forbidden');
  await expectError('viewer không ngừng chia sẻ preset studio', () => viewer.unpublishStudioPreset(lut.id), 'forbidden');
  await expectError('người ngoài không tải LUT studio', () => outsider.studioPresetLutDataUri(lut.id), 'not_found');
  await expectError('người ngoài không xoá preset studio', () => outsider.deleteStudioPreset(lut.id), 'not_found');

  // Editor quản lý được: tạo, đổi tên, xoá một preset studio.
  const byEditor = await editor.createStudioBasicPreset('Editor tạo', { contrast: 0.2 });
  check('editor tạo được preset studio', byEditor.scope === 'studio' && (await owner.listStudioPresets()).some(p => p.id === byEditor.id));
  const renamed = await editor.renameStudioPreset(byEditor.id, 'Editor đổi tên');
  check('editor đổi tên preset studio', renamed.name === 'Editor đổi tên' && (await owner.listStudioPresets()).some(p => p.id === byEditor.id && p.name === 'Editor đổi tên'));
  await editor.deleteStudioPreset(byEditor.id);
  check('editor xoá preset studio', (await owner.listStudioPresets()).every(p => p.id !== byEditor.id));

  // Cá nhân → đăng lên studio → ngừng chia sẻ.
  const personal = await owner.createBasicPreset('Cá nhân đăng', { exposure: -0.2 });
  const published = await owner.publishStudioPreset(personal.id);
  check('đăng preset cá nhân thành preset studio', published.id === personal.id && published.scope === 'studio');
  check('preset đã đăng nằm trong thư viện studio', (await viewer.listStudioPresets()).some(p => p.id === personal.id));
  await owner.unpublishStudioPreset(personal.id);
  check('ngừng chia sẻ đưa preset về danh sách cá nhân', (await owner.listStudioPresets()).every(p => p.id !== personal.id) && (await owner.listPresets()).some(p => p.id === personal.id));
  await owner.deletePreset(personal.id);

  // Studio khác (tài khoản outsider) không lẫn.
  const otherPreset = await outsider.createStudioPreset('Studio khác', cubeText);
  check('studio khác có thư viện riêng', (await outsider.listStudioPresets()).some(p => p.id === otherPreset.id) && (await owner.listStudioPresets()).every(p => p.id !== otherPreset.id));
  await expectError('không lấy được LUT studio khác', () => owner.studioPresetLutDataUri(otherPreset.id), 'not_found');

  // Áp preset studio cho ảnh của buổi chụp trong studio rồi xuất ảnh thật.
  const managed = await codeOf(owner.selectStorage('managed'));
  if (managed) {
    skip(`xuất ảnh dùng preset studio: máy chủ chưa bật lưu trữ managed (${managed})`);
  } else {
    const sess = await owner.createSession('Buổi preset studio');
    const made = await owner.batchImages(sess.ID, shots(41, 1));
    const imageId = made.ids['S41_00000']!;
    const jpeg = readFileSync(new URL('./public/shot-00.jpg', import.meta.url).pathname);
    const ticket = await owner.requestUpload(imageId, { tier: 'preview', byteSize: jpeg.length });
    const put = await fetch(ticket.url, { method: ticket.method, headers: ticket.headers, body: new Uint8Array(jpeg) });
    if (!put.ok) throw new Error(`tải preview lên hỏng: HTTP ${put.status}`);
    const size = jpegSize(jpeg)!;
    await owner.confirmAsset(imageId, { tier: 'preview', storageKey: ticket.storageKey, byteSize: jpeg.length, ...size });
    const editorApi = createFeaturesApi((m, p, b) => editor.request(m, p, b));
    const render = async () => {
      const { jobId } = await editorApi.exportImage(imageId, { longEdge: 400, quality: 85 });
      const res = await pollJobs(editorApi.getJob, [jobId], { initialDelayMs: 100, stallTimeoutMs: 20_000 });
      const job = res.jobs[0]!;
      if (job.status !== 'done') return { job, bytes: Buffer.alloc(0) };
      const url = await editor.downloadUrl(imageId, 'export');
      return { job, bytes: Buffer.from(await (await fetch(url.url, { headers: url.headers })).arrayBuffer()) };
    };
    const plain = await render();
    check('xuất ảnh gốc của buổi studio', plain.job.status === 'done', plain.job.error);

    const sync = new SessionSync(editor, sess.ID);
    await sync.sync();
    await expectError('viewer không sửa được ảnh bằng preset studio', () => viewer.putEdit(imageId, photoLookPatch({ ...NEUTRAL, presetId: lut.id })), 'forbidden');
    await expectError('người ngoài không sửa được ảnh studio', () => outsider.putEdit(imageId, photoLookPatch({ ...NEUTRAL, presetId: lut.id })), 'not_found');
    const applied = await sync.putEdit(imageId, photoLookPatch({ ...NEUTRAL, presetId: lut.id, amount: 1 }));
    check('editor áp preset LUT của chủ studio cho ảnh', applied === null, applied?.message);
    const history = await editor.editHistory(imageId);
    check('lịch sử chỉnh sửa ghi preset studio', history[0]?.presetId === lut.id);
    const changes = await pullAllChanges(owner, sess.ID, 0);
    check('đồng bộ mang preset studio', changes.edits.some(e => e.presetId === lut.id));

    const graded = await render();
    check('xuất ảnh dùng preset LUT studio', graded.job.status === 'done' && graded.bytes.length > 0 && !graded.bytes.equals(plain.bytes), graded.job.error);

    const basicEdit = await sync.putEdit(imageId, photoLookPatch({ ...NEUTRAL, presetId: basic.id, exposure: -1.5 }));
    check('áp preset Basic studio', basicEdit === null, basicEdit?.message);
    const basicOut = await render();
    check('xuất ảnh dùng preset Basic studio', basicOut.job.status === 'done' && !basicOut.bytes.equals(plain.bytes), basicOut.job.error);

    // Xoá mềm preset studio: ảnh cũ vẫn chấm sao được; xuất báo preset đã xoá như cũ.
    await owner.deleteStudioPreset(lut.id);
    const starred = await sync.putEdit(imageId, photoLookPatch({ ...NEUTRAL, presetId: lut.id, amount: 1 }));
    check('ảnh dùng preset studio đã xoá vẫn lưu chỉnh sửa', starred === null, starred?.message);
    const gone = await render();
    check('xuất ảnh báo preset studio đã xoá', gone.job.status === 'failed' && /preset/i.test(gone.job.error ?? ''), JSON.stringify(gone.job));
  }

  // Gỡ editor: mất quyền thấy thư viện ngay.
  await owner.removeStudioMember(editorId);
  check('editor bị gỡ không còn thấy thư viện studio', (await editor.listStudioPresets()).every(p => p.id !== basic.id));
  await expectError('editor bị gỡ không tải được LUT studio', () => editor.studioPresetLutDataUri(basic.id), 'not_found');

  // Chuyển quyền chủ giữ thư viện; viewer nâng thành editor sửa được.
  await owner.changeStudioMemberRole(viewerId, 'editor');
  await owner.transferStudioOwnership(viewerId);
  check('chuyển quyền chủ giữ thư viện studio', (await viewer.listStudioPresets()).some(p => p.id === basic.id) && (await owner.listStudioPresets()).some(p => p.id === basic.id));
  const afterTransfer = await viewer.createStudioBasicPreset('Chủ mới tạo', { tint: 0.1 });
  check('chủ mới quản lý được thư viện studio', (await owner.listStudioPresets()).some(p => p.id === afterTransfer.id));
  check('chủ cũ (editor) vẫn dùng được thư viện', (await owner.listStudioPresets()).some(p => p.id === basic.id));
}

/** Hai tài khoản cùng studio theo dõi buổi chụp trực tiếp; người ngoài không nhận. */
async function studioLiveTests() {
  console.log('\nStudio trực tiếp');
  const owner = newClient();
  const member = newClient();
  const outsider = newClient();
  await owner.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await member.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await outsider.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const memberId = (await member.me()).id;

  const inv = await owner.createStudioInvite('viewer');
  const joined = await member.acceptStudioInvite(inv.token);
  check('thành viên vào studio với vai trò viewer', joined.role === 'viewer');
  const sess = await owner.createSession('Buổi trực tiếp của studio');

  const ownerHints: HintKind[] = [];
  const memberHints: HintKind[] = [];
  const ownerFeed = new EventFeed({
    endpoint: () => owner.sessionEvents(sess.ID),
    onHint: k => ownerHints.push(k),
    makeXhr: nodeXhr,
  });
  const memberFeed = new EventFeed({
    endpoint: () => member.sessionEvents(sess.ID),
    onHint: k => memberHints.push(k),
    makeXhr: nodeXhr,
  });
  ownerFeed.start();
  memberFeed.start();
  await waitFor('chủ mở được kênh trực tiếp', () => ownerFeed.getSnapshot().status === 'live');
  await waitFor('thành viên mở được kênh trực tiếp', () => memberFeed.getSnapshot().status === 'live');
  await waitFor('cả hai nhận revision ban đầu', () => ownerHints.includes('revision') && memberHints.includes('revision'));

  const outside = outsider.sessionEvents(sess.ID);
  const denied = await fetch(outside.url, { headers: outside.headers });
  check('người ngoài studio nhận 404 khi mở kênh của studio khác', denied.status === 404, `HTTP ${denied.status}`);
  await denied.body?.cancel();

  // Ảnh mới của chủ studio tới cả người tether lẫn thành viên.
  const beforeOwner = ownerHints.length;
  const beforeMember = memberHints.length;
  const made = await owner.batchImages(sess.ID, shots(79, 1));
  const imgID = made.ids['S79_00000']!;
  check('đẩy được ảnh mới vào buổi chụp studio', made.created === 1 && !!imgID);
  await waitFor('chủ nhận tín hiệu ảnh mới', () => ownerHints.length > beforeOwner);
  await waitFor('thành viên nhận tín hiệu ảnh mới', () => memberHints.length > beforeMember);

  // Metadata (đánh giá/cờ) cũng tới cả hai.
  const beforeEditOwner = ownerHints.length;
  const beforeEditMember = memberHints.length;
  await owner.putEdit(imgID, { rating: 5, flagged: true, rejected: false });
  await waitFor('chủ nhận tín hiệu sửa metadata', () => ownerHints.length > beforeEditOwner);
  await waitFor('thành viên nhận tín hiệu sửa metadata', () => memberHints.length > beforeEditMember);

  // Nâng lên editor: kênh đang mở vẫn sống và member ghi được, chủ nhận sự kiện.
  await owner.changeStudioMemberRole(memberId, 'editor');
  const beforeMemberWrite = ownerHints.length;
  await member.putEdit(imgID, { rating: 4, flagged: true, rejected: false });
  await waitFor('chủ nhận tín hiệu khi editor sửa ảnh', () => ownerHints.length > beforeMemberWrite);

  // Hạ về viewer: ghi bị từ chối, kênh đọc vẫn mở.
  await owner.changeStudioMemberRole(memberId, 'viewer');
  await expectError('viewer không sửa được ảnh', () => member.putEdit(imgID, { rating: 1 }), 'forbidden');

  // Gỡ thành viên: kênh đang mở phải đóng ngay (không đợi kiểm quyền định kỳ 30 giây),
  // nối lại nhận 404 nên dừng hẳn.
  const removedAt = Date.now();
  await owner.removeStudioMember(memberId);
  await waitFor('gỡ thành viên thì kênh đóng và dừng hẳn', () => memberFeed.getSnapshot().status === 'off', 8_000);
  check('kênh đóng ngay sau khi gỡ, không đợi 30 giây', Date.now() - removedAt < 8_000, `${Date.now() - removedAt}ms`);
  const afterRemoval = memberHints.length;
  const beforeOwnerFinal = ownerHints.length;
  await owner.batchImages(sess.ID, shots(79, 2));
  await waitFor('chủ vẫn nhận sự kiện sau khi gỡ thành viên', () => ownerHints.length > beforeOwnerFinal);
  await new Promise(r => setTimeout(r, 300));
  check('người bị gỡ không còn nhận tín hiệu nào', memberHints.length === afterRemoval, `${afterRemoval} -> ${memberHints.length}`);
  const again = await fetch(member.sessionEvents(sess.ID).url, { headers: member.sessionEvents(sess.ID).headers });
  check('người bị gỡ mở lại kênh nhận 404', again.status === 404, `HTTP ${again.status}`);
  await again.body?.cancel();

  ownerFeed.stop();
  memberFeed.stop();
}

async function brandingTests() {
  console.log('\nThương hiệu album');
  const owner = newClient();
  const other = newClient();
  await owner.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await other.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const otherApi = createFeaturesApi((m, p, b) => other.request(m, p, b));

  const initial = await owner.albumBranding();
  check('chưa đặt thương hiệu: mặc định hợp lệ',
    initial.studioName === '' && initial.accent === '' && initial.resolvedAccent === '#4c8dff' &&
      initial.accentInk === '#000000' && initial.logo === null && initial.cover === null,
    JSON.stringify(initial));
  await expectError('màu nhấn không phải hex bị từ chối',
    () => owner.putAlbumBranding({ studioName: 'x', accent: 'red', greeting: '' }), 'invalid_input');
  await expectError('màu chèn CSS bị từ chối',
    () => owner.putAlbumBranding({ studioName: 'x', accent: '#fff; background:red', greeting: '' }), 'invalid_input');

  const brand = await owner.putAlbumBranding({
    studioName: 'Studio <b>M&B</b>',
    accent: '#FFFF00',
    greeting: 'Chào bạn <script>alert(1)</script>',
  });
  check('lưu tên/màu/lời chào: màu chuẩn hoá và giữ chữ là dữ liệu',
    brand.studioName === 'Studio <b>M&B</b>' && brand.accent === '#ffff00' &&
      brand.resolvedAccent === '#ffff00' && brand.accentInk === '#000000' &&
      brand.greeting === 'Chào bạn <script>alert(1)</script>',
    JSON.stringify(brand));

  const LOGO = 'iVBORw0KGgoAAAANSUhEUgAAAFAAAAAoCAIAAADmAupWAAAAU0lEQVR4nOzPAQ2AMBDAQELQ8f5FIWYutqS7U9B+/8xzk/d0wG6G6wzXGa4zXGe4znCd4TrDdYbrDNcZrjNcZ7jOcJ3hOsN1husM1xmuWwEAAP//qe8BawBUhs0AAAAASUVORK5CYII=';
  const COVER = 'iVBORw0KGgoAAAANSUhEUgAAAKAAAABQCAYAAACeXX40AAACmUlEQVR4nOzdMXLbOhSF4YiTJaTPDlOnSYqkUa0dutce7JE89HAkggQh4J4D8v/KJ1OPGf2+IDQS/f1boR+/f72XHov9uZ4vp5Ljsg4iNpTIiXLxBwgPNSyFOKQeID7UstTSbIDEh9pSTT0FSHxoZa6tYe0HgJoeGxtSDwCtTFtLbkKACPcAmX6INjbHBIQUAUKKACFFgJA6sQGBEhMQUgQIKQKEVLcBvv35pz4FVGC/CSkJ7ef/v03OBfVZBlhzuhGjN6sAWy6rhOjJ5hqw9TUd14yeLAKMioMI/UiXYGUQrZbk3H8TlwSfZBPw1fhefQGZhh6K74wQKRXb3H8nrL5IJuCWZWrrpNtyDLHqhQeY86KXhFf6HESoFRpgbnw1EaE3i7dhRq12huw4fYUFuDZlWkey9vxMQQ2rCYjjsQgwaolkKfYTEmAvy1sv57kn8gkYPZWYgl7kAeLYCBBSBAgpAoRU8wCXdpaqDcHS/5edcKzmATq+2I6/FEfFEgwpAoQUAUKKACElDzB6I8Iu10tIgL3sLHs5zz2x+FbcbSpFvPhO08/lXNS/dPIlGMcWFqD6I/HqrwRgntUEbBWhy3KHZ6EBKr4iqfgqKPKFT8DcCF8NMfc5iE9LsgRvuXXG1hC3HEN8ehZvw6yZC+oWD9d2/ZNtQtS3V2P6eZBOwDGCyElGeF5sblIeESHx+bF5H1B9bxho2EzAKf5OyHFYBjjFX0raN/sAU6I+QYO2ug0Q+2CzCcExESCkhuv5clKfBI7p1h4TEFIECCkChBQBQuoeIBsRRBubYwJC6itApiCiTFsbUg8ALTw29rQEEyFamWtr9hqQCFFbqqnkJoQIUctSS1mR8ZEtlMgZYsVTjigxVbpifgQAAP//vNT9RQaOiC4AAAAASUVORK5CYII=';

  const logo = await owner.putAlbumBrandingImage('logo', LOGO);
  const cover = await owner.putAlbumBrandingImage('cover', COVER);
  check('tải logo và ảnh bìa: máy chủ chuẩn hoá thành PNG',
    logo.width === 80 && logo.height === 40 && logo.byteSize > 0 && logo.sha256.length === 64 &&
      cover.width === 160 && cover.height === 80 && cover.sha256.length === 64 && cover.sha256 !== logo.sha256,
    JSON.stringify({ logo: [logo.width, logo.height], cover: [cover.width, cover.height] }));
  await expectError('ảnh thương hiệu không phải PNG/JPEG bị từ chối',
    () => owner.putAlbumBrandingImage('logo', Buffer.from('khong phai anh').toString('base64')), 'invalid_input');

  const session = await owner.createSession('Album thương hiệu');
  const share = await api.createShare(session.ID, { title: 'Cưới Minh & Lan' });

  const infoRes = await fetch(`${BASE}/g/${share.token}/info`);
  const info = await infoRes.json();
  check('trang khách nhận đúng thương hiệu của chủ link',
    infoRes.status === 200 && info.branding?.studioName === 'Studio <b>M&B</b>' &&
      info.branding?.greeting === 'Chào bạn <script>alert(1)</script>' &&
      info.branding?.accent === '#ffff00' && info.branding?.accentInk === '#000000' &&
      info.branding?.hasLogo === true && info.branding?.hasCover === true,
    JSON.stringify(info.branding));

  const logoRes = await fetch(`${BASE}/g/${share.token}/branding/logo`);
  const logoBytes = Buffer.from(await logoRes.arrayBuffer());
  const coverRes = await fetch(`${BASE}/g/${share.token}/branding/cover`);
  const coverBytes = Buffer.from(await coverRes.arrayBuffer());
  check('logo và ảnh bìa công khai trả đúng PNG đã chuẩn hoá',
    logoRes.status === 200 && logoRes.headers.get('content-type') === 'image/png' &&
      logoBytes.equals(Buffer.from(logo.pngBase64, 'base64')) &&
      coverRes.status === 200 && coverRes.headers.get('content-type') === 'image/png' &&
      coverBytes.equals(Buffer.from(cover.pngBase64, 'base64')));

  const pageRes = await fetch(`${BASE}/g/${share.token}`);
  const html = await pageRes.text();
  const csp = pageRes.headers.get('content-security-policy') ?? '';
  check('trang khách có chỗ cho thương hiệu, CSP hash và Trusted Types',
    pageRes.status === 200 && html.includes('id="brand-name"') && html.includes('id="brand-logo"') &&
      html.includes('id="brand-cover"') && html.includes('id="brand-greeting"') &&
      !/\sstyle=/.test(html) && !html.includes('.innerHTML') && !html.includes('innerHTML =') &&
      !html.includes('insertAdjacentHTML') &&
      /script-src 'sha256-/.test(csp) && /style-src 'sha256-/.test(csp) &&
      csp.includes("require-trusted-types-for 'script'") && !csp.includes('unsafe'),
    csp);

  const changed = await owner.putAlbumBranding({ studioName: 'Studio Mới', accent: '#000000', greeting: 'Chào mới' });
  check('màu tối được kéo sáng để đủ tương phản và chọn màu chữ',
    changed.accent === '#000000' && changed.resolvedAccent !== '#000000' &&
      (changed.accentInk === '#000000' || changed.accentInk === '#ffffff'),
    JSON.stringify(changed));
  const info2 = await (await fetch(`${BASE}/g/${share.token}/info`)).json();
  check('đổi thương hiệu sau khi tạo link: link cũ thấy bản mới',
    info2.branding?.studioName === 'Studio Mới' && info2.branding?.accent === changed.resolvedAccent &&
      info2.branding?.greeting === 'Chào mới');

  await other.putAlbumBranding({ studioName: 'Studio Khác', accent: '#00ff00', greeting: 'Khác' });
  const otherOnOld = await (await fetch(`${BASE}/g/${share.token}/info`)).json();
  check('dữ liệu thương hiệu của chủ khác không lộ',
    otherOnOld.branding?.studioName === 'Studio Mới' && !JSON.stringify(otherOnOld).includes('Studio Khác'));
  const otherSession = await other.createSession('Buổi khác');
  const otherShare = await otherApi.createShare(otherSession.ID, {});
  const otherInfo = await (await fetch(`${BASE}/g/${otherShare.token}/info`)).json();
  check('link của chủ khác dùng thương hiệu riêng của họ', otherInfo.branding?.studioName === 'Studio Khác');

  await api.revokeShare(share.id);
  const deadInfo = await fetch(`${BASE}/g/${share.token}/info`);
  const deadLogo = await fetch(`${BASE}/g/${share.token}/branding/logo`);
  check('thu hồi link: thương hiệu và ảnh đều trả 404', deadInfo.status === 404 && deadLogo.status === 404);

  await owner.deleteAlbumBrandingImage('logo');
  await owner.deleteAlbumBrandingImage('cover');
  const cleared = await owner.albumBranding();
  check('xoá logo/ảnh bìa idempotent, giữ chữ',
    cleared.logo === null && cleared.cover === null && cleared.studioName === 'Studio Mới');
}

const RECEIPT_SIGNATURE_PNG =
  'iVBORw0KGgoAAAANSUhEUgAAAHgAAAAoCAYAAAA16j4lAAAAhUlEQVR42u3YgQ2AMAgAQVZg/2F1hDaxiUDvExfoEZXGo9GFIwAswAIswAIswAIMWIAFWIAFWID1HTgztx7VOr/jwAah1vn9BnzbIJQHNgg9X+UxZaJ9Gpr+RRsEa5JBsAffOwguOoavhYCbXmAAFmDAAizAAizAAizAgAVYgAVYgAVYi17TIXRyXgxKzwAAAABJRU5ErkJggg==';

function pdfLooksValid(buf: Buffer): boolean {
  return buf.length > 1000 && buf.subarray(0, 8).toString('latin1') === '%PDF-1.4' &&
    buf.subarray(-6).toString('latin1') === '%%EOF\n' &&
    buf.includes(Buffer.from('/MediaBox [0 0 595.28 841.89]')) &&
    buf.includes(Buffer.from('/Filter /DCTDecode')) &&
    buf.includes(Buffer.from('/Type /Page '));
}

/** Biên nhận giao ảnh: tạo link bật cờ, khách ký, chủ đọc/tải PDF, thu hồi 404. */
async function receiptTests() {
  console.log('\nBiên nhận giao ảnh');
  const owner = newClient();
  const other = newClient();
  await owner.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await other.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const otherApi = createFeaturesApi((m, p, b) => other.request(m, p, b));

  await owner.selectStorage('managed');
  const session = await owner.createSession('Album biên nhận');
  const made = await owner.batchImages(session.ID, shots(17, 1));
  const imageId = made.ids['S17_00000']!;
  const jpeg = readFileSync(new URL('./public/shot-00.jpg', import.meta.url).pathname);
  const ticket = await owner.requestUpload(imageId, { tier: 'preview', byteSize: jpeg.length });
  const put = await fetch(ticket.url, { method: ticket.method, headers: ticket.headers, body: new Uint8Array(jpeg) });
  if (!put.ok) throw new Error(`tải preview lên hỏng: HTTP ${put.status}`);
  await owner.confirmAsset(imageId, { tier: 'preview', storageKey: ticket.storageKey, byteSize: jpeg.length });

  let share;
  try {
    share = await api.createShare(session.ID, { title: 'Biên nhận thử', receipt: true });
  } catch (e) {
    if (toApiError(e).code === 'invalid_input') {
      skip('biên nhận: máy chủ chưa cấu hình RECEIPT_KEY');
      return;
    }
    throw e;
  }
  const listed = (await api.listShares(session.ID)).find(x => x.id === share.id);
  check('danh sách link có cờ biên nhận, chưa có biên nhận',
    listed?.receipt === true && !listed.receiptSummary, JSON.stringify(listed));
  const base = `${BASE}/g/${share.token}`;
  const info = await (await fetch(`${base}/info`)).json();
  check('trang khách báo link bật biên nhận', info.receipt === true && !info.receiptConfirmed, JSON.stringify(info));

  const pageRes = await fetch(base, { headers: { 'Accept-Language': 'en-US,en;q=0.9' } });
  const html = await pageRes.text();
  const csp = pageRes.headers.get('content-security-policy') ?? '';
  check('trang khách có mục ký biên nhận, CSP hash và Trusted Types',
    pageRes.status === 200 && html.includes('id="receipt-signature"') && html.includes('Confirm receipt') &&
      html.includes('id="receipt-form"') && !/\sstyle=/.test(html) && !html.includes('innerHTML =') &&
      /script-src 'sha256-/.test(csp) && /style-src 'sha256-/.test(csp) &&
      csp.includes("require-trusted-types-for 'script'") && !csp.includes('unsafe'),
    csp);

  const postReceipt = (body: unknown) =>
    fetch(`${base}/receipt`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const bad = await postReceipt({ name: '', note: '', signaturePngBase64: RECEIPT_SIGNATURE_PNG });
  check('thiếu họ tên bị từ chối', bad.status === 400 && (await bad.json()).code === 'invalid_input');
  const confirm = await postReceipt({ name: 'Cô dâu Lan', note: 'Đã nhận đủ ảnh', signaturePngBase64: RECEIPT_SIGNATURE_PNG });
  const confirmed = await confirm.json();
  check('khách xác nhận được', confirm.status === 201 && confirmed.name === 'Cô dâu Lan' && confirmed.count === 1 &&
    /^[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}$/.test(confirmed.code ?? ''), JSON.stringify(confirmed));
  const dup = await postReceipt({ name: 'Người khác', note: '', signaturePngBase64: RECEIPT_SIGNATURE_PNG });
  check('xác nhận trùng bị chặn', dup.status === 409 && (await dup.json()).code === 'receipt_exists');

  const info2 = await (await fetch(`${base}/info`)).json();
  check('trang khách thấy biên nhận đã ký', info2.receiptConfirmed?.name === 'Cô dâu Lan' &&
    info2.receiptConfirmed?.count === 1 && info2.receiptConfirmed?.code === confirmed.code, JSON.stringify(info2.receiptConfirmed));

  // Ảnh bị loại sau khi xác nhận không đổi bản chụp trong biên nhận.
  const sync = new SessionSync(owner, session.ID);
  await sync.sync();
  await sync.putEdit(imageId, { rejected: true });
  const receipts = await api.listReceipts(share.id);
  const rc = receipts[0];
  check('chủ album đọc được biên nhận đã ký, snapshot giữ nguyên ảnh đã loại',
    receipts.length === 1 && rc?.id === confirmed.id && rc.verified === true && rc.count === 1 &&
      rc.photos[0]?.imageId === imageId && rc.photos[0]?.filename === 'DSC_4000.NEF' &&
      Buffer.from(rc.signaturePngBase64, 'base64').subarray(1, 4).toString('latin1') === 'PNG' &&
      Buffer.from(rc.signaturePngBase64, 'base64').length > 100,
    JSON.stringify(rc));
  const listed2 = (await api.listShares(session.ID)).find(x => x.id === share.id);
  check('danh sách link hiện tên khách và thời gian biên nhận',
    listed2?.receiptSummary?.id === confirmed.id && listed2?.receiptSummary?.name === 'Cô dâu Lan' &&
      listed2?.receiptSummary?.count === 1 && !!listed2?.receiptSummary?.confirmedAt, JSON.stringify(listed2?.receiptSummary));

  const guestPdf = await fetch(`${base}/receipt/pdf`);
  const guestPdfBuf = Buffer.from(await guestPdf.arrayBuffer());
  check('khách tải được biên nhận PDF hợp lệ',
    guestPdf.status === 200 && guestPdf.headers.get('content-type') === 'application/pdf' && pdfLooksValid(guestPdfBuf),
    `HTTP ${guestPdf.status} ${guestPdfBuf.length} byte`);
  const src = owner.receiptPdfSource(share.id);
  const ownerPdf = await fetch(src.url, { headers: src.headers });
  const ownerPdfBuf = Buffer.from(await ownerPdf.arrayBuffer());
  check('chủ album tải được biên nhận PDF hợp lệ',
    ownerPdf.status === 200 && ownerPdf.headers.get('content-type') === 'application/pdf' && pdfLooksValid(ownerPdfBuf),
    `HTTP ${ownerPdf.status} ${ownerPdfBuf.length} byte`);
  const ownerEn = await fetch(src.url, { headers: { ...src.headers, 'Accept-Language': 'en-US' } });
  const ownerEnBuf = Buffer.from(await ownerEn.arrayBuffer());
  check('PDF theo Accept-Language en khác bản vi và vẫn hợp lệ', ownerEn.status === 200 && pdfLooksValid(ownerEnBuf) && !ownerEnBuf.equals(ownerPdfBuf));

  await expectError('người khác không đọc được biên nhận', () => otherApi.listReceipts(share.id), 'not_found');
  await expectError('người khác không tải được PDF', () => other.request('GET', `/v1/shares/${share.id}/receipt/pdf`), 'not_found');

  await api.reopenReceipt(share.id, confirmed.id);
  const info3 = await (await fetch(`${base}/info`)).json();
  check('mở lại thì khách không còn biên nhận hiện hành', !info3.receiptConfirmed);
  const confirm2 = await postReceipt({ name: 'Khách lần hai', note: '', signaturePngBase64: RECEIPT_SIGNATURE_PNG });
  const second = await confirm2.json();
  const history = await api.listReceipts(share.id);
  check('khách xác nhận lại được, lịch sử còn bản cũ',
    confirm2.status === 201 && second.id !== confirmed.id && history.length === 2 &&
      !history[0]?.reopenedAt && history[1]?.id === confirmed.id && !!history[1]?.reopenedAt,
    JSON.stringify(history.map(x => [x.id, x.reopenedAt])));

  await api.revokeShare(share.id);
  const deadConfirm = await postReceipt({ name: 'Sau thu hồi', note: '', signaturePngBase64: RECEIPT_SIGNATURE_PNG });
  const deadPdf = await fetch(`${base}/receipt/pdf`);
  check('link thu hồi: khách không xác nhận/tải PDF được nữa', deadConfirm.status === 404 && deadPdf.status === 404,
    `HTTP ${deadConfirm.status}, ${deadPdf.status}`);
  check('link thu hồi: chủ vẫn đọc/tải được biên nhận đã có',
    (await api.listReceipts(share.id)).length === 2 && (await fetch(src.url, { headers: src.headers })).status === 200);
}


async function photoOrderTests(): Promise<{ owner: ApiClient; other: ApiClient }> {
  console.log('\nĐặt ảnh in / bản số');
  const owner = newClient();
  const other = newClient();
  const ownerEmail = uniqueEmail();
  await owner.signUp(ownerEmail, 'mat-khau-du-dai-12');
  await other.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const smtpPort = Number(process.env.ITEST_SMTP_PORT ?? 0);
  const mailOn = smtpPort !== 0 && (await newClient().authProviders()).email === true;
  const box = mailOn ? await openMailbox(smtpPort) : null;
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const otherApi = createFeaturesApi((m, p, b) => other.request(m, p, b));

  await owner.selectStorage('managed');
  const session = await owner.createSession('Album đặt ảnh');
  const made = await owner.batchImages(session.ID, shots(19, 2));
  const imageId = made.ids['S19_00000']!;
  const imageId2 = made.ids['S19_00001']!;
  const jpeg = readFileSync(new URL('./public/shot-00.jpg', import.meta.url).pathname);
  for (const id of [imageId, imageId2]) {
    const ticket = await owner.requestUpload(id, { tier: 'preview', byteSize: jpeg.length });
    const put = await fetch(ticket.url, { method: ticket.method, headers: ticket.headers, body: new Uint8Array(jpeg) });
    if (!put.ok) throw new Error(`tải preview lên hỏng: HTTP ${put.status}`);
    await owner.confirmAsset(id, { tier: 'preview', storageKey: ticket.storageKey, byteSize: jpeg.length });
  }

  // Chưa bật bán hàng thì không tạo được link nhận đặt ảnh.
  await expectError('chưa cấu hình bán hàng thì không bật được link đặt ảnh',
    () => api.createShare(session.ID, { title: 'Đặt ảnh', orders: true }), 'invalid_input');
  const def = await api.getPhotoOrderSettings();
  check('cấu hình bán hàng mặc định tắt', def.enabled === false && def.sizes.length === 0);

  const settings = {
    enabled: true,
    sizes: [
      { key: '10x15', label: '10×15 cm', widthMm: 100, heightMm: 150, price: 15000 },
      { key: '13x18', label: '13×18 cm', widthMm: 130, heightMm: 180, price: 25000 },
    ],
    digitalPrice: 50000,
    bankBin: '970436',
    bankAccount: '0123456789',
    bankAccountName: 'NGUYEN VAN AN',
    message: 'Ghi mã đơn khi chuyển khoản',
  };
  await expectError('cấu hình bán hàng thiếu ngân hàng bị từ chối',
    () => api.putPhotoOrderSettings({ ...settings, bankBin: '12' }), 'invalid_input');
  const saved = await api.putPhotoOrderSettings(settings);
  check('lưu cấu hình bán hàng', saved.enabled === true && saved.sizes.length === 2 && saved.bankBin === '970436' && !!saved.updatedAt);

  const share = await api.createShare(session.ID, { title: 'Đặt ảnh thử', orders: true, showFilenames: true });
  const listed = (await api.listShares(session.ID)).find(x => x.id === share.id);
  check('danh sách link có cờ nhận đặt ảnh', listed?.orders === true, JSON.stringify(listed));
  const base = `${BASE}/g/${share.token}`;
  const info = await (await fetch(`${base}/info`)).json();
  check('trang khách nhận cấu hình bán hàng', info.orders?.sizes?.length === 2 && info.orders?.digitalPrice === 50000 &&
    info.orders?.bank?.bin === '970436' && info.orders?.currency === 'VND', JSON.stringify(info.orders));

  const pageRes = await fetch(base, { headers: { 'Accept-Language': 'en-US,en;q=0.9' } });
  const html = await pageRes.text();
  const csp = pageRes.headers.get('content-security-policy') ?? '';
  check('trang khách có mục đặt ảnh, CSP hash và Trusted Types',
    pageRes.status === 200 && html.includes('id="orders"') && html.includes('Order prints / digital copies') &&
      html.includes('id="order-form"') && !/\sstyle=/.test(html) && !html.includes('innerHTML =') &&
      /script-src 'sha256-/.test(csp) && csp.includes("require-trusted-types-for 'script'") && !csp.includes('unsafe'), csp);

  const postJson = (path: string, body: unknown) =>
    fetch(`${base}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const items = [
    { imageId, kind: 'print', sizeKey: '10x15', quantity: 2 },
    { imageId: imageId2, kind: 'print', sizeKey: '13x18', quantity: 1 },
    { imageId, kind: 'digital', quantity: 1 },
  ];
  const tampered = await postJson('/orders/quote', { items: [{ ...items[0], price: 1 }] });
  check('giá client gửi kèm bị từ chối', tampered.status === 400 && (await tampered.json()).code === 'invalid_input');
  const quoteRes = await postJson('/orders/quote', { items });
  const quote = await quoteRes.json();
  check('tạm tính do máy chủ tính', quoteRes.status === 200 && quote.total === 2 * 15000 + 25000 + 50000 &&
    quote.items?.[0]?.lineTotal === 30000 && quote.items?.[2]?.unitPrice === 50000, JSON.stringify(quote));

  const payload = {
    idempotencyKey: 'itest-photo-order-0001',
    customer: { name: 'Cô dâu Lan', phone: '0900000001', email: 'lan@example.test', note: 'Giao trước lễ' },
    items,
  };
  const createRes = await postJson('/orders?lang=en', payload);
  const created = await createRes.json();
  const order = created.order;
  const payment = created.payment;
  check('khách gửi đơn nhận mã đơn + VietQR',
    createRes.status === 201 && /^DH-[A-Z0-9]{8}$/.test(order?.code ?? '') && order?.status === 'pending' &&
      order?.total === 105000 && payment?.amount === 105000 && payment?.content === order?.code &&
      typeof payment?.vietQr === 'string' && payment.vietQr.startsWith('000201') && payment.vietQr.includes('5303704') &&
      payment.vietQr.includes('5802VN') && payment.vietQr.includes(`5406105000`) && payment.vietQr.includes(order?.code) &&
      payment.qr?.size >= 21 && payment.qr?.rows?.length === payment.qr?.size,
    JSON.stringify({ status: createRes.status, order, payment: { ...payment, qr: payment?.qr?.size } }));
  const crcBody = String(payment?.vietQr ?? '').slice(0, -4);
  let crc = 0xffff;
  for (let i = 0; i < crcBody.length; i++) {
    crc ^= crcBody.charCodeAt(i) << 8;
    for (let b = 0; b < 8; b++) crc = (crc & 0x8000) ? ((crc << 1) ^ 0x1021) & 0xffff : (crc << 1) & 0xffff;
  }
  check('CRC16-CCITT trong VietQR khớp', String(payment?.vietQr ?? '').slice(-4) === crc.toString(16).toUpperCase().padStart(4, '0'));
  if (box) {
    const cust = decodeMail(await box.wait('lan@example.test', 1));
    const studio = decodeMail(await box.wait(ownerEmail, 1));
    check('email xác nhận đơn tiếng Anh + báo đơn mới cho studio',
      cust.subject.includes(`Photo order ${order.code} confirmation`) && cust.text.includes(order.code) &&
        cust.text.includes('105,000 VND') && cust.text.includes('VietQR (EMVCo):') && cust.html.includes('lang="en"') &&
        studio.subject.includes(`Đơn ảnh mới ${order.code}`) && studio.text.includes('Cô dâu Lan') &&
        studio.text.includes('DSC_4000.NEF'),
      JSON.stringify({ cust: cust.subject, studio: studio.subject }));
  }

  const replayRes = await postJson('/orders', payload);
  const replayed = await replayRes.json();
  check('gửi lại cùng khoá không tạo đơn mới', replayRes.status === 200 && replayed.order?.code === order.code);

  const guestOrder = await (await fetch(`${base}/orders/${order.code}`)).json();
  check('khách xem lại đơn bằng mã đơn', guestOrder.order?.code === order.code && guestOrder.payment?.content === order.code);

  const orders = await api.listSharePhotoOrders(share.id);
  const owned = orders[0];
  check('chủ album thấy đơn kèm liên hệ khách và dòng đơn',
    orders.length === 1 && owned?.code === order.code && owned?.customer?.name === 'Cô dâu Lan' &&
      owned?.customer?.phone === '0900000001' && owned?.items?.length === 3 && owned?.items?.[0]?.filename === 'DSC_4000.NEF',
    JSON.stringify(orders));

  await expectError('người khác không đọc được đơn', () => otherApi.listSharePhotoOrders(share.id), 'not_found');
  await expectError('người khác không đổi được trạng thái đơn',
    () => otherApi.setPhotoOrderStatus(share.id, owned!.id, 'confirmed'), 'not_found');

  await expectError('không nhảy cóc pending→delivered',
    () => api.setPhotoOrderStatus(share.id, owned!.id, 'delivered'), 'order_state');
  const confirmed = await api.setPhotoOrderStatus(share.id, owned!.id, 'confirmed');
  if (box) await box.wait('lan@example.test', 2);
  const confirmedAgain = await api.setPhotoOrderStatus(share.id, owned!.id, 'confirmed');
  const preparing = await api.setPhotoOrderStatus(share.id, owned!.id, 'preparing');
  if (box) await box.wait('lan@example.test', 3);
  check('đổi trạng thái hợp lệ và idempotent',
    confirmed.status === 'confirmed' && confirmedAgain.history.length === confirmed.history.length &&
      confirmedAgain.updatedAt === confirmed.updatedAt && preparing.status === 'preparing' && preparing.history.length === 3,
    JSON.stringify([confirmed.status, confirmed.history.length, confirmedAgain.history.length, preparing.status]));
  const paid = await api.setPhotoOrderPaid(share.id, owned!.id, true);
  if (box) await box.wait('lan@example.test', 4);
  const paidAgain = await api.setPhotoOrderPaid(share.id, owned!.id, true);
  check('xác nhận đã nhận tiền thủ công, lặp lại giữ thời điểm',
    paid.paid === true && !!paid.paidAt && paidAgain.paidAt === paid.paidAt, JSON.stringify([paid.paid, paid.paidAt, paidAgain.paidAt]));
  if (box) {
    await new Promise(r => setTimeout(r, 300));
    const last = decodeMail(await box.wait('lan@example.test', 4));
    check('đơn lặp lại không gửi trùng thư; studio chỉ nhận thư đơn mới',
      box.count('lan@example.test') === 4 && box.count(ownerEmail) === 1 &&
        last.subject.includes(`Đã nhận thanh toán đơn ${order.code}`),
      JSON.stringify({ lan: box.count('lan@example.test'), studio: box.count(ownerEmail), subject: last.subject }));
  }

  const zipSrc = owner.photoOrderLabZipSource(share.id, owned!.id);
  const zipRes = await fetch(zipSrc.url, { headers: zipSrc.headers });
  const zipBuf = Buffer.from(await zipRes.arrayBuffer());
  check('chủ album tải được gói lab ZIP có ảnh in đúng tên',
    zipRes.status === 200 && zipRes.headers.get('content-type') === 'application/zip' &&
      zipBuf[0] === 0x50 && zipBuf[1] === 0x4b && zipBuf.includes(`${order.code}/01-DSC_4000-100x150mm-1.jpg`) &&
      zipBuf.includes(`${order.code}/01-DSC_4000-100x150mm-2.jpg`) && zipBuf.includes(`${order.code}/02-DSC_4001-130x180mm-1.jpg`),
    `HTTP ${zipRes.status} ${zipBuf.length} byte`);
  const csvSrc = owner.photoOrderSheetSource(share.id, owned!.id, 'csv');
  const csvRes = await fetch(csvSrc.url, { headers: csvSrc.headers });
  const csv = Buffer.from(await csvRes.arrayBuffer()).toString('utf8');
  check('phiếu đơn CSV có mã đơn, khách, tổng tiền',
    csvRes.status === 200 && csv.includes(order.code) && csv.includes('Cô dâu Lan') && csv.includes('TỔNG CỘNG') &&
      csv.includes('105000') && csv.includes('Đang chuẩn bị'), csv.slice(0, 200));
  const pdfSrc = owner.photoOrderSheetSource(share.id, owned!.id, 'pdf');
  const pdfRes = await fetch(pdfSrc.url, { headers: { ...pdfSrc.headers, 'Accept-Language': 'en-US' } });
  const pdfBuf = Buffer.from(await pdfRes.arrayBuffer());
  check('phiếu đơn PDF hợp lệ', pdfRes.status === 200 && pdfRes.headers.get('content-type') === 'application/pdf' &&
    pdfBuf.subarray(0, 8).toString('latin1') === '%PDF-1.4' && pdfLooksValid(pdfBuf) && pdfBuf.length > 2000,
    `HTTP ${pdfRes.status} ${pdfBuf.length} byte`);

  await photoPaymentTests(owner, other, base, share.id, imageId);

  await api.revokeShare(share.id);
  const deadQuote = await postJson('/orders/quote', { items });
  const deadCreate = await postJson('/orders', payload);
  const deadGet = await fetch(`${base}/orders/${order.code}`);
  check('link thu hồi: khách không đặt/tra đơn được nữa',
    deadQuote.status === 404 && deadCreate.status === 404 && deadGet.status === 404,
    `HTTP ${deadQuote.status}, ${deadCreate.status}, ${deadGet.status}`);
  // Gồm đơn gốc của TN-18 và ba đơn tạo thêm cho đối soát chuyển khoản.
  check('link thu hồi: chủ vẫn đọc được đơn đã có', (await api.listSharePhotoOrders(share.id)).length === 4);
  box?.close();
  return { owner, other };
}

// Dùng lại chủ + người ngoài + link đặt ảnh của photoOrderTests để không thêm tài
// khoản đăng ký (hạn mức đăng ký theo địa chỉ tính trong RAM của máy chủ).
async function photoPaymentTests(owner: ApiClient, other: ApiClient, base: string, shareId: string, imageId: string) {
  console.log('\nĐối soát chuyển khoản');
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const otherApi = createFeaturesApi((m, p, b) => other.request(m, p, b));
  const me = await owner.me();
  const postJson = (path: string, body: unknown) =>
    fetch(`${base}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const mkOrder = async (key: string, items: { imageId: string; kind: 'print' | 'digital'; sizeKey?: string; quantity: number }[]) => {
    const res = await postJson('/orders', { idempotencyKey: key, customer: { name: 'Khách Đối Soát', phone: '0900000002' }, items });
    const json = await res.json();
    return json.order as { id: string; code: string; total: number; status: string; paid: boolean };
  };
  const orderA = await mkOrder('itest-payment-order-A', [
    { imageId, kind: 'print', sizeKey: '10x15', quantity: 2 }, { imageId, kind: 'digital', quantity: 1 },
  ]);
  const orderB = await mkOrder('itest-payment-order-B', [{ imageId, kind: 'digital', quantity: 1 }]);
  const orderC = await mkOrder('itest-payment-order-C', [{ imageId, kind: 'digital', quantity: 1 }]);
  check('tạo ba đơn TN-18 để đối soát', orderA.total === 80000 && orderB.total === 50000 && orderC.total === 50000,
    JSON.stringify([orderA.total, orderB.total, orderC.total]));
  // Phản hồi cho khách không kèm id nội bộ; lấy id từ danh sách phía chủ.
  const createdOrders = await api.listSharePhotoOrders(shareId);
  const orderIdOf = (code: string) => createdOrders.find(o => o.code === code)!.id;
  const idA = orderIdOf(orderA.code);
  const idB = orderIdOf(orderB.code);
  const idC = orderIdOf(orderC.code);

  // CSV UTF-8 có BOM, tiêu đề tiếng Việt, dấu chấm phẩy, số tiền có dấu/đơn vị,
  // mã đơn viết thường có khoảng trắng quanh gạch ngang; chuyển dư (100.000 > 80.000)
  // vẫn khớp và ghi số tiền thực nhận.
  const codeA = orderA.code.toLowerCase();
  const csv = '\uFEFF' + 'Ngày giao dịch;Số tiền;Nội dung chuyển khoản;Mã giao dịch\r\n' +
    `02/01/2026 09:00:00;100.000 đ;"Chuyen khoan dh - ${codeA.slice(3)} cam on";FT-IT-001\r\n` +
    `02/01/2026 09:01:00;25000;${orderB.code} chuyen thieu;FT-IT-002\r\n` +
    `02/01/2026 09:02:00;30000;khong co ma;FT-IT-003\r\n` +
    `02/01/2026 09:03:00;abc;${orderC.code};FT-IT-BAD\r\n`;

  // Xem trước: không ghi gì, không đánh dấu đơn.
  const prev = await api.importPhotoPayments(csv, false);
  check('xem trước CSV: khớp/lệch thiếu/không mã/dòng lỗi',
    prev.dryRun && !prev.applied && prev.total === 4 && prev.matched === 1 && prev.underpaid === 1 &&
      prev.notFound === 1 && prev.invalid === 1 && prev.imported === 0 &&
      prev.rows[0]?.status === 'matched' && prev.rows[0]?.orderCode === orderA.code &&
      prev.rows[1]?.reason === 'amount_short' && prev.rows[3]?.reason === 'bad_amount' &&
      prev.rows[0]?.wouldImport === true && prev.rows[3]?.wouldImport !== true,
    JSON.stringify(prev));
  const before = (await api.listSharePhotoOrders(shareId)).find(o => o.code === orderA.code)!;
  check('xem trước không đổi đơn', before.paid === false && before.status === 'pending');

  // Áp dụng: đơn A đủ tiền tự đánh dấu đã nhận tiền + số tiền thực nhận + confirmed.
  const app = await api.importPhotoPayments(csv, true);
  check('áp dụng CSV ghi 3 giao dịch hợp lệ', app.applied && app.dryRun === false && app.imported === 3 && app.matched === 1 && app.invalid === 1,
    JSON.stringify(app));
  const orders = await api.listSharePhotoOrders(shareId);
  const aAfter = orders.find(o => o.code === orderA.code)!;
  const bAfter = orders.find(o => o.code === orderB.code)!;
  const cAfter = orders.find(o => o.code === orderC.code)!;
  check('đơn A tự khớp: đã nhận tiền, đúng số tiền thực nhận, chuyển confirmed, có lịch sử',
    aAfter.paid === true && aAfter.paidAmount === 100000 && aAfter.status === 'confirmed' &&
      aAfter.history.length === 2 && aAfter.history[1]?.status === 'confirmed' && !!aAfter.paidAt,
    JSON.stringify(aAfter));
  check('đơn B lệch thiếu và đơn C không mã không tự xác nhận',
    bAfter.paid === false && bAfter.status === 'pending' && bAfter.paidAmount === undefined &&
      cAfter.paid === false && cAfter.status === 'pending', JSON.stringify([bAfter, cAfter]));

  // Nhập lại cùng tệp: idempotent, không nhân bản, không đổi đơn.
  const again = await api.importPhotoPayments(csv, true);
  check('nhập lại idempotent: trùng bỏ qua, không ghi thêm',
    again.imported === 0 && again.duplicate === 3 && again.skipped === 3 && again.matched === 0 && again.invalid === 1,
    JSON.stringify(again));
  const aAgain = (await api.listSharePhotoOrders(shareId)).find(o => o.code === orderA.code)!;
  check('nhập lại không đổi đơn A', aAgain.history.length === 2 && aAgain.paidAt === aAfter.paidAt);

  const matchedList = await api.listPhotoPayments('matched');
  const unmatchedList = await api.listPhotoPayments('unmatched');
  check('danh sách giao dịch lọc đúng',
    matchedList.length === 1 && matchedList[0]?.externalId === 'FT-IT-001' && matchedList[0]?.matchMethod === 'auto' &&
      matchedList[0]?.orderCode === orderA.code &&
      unmatchedList.length === 2 && unmatchedList.some(p => p.externalId === 'FT-IT-002' && p.matchStatus === 'underpaid') &&
      unmatchedList.some(p => p.externalId === 'FT-IT-003' && p.matchStatus === 'unmatched'),
    JSON.stringify({ matchedList, unmatchedList }));

  // Gắn thủ công giao dịch lệch thiếu vào đơn B.
  const ft2 = unmatchedList.find(p => p.externalId === 'FT-IT-002')!;
  const awaiting = await api.listPhotoPaymentOrders();
  check('danh sách đơn chờ gồm B và C, không gồm A', awaiting.length === 2 &&
    awaiting.every(o => o.id !== idA) && awaiting.some(o => o.id === idB) && awaiting.some(o => o.id === idC),
    JSON.stringify(awaiting));
  const matched = await api.matchPhotoPayment(ft2.id, idB);
  check('gắn thủ công vào đơn B ghi số tiền thực nhận 25.000',
    matched.payment.matchStatus === 'matched' && matched.payment.matchMethod === 'manual' &&
      matched.order.paid === true && matched.order.paidAmount === 25000 && matched.order.status === 'confirmed',
    JSON.stringify(matched));
  await expectError('gắn lại giao dịch đã khớp bị chặn',
    () => api.matchPhotoPayment(ft2.id, idC), 'payment_state');

  // Người ngoài studio: không thấy giao dịch/đơn, không gắn được (404).
  check('người ngoài không thấy giao dịch studio', (await otherApi.listPhotoPayments('all')).length === 0);
  await expectError('người ngoài không gắn được giao dịch studio',
    () => otherApi.matchPhotoPayment(ft2.id, idC), 'not_found');

  // Webhook cổng thanh toán: cần PAYMENT_WEBHOOK_KEY ở cả máy chủ lẫn itest.
  const hookKey = process.env.PAYMENT_WEBHOOK_KEY ?? '';
  if (!hookKey) {
    const probe = await fetch(`${BASE}/v1/payment-webhook`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}',
    });
    if (probe.status === 501) {
      const err = await probe.json();
      check('thiếu khoá webhook trả 501 not_configured', err?.code === 'not_configured');
    } else {
      check('webhook không nhận yêu cầu chưa ký', probe.status === 401, `HTTP ${probe.status}`);
    }
    skip('webhook thanh toán: thiếu PAYMENT_WEBHOOK_KEY trong môi trường itest');
    return;
  }
  const hookBody = JSON.stringify({
    studioId: me.id,
    transactionId: `WH-IT-${Date.now()}`,
    amount: 50000,
    content: `Thanh toan ${orderC.code}`,
    occurredAt: '2026-12-30T09:00:00Z',
  });
  const sign = (body: string) => createHmac('sha256', hookKey).update(body).digest('hex');
  const hookPost = (body: string, sig: string) => fetch(`${BASE}/v1/payment-webhook`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Payment-Signature': sig },
    body,
  });
  const badSig = await hookPost(hookBody, sign(hookBody + ' '));
  check('webhook sai chữ ký bị từ chối 401', badSig.status === 401 && (await badSig.json())?.code === 'invalid_signature',
    `HTTP ${badSig.status}`);
  const hookRes = await hookPost(hookBody, `sha256=${sign(hookBody)}`);
  const hookJson = await hookRes.json();
  check('webhook chữ ký đúng khớp đơn C',
    hookRes.status === 201 && hookJson?.duplicate === false && hookJson?.status === 'matched' && hookJson?.orderCode === orderC.code,
    `HTTP ${hookRes.status} ${JSON.stringify(hookJson)}`);
  const cHook = (await api.listSharePhotoOrders(shareId)).find(o => o.code === orderC.code)!;
  check('webhook đánh dấu đơn C đã nhận tiền, chuyển confirmed',
    cHook.paid === true && cHook.paidAmount === 50000 && cHook.status === 'confirmed' && cHook.history.length === 2 &&
      cHook.history[1]?.status === 'confirmed', JSON.stringify(cHook));
  const replayRes = await hookPost(hookBody, sign(hookBody));
  const replayJson = await replayRes.json();
  check('webhook phát lại idempotent: 200 duplicate, không đổi đơn',
    replayRes.status === 200 && replayJson?.duplicate === true && replayJson?.reason === 'already_imported',
    `HTTP ${replayRes.status} ${JSON.stringify(replayJson)}`);
  const cAgain = (await api.listSharePhotoOrders(shareId)).find(o => o.code === orderC.code)!;
  check('webhook phát lại không thêm lịch sử', cAgain.history.length === 2 && cAgain.paidAt === cHook.paidAt);
}

// Dùng tài khoản chính đang đăng nhập (c) làm studio để không tốn thêm lượt đăng ký
// (hạn 30 signup/15 phút theo IP mà cả bộ itest đã dùng hết). Quyền người ngoài
// được kiểm riêng trong backend/internal/api/booking_http_test.go.
async function bookingTests(owner: ApiClient) {
  console.log('\nĐặt lịch chụp & cọc VietQR');
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const studioEmail = (await owner.me()).email;
  const smtpPort = Number(process.env.ITEST_SMTP_PORT ?? 0);
  const mailOn = smtpPort !== 0 && (await newClient().authProviders()).email === true;
  const box = mailOn ? await openMailbox(smtpPort) : null;

  const def = await api.getBookingSettings();
  check('cấu hình đặt lịch mặc định trống', def.bankBin === '' && def.message === '', JSON.stringify(def));
  const basePkg = { name: 'Cưới căn bản', description: '2 giờ ngoài trời', durationMinutes: 120, price: 3000000, deposit: 500000, active: true };
  await expectError('gói có cọc chưa có ngân hàng bị từ chối', () => api.createBookingPackage(basePkg), 'invalid_input');
  const settings = { bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'NGUYEN VAN AN', message: 'Ghi mã yêu cầu khi chuyển khoản' };
  await expectError('BIN sai bị từ chối', () => api.putBookingSettings({ ...settings, bankBin: '12' }), 'invalid_input');
  const saved = await api.putBookingSettings(settings);
  check('lưu cấu hình nhận chuyển khoản', saved.bankBin === '970436' && saved.bankAccount === '0123456789' && !!saved.updatedAt);
  const pkg = await api.createBookingPackage(basePkg);
  const pkgFree = await api.createBookingPackage({ name: 'Chụp thử', description: '', durationMinutes: 30, price: 300000, deposit: 0, active: true });
  check('tạo gói dịch vụ', pkg.id !== '' && pkg.price === 3000000 && pkg.deposit === 500000 && pkgFree.deposit === 0);
  check('danh sách gói', (await api.listBookingPackages()).length === 2);

  const link = await api.createBookingLink({ title: 'Đặt lịch cưới', expiresInDays: 7 });
  check('tạo link đặt lịch trả token một lần',
    /^[A-Za-z0-9_-]{43}$/.test(link.token) && link.url === `${BASE}/book/${link.token}` && link.active && link.enabled,
    JSON.stringify({ id: link.id, url: link.url, tokenLen: link.token.length }));
  const links = await api.listBookingLinks();
  check('danh sách link không lộ token', links.length === 1 && links[0]?.id === link.id && !('token' in (links[0] as object)));

  const pageEn = await fetch(link.url, { headers: { 'Accept-Language': 'en-US,en;q=0.9' } });
  const htmlEn = await pageEn.text();
  const csp = pageEn.headers.get('content-security-policy') ?? '';
  check('trang đặt lịch en có CSP hash + Trusted Types',
    pageEn.status === 200 && pageEn.headers.get('content-language') === 'en' &&
      htmlEn.includes('<title>Book a photo session</title>') && htmlEn.includes('id="book-form"') &&
      /script-src 'sha256-/.test(csp) && csp.includes("require-trusted-types-for 'script'") &&
      !csp.includes('unsafe') && !/\.innerHTML\s*=/.test(htmlEn), csp);
  const pageVi = await fetch(link.url);
  const htmlVi = await pageVi.text();
  check('trang đặt lịch vi mặc định', pageVi.status === 200 && pageVi.headers.get('content-language') === 'vi' &&
    htmlVi.includes('<title>Đặt lịch chụp</title>') && htmlVi.includes('id="book-form"'));
  const infoRes = await fetch(`${link.url}/info`);
  const info = await infoRes.json();
  check('trang khách nhận gói đang bật + ngân hàng',
    infoRes.status === 200 && info.packages?.length === 2 && info.bank?.bin === '970436' && info.currency === 'VND',
    JSON.stringify(info));

  const desired = new Date(Date.now() + 10 * 86400000).toISOString().slice(0, 10);
  const postJson = (path: string, body: unknown) =>
    fetch(`${link.url}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const bad = await postJson('/requests', {
    idempotencyKey: 'itest-booking-bad', packageId: pkg.id,
    customer: { name: 'Lan', phone: '123' }, desiredDate: desired,
  });
  check('yêu cầu sai bị từ chối', bad.status === 400 && (await bad.json()).code === 'invalid_input');
  const payload = {
    idempotencyKey: 'itest-booking-0001', packageId: pkg.id,
    customer: { name: 'Cô dâu Lan', phone: '0900000001', email: 'lan@example.test', note: 'Chụp buổi sáng' },
    desiredDate: desired, desiredTime: '09:30',
  };
  const createRes = await postJson('/requests?lang=en', payload);
  const created = await createRes.json();
  const reqCode = String(created.request?.code ?? '');
  const payment = created.payment;
  check('khách gửi yêu cầu nhận mã + VietQR cọc',
    createRes.status === 201 && /^BK-[A-Z0-9]{8}$/.test(reqCode) && created.request?.status === 'pending' &&
      payment?.amount === 500000 && payment?.content === reqCode &&
      typeof payment?.vietQr === 'string' && payment.vietQr.startsWith('000201') && payment.vietQr.includes('5303704') &&
      payment.vietQr.includes('5802VN') && payment.vietQr.includes('5406500000') && payment.vietQr.includes(reqCode) &&
      payment?.qr?.size >= 21 && payment?.qr?.rows?.length === payment?.qr?.size,
    JSON.stringify({ status: createRes.status, created, payment: { ...payment, qr: payment?.qr?.size } }));
  const crcBody = String(payment?.vietQr ?? '').slice(0, -4);
  let crc = 0xffff;
  for (let i = 0; i < crcBody.length; i++) {
    crc ^= crcBody.charCodeAt(i) << 8;
    for (let b = 0; b < 8; b++) crc = (crc & 0x8000) ? ((crc << 1) ^ 0x1021) & 0xffff : (crc << 1) & 0xffff;
  }
  check('CRC16-CCITT trong VietQR khớp', String(payment?.vietQr ?? '').slice(-4) === crc.toString(16).toUpperCase().padStart(4, '0'));
  if (box) {
    const cust = decodeMail(await box.wait('lan@example.test', 1));
    const studio = decodeMail(await box.wait(studioEmail, 1));
    check('email xác nhận yêu cầu đặt lịch tiếng Anh + báo studio',
      cust.subject.includes(`Booking request ${reqCode} received`) && cust.text.includes(reqCode) &&
        cust.text.includes('500,000 VND') && cust.text.includes('VietQR (EMVCo):') && cust.html.includes('lang="en"') &&
        studio.subject.includes(`Yêu cầu đặt lịch mới ${reqCode}`) && studio.text.includes('Cô dâu Lan') &&
        studio.text.includes('Cưới căn bản'),
      JSON.stringify({ cust: cust.subject, studio: studio.subject }));
  }
  const replayRes = await postJson('/requests', payload);
  const replayed = await replayRes.json();
  check('gửi lại cùng khoá không tạo yêu cầu mới', replayRes.status === 200 && replayed.request?.code === reqCode);
  const lookupRes = await fetch(`${link.url}/requests/${reqCode}`);
  const lookup = await lookupRes.json();
  check('khách tra cứu trạng thái bằng mã', lookupRes.status === 200 && lookup.request?.code === reqCode && lookup.payment?.amount === 500000);
  const freeRes = await postJson('/requests', {
    idempotencyKey: 'itest-booking-free01', packageId: pkgFree.id,
    customer: { name: 'Minh', phone: '0912345678' }, desiredDate: desired,
  });
  const freeBody = await freeRes.json();
  check('gói không cọc không có VietQR', freeRes.status === 201 && !!freeBody.request?.code && !('payment' in freeBody), JSON.stringify(freeBody));
  if (box) await box.wait(studioEmail, 2);

  const reqs = await api.listBookingRequests();
  const mine = reqs.find(r => r.code === reqCode);
  check('studio thấy yêu cầu kèm liên hệ + gói + giờ',
    reqs.length === 2 && mine?.customer?.name === 'Cô dâu Lan' && mine?.customer?.phone === '0900000001' &&
      mine?.packageName === 'Cưới căn bản' && mine?.desiredDate === desired && mine?.desiredTime === '09:30' &&
      mine?.deposit === 500000 && mine?.depositPaid === false,
    JSON.stringify(reqs));
  await expectError('không nhảy cóc pending→completed', () => api.setBookingRequestStatus(mine!.id, 'completed'), 'booking_state');
  const conf = await api.setBookingRequestStatus(mine!.id, 'confirmed');
  if (box) await box.wait('lan@example.test', 2);
  const confAgain = await api.setBookingRequestStatus(mine!.id, 'confirmed');
  check('xác nhận yêu cầu idempotent', conf.status === 'confirmed' && confAgain.history.length === conf.history.length);
  const paid = await api.setBookingRequestDeposit(mine!.id, true, 'FT-ITEST-1');
  if (box) await box.wait('lan@example.test', 3);
  const paidAgain = await api.setBookingRequestDeposit(mine!.id, true, 'FT-ITEST-1');
  check('xác nhận cọc thủ công, giữ thời điểm',
    paid.depositPaid === true && !!paid.depositPaidAt && paid.depositReference === 'FT-ITEST-1' &&
      paidAgain.depositPaidAt === paid.depositPaidAt, JSON.stringify([paid.depositPaidAt, paidAgain.depositPaidAt]));

  const conv = await api.convertBookingRequest(mine!.id);
  check('tạo khách + buổi chụp từ yêu cầu',
    conv.created === true && conv.client.ID !== '' && conv.session.ID !== '' &&
      conv.request.clientId === conv.client.ID && conv.request.sessionId === conv.session.ID &&
      conv.client.Name === 'Cô dâu Lan' && conv.client.Phone === '0900000001' && conv.client.Email === 'lan@example.test' &&
      conv.session.ClientID === conv.client.ID && conv.session.ClientName === 'Cô dâu Lan' &&
      new Date(conv.session.StartedAt).toISOString().startsWith(`${desired}T09:30`), JSON.stringify(conv));
  const conv2 = await api.convertBookingRequest(mine!.id);
  check('bấm tạo lần hai không nhân bản',
    conv2.created === false && conv2.client.ID === conv.client.ID && conv2.session.ID === conv.session.ID &&
      conv2.request.clientId === conv.client.ID, JSON.stringify({ created: conv2.created, client: conv2.client?.ID, session: conv2.session?.ID }));

  const bookClient = await owner.getClient(conv.client.ID);
  const clientSessions = await owner.listClientSessions(conv.client.ID);
  const linkedSession = clientSessions.sessions.find(s => s.ID === conv.session.ID);
  check('sổ khách hàng có khách và buổi chụp liên kết',
    bookClient.Name === 'Cô dâu Lan' && bookClient.Phone === '0900000001' && bookClient.Email === 'lan@example.test' &&
      !!linkedSession && linkedSession.ClientID === conv.client.ID && linkedSession.ClientName === 'Cô dâu Lan' &&
      new Date(linkedSession.StartedAt).toISOString().startsWith(`${desired}T09:30`) && clientSessions.sessions.length === 1,
    JSON.stringify({ bookClient, clientSessions }));
  const allSessions = await owner.listSessions();
  check('danh sách buổi chụp có buổi mới gắn khách',
    allSessions.sessions.some(s => s.ID === conv.session.ID && s.ClientID === conv.client.ID));

  const cancelled = await api.setBookingRequestStatus(mine!.id, 'cancelled');
  if (box) await box.wait('lan@example.test', 4);
  check('huỷ yêu cầu giữ liên kết khách/buổi',
    cancelled.status === 'cancelled' && cancelled.clientId === conv.client.ID && cancelled.sessionId === conv.session.ID);
  const stillSessions = await owner.listClientSessions(conv.client.ID);
  check('huỷ yêu cầu không xoá khách/buổi',
    stillSessions.sessions.some(s => s.ID === conv.session.ID) && (await owner.getClient(conv.client.ID)).ID === conv.client.ID);
  const guestAfterCancel = await (await fetch(`${link.url}/requests/${reqCode}`)).json();
  check('khách thấy yêu cầu đã huỷ, bỏ mã QR', guestAfterCancel.request?.status === 'cancelled' && !('payment' in guestAfterCancel));
  if (box) {
    await new Promise(r => setTimeout(r, 300));
    const last = decodeMail(await box.wait('lan@example.test', 4));
    check('yêu cầu lặp lại không gửi trùng thư; studio chỉ nhận thư yêu cầu mới',
      box.count('lan@example.test') === 4 && box.count(studioEmail) === 2 &&
        last.subject.includes(`Yêu cầu đặt lịch ${reqCode} đã bị huỷ`),
      JSON.stringify({ lan: box.count('lan@example.test'), studio: box.count(studioEmail), subject: last.subject }));
    box.close();
  }

  await api.revokeBookingLink(link.id);
  const deadPage = await fetch(link.url, { headers: { Accept: 'text/html', 'Accept-Language': 'en-US' } });
  const deadPageBody = await deadPage.text();
  const wrongPage = await fetch(`${BASE}/book/rac`, { headers: { Accept: 'text/html', 'Accept-Language': 'en-US' } });
  const wrongBody = await wrongPage.text();
  const deadInfo = await fetch(`${link.url}/info`);
  const wrongInfo = await fetch(`${BASE}/book/rac/info`);
  const deadInfoBody = await deadInfo.text();
  const wrongInfoBody = await wrongInfo.text();
  check('link thu hồi 404 như link sai (trang + API)',
    deadPage.status === 404 && wrongPage.status === 404 && deadPageBody === wrongBody &&
      deadInfo.status === 404 && wrongInfo.status === 404 && deadInfoBody === wrongInfoBody,
    `HTML ${deadPage.status}/${wrongPage.status}, API ${deadInfo.status}/${wrongInfo.status}`);
  const deadCreate = await postJson('/requests', {
    idempotencyKey: 'itest-booking-dead', packageId: pkg.id,
    customer: { name: 'Lan', phone: '0900000001' }, desiredDate: desired,
  });
  check('link thu hồi không nhận yêu cầu mới', deadCreate.status === 404);
  check('chủ vẫn đọc yêu cầu sau khi thu hồi link', (await api.listBookingRequests()).some(r => r.code === reqCode));

  const link2 = await api.createBookingLink({ title: 'Link tắt', expiresInDays: 7 });
  const off = await api.updateBookingLink(link2.id, { enabled: false });
  const offInfo = await fetch(`${link2.url}/info`);
  const offPage = await fetch(link2.url, { headers: { Accept: 'text/html', 'Accept-Language': 'en-US' } });
  const offBody = await offPage.text();
  check('link tắt 404 như link sai', off.enabled === false && off.active === false && offInfo.status === 404 && offPage.status === 404 && offBody === wrongBody);
  const on = await api.updateBookingLink(link2.id, { enabled: true });
  check('bật lại link hoạt động', on.enabled === true && on.active === true);
  await api.updateBookingPackage(pkgFree.id, { name: 'Chụp thử', description: '', durationMinutes: 30, price: 300000, deposit: 0, active: false });
  const info2 = await (await fetch(`${link2.url}/info`)).json();
  check('gói đang tắt không hiện trên trang khách', info2.packages?.length === 1 && info2.packages[0]?.id === pkg.id, JSON.stringify(info2.packages));
  await api.revokeBookingLink(link2.id);
}

async function studioReportTests(owner: ApiClient, other: ApiClient) {
  console.log('\nBáo cáo doanh thu');
  const api = createFeaturesApi((m, p, b) => owner.request(m, p, b));
  const otherApi = createFeaturesApi((m, p, b) => other.request(m, p, b));
  const ownerId = (await owner.me()).id;

  // Đặt lịch cho đúng studio đã có đơn ảnh: một yêu cầu đã cọc còn mở, một chờ
  // chưa cọc, một đã huỷ.
  await api.putBookingSettings({ bankBin: '970436', bankAccount: '0123456789', bankAccountName: 'NGUYEN VAN AN', message: 'Ghi mã yêu cầu' });
  const pkg = await api.createBookingPackage({ name: 'Cưới báo cáo', description: '', durationMinutes: 120, price: 3000000, deposit: 500000, active: true });
  const link = await api.createBookingLink({ title: 'Báo cáo', expiresInDays: 7 });
  const desired = new Date(Date.now() + 10 * 86400000).toISOString().slice(0, 10);
  const postJson = (path: string, body: unknown) =>
    fetch(`${link.url}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const mk = async (key: string, name: string) => {
    const res = await postJson('/requests', { idempotencyKey: key, packageId: pkg.id, customer: { name, phone: '0900000003' }, desiredDate: desired });
    const json = await res.json();
    // Phản hồi khách không kèm id nội bộ: lấy id từ danh sách phía studio.
    return String(json.request?.code ?? '');
  };
  const codeConfirmed = await mk('itest-report-bk-0001', 'Khách Đã Cọc');
  const codePending = await mk('itest-report-bk-0002', 'Khách Chờ');
  const codeCancelled = await mk('itest-report-bk-0003', 'Khách Huỷ');
  const reqs = await api.listBookingRequests();
  const idOfCode = (code: string) => reqs.find(r => r.code === code)?.id ?? '';
  const idConfirmed = idOfCode(codeConfirmed);
  const idCancelled = idOfCode(codeCancelled);
  if (!idConfirmed || !idOfCode(codePending) || !idCancelled) throw new Error('không tạo được yêu cầu đặt lịch cho báo cáo');
  await api.setBookingRequestStatus(idConfirmed, 'confirmed');
  await api.setBookingRequestDeposit(idConfirmed, true, 'FT-REPORT-1');
  await api.setBookingRequestStatus(idCancelled, 'cancelled');

  const now = new Date();
  const from = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() - 1)).toISOString().slice(0, 10);
  const to = now.toISOString().slice(0, 10);
  const rep = await api.getStudioReport(ownerId, { from, to, groupBy: 'day' });

  // Dữ liệu đơn do photoOrderTests/photoPaymentTests tạo cho studio này: đơn gốc
  // 105.000 trả thủ công; A nhận 100.000 cho đơn 80.000; B nhận 25.000/50.000;
  // C chưa trả (hoặc đã nhận 50.000 nếu webhook được bật).
  const hookPaid = !!process.env.PAYMENT_WEBHOOK_KEY;
  const revenue = 105000 + 100000 + 25000 + (hookPaid ? 50000 : 0);
  const revenueOrders = 3 + (hookPaid ? 1 : 0);
  check('báo cáo doanh thu đơn khớp đơn đã tạo + đối soát',
    rep.from === `${from}T00:00:00Z` && rep.to === `${new Date(Date.parse(`${to}T00:00:00Z`) + 86400000).toISOString().slice(0, 10)}T00:00:00Z` &&
      rep.timezone === 'UTC' && rep.currency === 'VND' && rep.groupBy === 'day' && !!rep.generatedAt &&
      rep.summary.revenueReceived === revenue && rep.summary.revenueOrders === revenueOrders &&
      rep.summary.newOrders === 4 && rep.summary.newOrderValue === 285000 && rep.summary.avgOrderValue === 71250 &&
      rep.summary.unpaidOrders === (hookPaid ? 1 : 2) && rep.summary.unpaidNotPaid === (hookPaid ? 0 : 1) &&
      rep.summary.unpaidPartial === 1 && rep.summary.amountDue === (hookPaid ? 25000 : 75000),
    JSON.stringify(rep.summary));
  check('báo cáo đặt lịch: cọc đã nhận, trạng thái, giá trị dự kiến còn lại',
    rep.summary.depositsCount === 1 && rep.summary.depositsReceived === 500000 &&
      rep.summary.bookingRequests === 3 && rep.summary.bookingExpectedRemaining === 5500000 &&
      rep.bookings.byStatus.pending === 1 && rep.bookings.byStatus.confirmed === 1 &&
      rep.bookings.byStatus.cancelled === 1 && rep.bookings.byStatus.completed === 0 &&
      rep.bookings.deposits.count === 1 && rep.bookings.deposits.amount === 500000 &&
      rep.bookings.expectedRemaining === 5500000,
    JSON.stringify(rep.bookings));
  check('báo cáo theo cỡ in/dịch vụ/gói (bản chụp)',
    rep.bySize.length === 2 && rep.bySize[0]?.key === '10x15' && rep.bySize[0]?.quantity === 4 && rep.bySize[0]?.amount === 60000 &&
      rep.bySize[1]?.key === '13x18' && rep.bySize[1]?.quantity === 1 && rep.bySize[1]?.amount === 25000 &&
      rep.byService.length === 2 && rep.byService.find(s => s.kind === 'print')?.amount === 85000 &&
      rep.byService.find(s => s.kind === 'digital')?.amount === 200000 &&
      rep.byPackage.length === 1 && rep.byPackage[0]?.name === 'Cưới báo cáo' &&
      rep.byPackage[0]?.requests === 2 && rep.byPackage[0]?.value === 6000000,
    JSON.stringify({ bySize: rep.bySize, byService: rep.byService, byPackage: rep.byPackage }));
  const seriesRevenue = rep.series.reduce((n, b) => n + b.revenue, 0);
  const seriesOrders = rep.series.reduce((n, b) => n + b.newOrders, 0);
  const seriesDeposits = rep.series.reduce((n, b) => n + b.deposits, 0);
  check('chuỗi theo ngày: đủ 2 bucket và cộng đúng tổng',
    rep.series.length === 2 && rep.series[0]?.bucket === from && rep.series[1]?.bucket === to &&
      seriesRevenue === revenue && seriesOrders === 4 && seriesDeposits === 500000,
    JSON.stringify(rep.series));
  check('báo cáo không lộ email/SĐT khách',
    !JSON.stringify(rep).includes('090000000') && !JSON.stringify(rep).includes('@example.test'));

  await expectError('báo cáo: from sau to bị từ chối', () => api.getStudioReport(ownerId, { from: to, to: '2020-01-01' }), 'invalid_input');
  await expectError('báo cáo: kỳ quá 366 ngày bị từ chối', () => api.getStudioReport(ownerId, { from: '2020-01-01', to: '2026-12-31' }), 'invalid_input');
  await expectError('người ngoài không xem được báo cáo studio', () => otherApi.getStudioReport(ownerId, { from, to, groupBy: 'day' }), 'not_found');

  const csvSrc = owner.studioReportCsvSource(ownerId, { from, to, groupBy: 'day' });
  const csvRes = await fetch(csvSrc.url, { headers: csvSrc.headers });
  const csvBuf = Buffer.from(await csvRes.arrayBuffer());
  const csvText = csvBuf.toString('utf8');
  check('tải CSV báo cáo cùng bộ lọc: BOM, tiếng Việt, số nguyên',
    csvRes.status === 200 && csvRes.headers.get('content-type') === 'text/csv; charset=utf-8' &&
      csvBuf[0] === 0xef && csvBuf[1] === 0xbb && csvBuf[2] === 0xbf &&
      csvText.includes('Nhóm,Mục,Kỳ,Số lượng,Số tiền (VND)') &&
      csvText.includes(`Tổng quan,Doanh thu đã thu,,${revenueOrders},${revenue}`) &&
      csvText.includes('Theo cỡ in,') && csvText.includes('Theo gói,Cưới báo cáo,,2,6000000') &&
      !csvText.includes('090000000') && !csvText.includes('@example.test'),
    `HTTP ${csvRes.status} ${csvText.slice(0, 160)}`);
  const csvOther = other.studioReportCsvSource(ownerId, { from, to, groupBy: 'day' });
  const csvOtherRes = await fetch(csvOther.url, { headers: csvOther.headers });
  check('người ngoài không tải được CSV báo cáo studio (404)', csvOtherRes.status === 404, `HTTP ${csvOtherRes.status}`);
  await csvOtherRes.body?.cancel();
  await api.revokeBookingLink(link.id);
}

async function main() {
  console.log(`Kiểm thử tích hợp ApiClient với ${BASE}\n`);

  // --- xác thực ---
  console.log('Xác thực');
  const c = newClient();
  const email = uniqueEmail();

  const signUp = await c.signUp(email, 'mat-khau-du-dai-12', 'Người Dùng');
  check('đăng ký trả về token và user', !!signUp.token && !!signUp.user.id);
  check('token được lưu vào client', c.tokens.get() === signUp.token);
  check('email chuẩn hoá chữ thường', signUp.user.email === email.toLowerCase());

  const me = await c.me();
  check('/v1/me trả đúng người dùng', me.id === signUp.user.id);

  await expectError(
    'sai mật khẩu trả unauthorized',
    () => newClient().signIn(email, 'sai-mat-khau-dai'),
    'unauthorized',
  );
  await expectError(
    'email chưa đăng ký cũng trả unauthorized',
    () => newClient().signIn(uniqueEmail(), 'mat-khau-du-dai-12'),
    'unauthorized',
  );
  await expectError(
    'mật khẩu quá ngắn bị từ chối',
    () => newClient().signUp(uniqueEmail(), 'ngan', 'X'),
    'invalid_input',
  );
  await expectError(
    'email trùng bị từ chối',
    () => newClient().signUp(email, 'mat-khau-du-dai-12'),
    'conflict',
  );
  await expectError(
    'OIDC thiếu nonce bị từ chối',
    () =>
      newClient().signInWithOIDC({ provider: 'google', idToken: 'gia.mao', nonce: '' }),
    'invalid_input',
  );

  const providers = await newClient().authProviders();
  check('hỏi được phương thức đăng nhập khi chưa có token', providers.password === true);
  for (const p of ['apple', 'google'] as const) {
    if (providers[p]) continue;
    await expectError(
      `${p} chưa cấu hình trả not_configured, không phải lỗi máy chủ`,
      () => newClient().signInWithOIDC({ provider: p, idToken: 'gia.mao', nonce: 'n' }),
      'not_configured',
    );
  }

  // --- xác thực hai lớp ---
  await totpTests();

  // --- quên mật khẩu, xác minh email ---
  await recoveryTests(providers.email === true);

  // --- buổi chụp và đồng bộ ---
  console.log('\nBuổi chụp và đồng bộ');
  const session = await c.createSession('Kiểm thử tích hợp', 'Khách');
  check('tạo buổi chụp trả về id', !!session.ID);
  check('id là UUID v7', /^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-/.test(session.ID));

  const second = await c.createSession('Buổi thứ hai');
  const page1 = await c.listSessions({ limit: 1 });
  check('danh sách: mới nhất trước', page1.sessions[0]?.ID === second.ID);
  check('danh sách: còn trang sau', page1.nextBefore !== '');
  const page2 = await c.listSessions({ limit: 1, before: page1.nextBefore });
  check('danh sách: trang sau đúng buổi chụp cũ hơn', page2.sessions[0]?.ID === session.ID);
  // Trang cuối vừa khít thì server vẫn đưa con trỏ (nó không đếm trước), và lượt
  // kế tiếp phải rỗng. Client không được quay vòng ở đó.
  const last = page2.nextBefore
    ? await c.listSessions({ limit: 1, before: page2.nextBefore })
    : { sessions: [], nextBefore: '' };
  check('danh sách: hết thì con trỏ rỗng', last.sessions.length === 0 && last.nextBefore === '');

  const batch1 = await c.batchImages(session.ID, shots(1, 40));
  check('đẩy 40 ảnh: created=40', batch1.created === 40, `created=${batch1.created}`);
  check('trả về ánh xạ clientId -> id', Object.keys(batch1.ids).length === 40);

  const counted = (await c.listSessions()).sessions.find(s => s.ID === session.ID);
  check('danh sách đếm đúng số ảnh', counted?.ShotCount === 40, `${counted?.ShotCount}`);

  const batch2 = await c.batchImages(session.ID, shots(1, 40));
  check('gửi lại y hệt là no-op', batch2.created === 0 && batch2.updated === 0);
  check(
    'retry mù KHÔNG đẩy revision lên',
    batch2.revision === batch1.revision,
    `${batch1.revision} -> ${batch2.revision}`,
  );

  // Đồng bộ delta qua nhiều trang, dùng đúng hàm mà app sẽ dùng.
  const pull = await pullAllChanges(c, session.ID, 0, { limit: 7 });
  check('kéo hết delta: đủ 40 ảnh', pull.images.length === 40, `nhận ${pull.images.length}`);
  check('phân trang chạy nhiều vòng', pull.rounds > 1, `${pull.rounds} vòng`);
  const ids = new Set(pull.images.map(i => i.id));
  check('không bản ghi nào lặp lại', ids.size === 40, `${ids.size} id duy nhất`);
  check(
    'ảnh mới chưa có asset (vẫn trên thẻ)',
    pull.images.every(i => !i.assets || Object.keys(i.assets).length === 0),
  );

  const empty = await pullAllChanges(c, session.ID, pull.revision);
  check('đồng bộ lần hai không kéo lại gì', empty.images.length === 0 && empty.edits.length === 0);

  // --- chỉnh sửa ---
  console.log('\nChỉnh sửa');
  const firstId = batch1.ids['S1_00000']!;
  const edit = await c.putEdit(firstId, {
    rating: 5,
    flagged: true,
    rejected: false,
    deviceId: 'itest',
    overrides: { exposure: 0.2, toneCurve: [[0, 0], [0.5, 0.65], [1, 1]] },
  });
  check('ghi chỉnh sửa trả về bản ghi', edit.imageId === firstId && edit.rating === 5);

  const afterEdit = await pullAllChanges(c, session.ID, empty.revision);
  check('chỉnh sửa xuất hiện trong delta', afterEdit.edits.length === 1);
  check('overrides đi qua nguyên vẹn', afterEdit.edits[0]?.overrides?.exposure === 0.2);
  check(
    'đường cong trong overrides đi qua nguyên vẹn',
    Array.isArray(afterEdit.edits[0]?.overrides?.toneCurve) && (afterEdit.edits[0]!.overrides!.toneCurve as unknown[]).length === 3,
  );

  // Đúng lỗi mất dữ liệu từng có: mở lại buổi chụp rồi chỉ gắn cờ.
  const reopened = new SessionSync(c, session.ID);
  await reopened.putEdit(firstId, { flagged: false });
  const kept = reopened.getSnapshot().edits.get(firstId);
  check('đổi cờ giữ nguyên điểm và override', kept?.rating === 5 && kept.overrides?.exposure === 0.2);

  // --- máy ảnh ---
  console.log('\nMáy ảnh');
  const cam = await c.registerCamera({
    manufacturer: 'Nikon', model: 'Z 8', firmware: '2.10', transport: 'wifi', capabilities: ['remoteShutter'],
  });
  check('đăng ký máy ảnh trả về id', !!cam.ID && cam.Model === 'Z 8', JSON.stringify(cam));
  const again = await c.registerCamera({ manufacturer: 'Nikon', model: 'Z 8', transport: 'usb' });
  check('cắm lại cùng thân máy không sinh id mới', again.ID === cam.ID);
  check('đường truyền theo lần gần nhất', again.Transport === 'usb', again.Transport);
  const tagged = (clientId: string, cameraId: string) => [{ ...shots(7, 1)[0]!, clientId, cameraId }];
  await expectError(
    'ảnh gắn máy ảnh không có thật bị từ chối',
    () => c.batchImages(session.ID, tagged('BOGUS', '00000000-0000-0000-0000-000000000000')),
    'invalid_input',
  );
  await expectError('id của SDK không phải id máy ảnh', () => c.batchImages(session.ID, tagged('SDK', 'cam-1')), 'invalid_input');

  const withExif = { ...shots(1, 1)[0]!, exif: { iso: 400, aperture: 'f/2.8' }, cameraId: cam.ID };
  const exifBatch = await c.batchImages(session.ID, [withExif]);
  check('EXIF tới sau được tính là cập nhật', exifBatch.updated === 1, `${exifBatch.updated}`);
  await reopened.sync();
  const exifImage = reopened.getSnapshot().images.find(i => i.id === firstId);
  check('EXIF đi qua nguyên vẹn', exifImage?.exif?.iso === 400 && exifImage.cameraId === cam.ID);

  // --- preset ---
  console.log('\nPreset');
  const cube = ['TITLE "itest"', 'LUT_3D_SIZE 2'];
  for (const b of [0, 1]) for (const g of [0, 1]) for (const r of [0, 1]) cube.push(`${r} ${g} ${b}`);
  const preset = await c.createPreset('Thử nghiệm', cube.join('\n'));
  check('nhập .cube trả về preset', !!preset.id && preset.name === 'Thử nghiệm');
  await expectError('.cube hỏng bị từ chối', () => c.createPreset('Hỏng', 'xin chào'), 'invalid_input');
  const lut = await c.presetLutDataUri(preset.id);
  const png = Buffer.from(lut.split(',')[1]!, 'base64');
  check('LUT là PNG 512x512', png.readUInt32BE(16) === 512 && png.readUInt32BE(20) === 512);
  await c.renamePreset(preset.id, 'Tên mới');
  check('đổi tên preset', (await c.listPresets()).some(p => p.id === preset.id && p.name === 'Tên mới'));
  await reopened.putEdit(firstId, { presetId: preset.id, overrides: { amount: 0.5 } });
  check('gắn preset cho ảnh', reopened.getSnapshot().edits.get(firstId)?.presetId === preset.id);
  await expectError(
    'preset không tồn tại bị từ chối là invalid_input',
    () => c.putEdit(firstId, { presetId: 'khong-co', rating: 0, flagged: false, rejected: false }),
    'invalid_input',
  );
  await c.deletePreset(preset.id);
  check('xoá preset', !(await c.listPresets()).some(p => p.id === preset.id));
  await reopened.putEdit(firstId, { rating: 4 });
  check(
    'ảnh dùng preset đã xoá vẫn chấm sao được',
    reopened.getSnapshot().edits.get(firstId)?.rating === 4,
    reopened.getSnapshot().editError?.message,
  );

  // --- sidecar XMP ---
  console.log('\nSidecar XMP');
  const xmp = c.sessionXmpSource(session.ID, true);
  const packed = await fetch(xmp.url, { headers: xmp.headers });
  const zipBytes = Buffer.from(await packed.arrayBuffer());
  check('gói XMP tải được bằng địa chỉ client dựng', packed.status === 200 && zipBytes.toString('latin1', 0, 2) === 'PK', `HTTP ${packed.status}`);
  check('thiếu token thì bị từ chối', (await fetch(xmp.url)).status === 401);

  // --- bảng ghép ảnh ---
  console.log('\nBảng ghép ảnh');
  const sheetSrc = c.contactSheetSource(session.ID, { cols: 4, cell: 200, page: 1 });
  const sheetRes = await fetch(sheetSrc.url, { headers: sheetSrc.headers });
  if (sheetRes.status === 501) {
    skip('bảng ghép ảnh: máy chủ chưa bật lưu trữ managed');
  } else {
    const sheetBytes = Buffer.from(await sheetRes.arrayBuffer());
    const sheetSize = jpegSize(sheetBytes);
    check(
      'bảng ghép tải được là JPEG',
      sheetRes.status === 200 && sheetRes.headers.get('content-type') === 'image/jpeg' && sheetSize !== null && sheetSize.width > 0,
      `HTTP ${sheetRes.status}, ${sheetSize?.width}x${sheetSize?.height}`,
    );
    check('bảng ghép: thiếu token thì bị từ chối', (await fetch(sheetSrc.url)).status === 401);
    const sheetClamped = await fetch(
      c.contactSheetSource(session.ID, { cols: 99, cell: 10, page: 0 }).url,
      { headers: sheetSrc.headers },
    );
    check('bảng ghép: client kẹp tham số nên server nhận', sheetClamped.status === 200, `HTTP ${sheetClamped.status}`);
    const sheetBad = await fetch(`${BASE}/v1/sessions/${session.ID}/contact-sheet?cols=99`, {
      headers: sheetSrc.headers,
    });
    check('bảng ghép: tham số ngoài khoảng bị từ chối', sheetBad.status === 400, `HTTP ${sheetBad.status}`);
  }

  // Preset tự lưu: chỉ có bộ chỉnh màu, không có LUT.
  const own = await c.createBasicPreset('Cưới ấm', { exposure: 1.5, temperature: 0.35 });
  check('lưu bộ chỉnh màu thành preset', !!own.id && own.basic?.exposure === 1.5, JSON.stringify(own));
  await expectError('tên preset rỗng bị từ chối', () => c.createBasicPreset('   ', { exposure: 1 }), 'invalid_input');
  const presetStore = new PresetStore(c);
  await presetStore.reload();
  const listed = presetStore.getSnapshot();
  check(
    'danh sách trả lại nguyên bộ chỉnh màu, không lỗi LUT',
    listed.error === null && listed.presets.find(p => p.id === own.id)?.basic?.temperature === 0.35,
    JSON.stringify(listed),
  );
  await c.renamePreset(own.id, 'Cưới ấm 2');
  const renamedOwn = (await c.listPresets()).find(p => p.id === own.id);
  check('đổi tên không làm mất bộ chỉnh màu', renamedOwn?.name === 'Cưới ấm 2' && renamedOwn.basic?.exposure === 1.5);

  // Preset có đường cong tông màu, kể cả chỉ có đường cong.
  const curvePreset = await c.createBasicPreset('Đường cong', { exposure: 0.2 }, {
    toneCurve: [[0, 0], [0.5, 0.65], [1, 1]],
    toneCurveRed: [[0, 0.05], [1, 0.95]],
  });
  check(
    'lưu preset có đường cong',
    !!curvePreset.id && curvePreset.toneCurve?.length === 3 && curvePreset.toneCurveRed?.length === 2,
    JSON.stringify(curvePreset),
  );
  const curveOnly = await c.createBasicPreset('Chỉ cong', {}, { toneCurveBlue: [[0, 0], [0.4, 0.6], [1, 1]] });
  check('preset chỉ có đường cong', !!curveOnly.id && curveOnly.toneCurveBlue?.length === 3, JSON.stringify(curveOnly));
  await expectError('đường cong một điểm bị từ chối', () => c.createBasicPreset('Hỏng', { exposure: 0.1 }, { toneCurve: [[0, 0]] }), 'invalid_input');
  const listedCurve = (await c.listPresets()).find(p => p.id === curvePreset.id);
  check('danh sách giữ đường cong', listedCurve?.toneCurve?.[1]?.[1] === 0.65 && listedCurve?.toneCurveRed?.length === 2);
  await c.renamePreset(curvePreset.id, 'Đường cong 2');
  const renamedCurve = (await c.listPresets()).find(p => p.id === curvePreset.id);
  check('đổi tên giữ đường cong', renamedCurve?.name === 'Đường cong 2' && renamedCurve?.toneCurve?.length === 3);
  await c.deletePreset(curvePreset.id);
  await c.deletePreset(curveOnly.id);

  // --- khớp màu theo ảnh mẫu ---
  console.log('\nKhớp màu theo ảnh mẫu');
  {
    const srcBytes = readFileSync(new URL('./public/shot-00.jpg', import.meta.url).pathname);
    const refBytes = readFileSync(new URL('./public/shot-05.jpg', import.meta.url).pathname);
    const srcB64 = srcBytes.toString('base64');
    const refB64 = refBytes.toString('base64');
    const look = await c.createReferenceLookPreset({
      name: 'Khớp màu itest',
      sourceImageBase64: srcB64,
      referenceImageBase64: refB64,
      strength: 0.8,
    });
    check(
      'khớp màu tạo preset LUT',
      !!look.preset.id && look.preset.name === 'Khớp màu itest' && !look.preset.basic,
      JSON.stringify(look),
    );
    check(
      'tóm tắt độ lệch màu trước/sau',
      Number.isFinite(look.metrics.before) && Number.isFinite(look.metrics.after) && look.metrics.after < look.metrics.before,
      JSON.stringify(look.metrics),
    );
    check('preset khớp màu có trong danh sách', (await c.listPresets()).some(p => p.id === look.preset.id && p.name === 'Khớp màu itest'));
    const lookLut = Buffer.from((await c.presetLutDataUri(look.preset.id)).split(',')[1]!, 'base64');
    check('LUT khớp màu là PNG 512x512', lookLut.readUInt32BE(16) === 512 && lookLut.readUInt32BE(20) === 512);
    await reopened.putEdit(firstId, { presetId: look.preset.id, overrides: { amount: 1 } });
    check('áp preset khớp màu cho ảnh', reopened.getSnapshot().edits.get(firstId)?.presetId === look.preset.id);

    const identity = await c.createReferenceLookPreset({
      name: 'Khớp màu cường độ 0',
      sourceImageBase64: srcB64,
      referenceImageBase64: refB64,
      strength: 0,
    });
    check(
      'cường độ 0 không đổi màu',
      identity.metrics.before === identity.metrics.after && identity.metrics.reduced === 0,
      JSON.stringify(identity.metrics),
    );
    await expectError(
      'ảnh khớp màu hỏng bị từ chối rõ',
      () => c.createReferenceLookPreset({ name: 'Hỏng', sourceImageBase64: srcB64, referenceImageBase64: 'khong-phai-anh', strength: 0.5 }),
      'invalid_input',
    );
    const stranger = newClient();
    await stranger.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
    check('người khác không thấy preset khớp màu', (await stranger.listPresets()).every(p => p.id !== look.preset.id));
    await expectError('người khác không lấy được LUT khớp màu', () => stranger.presetLutDataUri(look.preset.id), 'not_found');
    await c.deletePreset(identity.preset.id);
    await c.deletePreset(look.preset.id);
  }

  const beforeAsset = await pullAllChanges(c, session.ID, afterEdit.revision);

  // --- asset ---
  console.log('\nAsset');
  await expectError(
    'đang chọn chỉ lưu trên máy thì không cấp link tải lên',
    () => c.requestUpload(firstId, { tier: 'preview', byteSize: 10 }),
    'invalid_input',
  );
  const managed = await codeOf(c.selectStorage('managed'));
  let cursor = beforeAsset.revision;
  if (managed) {
    skip(`tải file thật: máy chủ chưa bật lưu trữ managed (${managed})`);
  } else {
    const bytes = Buffer.alloc(300_000, 7);
    const ticket = await c.requestUpload(firstId, { tier: 'preview', byteSize: bytes.length });
    const put = await fetch(ticket.url, {
      method: ticket.method,
      headers: ticket.headers,
      body: new Uint8Array(bytes),
    });
    check('tải lên thẳng nơi lưu trữ bằng presigned URL', put.ok, `HTTP ${put.status}`);

    // Khai sai kích thước: server phải hỏi nơi lưu trữ chứ không tin client.
    const confirm = { tier: 'preview' as const, storageKey: ticket.storageKey, byteSize: 1, width: 2048, height: 1365 };
    await c.confirmAsset(firstId, confirm);
    const usedOnce = (await c.storageUsage()).usedBytes;
    check('dung lượng tính theo kích thước THẬT', usedOnce === bytes.length, `${usedOnce}`);
    await c.confirmAsset(firstId, confirm);
    check('xác nhận lại không tính hai lần', (await c.storageUsage()).usedBytes === usedOnce);

    const afterAsset = await pullAllChanges(c, session.ID, cursor);
    cursor = afterAsset.revision;
    const withAsset = afterAsset.images.find(i => i.id === firstId);
    check('asset xuất hiện trong delta', withAsset?.assets?.preview?.byteSize === bytes.length);
    check('kích thước ảnh đúng', withAsset?.assets?.preview?.width === 2048);

    const down = await c.downloadUrl(firstId, 'preview');
    const got = Buffer.from(await (await fetch(down.url, { headers: down.headers })).arrayBuffer());
    check('tải về đúng từng byte', got.equals(bytes), `${got.length} byte`);

    const other = batch1.ids['S1_00002']!;
    await expectError(
      'không nhận khoá lưu trữ của ảnh khác',
      () => c.confirmAsset(other, { ...confirm }),
      'invalid_input',
    );
  }
  await expectError('tier chưa có thì 404', () => c.downloadUrl(firstId, 'original'), 'not_found');

  // --- xoá mềm ---
  console.log('\nXoá mềm');
  const toDelete = batch1.ids['S1_00001']!;
  await c.deleteImage(toDelete);
  const afterDelete = await pullAllChanges(c, session.ID, cursor);
  const deleted = afterDelete.images.find(i => i.id === toDelete);
  check('bản ghi xoá tới được client', deleted?.deleted === true);

  // --- phân quyền ---
  console.log('\nPhân quyền');
  const attacker = newClient();
  await attacker.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  await expectError(
    'không đọc được buổi chụp của người khác',
    () => attacker.changes(session.ID, 0),
    'not_found',
  );
  await expectError(
    'không sửa được ảnh của người khác',
    () => attacker.putEdit(firstId, { rating: 1, flagged: false, rejected: false }),
    'not_found',
  );
  const theirs = await attacker.createSession('Buổi khác');
  await expectError(
    'không gắn được máy ảnh của người khác',
    () => attacker.batchImages(theirs.ID, tagged('STOLEN', cam.ID)),
    'invalid_input',
  );
  check('không thấy preset của người khác', (await attacker.listPresets()).every(p => p.id !== own.id));
  await expectError('không xoá được preset của người khác', () => attacker.deletePreset(own.id), 'not_found');
  await c.deletePreset(own.id);
  check('xoá preset tự lưu', (await c.listPresets()).every(p => p.id !== own.id));
  await expectError(
    'không có token thì bị từ chối',
    () => new ApiClient({ baseUrl: BASE }).me(),
    'unauthorized',
  );

  // --- hồ sơ giao ảnh ---
  console.log('\nHồ sơ giao ảnh');
  const emptyProfile = await c.deliveryProfile();
  check('chưa đặt thì trả hồ sơ rỗng', !emptyProfile.creator && !emptyProfile.email && !emptyProfile.licenseUrl);
  const profile = {
    creator: 'Nguyễn Văn Ảnh',
    copyright: '© 2026 Studio Ảnh Việt',
    credit: 'Ảnh: Studio Ảnh Việt',
    email: 'anh@studio.vn',
    website: 'https://studio.vn',
    usageTerms: 'Chỉ dùng cho mục đích cá nhân',
    licenseUrl: 'https://creativecommons.org/licenses/by-nc/4.0/',
    caption: 'Ảnh cưới Đà Lạt',
    provenance: false,
  };
  const savedProfile = await c.putDeliveryProfile({ ...profile, creator: '  Nguyễn Văn Ảnh  ' });
  check(
    'lưu hồ sơ: server cắt khoảng trắng hai đầu',
    savedProfile.creator === profile.creator && savedProfile.copyright === profile.copyright && savedProfile.licenseUrl === profile.licenseUrl,
    savedProfile,
  );
  const readBack = await c.deliveryProfile();
  check('đọc lại đúng hồ sơ vừa lưu', JSON.stringify(readBack) === JSON.stringify(profile), readBack);
  await expectError('email sai bị từ chối', () => c.putDeliveryProfile({ ...profile, email: 'khong-phai-email' }), 'invalid_input');
  check('hồ sơ cũ còn nguyên sau lần lưu hỏng', (await c.deliveryProfile()).email === profile.email);
  const stranger = newClient();
  await stranger.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  check('người khác không thấy hồ sơ của tôi', (await stranger.deliveryProfile()).email === '');
  await c.putDeliveryProfile(profile);

  // --- quản lý buổi chụp ---
  console.log('\nTìm và đổi tên buổi chụp');
  const wedding = await c.createSession('Cưới Đức & Hạnh', 'Nguyễn Đức');
  const find = async (query: string) => (await c.listSessions({ query })).sessions.map(x => x.ID);
  check('tìm không dấu, không phân biệt hoa thường', (await find('CUOI DUC')).join() === wedding.ID);
  check('mỗi từ khớp một chỗ, thứ tự bất kỳ', (await find('hanh duc nguyen')).join() === wedding.ID);
  check('tìm theo tên khách', (await find('nguyễn')).includes(wedding.ID));
  check('ký tự đặc biệt là chữ thường, không phải mẫu tìm', (await find('%')).length === 0);
  const renamed = await c.renameSession(wedding.ID, 'Cưới Đức Hạnh', '');
  check('đổi tên và xoá tên khách', renamed.Name === 'Cưới Đức Hạnh' && renamed.ClientName === '');
  await expectError('không đổi tên buổi của người khác', () => attacker.renameSession(wedding.ID, 'x', ''), 'not_found');
  await expectError('không xoá buổi của người khác', () => attacker.deleteSession(wedding.ID), 'not_found');
  await c.deleteSession(wedding.ID);
  check('xoá xong không còn trong danh sách', (await find('duc hanh')).length === 0);

  // --- đổi tên hàng loạt ảnh ---
  console.log('\nĐổi tên hàng loạt ảnh');
  {
    const rs = await c.createSession('Đám cưới');
    const base = Date.UTC(2026, 7, 26, 9, 0, 0);
    const made = await c.batchImages(rs.ID, [
      { clientId: 'r1', filename: 'DSC_0002.NEF', format: 'NEF', byteSize: 1, capturedAt: new Date(base + 1000).toISOString(), isRaw: true },
      { clientId: 'r0', filename: 'DSC_0001.NEF', format: 'NEF', byteSize: 1, capturedAt: new Date(base).toISOString(), isRaw: true },
    ]);
    const firstRename = await c.renameImages(rs.ID, { pattern: '{ten}-{ngay}-{so}', start: 98 });
    check(
      'đổi tên theo mẫu, giữ đuôi và thứ tự CapturedAt',
      firstRename.count === 2 &&
        firstRename.renamed[0]?.id === made.ids['r0'] &&
        firstRename.renamed[0]?.oldFilename === 'DSC_0001.NEF' &&
        firstRename.renamed[0]?.newFilename === 'dam-cuoi-20260826-0098.NEF' &&
        firstRename.renamed[1]?.newFilename === 'dam-cuoi-20260826-0099.NEF',
      JSON.stringify(firstRename),
    );
    const pulled = await pullAllChanges(c, rs.ID, 0);
    check(
      'tên mới tới /changes',
      pulled.images.length === 2 && pulled.images.every(x => x.filename.startsWith('dam-cuoi-20260826-009')),
      JSON.stringify(pulled.images.map(x => x.filename)),
    );
    const runAgain = await c.renameImages(rs.ID, { pattern: '{ten}-{ngay}-{so}', start: 98 });
    check('chạy lại cùng mẫu là no-op', runAgain.count === 0 && runAgain.renamed.length === 0, JSON.stringify(runAgain));
    await expectError('placeholder lạ trả invalid_input', () => c.renameImages(rs.ID, { pattern: '{tacgia}' }), 'invalid_input');
    await expectError(
      'trùng tên ảnh khác trong buổi trả conflict',
      () => c.renameImages(rs.ID, { pattern: 'dam-cuoi-20260826-0099', imageIds: [made.ids['r0']!] }),
      'conflict',
    );
    await expectError('người khác không đổi tên được', () => attacker.renameImages(rs.ID, { pattern: '{so}' }), 'not_found');
  }

  // --- lịch sử chỉnh sửa ---
  console.log('\nLịch sử chỉnh sửa');
  {
    const histImg = batch1.ids['S1_00005']!;
    const firstEdit = await c.putEdit(histImg, {
      rating: 3, flagged: false, rejected: false, deviceId: 'itest-a', overrides: { exposure: 0.4 },
    });
    const secondEdit = await c.putEdit(histImg, {
      rating: 5, flagged: true, rejected: false, deviceId: 'itest-b', overrides: { exposure: -0.5 },
    });
    const before = await c.editHistory(histImg);
    check(
      'lịch sử trả về mới nhất trước',
      before.length === 2 && before[0]?.revision === secondEdit.revision && before[1]?.revision === firstEdit.revision,
      JSON.stringify(before),
    );
    check(
      'phiên bản giữ đúng trạng thái và thiết bị',
      before[1]?.rating === 3 && before[1]?.overrides?.exposure === 0.4 &&
        before[1]?.updatedByDevice === 'itest-a' && !!before[1]?.recordedAt,
      JSON.stringify(before[1]),
    );
    const limited = await c.editHistory(histImg, 1);
    check('limit cắt bớt nhưng vẫn mới nhất trước', limited.length === 1 && limited[0]?.revision === secondEdit.revision);

    // Gửi lại y hệt: revision mới nhưng không thêm phiên bản trùng.
    const replay = await c.putEdit(histImg, {
      rating: 5, flagged: true, rejected: false, deviceId: 'itest-b', overrides: { exposure: -0.5 },
    });
    check('gửi lại y hệt vẫn có revision mới', replay.revision > secondEdit.revision);
    check('… nhưng không thêm phiên bản trùng', (await c.editHistory(histImg)).length === 2);

    // Khôi phục trạng thái đầu: revision mới, hiện trong delta, tự thành phiên bản mới.
    const cursor = (await pullAllChanges(c, session.ID, 0)).revision;
    const restored = await c.restoreEdit(histImg, before[1]!.id);
    check(
      'khôi phục ghi thành revision mới với trạng thái cũ',
      restored.revision > replay.revision && restored.rating === 3 && restored.overrides?.exposure === 0.4,
      JSON.stringify(restored),
    );
    const delta = await pullAllChanges(c, session.ID, cursor);
    check(
      'bản khôi phục xuất hiện trong delta',
      delta.edits.some(e => e.imageId === histImg && e.revision === restored.revision && e.rating === 3),
      JSON.stringify(delta.edits),
    );
    const after = await c.editHistory(histImg);
    check(
      'bản khôi phục đứng đầu lịch sử, bản cũ còn nguyên',
      after.length === 3 && after[0]?.revision === restored.revision && after[0]?.rating === 3 &&
        after[2]?.id === before[1]?.id,
      JSON.stringify(after),
    );
    const syncAfter = new SessionSync(c, session.ID);
    await syncAfter.sync();
    check('SessionSync nhận trạng thái vừa khôi phục', syncAfter.getSnapshot().edits.get(histImg)?.rating === 3);

    // Preset đã xoá mềm vẫn khôi phục được.
    const oldPreset = await c.createBasicPreset('Lịch sử', { exposure: 0.3 });
    await c.putEdit(histImg, {
      rating: 4, flagged: false, rejected: false, presetId: oldPreset.id, overrides: { exposure: 0.3 },
    });
    await c.putEdit(histImg, { rating: 1, flagged: false, rejected: false, presetId: '', overrides: {} });
    const withPreset = (await c.editHistory(histImg)).find(e => e.presetId === oldPreset.id);
    await c.deletePreset(oldPreset.id);
    const fromPreset = await c.restoreEdit(histImg, withPreset!.id);
    check(
      'khôi phục bản có preset đã xoá mềm',
      fromPreset.presetId === oldPreset.id && fromPreset.rating === 4,
      JSON.stringify(fromPreset),
    );

    // Người khác không đọc hay khôi phục được lịch sử ảnh này.
    await expectError('không đọc được lịch sử ảnh người khác', () => attacker.editHistory(histImg), 'not_found');
    await expectError(
      'không khôi phục được ảnh người khác',
      () => attacker.restoreEdit(histImg, before[0]!.id),
      'not_found',
    );
    await expectError('phiên bản không tồn tại trả not_found', () => c.restoreEdit(histImg, 'khong-co'), 'not_found');
    check('lịch sử không bị đụng bởi lời gọi lạ', (await c.editHistory(histImg))[0]?.revision === fromPreset.revision);
  }

  // --- sổ khách hàng ---
  console.log('\nSổ khách hàng');
  {
    const cl = await c.createClient({
      name: '  Chị   Lan ', phone: '+84 912 345 678', email: ' Lan@Example.COM ', note: 'Gọi trước 1 giờ',
    });
    check(
      'tạo khách: chuẩn hoá tên, số, email',
      cl.ID !== '' && cl.Name === 'Chị Lan' && cl.Phone === '+84912345678' && cl.Email === 'lan@example.com' && cl.Note === 'Gọi trước 1 giờ',
      JSON.stringify(cl),
    );
    await expectError('tên khách rỗng bị từ chối', () => c.createClient({ name: '  ', phone: '', email: '', note: '' }), 'invalid_input');
    await expectError('email sai bị từ chối', () => c.createClient({ name: 'A', phone: '', email: 'khong-phai-email', note: '' }), 'invalid_input');
    await expectError('số điện thoại sai bị từ chối', () => c.createClient({ name: 'A', phone: 'abc', email: '', note: '' }), 'invalid_input');
    await expectError('tên quá dài bị từ chối', () => c.createClient({ name: 'a'.repeat(121), phone: '', email: '', note: '' }), 'invalid_input');

    const second = await c.createClient({ name: 'Anh Đào', phone: '0912.345.678', email: 'dao@example.test', note: 'Album ngoại cảnh' });
    check('đọc lại khách', (await c.getClient(cl.ID)).Name === 'Chị Lan');
    const found = await c.listClients({ query: 'lan' });
    check('tìm khách không dấu, không phân biệt hoa thường', found.clients.some(x => x.ID === cl.ID) && !found.clients.some(x => x.ID === second.ID));
    check('tìm theo ghi chú', (await c.listClients({ query: 'ngoai canh' })).clients.some(x => x.ID === second.ID));
    const page1 = await c.listClients({ limit: 1 });
    check('phân trang khách: còn trang sau', page1.clients.length === 1 && page1.nextBefore !== '');
    const page2 = await c.listClients({ limit: 10, before: page1.nextBefore });
    check('phân trang khách: trang sau không lặp', page2.clients.length >= 1 && page2.clients.every(x => x.ID !== page1.clients[0]?.ID));

    const updated = await c.updateClient(cl.ID, { name: 'Chị Lan Nguyễn', phone: '(028) 3822 1234', email: 'lan.new@example.com', note: '' });
    check('sửa khách chuẩn hoá lại số', updated.Name === 'Chị Lan Nguyễn' && updated.Phone === '02838221234' && updated.Note === '');

    // Tạo buổi chụp gắn khách ngay khi tạo.
    const linked = await c.createSession('Cưới nhà Lan', undefined, undefined, cl.ID);
    check('tạo buổi chụp gắn khách', linked.ClientID === cl.ID && linked.ClientName === 'Chị Lan Nguyễn', JSON.stringify(linked));
    const free = await c.createSession('Buổi tự do');
    check('tạo buổi không gắn khách vẫn như cũ', !free.ClientID && free.ClientName === '');
    const attached = await c.attachClientSession(cl.ID, free.ID);
    check('gắn buổi vào khách', attached.ClientID === cl.ID && attached.ClientName === 'Chị Lan Nguyễn');
    const byClient = await c.listClientSessions(cl.ID);
    check('liệt kê buổi của khách', byClient.sessions.length === 2 && byClient.sessions.some(x => x.ID === free.ID) && byClient.sessions.some(x => x.ID === linked.ID));
    await c.detachClientSession(cl.ID, free.ID);
    const afterDetach = (await c.listSessions()).sessions.find(x => x.ID === free.ID);
    check('gỡ buổi: buổi còn, liên kết rỗng', !!afterDetach && !afterDetach.ClientID);
    check('buổi đã gỡ không còn trong khách', !(await c.listClientSessions(cl.ID)).sessions.some(x => x.ID === free.ID));

    // Người khác nhận 404 với mọi đường khách.
    await expectError('không đọc được khách người khác', () => attacker.getClient(cl.ID), 'not_found');
    await expectError('không sửa được khách người khác', () => attacker.updateClient(cl.ID, { name: 'x', phone: '', email: '', note: '' }), 'not_found');
    await expectError('không xoá được khách người khác', () => attacker.deleteClient(cl.ID), 'not_found');
    await expectError('không thấy buổi của khách người khác', () => attacker.listClientSessions(cl.ID), 'not_found');
    await expectError('không tạo buổi gắn khách người khác', () => attacker.createSession('x', undefined, undefined, cl.ID), 'not_found');
    const attackerClient = await attacker.createClient({ name: 'Khách attacker', phone: '', email: '', note: '' });
    await expectError(
      'không gắn buổi người khác vào khách mình',
      () => attacker.attachClientSession(attackerClient.ID, linked.ID),
      'not_found',
    );

    // Xoá khách KHÔNG xoá buổi chụp.
    await c.deleteClient(cl.ID);
    await expectError('khách đã xoá trả not_found', () => c.getClient(cl.ID), 'not_found');
    const survivor = (await c.listSessions()).sessions.find(x => x.ID === linked.ID);
    check('xoá khách: buổi chụp vẫn còn, chỉ gỡ liên kết', !!survivor && !survivor.ClientID && survivor.ClientName === 'Chị Lan Nguyễn', JSON.stringify(survivor));
    check('buổi chụp của khách đã xoá vẫn đồng bộ được', (await c.changes(linked.ID, 0)).revision >= 0);
    await c.deleteSession(linked.ID);
    await c.deleteSession(free.ID);
    await c.deleteClient(second.ID);
  }

  // --- lưu trữ ---
  console.log('\nLưu trữ');
  const fresh = newClient();
  await fresh.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const opts = await fresh.storageOptions();
  check('luôn có device, và đứng đầu', opts.options[0]?.provider === 'device');
  check('mặc định là device', opts.selected === 'device', `selected=${opts.selected}`);
  await fresh.selectStorage('device');
  check('chọn device luôn được', (await fresh.storageUsage()).provider === 'device');
  if (!managed) {
    const usage = await c.storageUsage();
    check('hạn mức mặc định 2 GiB', usage.limitBytes === 2 * 1024 ** 3, `${usage.limitBytes}`);
    check('managed cưỡng chế hạn mức', usage.enforced === true);
  }

  await featureTests(c);

  const plans = await c.billingPlans().catch(e => toApiError(e).code);
  check(
    'gói: có danh sách, hoặc not_configured để app không bán',
    plans === 'not_configured' || (typeof plans === 'object' && plans.plans.length === 3 && plans.current.length === 0),
    JSON.stringify(plans),
  );
  const redeem = await codeOf(c.redeemPurchase('apple', 'hoa-don-tu-che'));
  check('hoá đơn tự chế không được chấp nhận', ['invalid_input', 'not_configured'].includes(redeem), redeem);

  // Drive chưa cấu hình phải là 501 not_configured, không phải lỗi máy chủ, để
  // giao diện nói "chưa bật" thay vì báo hỏng.
  const drive = await codeOf(c.driveAuthUrl());
  check('Drive: có URL hoặc not_configured', drive === '' || drive === 'not_configured', drive);
  await expectError(
    'liên kết Drive bằng state giả bị từ chối',
    () => c.linkDrive('ma-gia', 'state-gia'),
    drive ? 'not_configured' : 'invalid_input',
  );

  // --- cập nhật trực tiếp ---
  console.log('\nCập nhật trực tiếp');
  {
    const ep = c.sessionEvents(session.ID);
    const token = c.tokens.get()!;
    check(
      'địa chỉ luồng không chứa token, token chỉ nằm trong header',
      !ep.url.includes(token) && ep.headers.Authorization === `Bearer ${token}`,
      ep.url,
    );

    const hints: HintKind[] = [];
    const feed = new EventFeed({
      endpoint: () => c.sessionEvents(session.ID),
      onHint: k => hints.push(k),
      makeXhr: nodeXhr,
    });
    feed.start();
    await waitFor('mở được luồng sự kiện thật', () => feed.getSnapshot().status === 'live');
    await waitFor('nhận lời nhắc revision ban đầu', () => hints.includes('revision'));

    const before = hints.length;
    const extra = await c.batchImages(session.ID, shots(77, 1));
    check('đẩy ảnh mới cho buổi chụp', extra.created === 1);
    await waitFor('ảnh mới vào là nhận lời nhắc ngay', () => hints.length > before);

    // Lời nhắc chỉ là tín hiệu; người khác và người không có token đều bị chặn ngay
    // ở bước mở luồng.
    const other = newClient();
    await other.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
    const theirs = await fetch(ep.url, { headers: { Authorization: `Bearer ${other.tokens.get()}` } });
    check('người khác không mở được luồng của buổi chụp', theirs.status === 404, `HTTP ${theirs.status}`);
    await theirs.body?.cancel();
    const anon = await fetch(ep.url);
    check('thiếu token thì bị từ chối', anon.status === 401, `HTTP ${anon.status}`);
    await anon.body?.cancel();
    feed.stop();
    check('đóng luồng thì đúng trạng thái dừng', feed.getSnapshot().status === 'idle');
  }
  {
    // Đăng xuất thu hồi token: kết nối MỚI phải bị 401 ngay (kết nối đang mở do
    // máy chủ đóng ở lượt kiểm lại quyền — kiểm bằng test Go với hạn ngắn).
    const revoked = newClient();
    await revoked.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
    const s = await revoked.createSession('Thu hồi token');
    await revoked.signOut();
    const ep = revoked.sessionEvents(s.ID);
    const res = await fetch(ep.url, { headers: ep.headers });
    check('token đã thu hồi không mở được luồng', res.status === 401, `HTTP ${res.status}`);
    await res.body?.cancel();
  }

  // --- thống kê buổi chụp ---
  await statsTests();

  // --- studio / nhóm ---
  await studioTests();
  await studioLiveTests();
  await studioPresetTests(c, fresh, attacker);

  // --- thương hiệu album ---
  await brandingTests();

  // --- biên nhận giao ảnh ---
  await receiptTests();

  // --- đặt ảnh in / bản số ---
  const orderStudio = await photoOrderTests();

  // --- đặt lịch chụp & cọc VietQR ---
  await bookingTests(c);

  // --- báo cáo doanh thu (dùng lại studio có đơn ảnh để khớp tổng) ---
  await studioReportTests(orderStudio.owner, orderStudio.other);

  // --- xoá tài khoản ---
  await deletionTests();

  // --- đăng xuất ---
  console.log('\nĐăng xuất');
  await c.signOut();
  check('token bị xoá khỏi client', c.tokens.get() === null);
  await expectError('token sau đăng xuất không dùng được', () => c.me(), 'unauthorized');

  const other = newClient();
  await other.signUp(uniqueEmail(), 'mat-khau-du-dai-12');
  const sameUser = new ApiClient({ baseUrl: BASE });
  sameUser.tokens.set(other.tokens.get());
  await other.signOutEverywhere();
  await expectError('đăng xuất mọi nơi thu hồi cả phiên khác', () => sameUser.me(), 'unauthorized');

  console.log(`\n${passed} đạt, ${failed} hỏng, ${skipped} bỏ qua`);
  const strict = process.env.ITEST_STRICT === '1' && skipped > 0;
  process.exit(failed === 0 && !strict ? 0 : 1);
}

main().catch(e => {
  console.error('\nLỗi không mong đợi:', e);
  process.exit(1);
});
