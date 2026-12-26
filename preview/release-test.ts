/**
 * Kiểm thử cấu hình phát hành — chạy trong Node, không cần Xcode.
 *
 * Phần lớn là thứ chỉ hỏng ở bản đã lên App Store: địa chỉ máy chủ trỏ về 127.0.0.1, URL
 * scheme khai ba nơi lệch nhau, nhãn riêng tư thiếu một loại dữ liệu.
 *
 * Chạy:
 *   cd preview && npx tsx release-test.ts
 */
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { createDemoCaptureSource } from '@app/capture/demoCaptureSource';
import type { CaptureEvent } from '@app/capture/types';
import { DRIVE_LINK_PREFIX, parseDriveDeepLink } from '@app/state/driveLink';
import { legalUrl } from '@app/state/legalLinks';
import { TetherController, type TetherSnapshot } from '@app/state/tetherController';

let passed = 0;
let failed = 0;
function check(name: string, ok: boolean, detail?: unknown): void {
  if (ok) passed++;
  else {
    failed++;
    console.log(`  ✗ ${name}`, detail ?? '');
  }
}

const root = fileURLToPath(new URL('..', import.meta.url));
const read = (path: string) => readFileSync(root + path, 'utf8');

console.log('Kiểm thử cấu hình phát hành');

// --- địa chỉ máy chủ lúc build ---

function build(CONFIGURATION: string, PLATFORM_NAME: string, HFOTO_API_BASE_URL?: string) {
  const env: Record<string, string> = { PATH: process.env.PATH ?? '', CONFIGURATION, PLATFORM_NAME };
  if (HFOTO_API_BASE_URL !== undefined) env.HFOTO_API_BASE_URL = HFOTO_API_BASE_URL;
  const r = spawnSync('/bin/sh', [`${root}mobile/ios/check-release-config.sh`], {
    env: env as NodeJS.ProcessEnv,
    encoding: 'utf8',
  });
  return { ok: r.status === 0, out: r.stdout + r.stderr };
}

for (const url of [
  undefined, '', 'http://api.example.com', 'api.example.com', 'https://', 'https://localhost',
  'https://127.0.0.1:8420', 'https://192.168.1.5', 'https://10.0.0.2', 'https://172.20.1.1',
  'https://mac.local', 'https://maychu', 'https://u:p@api.example.com', 'https://api.example.com?x=1',
  'https://api.example.com x',
]) {
  const r = build('Release', 'iphoneos', url);
  check(`Release máy thật từ chối ${url}`, !r.ok && r.out.startsWith('error: ') && r.out.includes('HFOTO_API_BASE_URL'), r);
}
check('Release máy thật nhận https', build('Release', 'iphoneos', 'https://api.example.com').ok);
check('Release máy thật nhận https kèm cổng và đường dẫn', build('Release', 'iphoneos', 'https://api.example.com:8443/hfoto').ok);
check('cấu hình lạ được coi là phát hành', !build('AdHoc', 'iphoneos', 'http://127.0.0.1:8420').ok);
check('Release simulator chạy với server trên máy Mac', build('Release', 'iphonesimulator', 'http://127.0.0.1:8420').ok);
check('Debug máy thật nhận IP trong Wi-Fi', build('Debug', 'iphoneos', 'http://192.168.1.5:8420').ok);
const loopback = build('Debug', 'iphoneos', 'http://127.0.0.1:8420');
check('Debug máy thật cảnh báo 127.0.0.1', loopback.ok && loopback.out.startsWith('warning: '), loopback);
check('địa chỉ thiếu http bị chặn cả ở Debug', !build('Debug', 'iphonesimulator', '127.0.0.1:8420').ok);

const project = read('mobile/ios/CameraPicture.xcodeproj/project.pbxproj');
check('Xcode gọi script kiểm tra', project.includes('$SRCROOT/check-release-config.sh'));
check('Release không có địa chỉ mặc định cho máy thật', project.includes('HFOTO_API_BASE_URL = "";'));

const plist = read('mobile/ios/CameraPicture/Info.plist');
check('Info.plist lấy địa chỉ từ build setting', plist.includes('<string>$(HFOTO_API_BASE_URL)</string>'));
check('không khai quyền mà app không dùng', !/NSLocation|NSCameraUsage/.test(plist));
check('không có câu xin quyền rỗng', !/UsageDescription<\/key>\s*<string>\s*<\/string>/.test(plist));

