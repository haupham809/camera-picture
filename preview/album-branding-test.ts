/**
 * Kiểm thử thương hiệu album: luật màu/tương phản (khớp
 * backend/internal/gallery/branding.go), luật thuần của trang khách
 * (backend/internal/gallery/web/branding.js) và store của app — trong Node,
 * không cần React hay backend.
 *
 * Chạy:
 *   cd preview && npx tsx album-branding-test.ts
 */

import { readFileSync } from 'node:fs';
import { ApiError, type AlbumBranding } from '@app/api/client';
import {
  ACCENT_SURFACE,
  accentProblem,
  AlbumBrandingStore,
  contrastRatio,
  DEFAULT_ACCENT,
  EMPTY_ALBUM_BRANDING,
  IDLE_ALBUM_BRANDING,
  MIN_ACCENT_CONTRAST,
  relativeLuminance,
  resolveAccent,
  validateAccent,
  type AlbumBrandingClient,
} from '@app/state/albumBranding';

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

console.log('\nThương hiệu: validate màu nhấn');
{
  eq('rỗng = mặc định', validateAccent('   '), '');
  eq('chữ hoa chuẩn hoá', validateAccent(' #4C8DFF '), '#4c8dff');
  for (const bad of ['#fff', '#12345', '#1234567', 'red', 'rgb(0,0,0)', '#gggggg', '#123456; background:red', '123456']) {
    eq(`từ chối ${bad}`, validateAccent(bad), null);
  }
  check('accentProblem báo lỗi cho màu sai', accentProblem('red') !== null);
  check('accentProblem chấp nhận rỗng', accentProblem('') === null);
}

console.log('\nThương hiệu: tương phản WCAG');
{
  check('đen/trắng = 21:1', Math.abs(contrastRatio('#000000', '#ffffff') - 21) < 1e-9);
  eq('luminance trắng = 1', Math.round(relativeLuminance('#ffffff') * 1e6) / 1e6, 1);
  eq('luminance đen = 0', relativeLuminance('#000000'), 0);

  const inputs = [
    '', '#4c8dff', '#ffffff', '#ffff00', '#000000', '#050505', '#1a1a1a', '#232327',
    '#777777', '#ff0000', '#00ff00', '#0000ff', '#ff00ff', '#00ffff', '#ff8800', '#bada55',
    'không phải màu',
  ];
  for (const input of inputs) {
    const r = resolveAccent(input);
    check(
      `${JSON.stringify(input)} → ${r.accent}/${r.ink}: đủ tương phản`,
      /^#[0-9a-f]{6}$/.test(r.accent) &&
        (r.ink === '#000000' || r.ink === '#ffffff') &&
        r.contrast >= MIN_ACCENT_CONTRAST - 1e-9 &&
        r.inkContrast >= 4.5 - 1e-9,
      JSON.stringify(r),
    );
  }
  for (const [input, want] of [
    ['#ffff00', { accent: '#ffff00', ink: '#000000', adjusted: false }],
    ['#ffffff', { accent: '#ffffff', ink: '#000000', adjusted: false }],
    ['#4c8dff', { accent: '#4c8dff', ink: '#000000', adjusted: false }],
    ['#000000', { accent: '#8a8a8a', ink: '#000000', adjusted: true }],
    ['', { accent: DEFAULT_ACCENT, ink: '#000000', adjusted: false }],
    ['#bad', { accent: DEFAULT_ACCENT, ink: '#000000', adjusted: false }],
  ] as const) {
    const r = resolveAccent(input);
    eq(`màu ${JSON.stringify(input)}`, { accent: r.accent, ink: r.ink, adjusted: r.adjusted }, want);
  }
  const dark = resolveAccent('#000000');
  check('màu đen được kéo sáng và báo adjusted', dark.adjusted && dark.accent !== '#000000');
  check('nền nền tối dùng để tính là #232327', ACCENT_SURFACE === '#232327');
}

console.log('\nThương hiệu: trang khách lọc dữ liệu thương hiệu');
{
  const src = readFileSync(new URL('../backend/internal/gallery/web/branding.js', import.meta.url), 'utf8');
  const branding = new Function(`${src}; return branding;`)() as {
    hex(v: unknown): string;
    parse(raw: unknown): {
      studioName: string; greeting: string; accent: string; accentInk: string;
      hasLogo: boolean; hasCover: boolean;
    };
  };
  eq('hex nhận chữ hoa', branding.hex('#FFB000'), '#ffb000');
  eq('hex bỏ CSS lạ', branding.hex('#ffb000; background:red'), '');
  eq('hex bỏ chuỗi rỗng/không phải string', [branding.hex(''), branding.hex(123)], ['', '']);
  const p = branding.parse({
    studioName: '<b>Studio</b>', greeting: 'Chào\nbạn', accent: '#FFB000', accentInk: '#000000',
    hasLogo: true, hasCover: 'yes',
  });
  eq('parse giữ chữ nguyên và chỉ nhận hex/cờ tuyệt đối', p, {
    studioName: '<b>Studio</b>', greeting: 'Chào\nbạn', accent: '#ffb000', accentInk: '#000000',
    hasLogo: true, hasCover: false,
  });
  eq('parse chịu được null', branding.parse(null), {
    studioName: '', greeting: '', accent: '', accentInk: '', hasLogo: false, hasCover: false,
  });
}

