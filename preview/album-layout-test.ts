/**
 * Kiểm thử dàn trang album phía client — chạy trong Node, không cần backend.
 *
 * Gồm quy tắc kiểm draft/body, controller (xem trước, theo dõi việc, bỏ kết quả
 * cũ khi đổi lựa chọn), API client và DeviceExporter tải PDF qua native.
 *
 * Chạy:
 *   cd preview && npx tsx album-layout-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore } from '@app/api/client';
import { createFeaturesApi, type AlbumLayoutSummary } from '@app/features/api';
import { DeviceExporter } from '@app/export/deviceExport';
import { setLocale, t } from '@app/i18n';
import {
  ALBUM_LAYOUT,
  albumLayoutDownloadReady,
  albumLayoutFileName,
  albumLayoutProblem,
  albumLayoutSpec,
  AlbumLayoutController,
  albumMissingReasonText,
  EMPTY_ALBUM_LAYOUT_DRAFT,
  parseAlbumLayoutResult,
  type AlbumLayoutApi,
} from '@app/state/albumLayout';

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

function summary(over: Partial<AlbumLayoutSummary> = {}): AlbumLayoutSummary {
  return {
    size: '20x20',
    widthMm: 200,
    heightMm: 200,
    spread: false,
    perPage: 2,
    cover: false,
    marginMm: 8,
    bleedMm: 3,
    gutterMm: 4,
    dpi: 300,
    photoCount: 4,
    excluded: 1,
    pageCount: 2,
    physicalPages: 2,
    missing: [],
    warnings: [],
    pages: [],
    ...over,
  };
}

const tick = () => new Promise<void>(r => setTimeout(r, 0));

async function until(fn: () => boolean, ms = 500): Promise<boolean> {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (fn()) return true;
    await new Promise(r => setTimeout(r, 2));
  }
  return fn();
}

console.log('\nDraft, body và kiểm form');
{
  eq('spec mặc định chỉ gửi trường cần thiết', albumLayoutSpec(EMPTY_ALBUM_LAYOUT_DRAFT), {
    size: '20x20',
    perPage: 0,
    minRating: 0,
  });
  eq(
    'spec đầy đủ',
    albumLayoutSpec({
      ...EMPTY_ALBUM_LAYOUT_DRAFT,
      size: '30x20',
      cover: true,
      perPage: 3,
      minRating: 4,
      flaggedOnly: true,
      order: 'rating',
      blankPages: 2,
    }),
    {
      size: '30x20',
      cover: true,
      perPage: 3,
      minRating: 4,
      flaggedOnly: true,
      order: 'rating',
      blankPages: 2,
    },
  );
  check('draft mặc định hợp lệ', albumLayoutProblem(EMPTY_ALBUM_LAYOUT_DRAFT) === null);
  check('khổ lạ bị chặn', albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, size: '99x99' as never }) !== null);
  check('perPage 5 bị chặn', albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, perPage: 5 }) !== null);
  check('perPage 0..4 hợp lệ', [0, 1, 2, 3, 4].every(perPage => albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, perPage }) === null));
  check('minRating 6 bị chặn', albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, minRating: 6 }) !== null);
  check('blankPages âm bị chặn', albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, blankPages: -1 }) !== null);
  check('order lạ bị chặn', albumLayoutProblem({ ...EMPTY_ALBUM_LAYOUT_DRAFT, order: 'x' as never }) !== null);
  eq('khớp giới hạn backend', [ALBUM_LAYOUT.maxImages, ALBUM_LAYOUT.cropWarnPercent, ALBUM_LAYOUT.defaultDpi], [150, 30, 300]);
  eq('tên file PDF bỏ ký tự cấm', albumLayoutFileName('Cưới Minh & Lan'), 'Cưới Minh & Lan - album.pdf');
  eq('tên file PDF rỗng → hfoto', albumLayoutFileName('  /:*?  '), 'hfoto - album.pdf');
  eq('mã thiếu ảnh dịch được', albumMissingReasonText({ code: 'no_source', reason: 'x' }), 'chưa có bản JPEG trên máy chủ');
  setLocale('en');
  eq('mã thiếu ảnh tiếng Anh', albumMissingReasonText({ code: 'render', reason: 'x' }), 'could not render the photo');
  eq('mã lạ giữ câu server', albumMissingReasonText({ code: 'khac', reason: 'lý do' }), 'lý do');
  setLocale('vi');
}

console.log('\nĐọc result của việc');
{
  eq('result rỗng an toàn', parseAlbumLayoutResult(null), {});
  eq(
    'result đầy đủ',
    parseAlbumLayoutResult({
      storageKey: 'k',
      byteSize: 12,
      pageCount: 3,
      physicalPages: 3,
      perPage: 2,
      missing: [{ imageId: 'a', filename: 'a.jpg', code: 'no_source', reason: 'x' }],
      warnings: [{ imageId: 'b', filename: 'b.jpg', page: 1, cropPercent: 33, crop: 0.3 }],
    }),
    {
      storageKey: 'k',
      byteSize: 12,
      pageCount: 3,
      physicalPages: 3,
      perPage: 2,
      missing: [{ imageId: 'a', filename: 'a.jpg', code: 'no_source', reason: 'x' }],
      warnings: [{ imageId: 'b', filename: 'b.jpg', page: 1, cropPercent: 33 }],
    },
  );
}

console.log('\nController: xem trước, theo dõi, đổi lựa chọn');
async function controllerTests() {
  // Xem trước: cập nhật tóm tắt, lỗi validation hiện câu, 501 tự ẩn.
  const previews: unknown[] = [];
  const api: AlbumLayoutApi = {
    previewAlbumLayout: async (_s, spec) => {
      previews.push(spec);
      return summary({ photoCount: 4 });
    },
    createAlbumLayout: async () => ({ ...summary(), jobId: 'j1', status: 'queued' }),
    getAlbumLayoutJob: async id => ({ id, kind: 'album_layout', status: 'done' }),
  };
  const ctrl = new AlbumLayoutController(api, 'sess-1');
  await ctrl.preview();
  check('xem trước lưu tóm tắt', ctrl.getSnapshot().preview?.photoCount === 4 && !ctrl.getSnapshot().previewing);
  eq('xem trước gửi đúng body', previews[0], { size: '20x20', perPage: 0, minRating: 0 });
  ctrl.update({ size: '30x30', cover: true, perPage: 2 });
  check('đổi lựa chọn xoá tóm tắt cũ', ctrl.getSnapshot().preview === null && ctrl.getSnapshot().draft.perPage === 2);
  await ctrl.preview();
  eq('xem trước sau đổi gửi body mới', previews[1], { size: '30x30', cover: true, perPage: 2, minRating: 0 });

  // Trả về muộn của lựa chọn cũ bị bỏ.
  let releaseFirst: (() => void) | null = null;
  let call = 0;
  const raceApi: AlbumLayoutApi = {
    previewAlbumLayout: async () => {
      call++;
      if (call === 1) await new Promise<void>(r => { releaseFirst = r; });
      return summary({ photoCount: call === 1 ? 11 : 22 });
    },
    createAlbumLayout: async () => ({ ...summary(), jobId: 'j1', status: 'queued' }),
    getAlbumLayoutJob: async id => ({ id, kind: 'album_layout', status: 'done' }),
  };
  const race = new AlbumLayoutController(raceApi, 's');
  const p1 = race.preview();
  race.update({ perPage: 1 });
  const p2 = race.preview();
  await p2;
  releaseFirst!();
  await p1;
  eq('tóm tắt muộn của lựa chọn cũ không đè', race.getSnapshot().preview?.photoCount, 22);

  // Lỗi xem trước 501 → tắt tính năng.
  const off = new AlbumLayoutController(
    {
      previewAlbumLayout: async () => { throw new ApiError('not_configured', 'chưa bật', 501); },
      createAlbumLayout: async () => { throw new Error('không gọi'); },
      getAlbumLayoutJob: async () => { throw new Error('không gọi'); },
    },
    's',
  );
  await off.preview();
  check('501 thì ẩn thẻ', !off.getSnapshot().enabled && off.getSnapshot().previewError === null);
  // Lỗi khác giữ để báo.
  const broken = new AlbumLayoutController(
    {
      previewAlbumLayout: async () => { throw new ApiError('internal', 'lỗi', 500); },
      createAlbumLayout: async () => { throw new Error('không gọi'); },
      getAlbumLayoutJob: async () => { throw new Error('không gọi'); },
    },
    's',
  );
  await broken.preview();
  check('lỗi khác được giữ', broken.getSnapshot().previewError !== null && broken.getSnapshot().enabled);

  // Tạo + theo dõi tới khi xong.
  let polls = 0;
  const doneApi: AlbumLayoutApi = {
    previewAlbumLayout: async () => summary(),
    createAlbumLayout: async () => ({ ...summary({ pageCount: 3 }), jobId: 'job-1', status: 'queued' }),
    getAlbumLayoutJob: async id => {
      polls++;
      if (polls === 1) return { id, kind: 'album_layout', status: 'running' };
      return {
        id, kind: 'album_layout', status: 'done',
        result: { storageKey: 'u/s/album-layout.pdf', byteSize: 99, pageCount: 3, physicalPages: 3, perPage: 2 },
      };
    },
  };
  const running = new AlbumLayoutController(doneApi, 'sess-1', { sleep: async () => {}, initialDelayMs: 0, maxDelayMs: 0 });
  await running.start();
  check('bắt đầu: có jobId, đang chờ', running.getSnapshot().jobId === 'job-1' && running.getSnapshot().status === 'queued');
  check('theo dõi tới khi xong', await until(() => running.getSnapshot().status === 'done'));
  const doneSnap = running.getSnapshot();
  check('xong có result và tải được PDF', doneSnap.result?.storageKey === 'u/s/album-layout.pdf' && albumLayoutDownloadReady(doneSnap));
  check('tóm tắt từ lúc tạo được giữ', doneSnap.preview?.pageCount === 3 && doneSnap.preview?.photoCount === 4);
  check('poll gọi ít nhất 2 lần', polls >= 2, polls);

  // Việc hỏng → failed, không tải được.
  const failing = new AlbumLayoutController(
    {
      previewAlbumLayout: async () => summary(),
      createAlbumLayout: async () => ({ ...summary(), jobId: 'jf', status: 'queued' }),
      getAlbumLayoutJob: async id => ({ id, kind: 'album_layout', status: 'failed', error: 'hỏng' }),
    },
    's',
    { sleep: async () => {}, initialDelayMs: 0, maxDelayMs: 0 },
  );
  await failing.start();
  check('việc hỏng hiện lỗi', await until(() => failing.getSnapshot().status === 'failed'));
  const failedSnap = failing.getSnapshot();
  check('hỏng không cho tải', failedSnap.error !== null && !albumLayoutDownloadReady(failedSnap));

  // Tạo trả conflict (không còn ảnh khớp) → câu thân thiện.
  const conflict = new AlbumLayoutController(
    {
      previewAlbumLayout: async () => summary({ photoCount: 0 }),
      createAlbumLayout: async () => { throw new ApiError('conflict', 'không có ảnh', 409); },
      getAlbumLayoutJob: async () => { throw new Error('không gọi'); },
    },
    's',
  );
  await conflict.start();
  eq('conflict báo không có ảnh khớp', conflict.getSnapshot().error, t('album_no_photos_match'));
  check('không giao dịch thì không tải được', !albumLayoutDownloadReady(conflict.getSnapshot()));

  // Đổi lựa chọn khi đang dàn trang: bỏ theo dõi, kết quả cũ không đè.
  let releaseJob: (() => void) | null = null;
  let started = false;
  const slow = new AlbumLayoutController(
    {
      previewAlbumLayout: async () => summary(),
      createAlbumLayout: async () => ({ ...summary(), jobId: 'slow', status: 'queued' }),
      getAlbumLayoutJob: async id => {
        started = true;
        await new Promise<void>(r => { releaseJob = r; });
        return { id, kind: 'album_layout', status: 'done', result: { storageKey: 'k' } };
      },
    },
    's',
    { sleep: async () => {}, initialDelayMs: 0, maxDelayMs: 0 },
  );
  await slow.start();
  check('bắt đầu poll chậm', await until(() => started));
  slow.update({ perPage: 1 });
  releaseJob!();
  await tick();
  await tick();
  const afterChange = slow.getSnapshot();
  check('đổi lựa chọn bỏ theo dõi lượt cũ', afterChange.jobId === null && afterChange.status === 'idle' && afterChange.result === null);
}

console.log('\nAPI client');
async function apiTests() {
  const calls: { method: string; path: string; body: unknown }[] = [];
  const rawSummary = {
    size: '30x20', widthMm: 300, heightMm: 200, spread: false, perPage: 2, cover: true,
    marginMm: 8, bleedMm: 3, gutterMm: 4, dpi: 300,
    photoCount: 3, excluded: 1, pageCount: 2, physicalPages: 2,
    missing: null, warnings: null, pages: null,
  };
  const api = createFeaturesApi(async (method: string, path: string, body?: unknown) => {
    calls.push({ method, path, body });
    if (path.endsWith('/album-layout/preview')) return rawSummary;
    if (path.endsWith('/album-layout')) return { ...rawSummary, jobId: 'j1', status: 'queued' };
    if (path.includes('/album-layouts/')) {
      return { id: 'j1', kind: 'album_layout', status: 'done', result: { storageKey: 'k', pageCount: 2 } };
    }
    return {};
  });
  const prev = await api.previewAlbumLayout('s/1', { size: '30x20', cover: true, perPage: 2 });
  eq('xem trước: đường dẫn và body', calls[0], {
    method: 'POST', path: '/v1/sessions/s%2F1/album-layout/preview',
    body: { size: '30x20', cover: true, perPage: 2 },
  });
  eq('mảng null thành []', [prev.missing, prev.warnings, prev.pages], [[], [], []]);
  eq('số trang giữ nguyên', [prev.pageCount, prev.photoCount], [2, 3]);
  const made = await api.createAlbumLayout('s/1', { size: '30x20', cover: true, perPage: 2 });
  eq('tạo: đường dẫn và body', calls[1], {
    method: 'POST', path: '/v1/sessions/s%2F1/album-layout',
    body: { size: '30x20', cover: true, perPage: 2 },
  });
  check('tạo trả jobId và status', made.jobId === 'j1' && made.status === 'queued' && made.pageCount === 2);
  const job = await api.getAlbumLayoutJob('job/1');
  eq('trạng thái việc', calls[2], { method: 'GET', path: '/v1/album-layouts/job%2F1', body: undefined });
  check('đọc result của việc', job.status === 'done' && job.result?.storageKey === 'k');

  const client = new ApiClient({ baseUrl: 'http://thu.test', tokens: memoryTokenStore('tok') });
  const src = client.albumLayoutPdfSource('job/1');
  check(
    'nguồn PDF có token và mã hoá id',
    src.url === 'http://thu.test/v1/album-layouts/job%2F1/pdf' && src.headers.Authorization === 'Bearer tok',
    src,
  );
}

console.log('\nLưu PDF trên máy');
async function deviceTests() {
  const calls: string[] = [];
  const files = {
    writeJPEG: async () => '',
    download: async (url: string, headers: Record<string, string>, filename: string) => {
      calls.push(`download ${url} ${headers.Authorization} ${filename}`);
      return 'file://album.pdf';
    },
    uploadFile: async () => ({ status: 200, body: '' }),
    remove: async (uri: string) => {
      calls.push(`remove ${uri}`);
    },
  };
  const exporter = new DeviceExporter({
    files,
    client: {
      albumLayoutPdfSource: (jobId: string) => ({
        url: `http://thu.test/v1/album-layouts/${encodeURIComponent(jobId)}/pdf`,
        headers: { Authorization: 'Bearer t' },
      }),
    } as never,
    resolveUri: async () => null,
    render: async () => ({ base64: '', width: 0, height: 0, byteSize: 0 }),
    share: async (uri, title) => {
      calls.push(`share ${uri} ${title}`);
    },
  });
  await exporter.saveAlbumPdf('job/1', 'Cưới Minh & Lan');
  eq('tải PDF qua native, mở bảng chia sẻ rồi xoá file tạm', calls, [
    'download http://thu.test/v1/album-layouts/job%2F1/pdf Bearer t Cưới Minh & Lan - album.pdf',
    'share file://album.pdf Cưới Minh & Lan - album.pdf',
    'remove file://album.pdf',
  ]);
}

await controllerTests();
await apiTests();
await deviceTests();

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