// RCTDeviceInfo đọc delegate.window mà không hỏi trước; chỉ XCUITest mới thấy app văng.
check('AppDelegate có window cho React Native',
  /class AppDelegate[^}]*var window: UIWindow\?/.test(read('mobile/ios/CameraPicture/AppDelegate.swift')));

// --- quay lại app sau khi liên kết Drive ---

const scheme = DRIVE_LINK_PREFIX.split(':')[0]!;
check('scheme có trong Info.plist', plist.includes(`<string>${scheme}</string>`));
check('máy chủ dùng đúng địa chỉ đó', read('backend/internal/api/drive_callback.go').includes(`"${DRIVE_LINK_PREFIX}"`));
const link = parseDriveDeepLink('hfoto://drive?code=4%2F0A&state=s-1');
check('đọc được URL quay lại', link?.kind === 'ok' && link.code === '4/0A' && link.state === 's-1', link);
check('người dùng từ chối', parseDriveDeepLink('hfoto://drive?error=access_denied&state=s')?.kind === 'denied');
check('URL đăng nhập Google không bị nhầm là Drive',
  parseDriveDeepLink('com.googleusercontent.apps.1:/oauth2redirect?code=c&state=s') === null &&
    parseDriveDeepLink('hfoto://drive-khac?code=c&state=s') === null);

// --- trang pháp lý ---

check('địa chỉ trang pháp lý', legalUrl('https://api.example.com/', 'privacy') === 'https://api.example.com/legal/privacy');

// --- nhãn riêng tư ---

const manifest = read('mobile/ios/CameraPicture/PrivacyInfo.xcprivacy');
const declared = [...manifest.matchAll(/<string>NSPrivacyCollectedDataType(?!Purpose)(\w+)<\/string>/g)].map(m => m[1]!);
const releaseDoc = read('docs/release.md');
check('có khai dữ liệu thu thập', declared.length > 0);
for (const type of declared) check(`docs/release.md giải thích ${type}`, releaseDoc.includes(`\`${type}\``));

// --- máy ảnh giả ---

const factory = read('mobile/ios/CaptureSource/CaptureBackendFactory.swift');
const uses = ['CaptureSourceModule.swift', 'CameraBackend.swift', 'UnavailableBackend.swift']
  .filter(f => /MockBackend\(\)/.test(read(`mobile/ios/CaptureSource/${f}`)));
check('chỉ factory tạo máy ảnh giả', factory.includes('MockBackend()') && uses.length === 0, uses);
check('bản phát hành mặc định tắt dùng thử', /#if DEBUG\s+true\s+#else\s+false\s+#endif/.test(factory));

const codes = (text: string, pattern: RegExp) => [...text.matchAll(pattern)].map(m => m[1]!).sort().join();
const swiftCodes = codes(
  read('mobile/ios/CaptureSource/CameraBackend.swift').split('enum CaptureErrorCode')[1]!.split('\n}')[0]!,
  /case (\w+)/g,
);
const tsCodes = codes(
  read('mobile/src/capture/types.ts').split('export type CaptureErrorCode =')[1]!.split(';')[0]!,
  /'(\w+)'/g,
);
check('mã lỗi máy ảnh khớp giữa Swift và TypeScript', swiftCodes === tsCodes, { swiftCodes, tsCodes });

// Bản build chưa nối được máy thật phải nói thẳng, không để màn hình "đang tìm" mãi.
{
  const demo = createDemoCaptureSource();
  const listeners: ((e: CaptureEvent) => void)[] = [];
  let snapshot: TetherSnapshot | undefined;
  let stopped = false;
  const it = new TetherController({
    source: {
      ...demo,
      subscribe: l => (listeners.push(l), () => {}),
      startDiscovery: () => () => void (stopped = true),
    },
    client: null,
    sessionId: 's',
    onChange: s => (snapshot = s),
  });
  it.start();
  for (const l of listeners) l({ type: 'error', code: 'cameraUnavailable', message: '' });
  check('nói rõ chưa kết nối được máy thật và chỉ sang dùng thử',
    !!snapshot?.error?.includes('chưa kết nối được máy ảnh thật') && snapshot.error.includes('Chế độ dùng thử'), snapshot?.error);
  check('thôi tìm máy', stopped && snapshot?.discovering === false);
  it.dispose();
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
