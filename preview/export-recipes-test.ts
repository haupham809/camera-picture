/**
 * Kiểm thử logic công thức xuất phía client — chạy trong Node, không cần backend.
 *
 * Phần dễ sai: quy tắc kiểm và đặt tên thư mục phải khớp backend/internal/recipe,
 * chiều đi của payload (longEdge 0 phải bị bỏ), và một lượt xuất chỉ sẵn sàng tải
 * ZIP khi mọi việc đã kết thúc.
 *
 * Chạy:
 *   cd preview && npx tsx export-recipes-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore, type ExportRecipeRecord } from '@app/api/client';
import { createFeaturesApi } from '@app/features/api';
import { DeviceExporter } from '@app/export/deviceExport';
import {
  describeRecipe,
  draftFromRecipe,
  draftToInput,
  EMPTY_RECIPE_DRAFT,
  EXPORT_RECIPE,
  ExportRecipeStore,
  recipeProblem,
  recipeRunZipReady,
  recipeZipFileName,
  RecipeRunTracker,
  safeRecipeFolder,
  uniqueRecipeFolders,
} from '@app/state/exportRecipes';
import { IDLE_RECIPE_RUN } from '@app/state/exportRecipes';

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

const recipe: ExportRecipeRecord = {
  id: 'r1',
  name: 'Bản in',
  longEdge: 3000,
  quality: 95,
  watermark: '© Studio',
  watermarkLogo: { position: 'top-right', scale: 0.3, opacity: 0.5 },
  filenamePattern: '{goc}-{so}',
  createdAt: '2026-08-24T09:00:00Z',
  updatedAt: '2026-08-24T09:00:00Z',
};

console.log('\nQuy tắc kiểm công thức');
{
  check('mặc định hợp lệ', recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'Bản in' }) === null);
  check('tên rỗng', (recipeProblem(EMPTY_RECIPE_DRAFT) ?? '').includes('tên'));
  check('tên quá dài', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'ệ'.repeat(81) }) ?? '').includes('80'));
  check('tên có xuống dòng', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a\nb' }) ?? '').includes('điều khiển'));
  check('longEdge quá nhỏ', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', longEdge: 1 }) ?? '').includes('64'));
  check('longEdge quá lớn', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', longEdge: 20001 }) ?? '').includes('20000'));
  check('longEdge không nguyên', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', longEdge: 100.5 }) ?? '').includes('64'));
  check('longEdge 0 là giữ nguyên', recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', longEdge: 0 }) === null);
  check('quality 0', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', quality: 0 }) ?? '').includes('1'));
  check('quality 101', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', quality: 101 }) ?? '').includes('100'));
  check('chữ đóng dấu quá dài', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', watermark: 'ệ'.repeat(61) }) ?? '').includes('60'));
  check('chữ đóng dấu xuống dòng', (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', watermark: 'a\nb' }) ?? '') !== '');

  for (const [label, pattern] of [
    ['đường dẫn', '../x'],
    ['gạch chéo', 'a/b'],
    ['ký tự cấm *', 'anh*'],
    ['hai chấm', 'anh:1'],
    ['placeholder lạ', '{tacgia}'],
    ['ngoặc hở', '{so'],
    ['ngoặc lẻ', 'a}b'],
  ] as const) {
    const p = recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', filenamePattern: pattern });
    check(`mẫu tên file: ${label}`, p !== null && p.includes('Mẫu tên file'), p);
  }
  check(
    'mẫu hợp lệ có placeholder và chữ cấm thoát {{',
    recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', filenamePattern: '{{ten}}-{so}' }) === null,
  );
  check(
    'logo sai tỉ lệ',
    (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', useLogo: true, logoScale: 0.7 }) ?? '').includes('0.08'),
  );
  check(
    'logo sai độ rõ',
    (recipeProblem({ ...EMPTY_RECIPE_DRAFT, name: 'a', useLogo: true, logoOpacity: 0 }) ?? '').includes('0.1'),
  );
  check(
    'logo vị trí lạ',
    (recipeProblem({
      ...EMPTY_RECIPE_DRAFT,
      name: 'a',
      useLogo: true,
      logoPosition: 'giữa' as never,
    }) ?? '').includes('Vị trí'),
  );
}

console.log('\nDraft → payload');
{
  eq('bỏ longEdge 0 và không đóng dấu', draftToInput(EMPTY_RECIPE_DRAFT), {
    name: '',
    quality: 90,
    filenamePattern: '{goc}',
  });
  eq('đủ trường', draftFromRecipe(recipe), {
    name: 'Bản in',
    longEdge: 3000,
    quality: 95,
    watermark: '© Studio',
    useLogo: true,
    logoPosition: 'top-right',
    logoScale: 0.3,
    logoOpacity: 0.5,
    filenamePattern: '{goc}-{so}',
  });
  eq('gửi đủ trường khi có logo', draftToInput(draftFromRecipe(recipe)), {
    name: 'Bản in',
    longEdge: 3000,
    quality: 95,
    watermark: '© Studio',
    watermarkLogo: { position: 'top-right', scale: 0.3, opacity: 0.5 },
    filenamePattern: '{goc}-{so}',
  });
  const cleared = draftToInput({ ...draftFromRecipe(recipe), useLogo: false, watermark: '   ' });
  check('tắt logo/chữ thì bỏ trường để server xoá', !('watermark' in cleared) && !('watermarkLogo' in cleared), cleared);
  eq('mẫu rỗng thành mặc định', draftToInput({ ...EMPTY_RECIPE_DRAFT, name: 'a', filenamePattern: '  ' }).filenamePattern, '{goc}');
}

console.log('\nThư mục trong ZIP');
{
  eq('lọc ký tự cấm', safeRecipeFolder('Bản/in*'), 'Bản_in_');
  eq('rỗng → mặc định', safeRecipeFolder('   '), 'cong-thuc');
  eq('tên thiết bị Windows', safeRecipeFolder('CON'), '_CON');
  eq(
    'trùng tên không phân biệt hoa thường nhận (2), (3)',
    uniqueRecipeFolders(['Bản in', 'bản in', 'Bản in', '  ', 'Bản in (2)']),
    ['Bản in', 'bản in (2)', 'Bản in (3)', 'cong-thuc', 'Bản in (2) (2)'],
  );
  check('khớp hằng số giới hạn backend', EXPORT_RECIPE.maxRecipesPerRun === 10 && EXPORT_RECIPE.maxJobsPerRun === 300 && EXPORT_RECIPE.maxPerUser === 20);
  check('mô tả công thức', describeRecipe(recipe).includes('3000px') && describeRecipe(recipe).includes('logo studio'));
  eq('tên ZIP bỏ ký tự cấm', recipeZipFileName('Cưới Minh & Lan'), 'Cưới Minh & Lan công thức xuất.zip');
  eq('tên ZIP bỏ ký tự cấm', recipeZipFileName('  a/b:c*?"<>|  '), 'a b c công thức xuất.zip');
  eq('tên ZIP rỗng hoàn toàn', recipeZipFileName('   '), 'hfoto công thức xuất.zip');
  check('tên ZIP cắt 60 điểm mã', Array.from(recipeZipFileName('ệ'.repeat(100)).split(' công thức')[0]!).length === 60);
}

console.log('\nApiClient và FeaturesApi');
async function apiTests() {
  const calls: { url: string; method: string; body: unknown }[] = [];
  const json = (body: unknown, status = 200) =>
    new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
  const client = new ApiClient({
    baseUrl: 'http://thu.test',
    tokens: memoryTokenStore('tok'),
    fetchImpl: async (input, init) => {
      const url = String(input);
      calls.push({
        url,
        method: init?.method ?? 'GET',
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      });
      if (url.endsWith('/v1/export-recipes') && (init?.method ?? 'GET') === 'GET') {
        return json({ recipes: [recipe] });
      }
      if (url.endsWith('/v1/export-recipes') && init?.method === 'POST') {
        return json({ ...recipe, id: 'r2' }, 201);
      }
      if (url.includes('/v1/export-recipes/r1') && init?.method === 'PUT') {
        return json({ ...recipe, name: 'Mới' });
      }
      if (url.includes('/v1/export-recipes/r1') && init?.method === 'DELETE') {
        return new Response(null, { status: 204 });
      }
      return json({ message: 'không có' }, 500);
    },
  });
  eq('danh sách công thức', (await client.listExportRecipes()).length, 1);
  eq('tạo công thức', (await client.createExportRecipe({ name: 'Bản in' })).id, 'r2');
  eq('sửa công thức', (await client.updateExportRecipe('r1', { name: 'Mới', quality: 90 })).name, 'Mới');
  await client.deleteExportRecipe('r1');
  const src = client.exportRunZipSource('run/1');
  check(
    'nguồn ZIP có token và mã hoá id',
    src.url === 'http://thu.test/v1/export-runs/run%2F1/zip' && src.headers.Authorization === 'Bearer tok',
    src,
  );
  check('DELETE gọi đúng đường', calls.some(c => c.method === 'DELETE' && c.url.endsWith('/v1/export-recipes/r1')));

  const seen: { method: string; path: string; body: unknown }[] = [];
  const api = createFeaturesApi(async (method, path, body) => {
    seen.push({ method, path, body });
    if (path.endsWith('/images/img1/export-recipes')) {
      return { runId: 'rA', jobIds: null, count: 0, skipped: 2 };
    }
    return { runId: 'rB', jobIds: ['j1', 'j2'], count: 2, skipped: 0 };
  });
  const one = await api.exportImageRecipes('img1', ['a', 'b']);
  eq('xuất ảnh theo công thức chuẩn hoá jobIds null', one, { runId: 'rA', jobIds: [], count: 0, skipped: 2 });
  eq('body ảnh chỉ có recipeIds', seen[0], {
    method: 'POST',
    path: '/v1/images/img1/export-recipes',
    body: { recipeIds: ['a', 'b'] },
  });
  const many = await api.exportSessionRecipes('s/1', ['a'], { minRating: 4, flaggedOnly: true });
  eq('xuất buổi chụp theo công thức', many, { runId: 'rB', jobIds: ['j1', 'j2'], count: 2, skipped: 0 });
  eq('đường và body buổi chụp', seen[1], {
    method: 'POST',
    path: '/v1/sessions/s%2F1/export-recipes',
    body: { recipeIds: ['a'], minRating: 4, flaggedOnly: true },
  });
}

console.log('\nKho công thức');
async function storeTests() {
  const rows: ExportRecipeRecord[] = [{ ...recipe }];
  const api = {
    listExportRecipes: async () => [...rows],
    createExportRecipe: async (input: unknown) => {
      const made = { ...recipe, id: 'r2', name: (input as { name: string }).name };
      rows.push(made);
      return made;
    },
    updateExportRecipe: async (id: string, input: unknown) => {
      const i = rows.findIndex(r => r.id === id);
      const saved = { ...rows[i]!, name: (input as { name: string }).name };
      rows[i] = saved;
      return saved;
    },
    deleteExportRecipe: async (id: string) => {
      const i = rows.findIndex(r => r.id === id);
      if (i >= 0) rows.splice(i, 1);
    },
  };
  const store = new ExportRecipeStore(api);
  await store.reload();
  check('tải danh sách', store.getSnapshot().loaded && store.getSnapshot().recipes.length === 1);
  await store.create({ ...EMPTY_RECIPE_DRAFT, name: 'Facebook' });
  check('tạo thêm vào danh sách', store.getSnapshot().recipes.map(r => r.id).join() === 'r1,r2');
  await store.update('r2', { ...EMPTY_RECIPE_DRAFT, name: 'Bạn bè' });
  check('sửa giữ vị trí', store.getSnapshot().recipes[1]?.name === 'Bạn bè');
  await store.remove('r1');
  check('xoá khỏi danh sách', store.getSnapshot().recipes.map(r => r.id).join() === 'r2');

  const off = new ExportRecipeStore({
    listExportRecipes: async () => {
      throw new ApiError('not_configured', 'chưa bật', 501);
    },
    createExportRecipe: async () => recipe,
    updateExportRecipe: async () => recipe,
    deleteExportRecipe: async () => {},
  });
  await off.reload();
  check('501 thì ẩn phần công thức thay vì báo lỗi', !off.getSnapshot().enabled && off.getSnapshot().error === null);

  const broken = new ExportRecipeStore({
    listExportRecipes: async () => {
      throw new ApiError('internal', 'lỗi', 500);
    },
    createExportRecipe: async () => recipe,
    updateExportRecipe: async () => recipe,
    deleteExportRecipe: async () => {},
  });
  await broken.reload();
  check('lỗi khác được giữ để hiện thử lại', broken.getSnapshot().enabled && broken.getSnapshot().error?.code === 'internal');
}

console.log('\nTheo dõi lượt xuất');
async function trackerTests() {
  check('chưa có runId thì chưa tải ZIP', !recipeRunZipReady(IDLE_RECIPE_RUN));
  const states: Record<string, 'queued' | 'done' | 'failed'> = { j1: 'queued', j2: 'done', j3: 'failed' };
  let polls = 0;
  const api = {
    exportSessionRecipes: async () => ({ runId: 'run1', jobIds: ['j1', 'j2', 'j3'], count: 3, skipped: 1 }),
    exportImageRecipes: async () => ({ runId: 'run2', jobIds: ['j1'], count: 1, skipped: 0 }),
    getJob: async (id: string) => {
      polls++;
      if (states[id] === 'queued') states[id] = 'done';
      return { id, kind: 'export', status: states[id]!, imageId: `img-${id}` };
    },
  };
  const tracker = new RecipeRunTracker(api, { sleep: async () => {}, initialDelayMs: 0 });
  await tracker.startSession('s1', ['a', 'b']);
  const snap = tracker.getSnapshot();
  check('bắt đầu lượt: có runId, việc và skipped', snap.runId === 'run1' && snap.jobs?.length === 3 && snap.skipped === 1, snap);
  await new Promise(r => setTimeout(r, 10));
  const doneSnap = tracker.getSnapshot();
  check('mọi việc kết thúc (kể cả hỏng) thì hết theo dõi', doneSnap.outcome === 'finished' && polls >= 3, doneSnap);
  check('tải ZIP được khi mọi việc đã kết thúc', recipeRunZipReady(doneSnap));
  check('lỗi của việc được giữ', doneSnap.jobs?.find(j => j.id === 'j3')?.status === 'failed');

  await tracker.startImage('img9', ['a']);
  check('xuất một ảnh dùng runId của nó', tracker.getSnapshot().runId === 'run2');
  await new Promise(r => setTimeout(r, 10));

  const empty = new RecipeRunTracker(
    {
      exportSessionRecipes: async () => ({ runId: '', jobIds: [], count: 0, skipped: 3 }),
      exportImageRecipes: async () => ({ runId: '', jobIds: [], count: 0, skipped: 0 }),
      getJob: async () => ({ id: 'x', kind: 'export', status: 'queued', imageId: '' }),
    },
    { sleep: async () => {} },
  );
  await empty.startSession('s1', ['a']);
  const es = empty.getSnapshot();
  check('không có ảnh khớp: kết thúc ngay, không tải ZIP', es.runId === null && es.outcome === 'finished' && !recipeRunZipReady(es), es);
}

console.log('\nLưu ZIP trên máy');
async function deviceTests() {
  const calls: string[] = [];
  const files = {
    writeJPEG: async () => '',
    download: async (url: string, headers: Record<string, string>, filename: string) => {
      calls.push(`download ${url} ${headers.Authorization} ${filename}`);
      return 'file://zip';
    },
    uploadFile: async () => ({ status: 200, body: '' }),
    remove: async () => {},
  };
  const exporter = new DeviceExporter({
    files,
    client: {
      exportRunZipSource: (runId: string) => ({
        url: `http://thu.test/v1/export-runs/${runId}/zip`,
        headers: { Authorization: 'Bearer t' },
      }),
    } as never,
    resolveUri: async () => null,
    render: async () => ({ base64: '', width: 0, height: 0, byteSize: 0 }),
    share: async (_uri, title) => {
      calls.push(`share ${title}`);
    },
  });
  await exporter.saveRecipeZip('run1', 'Cưới Minh & Lan');
  eq('tải ZIP qua native rồi mở bảng chia sẻ', calls, [
    'download http://thu.test/v1/export-runs/run1/zip Bearer t Cưới Minh & Lan công thức xuất.zip',
    'share Cưới Minh & Lan công thức xuất.zip',
  ]);
}

await apiTests();
await storeTests();
await trackerTests();
await deviceTests();

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
