/**
 * Kiểm thử giao diện tiếng Anh (TM-08) — chạy trong Node, không cần backend.
 *
 * Gồm: từ điển vi/en đủ khoá và đủ placeholder như nhau, hàm t() thay tham số an
 * toàn, nhận/đổi/lưu ngôn ngữ, quét chữ Việt viết cứng trong UI mobile, và vẽ thật
 * vài màn hình chính bằng Vite SSR để chắc chúng hiện tiếng Anh khi locale en.
 *
 * Chạy:
 *   cd preview && npx tsx english-test.ts
 */

import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import ts from 'typescript';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';
import {
  detectLocale,
  getLocale,
  LANGUAGE_FILE,
  loadStoredLocale,
  normalizeLocaleTag,
  resolveLocale,
  setLocale,
  storeLocale,
  subscribeLocale,
  t,
  type LanguageStore,
  type MessageKey,
} from '@app/i18n';
import { en } from '@app/i18n/en';
import { vi } from '@app/i18n/vi';
import { ApiError } from '@app/api/client';
import { flagLabels } from '@app/features/cull/suggestions';
import { relativeTime } from '@app/features/history/summary';
import { buildPrintSheetHtml } from '@app/features/share/qrSheet';
import { ratingLabel } from '@app/features/stats/model';
import { auditLabel } from '@app/state/audit';
import { credentialProblem, errorText } from '@app/state/messages';
import { periodLabel } from '@app/state/purchases';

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

// --- từ điển ---
console.log('\nTừ điển vi/en');
{
  const viKeys = Object.keys(vi).sort();
  const enKeys = Object.keys(en).sort();
  eq('vi và en có cùng tập khoá', enKeys, viKeys);
  const empty = viKeys.filter(k => !vi[k as keyof typeof vi].trim() || !en[k as keyof typeof en].trim());
  eq('không có bản dịch rỗng', empty, []);
  const placeholders = (s: string) => [...s.matchAll(/\{([A-Za-z0-9_]+)\}/g)]
    .map(m => m[1]).filter(n => /^p\d+$/.test(n!)).sort();
  const mismatched = viKeys.filter(k => {
    const a = placeholders(vi[k as keyof typeof vi]).join(',');
    const b = placeholders(en[k as keyof typeof en]).join(',');
    return a !== b;
  });
  eq('mỗi khoá có cùng bộ tham số {p0}... ở hai ngôn ngữ', mismatched, []);
  check('khoá là tên tiếng Anh có nghĩa, không phải câu tiếng Việt',
    viKeys.every(k => /^[a-z][a-z0-9_]*$/.test(k)));
  check('bản tiếng Anh không còn ký tự Việt trong câu chữ (trừ tên riêng như Tiếng Việt)',
    Object.entries(en).every(([k, v]) => k === 'language_vi' || !/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]/.test(v as string)));
}

// --- t() và đổi ngôn ngữ ---
console.log('\nHàm t() và đổi ngôn ngữ');
{
  eq('mặc định tiếng Việt khi mới nạp', getLocale(), 'vi');
  eq('t trả câu tiếng Việt', t('try_again'), 'Thử lại');
  let notified = 0;
  const off = subscribeLocale(() => { notified++; });
  setLocale('en');
  eq('đổi sang en', [getLocale(), t('try_again')], ['en', 'Try again']);
  eq('người nghe được báo một lần', notified, 1);
  setLocale('en');
  eq('đặt lại cùng ngôn ngữ không báo thêm', notified, 1);
  setLocale('vi');
  eq('nghe được cả khi đổi về vi', [notified, t('try_again')], [2, 'Thử lại']);
  off();
  setLocale('en');
  eq('sau khi huỷ đăng ký không báo nữa', notified, 2);

  setLocale('vi');
  eq('thay tham số chuỗi và số',
    t('p0_finalized_p1_photos', { p0: 'Lan', p1: '28/30' }),
    'Lan đã chốt 28/30 ảnh');
  eq('tham số lặp lại nhiều lần',
    t('page_p0_p1', { p0: 2, p1: 5 }),
    'Trang 2/5');
  eq('thiếu tham số thì giữ chỗ trống, không in undefined',
    t('page_p0_p1', { p0: 2 }),
    'Trang 2/{p1}');
  eq('tham số thừa bị bỏ qua', t('done', { unused: 'x' }), 'Xong');
  eq('dấu ngoặc nhọn của mẫu tên file không bị thay khi không truyền tham số',
    t('goc_original_name_ten_session_name_ngay_shooting'),
    '{goc} tên gốc · {ten} tên buổi chụp · {ngay} ngày chụp · {so} số thứ tự. Đuôi luôn là .jpg.');
  setLocale('en');
  eq('t thay tham số khi locale en', t('page_p0_p1', { p0: 2, p1: 5 }), 'Page 2/5');
  eq('t khoá lạ trả lại chính tên khoá thay vì crash', t('khong_co_khoa_nay' as MessageKey), 'khong_co_khoa_nay');
}

