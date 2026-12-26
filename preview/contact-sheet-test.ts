/**
 * Kiểm thử phía client của bảng ghép ảnh — chạy trong Node, không cần backend.
 *
 * Phần dễ sai ở đây là kẹp tham số cho khớp backend/internal/imaging/contactsheet
 * và đường dẫn/hàm tải file: ảnh bảng ghép phải đi thẳng từ máy chủ vào file qua
 * module native, KHÔNG thành base64 trong state React.
 *
 * Chạy:
 *   cd preview && npx tsx contact-sheet-test.ts
 */

import { ApiClient, memoryTokenStore } from '@app/api/client';
import {
  CONTACT_SHEET,
  contactSheetFileName,
  contactSheetPageCount,
  contactSheetParams,
  contactSheetPath,
} from '@app/api/contactSheet';
import { DeviceExporter } from '@app/export/deviceExport';
import type { ExportFiles } from '@app/export/nativeExport';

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

console.log('\nTham số và kẹp biên');
{
  eq('mặc định', contactSheetParams(), { cols: 4, cell: 320, page: 1 });
  eq('mặc định không đối số', contactSheetParams({}), { cols: 4, cell: 320, page: 1 });
  eq('kẹp trên', contactSheetParams({ cols: 99, cell: 9999, page: 5 }), { cols: 8, cell: 640, page: 5 });
  eq('kẹp dưới', contactSheetParams({ cols: 0, cell: 10, page: 0 }), { cols: 1, cell: 96, page: 1 });
  eq('số âm', contactSheetParams({ cols: -3, cell: -1, page: -9 }), { cols: 1, cell: 96, page: 1 });
  eq('NaN/Infinity về mặc định', contactSheetParams({ cols: NaN, cell: Infinity, page: NaN }), {
    cols: 4, cell: 320, page: 1,
  });
  eq('số lẻ cắt phần thập phân', contactSheetParams({ cols: 3.9, cell: 250.8, page: 2.7 }), {
    cols: 3, cell: 250, page: 2,
  });
  eq('biên hợp lệ giữ nguyên', contactSheetParams({ cols: 1, cell: 96, page: 1 }), { cols: 1, cell: 96, page: 1 });
  eq('biên trên giữ nguyên', contactSheetParams({ cols: 8, cell: 640, page: 1000 }), {
    cols: 8, cell: 640, page: 1000,
  });
  eq('hằng số khớp backend', [CONTACT_SHEET.defaultCols, CONTACT_SHEET.defaultCell, CONTACT_SHEET.rowsPerPage], [4, 320, 4]);
}

console.log('\nĐường dẫn API');
{
  eq(
    'mặc định ghi đủ ba tham số',
    contactSheetPath('abc'),
    '/v1/sessions/abc/contact-sheet?cols=4&cell=320&page=1',
  );
  eq(
    'kẹp trước khi gửi',
    contactSheetPath('abc', { cols: 50, cell: 50, page: 0 }),
    '/v1/sessions/abc/contact-sheet?cols=8&cell=96&page=1',
  );
  eq(
    'mã hoá id buổi chụp',
    contactSheetPath('a/b c', { cols: 2, page: 3 }),
    '/v1/sessions/a%2Fb%20c/contact-sheet?cols=2&cell=320&page=3',
  );
}

