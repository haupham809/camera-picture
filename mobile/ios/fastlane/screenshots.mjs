#!/usr/bin/env node
// Sinh ảnh chụp màn hình App Store từ bản xem trước (preview/) bằng Chrome headless.
//
// Vì sao dùng preview thay vì điều khiển giao diện simulator: preview nạp ĐÚNG các
// màn hình ở mobile/src (chỉ thay react-native bằng react-native-web) và có sẵn
// hash chọn màn hình + dữ liệu mẫu tổng hợp, nên chụp lại được nhiều màn hình
// không cần thao tác tay. Hạn chế: màu ảnh là xấp xỉ bằng CSS filter (không phải
// LUT Skia), không có thanh trạng thái iOS, và nút Apple/Google luôn hiện dù bản
// build thật chỉ hiện nhà cung cấp đã cấu hình. Xem docs/store-submission.md.
//
// Kích thước lấy từ store-metadata.json: mặc định 440×956 @3x = 1320×2868,
// kích thước 6.9-inch App Store yêu cầu.
//
//   node mobile/ios/fastlane/screenshots.mjs
//   PREVIEW_URL=http://127.0.0.1:5244 node mobile/ios/fastlane/screenshots.mjs
import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { existsSync, mkdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const HERE = dirname(fileURLToPath(import.meta.url));
const ROOT = join(HERE, '..', '..', '..');
const PREVIEW_DIR = join(ROOT, 'preview');
const meta = JSON.parse(readFileSync(join(HERE, 'store-metadata.json'), 'utf8'));
const shots = meta.screenshots;

function argValue(name) {
  const i = process.argv.indexOf(name);
  return i >= 0 ? process.argv[i + 1] : undefined;
}
if (process.argv.includes('--help') || process.argv.includes('-h')) {
  console.log('Cách dùng: node mobile/ios/fastlane/screenshots.mjs [--url URL] [--out THƯ-MỤC] [--only slug]');
  process.exit(0);
}
if (shots.viewport.width * shots.viewport.scale !== shots.widthPx ||
    shots.viewport.height * shots.viewport.scale !== shots.heightPx) {
  console.error('store-metadata.json: viewport × scale không khớp widthPx × heightPx');
  process.exit(1);
}

const outDir = argValue('--out') ?? join(HERE, 'screenshots', shots.display, meta.locale);
const only = argValue('--only');
const items = only ? shots.items.filter(i => i.slug === only) : shots.items;
if (items.length === 0) {
  console.error(`Không có màn hình nào khớp --only ${only}`);
  process.exit(1);
}

const CHROME = process.env.CHROME_PATH ??
  ({
    win32: 'C:/Program Files/Google/Chrome/Application/chrome.exe',
    darwin: '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  }[process.platform] ?? '/usr/bin/google-chrome');
if (!existsSync(CHROME)) {
  console.error(`Không tìm thấy Chrome: ${CHROME}. Đặt CHROME_PATH hoặc cài Google Chrome.`);
  process.exit(1);
}

const defaultPort = Number(process.env.PREVIEW_PORT ?? 5244);
let previewUrl = (argValue('--url') ?? process.env.PREVIEW_URL ?? `http://127.0.0.1:${defaultPort}`).replace(/\/+$/, '');
let vite = null;

async function reachable(url) {
  try {
    const r = await fetch(url + '/', { signal: AbortSignal.timeout(1500) });
    return r.ok;
  } catch {
    return false;
  }
}

async function stopVite() {
  if (!vite) return;
  vite.kill('SIGTERM');
  await new Promise(r => {
    vite.once('exit', r);
    setTimeout(r, 1500);
  });
  vite = null;
}
process.on('SIGINT', async () => { await stopVite(); process.exit(130); });

if (!(await reachable(previewUrl))) {
  const u = new URL(previewUrl);
  const port = u.port || '5244';
  const viteBin = join(PREVIEW_DIR, 'node_modules', '.bin', 'vite');
  if (!existsSync(viteBin)) {
    console.error(`Bản xem trước chưa chạy và không thấy ${viteBin}. Chạy: cd preview && npm install`);
    process.exit(1);
  }
  console.log(`Khởi động preview trên ${previewUrl} ...`);
  vite = spawn(viteBin, ['--host', u.hostname, '--port', port, '--strictPort'], {
    cwd: PREVIEW_DIR,
    stdio: ['ignore', 'ignore', 'pipe'],
  });
  let err = '';
  vite.stderr.on('data', d => { err += d; });
  const deadline = Date.now() + 30000;
  while (!(await reachable(previewUrl))) {
    if (vite.exitCode !== null || Date.now() > deadline) {
      console.error(`Không khởi động được preview (${previewUrl}).\n${err}`);
      await stopVite();
      process.exit(1);
    }
    await new Promise(r => setTimeout(r, 300));
  }
}

const requireFromPreview = createRequire(join(PREVIEW_DIR, 'package.json'));
const puppeteer = requireFromPreview('puppeteer-core');

let browser = null;
let failures = 0;
try {
  mkdirSync(outDir, { recursive: true });
  browser = await puppeteer.launch({
    executablePath: CHROME,
    headless: true,
    args: ['--no-sandbox', '--disable-gpu', '--force-color-profile=srgb'],
  });
  const page = await browser.newPage();
  await page.setViewport({
    width: shots.viewport.width,
    height: shots.viewport.height,
    deviceScaleFactor: shots.viewport.scale,
  });

  for (const item of items) {
    const pageErrors = [];
    const onConsole = msg => {
      const text = msg.text();
      if (msg.type() === 'error' && /same key|unique "key"/i.test(text)) pageErrors.push(text);
    };
    page.on('console', onConsole);

    await page.goto(`${previewUrl}/#${item.hash}`, { waitUntil: 'networkidle0' });
    await page.evaluate(() =>
      Promise.all(
        [...document.images]
          .filter(i => !i.complete)
          .map(i => new Promise(r => { i.onload = i.onerror = r; })),
      ),
    );
    await new Promise(r => setTimeout(r, 500));

    const info = await page.evaluate(() => ({
      innerWidth: window.innerWidth,
      scrollWidth: document.body.scrollWidth,
      text: document.body.innerText,
    }));
    if (info.scrollWidth > info.innerWidth) {
      console.warn(`  ! ${item.file}: tràn ngang (${info.scrollWidth} > ${info.innerWidth})`);
    }
    if (pageErrors.length > 0) {
      console.error(`  ✗ ${item.file}: lỗi React key trùng — ${pageErrors[0]}`);
      failures++;
    }

    const target = join(outDir, item.file);
    await page.screenshot({ path: target });
    const buf = readFileSync(target);
    const width = buf.readUInt32BE(16);
    const height = buf.readUInt32BE(20);
    if (buf.readUInt32BE(0) !== 0x89504e47 || width !== shots.widthPx || height !== shots.heightPx) {
      console.error(`  ✗ ${item.file}: kích thước ${width}×${height}, cần ${shots.widthPx}×${shots.heightPx}`);
      failures++;
    } else {
      console.log(`  ✓ ${item.file}  ${width}×${height}  (#${item.hash})`);
    }
    page.off('console', onConsole);
  }
} finally {
  if (browser) await browser.close();
  await stopVite();
}

if (failures > 0) {
  console.error(`\n${failures} ảnh lỗi.`);
  process.exit(1);
}
console.log(`\nĐã ghi ${items.length} ảnh vào ${outDir}`);