// --- nhận ngôn ngữ thiết bị ---
console.log('\nNhận ngôn ngữ');
{
  eq('vi-VN là vi', [normalizeLocaleTag('vi-VN'), normalizeLocaleTag('vi'), normalizeLocaleTag('VI_vn')], ['vi', 'vi', 'vi']);
  eq('en-US là en', [normalizeLocaleTag('en-US'), normalizeLocaleTag('en'), normalizeLocaleTag('EN_gb')], ['en', 'en', 'en']);
  eq('ngôn ngữ khác là null', [normalizeLocaleTag('fr-FR'), normalizeLocaleTag('ja'), normalizeLocaleTag(''), normalizeLocaleTag(null)], [null, null, null, null]);
  eq('máy en dùng en, máy vi dùng vi', [detectLocale('en-US'), detectLocale('vi-VN')], ['en', 'vi']);
  eq('máy ngôn ngữ lạ mặc định tiếng Việt', [detectLocale('fr-FR'), detectLocale(null), detectLocale(undefined)], ['vi', 'vi', 'vi']);
  eq('lựa chọn đã lưu thắng ngôn ngữ máy',
    [resolveLocale('vi', 'en-US'), resolveLocale('en', 'vi-VN'), resolveLocale('xx', 'en-US'), resolveLocale(null, 'fr-FR')],
    ['vi', 'en', 'en', 'vi']);
}

// --- lưu lựa chọn ---
console.log('\nLưu lựa chọn ngôn ngữ');
async function testPersistence() {
  const files = new Map<string, string>();
  const store: LanguageStore = {
    async read(name) { return files.has(name) ? files.get(name)! : null; },
    async write(name, data) { files.set(name, data); },
  };
  eq('chưa lưu thì không có lựa chọn', await loadStoredLocale(store), null);
  await storeLocale(store, 'en');
  eq('ghi vào file settings/language', [...files.entries()], [[LANGUAGE_FILE, 'en']]);
  eq('đọc lại được en', await loadStoredLocale(store), 'en');
  await storeLocale(store, 'vi');
  eq('ghi đè thành vi', await loadStoredLocale(store), 'vi');
  files.set(LANGUAGE_FILE, 'tiếng pháp');
  eq('giá trị lạ bị bỏ qua', await loadStoredLocale(store), null);
  const broken: LanguageStore = {
    async read() { throw new Error('hỏng'); },
    async write() { throw new Error('hỏng'); },
  };
  eq('lỗi đọc trả null', await loadStoredLocale(broken), null);
  let threw = false;
  try { await storeLocale(broken, 'en'); } catch { threw = true; }
  check('lỗi ghi không làm app hỏng', !threw);
  eq('không có kho lưu thì bỏ qua', [await loadStoredLocale(null), await loadStoredLocale(undefined)], [null, null]);
  await storeLocale(null, 'en');
}

