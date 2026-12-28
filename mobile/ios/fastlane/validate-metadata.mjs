#!/usr/bin/env node
// Kiểm nguồn sự thật của hồ sơ App Store trước khi dán vào App Store Connect.
//
// Chạy không cần Xcode hay tài khoản:
//   node mobile/ios/fastlane/validate-metadata.mjs
//   PUBLIC_BASE_URL=https://api.ten-mien.vn APP_REVIEW_DEMO_EMAIL=... \
//   APP_REVIEW_DEMO_PASSWORD=... node mobile/ios/fastlane/validate-metadata.mjs --strict
//
// --strict dùng lúc nộp thật: đòi URL công khai đã điền, tài khoản duyệt đã có
// trong biến môi trường, và đủ ảnh chụp đúng kích thước. Mặc định chỉ kiểm cấu
// trúc để chạy được trong CI mà không cần tài khoản.
import { existsSync, readFileSync, statSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = join(HERE, '..', '..', '..');
const STRICT = process.argv.includes('--strict');

if (process.argv.includes('--help') || process.argv.includes('-h')) {
  console.log('Cách dùng: node mobile/ios/fastlane/validate-metadata.mjs [--strict]');
  process.exit(0);
}

let passed = 0;
let failed = 0;
let warned = 0;
const errors = [];
const warnings = [];

function check(name, ok, detail) {
  if (ok) {
    passed++;
  } else {
    failed++;
    errors.push(`${name}${detail === undefined ? '' : ` — ${detail}`}`);
  }
}
function warn(name, detail) {
  warned++;
  warnings.push(`${name}${detail === undefined ? '' : ` — ${detail}`}`);
}
function section(title) {
  console.log(`\n== ${title} ==`);
}

const metadataPath = join(HERE, 'store-metadata.json');
let meta;
try {
  meta = JSON.parse(readFileSync(metadataPath, 'utf8'));
} catch (e) {
  console.error(`Không đọc được ${metadataPath}: ${e.message}`);
  process.exit(1);
}

const read = rel => readFileSync(join(ROOT, rel), 'utf8');

// --- Trường chữ theo giới hạn App Store Connect -----------------------------
section('Trường chữ');

const limits = [
  ['appName', 1, 30],
  ['subtitle', 1, 30],
  ['promotionalText', 0, 170],
  ['description', 1, 4000],
  ['keywords', 1, 100],
  ['releaseNotes', 1, 4000],
  ['copyright', 1, 100],
];
for (const [field, min, max] of limits) {
  const value = meta[field];
  const ok = typeof value === 'string' && value.trim().length >= min && [...value].length <= max;
  check(`${field} (${[...(value ?? '')].length}/${max} ký tự)`, ok, ok ? undefined : `phải có ${min}..${max} ký tự`);
}

check('appName giống mobile/app.json', (() => {
  try {
    return JSON.parse(read('mobile/app.json')).displayName === meta.appName;
  } catch {
    return false;
  }
})(), 'sửa appName hoặc mobile/app.json cho khớp');

check('bundleId giống project Xcode', read('mobile/ios/CameraPicture.xcodeproj/project.pbxproj')
  .includes(`PRODUCT_BUNDLE_IDENTIFIER = ${meta.bundleId};`), `project không khai ${meta.bundleId}`);

check('category là Photo & Video', meta.category === 'Photo & Video', String(meta.category));

const keywords = typeof meta.keywords === 'string' ? meta.keywords.split(',') : [];
check('keywords không có mục rỗng, không lặp, không có khoảng trắng thừa',
  keywords.length > 0 &&
    keywords.every(k => k.trim() === k && k.length > 0) &&
    new Set(keywords.map(k => k.toLowerCase())).size === keywords.length,
  'dùng dạng "từ khoá,từ khoá", không dấu phẩy thừa');

// --- Địa chỉ trang pháp lý trỏ đúng route server có -------------------------
section('URL chính sách, hỗ trợ, điều khoản');

const legalGo = read('backend/internal/legal/legal.go');
const legalPages = [...legalGo.matchAll(/"([a-z]+)":\s+"/g)].map(m => m[1]);
const envBase = (process.env.PUBLIC_BASE_URL ?? '').trim().replace(/\/+$/, '');
let base = envBase;
if (!base) {
  if (STRICT) {
    check('PUBLIC_BASE_URL đã đặt (--strict)', false, 'đặt https://<tên miền API công khai>');
  } else {
    warn('PUBLIC_BASE_URL chưa đặt', 'dùng https://example.invalid để kiểm cấu trúc');
  }
  base = 'https://example.invalid';
}
if (base) {
  let baseUrl = null;
  try {
    baseUrl = new URL(base);
  } catch {}
  check('PUBLIC_BASE_URL là URL https hợp lệ', baseUrl !== null && baseUrl.protocol === 'https:' && !baseUrl.search && !baseUrl.hash,
    base);
  if (STRICT && baseUrl) {
    const host = baseUrl.hostname;
    check('PUBLIC_BASE_URL là tên miền công khai (không phải localhost/nội bộ)',
      !/^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|0\.0\.0\.0$)|\.local$|\.invalid$/.test(host),
      host);
  }
}

for (const field of ['supportUrl', 'privacyPolicyUrl', 'termsUrl', 'marketingUrl']) {
  const raw = meta[field];
  check(`${field} dùng mẫu {{PUBLIC_BASE_URL}}`, typeof raw === 'string' && raw.startsWith('{{PUBLIC_BASE_URL}}/'),
    String(raw));
  const expanded = typeof raw === 'string' ? raw.replaceAll('{{PUBLIC_BASE_URL}}', base) : '';
  const unresolved = expanded.match(/\{\{[^}]+\}\}/);
  check(`${field} không còn chỗ trống chưa điền`, !unresolved, unresolved?.[0]);
  let parsed = null;
  try {
    parsed = new URL(expanded);
  } catch {}
  check(`${field} là URL hợp lệ`, parsed !== null, expanded);
  if (parsed) {
    const m = parsed.pathname.match(/^\/legal\/([a-z]+)$/);
    check(`${field} trỏ đúng route /legal/<trang> của server`, m !== null && legalPages.includes(m[1]),
      `route /legal/... không có trong legal.go (có: ${legalPages.join(', ')})`);
  }
}

// --- Ghi chú cho người duyệt, tài khoản thử, phân loại tuổi ---------------
section('Ghi chú duyệt, tài khoản thử, phân loại tuổi');

const review = meta.review ?? {};
check('review.notes có hướng dẫn chế độ dùng thử',
  typeof review.notes === 'string' &&
    review.notes.length > 0 && review.notes.length <= 4000 &&
    review.notes.includes('Chế độ dùng thử') &&
    review.notes.includes('Kết nối') &&
    review.notes.includes('Buổi chụp mới'),
  'cần nhắc "Chế độ dùng thử", "Buổi chụp mới", "Kết nối"');

const local = review.demoAccount?.localDev ?? {};
check('tài khoản thử local dùng tên miền giả .example',
  typeof local.email === 'string' && /@([a-z0-9-]+\.)?example$/.test(local.email),
  String(local.email));
check('mật khẩu tài khoản thử local đủ 12 ký tự (luật backend)', typeof local.password === 'string' && local.password.length >= 12);
check('ghi chú duyệt không chứa mật khẩu local', !review.notes?.includes(local.password));

const demoEmailEnv = review.demoAccount?.emailEnv;
const demoPassEnv = review.demoAccount?.passwordEnv;
const demos = [process.env[demoEmailEnv ?? ''], process.env[demoPassEnv ?? '']];
if (STRICT) {
  check(`đã đặt ${demoEmailEnv}`, typeof demos[0] === 'string' && demos[0].includes('@') && demos[0] !== local.email,
    'tạo tài khoản thử trên máy chủ production rồi truyền qua biến môi trường');
  check(`đã đặt ${demoPassEnv}`, typeof demos[1] === 'string' && demos[1].length >= 12 && demos[1] !== local.password);
} else if (!demos[0] || !demos[1]) {
  warn('tài khoản duyệt chưa truyền qua biến môi trường', `cần ${demoEmailEnv} và ${demoPassEnv} lúc nộp --strict`);
}

const age = meta.ageRating ?? {};
const allowedLevels = ['4+', '9+', '13+', '16+', '18+'];
check('ageRating.proposed thuộc bảng phân loại hiện hành', allowedLevels.includes(age.proposed), String(age.proposed));
const answers = age.ascAnswers ?? {};
const contentKeys = ['violence', 'sexualContent', 'profanity', 'gambling', 'drugs', 'horror'];
check('câu trả lời nội dung đều là "none"', contentKeys.every(k => answers[k] === 'none'),
  JSON.stringify(answers));
check('không quảng cáo, không truy cập web mở', answers.advertising === false && answers.unrestrictedWebAccess === false);
check('đề xuất 4+ khớp câu trả lời không có nội dung bị phản đối',
  !(age.proposed === '4+' && (contentKeys.some(k => answers[k] !== 'none') || answers.advertising === true || answers.unrestrictedWebAccess === true)));

// --- Nhãn quyền riêng tư khớp PrivacyInfo.xcprivacy và docs/release.md ----
section('Nhãn quyền riêng tư');

const manifest = read('mobile/ios/CameraPicture/PrivacyInfo.xcprivacy');
const declared = [...new Set([...manifest.matchAll(/<string>NSPrivacyCollectedDataType(?!Purpose)(\w+)<\/string>/g)]
  .map(m => m[1]))].sort();
const labels = meta.privacyLabels ?? {};
check('dataTypes khớp NSPrivacyCollectedDataType trong PrivacyInfo.xcprivacy',
  Array.isArray(labels.dataTypes) &&
    JSON.stringify([...labels.dataTypes].sort()) === JSON.stringify(declared),
  `metadata: ${JSON.stringify(labels.dataTypes)} / manifest: ${JSON.stringify(declared)}`);
check('tracking = false khớp PrivacyInfo.xcprivacy',
  labels.tracking === false && /<key>NSPrivacyTracking<\/key>\s*<false\/>/.test(manifest));
check('linkedToUser = true', labels.linkedToUser === true);
check('purpose = App Functionality', labels.purpose === 'App Functionality');
const releaseDoc = read('docs/release.md');
for (const type of declared) {
  check(`docs/release.md giải thích ${type}`, releaseDoc.includes(`\`${type}\``));
}

// --- Không secret, không thông tin cá nhân thật ----------------------------
section('Không secret / thông tin cá nhân trong metadata');

const rawMeta = readFileSync(metadataPath, 'utf8');
for (const [name, pattern] of [
  ['private key', /-----BEGIN [A-Z ]*PRIVATE KEY-----/],
  ['tên file khoá ký', /AuthKey_|\.p8\b|\.mobileprovision\b|\.p12\b|\.cer\b/],
  ['chữ ký số / mật khẩu nhúng', /(?:password|secret|token)\s*[:=]\s*["'][^"']{6,}["']/i],
]) {
  check(`không có ${name}`, !pattern.test(rawMeta));
}
const allowedEmailDomains = ['hfoto.example', 'example.com', 'example.org', 'example.net'];
const emails = [...rawMeta.matchAll(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g)].map(m => m[0]);
const badEmails = emails.filter(e => !allowedEmailDomains.some(d => e.toLowerCase().endsWith(`@${d}`)));
check('mọi email trong metadata là địa chỉ giả (.example/example.com)', badEmails.length === 0, badEmails.join(', '));
check('không có số điện thoại', !/(?<![\w+])(?:\+84|0)[35789]\d{8}(?!\w)/.test(rawMeta));

// --- Ảnh chụp màn hình ------------------------------------------------------
section('Ảnh chụp màn hình');

const shots = meta.screenshots ?? {};
const view = shots.viewport ?? {};
check('kích thước ảnh = viewport × scale',
  view.width * view.scale === shots.widthPx && view.height * view.scale === shots.heightPx,
  `${view.width}×${view.scale} = ${view.width * view.scale}, ${view.height}×${view.scale} = ${view.height * view.scale}`);
const accepted = {
  '6.9-inch': [[1320, 2868], [1290, 2796]],
  '6.5-inch': [[1284, 2778], [1242, 2688]],
};
check(`kích thước ${shots.widthPx}×${shots.heightPx} nằm trong bảng App Store cho ${shots.display}`,
  (accepted[shots.display] ?? []).some(([w, h]) => w === shots.widthPx && h === shots.heightPx),
  `App Store nhận: ${JSON.stringify(accepted[shots.display] ?? [])}`);

const items = Array.isArray(shots.items) ? shots.items : [];
check('có 3..10 ảnh', items.length >= 3 && items.length <= 10, `${items.length} ảnh`);
const files = items.map(i => i.file);
check('tên file ảnh duy nhất, đuôi .png, không chứa đường dẫn',
  new Set(files).size === files.length && files.every(f => /^[a-z0-9-]+\.png$/.test(f ?? '')),
  files.join(', '));
for (const item of items) {
  check(`ảnh ${item.file} có slug, hash, caption`,
    [item.slug, item.hash, item.caption].every(v => typeof v === 'string' && v.trim().length > 0));
}

function pngSize(path) {
  const buf = readFileSync(path);
  if (buf.length < 24 || buf.readUInt32BE(0) !== 0x89504e47 || buf.readUInt32BE(4) !== 0x0d0a1a0a) return null;
  return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
}

const shotsDir = join(HERE, 'screenshots', shots.display, meta.locale);
let missingShots = 0;
for (const item of items) {
  const path = join(shotsDir, item.file ?? '');
  if (!existsSync(path) || !statSync(path).isFile()) {
    missingShots++;
    if (STRICT) {
      check(`có ảnh ${shots.display}/${meta.locale}/${item.file}`, false, 'chạy node mobile/ios/fastlane/screenshots.mjs');
    } else {
      warn(`chưa có ảnh ${item.file}`, 'chạy node mobile/ios/fastlane/screenshots.mjs');
    }
    continue;
  }
  const size = pngSize(path);
  check(`${item.file} là PNG ${shots.widthPx}×${shots.heightPx}`,
    size !== null && size.width === shots.widthPx && size.height === shots.heightPx,
    size ? `${size.width}×${size.height}` : 'không phải PNG');
}
if (missingShots === 0) check('có đủ ảnh chụp đã khai', true);

// --- Tổng kết ---------------------------------------------------------------
if (warnings.length > 0 && !STRICT) {
  console.log('\nCảnh báo:');
  for (const w of warnings) console.log(`  - ${w}`);
}
if (errors.length > 0) {
  console.log('\nLỗi:');
  for (const e of errors) console.log(`  - ${e}`);
}
console.log(`\n${passed} đạt, ${failed} lỗi, ${warned} cảnh báo`);
process.exit(failed === 0 ? 0 : 1);