const baseBranding: AlbumBranding = {
  studioName: 'Studio A',
  accent: '#ffff00',
  resolvedAccent: '#ffff00',
  accentInk: '#000000',
  greeting: 'Chào bạn',
  logo: null,
  cover: null,
};
const imageInfo = {
  width: 80, height: 40, byteSize: 123, sha256: 'a'.repeat(64), updatedAt: '2026-12-28T00:00:00Z',
  pngBase64: 'iVBORw0KGgo=',
};

function fakeClient(overrides: Partial<AlbumBrandingClient> = {}) {
  const calls: { name: string; args: unknown[] }[] = [];
  const client: AlbumBrandingClient = {
    async albumBranding() {
      calls.push({ name: 'albumBranding', args: [] });
      return baseBranding;
    },
    async putAlbumBranding(input) {
      calls.push({ name: 'putAlbumBranding', args: [input] });
      return { ...baseBranding, ...input, resolvedAccent: input.accent, accentInk: '#000000' };
    },
    async deleteAlbumBranding() {
      calls.push({ name: 'deleteAlbumBranding', args: [] });
    },
    async putAlbumBrandingImage(kind, pngBase64) {
      calls.push({ name: 'putAlbumBrandingImage', args: [kind, pngBase64] });
      return imageInfo;
    },
    async deleteAlbumBrandingImage(kind) {
      calls.push({ name: 'deleteAlbumBrandingImage', args: [kind] });
    },
    ...overrides,
  };
  return { client, calls };
}

console.log('\nThương hiệu: store của app');
{
  const { client, calls } = fakeClient();
  const store = new AlbumBrandingStore(client);
  eq('trạng thái ban đầu rỗng', store.getSnapshot(), IDLE_ALBUM_BRANDING);
  await store.reload();
  eq('đã tải', [store.getSnapshot().loaded, store.getSnapshot().enabled, store.getSnapshot().branding.studioName], [true, true, 'Studio A']);

  const saved = await store.save({ studioName: '  Studio B  ', accent: ' #FFB000 ', greeting: ' Chào mới ' });
  eq('gửi đúng dữ liệu đã cắt và bỏ hoa màu', calls.find(c => c.name === 'putAlbumBranding')?.args,
    [{ studioName: 'Studio B', accent: '#ffb000', greeting: 'Chào mới' }]);
  eq('state theo bản đã lưu', [saved.studioName, saved.accent, store.getSnapshot().branding.studioName], ['Studio B', '#ffb000', 'Studio B']);
  eq('lưu xong không còn saving', store.getSnapshot().saving, false);

  let rejected = false;
  try {
    await store.save({ studioName: 'x', accent: 'red', greeting: '' });
  } catch {
    rejected = true;
  }
  check('màu sai bị từ chối trước khi gọi mạng', rejected &&
    calls.filter(c => c.name === 'putAlbumBranding').length === 1);

  await store.uploadImage('logo', 'QUJD');
  eq('gửi ảnh logo', calls.find(c => c.name === 'putAlbumBrandingImage')?.args, ['logo', 'QUJD']);
  eq('logo vào state', store.getSnapshot().branding.logo?.sha256, imageInfo.sha256);
  eq('upload xong không còn uploading', store.getSnapshot().uploading, null);
  await store.uploadImage('cover', 'REVG');
  eq('ảnh bìa vào state', [store.getSnapshot().branding.logo !== null, store.getSnapshot().branding.cover !== null], [true, true]);
  await store.removeImage('logo');
  eq('gỡ logo', [store.getSnapshot().branding.logo, store.getSnapshot().branding.cover !== null], [null, true]);

  const failing = new AlbumBrandingStore(fakeClient({
    async albumBranding() {
      throw new ApiError('not_configured', 'chưa bật album', 501);
    },
  }).client);
  await failing.reload();
  eq('501 thì ẩn phần thương hiệu', [failing.getSnapshot().enabled, failing.getSnapshot().loaded], [false, true]);

  const broken = new AlbumBrandingStore(fakeClient({
    async albumBranding() {
      throw new ApiError('network', 'mất mạng', 0);
    },
  }).client);
  await broken.reload();
  eq('lỗi mạng thành ApiError', [broken.getSnapshot().loaded, broken.getSnapshot().error?.code], [false, 'network']);

  const strict: AlbumBrandingClient = {
    ...fakeClient().client,
  };
  const emptyStore = new AlbumBrandingStore({
    ...strict,
    async albumBranding() {
      return { ...baseBranding, accent: '', resolvedAccent: '', accentInk: '' };
    },
  });
  await emptyStore.reload();
  eq('màu thiếu được bù mặc định', [emptyStore.getSnapshot().branding.resolvedAccent, emptyStore.getSnapshot().branding.accentInk], [DEFAULT_ACCENT, '#000000']);
  eq('hằng rỗng khớp', EMPTY_ALBUM_BRANDING.studioName, '');
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