// --- câu chữ nghiệp vụ bằng tiếng Anh ---
console.log('\nCâu chữ nghiệp vụ tiếng Anh');
{
  setLocale('en');
  eq('errorText mạng', errorText(new ApiError('network', 'x')), 'Could not connect to the server. Check your network and try again.');
  eq('errorText đăng nhập sai', errorText(new ApiError('unauthorized', 'x'), 'signin'), 'Incorrect email or password.');
  eq('kiểm tra form đăng ký', [credentialProblem('sai', '', true), credentialProblem('a@b.c', 'ngan', true), credentialProblem('a@b.c', 'dai du 12 ky tu', true)],
    ['Email format is invalid.', 'Password must be at least 12 characters.', null]);
  eq('nhãn gợi ý chọn ảnh', flagLabels(['blurry', 'unknown']), ['May be blurry']);
  eq('thời gian tương đối', [relativeTime('2026-01-01T00:00:00Z', Date.parse('2026-01-01T00:00:30Z')), relativeTime('2026-01-01T00:00:00Z', Date.parse('2026-01-01T00:05:00Z'))],
    ['just now', '5 minutes ago']);
  eq('nhãn hoạt động', auditLabel('auth.signin'), 'Signed in with password');
  eq('nhãn số sao', ratingLabel('5'), '5 stars');
  eq('nhãn kỳ hạn', periodLabel({ unit: 'month', count: 3 }), '3 month');
  const sheet = buildPrintSheetHtml({ url: 'https://example.test/g/abc', sessionName: 'Minh & Lan' });
  check('phiếu in QR tiếng Anh', sheet.includes('lang="en"') && sheet.includes('Scan the code to open the album') && sheet.includes('QR sheet'));
  setLocale('vi');
  const sheetVi = buildPrintSheetHtml({ url: 'https://example.test/g/abc', sessionName: 'Minh & Lan' });
  check('phiếu in QR tiếng Việt', sheetVi.includes('lang="vi"') && sheetVi.includes('Quét mã để mở album') && sheetVi.includes('phiếu QR'));
}