console.log('\nSố trang và tên file');
{
  eq('buổi rỗng: 0 trang', contactSheetPageCount(0, 4), 0);
  eq('40 ảnh / 16 ô mỗi trang = 3 trang', contactSheetPageCount(40, 4), 3);
  eq('vừa khít', contactSheetPageCount(16, 4), 1);
  eq('thiếu một ảnh là thêm trang', contactSheetPageCount(17, 4), 2);
  eq('1 cột → 4 ô/trang', contactSheetPageCount(5, 1), 2);
  eq('8 cột → 32 ô/trang', contactSheetPageCount(64, 8), 2);
  eq('cols ngoài khoảng vẫn kẹp', contactSheetPageCount(10, 99), 1);
  eq('NaN → 0 trang', contactSheetPageCount(NaN, 4), 0);

  eq('tên file có tên buổi và trang', contactSheetFileName('Cưới Minh & Lan', 2), 'Cưới Minh & Lan bảng ghép - trang 2.jpg');
  eq('bỏ ký tự cấm', contactSheetFileName('a/b:c*?"<>|', 1), 'a b c bảng ghép - trang 1.jpg');
  eq('rỗng → hfoto', contactSheetFileName('   ', 1), 'hfoto bảng ghép - trang 1.jpg');
  eq('trang ≤ 0 thành 1', contactSheetFileName('Cưới', 0), 'Cưới bảng ghép - trang 1.jpg');
  const long = contactSheetFileName('ệ'.repeat(100), 1);
  check('cắt theo điểm mã, không quá 60 ký tự tên', Array.from(long.split(' bảng ghép')[0]!).length === 60, long);
}

console.log('\nApiClient.contactSheetSource');
{
  const c = new ApiClient({ baseUrl: 'https://api.test///', tokens: memoryTokenStore('tok-1') });
  const src = c.contactSheetSource('s-1', { cols: 6, page: 2 });
  eq('URL có base và tham số đã kẹp', src.url, 'https://api.test/v1/sessions/s-1/contact-sheet?cols=6&cell=320&page=2');
  eq('có token thì gửi Bearer', src.headers, { Authorization: 'Bearer tok-1' });

  const anon = new ApiClient({ baseUrl: 'https://api.test', tokens: memoryTokenStore(null) });
  eq('không token thì không có header', anon.contactSheetSource('s-1').headers, {});
  eq(
    'không token vẫn kẹp tham số',
    anon.contactSheetSource('s-1', { cols: 100, cell: 10 }).url,
    'https://api.test/v1/sessions/s-1/contact-sheet?cols=8&cell=96&page=1',
  );
}

console.log('\nDeviceExporter tải bảng ghép qua native (pixel không qua JS)');
{
  const client = new ApiClient({ baseUrl: 'https://api.test', tokens: memoryTokenStore('tok-2') });
  const seen = { download: [] as { url: string; headers: Record<string, string>; name: string }[], share: [] as string[], removed: [] as string[] };
  const files: ExportFiles = {
    writeJPEG: async () => {
      throw new Error('không dùng');
    },
    uploadFile: async () => {
      throw new Error('không dùng');
    },
    download: async (url, headers, name) => {
      seen.download.push({ url, headers, name });
      return 'file:///tmp/bang-ghep.jpg';
    },
    remove: async uri => {
      seen.removed.push(uri);
    },
  };
  const exporter = new DeviceExporter({
    files,
    client,
    resolveUri: async () => null,
    render: async () => {
      throw new Error('không dùng');
    },
    share: async (uri, title) => {
      seen.share.push(`${uri}|${title}`);
    },
  });

  await exporter.saveContactSheet('s-9', 'Cưới', { cols: 50, page: 3 });
  eq('một lượt download', seen.download.length, 1);
  eq(
    'URL có tham số đã kẹp',
    seen.download[0]!.url,
    'https://api.test/v1/sessions/s-9/contact-sheet?cols=8&cell=320&page=3',
  );
  eq('mang token', seen.download[0]!.headers, { Authorization: 'Bearer tok-2' });
  eq('tên file gợi ý', seen.download[0]!.name, 'Cưới bảng ghép - trang 3.jpg');
  eq('mở bảng chia sẻ với file tạm', seen.share, ['file:///tmp/bang-ghep.jpg|Cưới bảng ghép - trang 3.jpg']);
  eq('xoá file tạm sau khi chia sẻ', seen.removed, ['file:///tmp/bang-ghep.jpg']);
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
if (failed > 0) process.exit(1);