// --- quét chữ Việt viết cứng trong UI mobile ---
console.log('\nQuét chữ Việt viết cứng trong mobile/src');
{
  const srcRoot = fileURLToPath(new URL('../mobile/src/', import.meta.url));
  // Quy tắc loại trừ (ghi rõ, có lý do):
  //  - i18n/vi.ts, i18n/en.ts: chính là bảng chữ.
  //  - demo/fixtures.ts, capture/demoCaptureSource.ts: dữ liệu mẫu/máy ảnh giả.
  //  - api/client.ts, capture/createNativeCaptureSource.ts, export/jpegMeta.ts,
  //    export/render*.ts, color/haldLut.ts, color/LutImage.tsx, features/share/qr.ts:
  //    thông điệp chẩn đoán nội bộ cho lập trình viên, không hiển thị trong UI;
  //    lỗi người dùng đều đi qua errorText hoặc chuỗi UserError đã dịch.
  //  - Khối <script>/shader dài trong color/adjust.ts (chú thích trong SkSL).
  //  - Comment, tên định danh, token mẫu tên file ({ten}, {so}...) không phải chuỗi UI.
  const excluded = new Set([
    'i18n/vi.ts', 'i18n/en.ts',
    'demo/fixtures.ts', 'capture/demoCaptureSource.ts',
    'api/client.ts', 'capture/createNativeCaptureSource.ts',
    'export/jpegMeta.ts', 'export/render.ts', 'export/render.web.ts',
    'color/haldLut.ts', 'color/LutImage.tsx', 'color/gradeShader.ts', 'color/toneCurve.ts',
    'features/share/qr.ts',
  ]);
  const VI = /[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐÀÁẢÃẠĂẰẮẲẴẶÂẦẤẨẪẬÈÉẺẼẸÊỀẾỂỄỆÌÍỈĨỊÒÓỎÕỌÔỒỐỔỖỘƠỜỚỞỠỢÙÚỦŨỤƯỪỨỬỮỰỲÝỶỸỴ]/;
  // Từ Việt không dấu vẫn lọt qua nếu chỉ soi dấu: giữ danh sách nhỏ các nhãn đã
  // từng bị sót trong chính đợt dịch này (sao, Xong, Cam, Lam, Trang, Cao).
  const VI_WORD = /\b(sao|Xong|Cam|Lam|Trang|Cao|Tham)\b/;
  const hits: string[] = [];
  const walk = (d: string): string[] => readdirSync(d).flatMap(f => {
    const p = join(d, f);
    if (statSync(p).isDirectory()) return walk(p);
    return /\.(ts|tsx)$/.test(f) ? [p] : [];
  });
  for (const file of walk(srcRoot)) {
    const rel = relative(srcRoot, file).split(sep).join('/');
    if (excluded.has(rel)) continue;
    const src = readFileSync(file, 'utf8');
    const sf = ts.createSourceFile(file, src, ts.ScriptTarget.Latest, true,
      file.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
    const note = (n: ts.Node, text: string) => {
      if (!text.trim() || text.includes('uniform ') || text.includes('float3')) return;
      if (!VI.test(text) && !VI_WORD.test(text)) return;
      const line = sf.getLineAndCharacterOfPosition(n.getStart(sf)).line + 1;
      hits.push(`${rel}:${line}: ${text.replace(/\s+/g, ' ').slice(0, 90)}`);
    };
    const visit = (n: ts.Node) => {
      if (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) {
        const p = n.parent;
        const skip = !p || ts.isImportDeclaration(p) || ts.isImportSpecifier(p) ||
          ts.isExportDeclaration(p) || ts.isLiteralTypeNode(p) ||
          (ts.isPropertyAssignment(p) && p.name === n) ||
          (ts.isJsxAttribute(p) && p.initializer === n) ||
          (ts.isCallExpression(p) && ts.isIdentifier(p.expression) && p.expression.text === 't');
        if (!skip) note(n, n.text);
      } else if (ts.isJsxAttribute(n) && n.initializer && ts.isStringLiteral(n.initializer)) {
        note(n, n.initializer.text);
      } else if (ts.isJsxText(n)) {
        note(n, n.text);
      } else if (ts.isTemplateExpression(n)) {
        const parts = [n.head.text, ...n.templateSpans.map(s => s.literal.text)].join(' ');
        note(n, parts);
      }
      ts.forEachChild(n, visit);
    };
    visit(sf);
  }
  if (hits.length) console.log(hits.join('\n'));
  eq('không còn chữ Việt viết cứng ngoài bảng chữ và ngoại lệ đã ghi', hits, []);
  // Chính file quét phải bắt được chữ Việt nếu ai đó thêm lại vào UI.
  const probe = ts.createSourceFile('probe.tsx', "const x = <Text>Chào bạn</Text>;", ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  let probed = false;
  const scanProbe = (n: ts.Node) => { if (ts.isJsxText(n) && VI.test(n.text)) probed = true; ts.forEachChild(n, scanProbe); };
  scanProbe(probe);
  check('bộ quét bắt được JSX text tiếng Việt', probed);
}

// --- màn hình chính hiển thị tiếng Anh ---
async function testScreens() {
  console.log('\nMàn hình chính khi locale en');
  const previewRoot = fileURLToPath(new URL('.', import.meta.url));
  const server = await createServer({
    configFile: join(previewRoot, 'vite.config.ts'),
    root: previewRoot,
    server: { middlewareMode: true },
    appType: 'custom',
    logLevel: 'error',
  });
  try {
    const ssrI18n = await server.ssrLoadModule('/../mobile/src/i18n/index.ts') as {
      setLocale(l: string): void; getLocale(): string;
    };
    const sessionsMod = await server.ssrLoadModule('/../mobile/src/screens/SessionsScreen.tsx') as { SessionsScreen: (p: unknown) => unknown };
    const clientsMod = await server.ssrLoadModule('/../mobile/src/screens/ClientsScreen.tsx') as { ClientsScreen: (p: unknown) => unknown };
    const signInMod = await server.ssrLoadModule('/../mobile/src/screens/SignInScreen.tsx') as { SignInScreen: (p: unknown) => unknown };
    const storageMod = await server.ssrLoadModule('/../mobile/src/screens/StorageScreen.tsx') as { StorageScreen: (p: unknown) => unknown };
    const noop = async () => {};
    ssrI18n.setLocale('en');
    eq('module SSR thấy locale en', ssrI18n.getLocale(), 'en');

    const sessions = renderToStaticMarkup(createElement(sessionsMod.SessionsScreen, {
      sessions: [], loading: false, error: null, onRetry: () => {}, hasMore: false,
      loadingMore: false, onLoadMore: () => {}, query: '', onSearch: () => {},
      onRename: noop, onDelete: noop, onOpenSession: () => {}, onCreateSession: noop,
      clients: [], onOpenClients: () => {}, onOpenSettings: () => {},
    }));
    check('SessionsScreen: tiêu đề/nút tiếng Anh',
      sessions.includes('Shooting session') && sessions.includes('0 sessions') &&
      sessions.includes('Settings') && sessions.includes('Client book'));
    check('SessionsScreen: không còn chữ Việt', !/Buổi chụp|Cài đặt|Sổ khách/.test(sessions));

    const clients = renderToStaticMarkup(createElement(clientsMod.ClientsScreen, {
      clients: [], loading: false, error: null, onRetry: () => {}, hasMore: false,
      loadingMore: false, onLoadMore: () => {}, query: '', onSearch: () => {},
      onCreate: noop, onOpenClient: () => {}, onBack: () => {},
    }));
    check('ClientsScreen: tiếng Anh',
      clients.includes('Client book') && clients.includes('New client') && clients.includes('Client book is empty'));
    check('ClientsScreen: không còn chữ Việt', !/Sổ khách|Khách mới|Chưa có/.test(clients));

    const signIn = renderToStaticMarkup(createElement(signInMod.SignInScreen, {
      apple: { visible: true, enabled: true, reason: '' },
      google: { visible: true, enabled: true, reason: '' },
      onEmail: async () => null, onOidc: noop, onMfa: noop,
      recovery: null, onRetryProviders: () => {}, notice: null, onOpenLegal: noop,
    }));
    check('SignInScreen: tiếng Anh',
      signIn.includes('Your color, right at the shoot') && signIn.includes('Sign in with Apple') &&
      signIn.includes('Sign in with Google') && signIn.includes('Use email'));
    check('SignInScreen: không còn chữ Việt', !/Màu của bạn|Đăng nhập|Dùng email/.test(signIn));

    const storage = renderToStaticMarkup(createElement(storageMod.StorageScreen, {
      options: [
        { provider: 'device', capabilities: [] },
        { provider: 'managed', capabilities: ['serverSideRender', 'enforcedQuota', 'durable'] },
      ],
      selected: 'managed', usage: null, onSelect: noop, purchases: null,
      drive: { open: noop, finish: noop, status: null },
      locale: 'en', onChangeLocale: () => {}, onBack: () => {},
    }));
    check('StorageScreen: tiếng Anh',
      storage.includes('Settings') && storage.includes('CHOICE') &&
      storage.includes('Device only') && storage.includes('hfoto storage') && storage.includes('English') &&
      storage.includes('Tiếng Việt'));
    check('StorageScreen: không còn chữ Việt trừ tên ngôn ngữ', !/Cài đặt|Dung lượng|Lựa chọn|Chỉ trên máy/.test(storage));

    ssrI18n.setLocale('vi');
    const sessionsVi = renderToStaticMarkup(createElement(sessionsMod.SessionsScreen, {
      sessions: [], loading: false, error: null, onRetry: () => {}, hasMore: false,
      loadingMore: false, onLoadMore: () => {}, query: '', onSearch: () => {},
      onRename: noop, onDelete: noop, onOpenSession: () => {}, onCreateSession: noop,
      clients: [], onOpenClients: () => {}, onOpenSettings: () => {},
    }));
    check('đổi lại vi thì màn hình vẽ lại tiếng Việt',
      sessionsVi.includes('Buổi chụp') && sessionsVi.includes('Cài đặt') && !sessionsVi.includes('Shooting session'));
  } finally {
    await server.close();
  }
}

async function main() {
  await testPersistence();
  await testScreens();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  if (failed > 0) process.exit(1);
}

void main();
