/**
 * Kiểm thử báo cáo doanh thu studio phía app (TN-23): từ điển vi/en, khoảng
 * ngày UTC, controller thuần (không React), chuẩn hoá API, nguồn CSV và màn hình
 * hiển thị tiếng Anh/tiếng Việt qua Vite SSR.
 *
 * Chạy:
 *   cd preview && npx tsx studio-reports-test.ts
 */

import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { ApiClient, memoryTokenStore } from '@app/api/client';
import { setLocale, t } from '@app/i18n';
import { vi } from '@app/i18n/vi';
import { en } from '@app/i18n/en';
import { createFeaturesApi, type StudioReport } from '@app/features/api';
import { DeviceExporter } from '@app/export/deviceExport';
import {
  barPercent, bucketLabel, groupByFor, IDLE_STUDIO_REPORTS, maxBucketRevenue, quickRange,
  reportRangeText, serviceKindText, StudioReportController, validateReportRange,
} from '@app/state/studioReports';
import type { StudioReportsActions } from '@app/screens/StudioReportsSection';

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

const sampleReport = (over: Partial<StudioReport> = {}): StudioReport => ({
  from: '2026-12-01T00:00:00Z', to: '2027-01-01T00:00:00Z', groupBy: 'day', timezone: 'UTC', currency: 'VND',
  generatedAt: '2027-01-02T00:00:00Z',
  summary: {
    revenueReceived: 235000, revenueOrders: 4, newOrders: 6, newOrderValue: 410000, avgOrderValue: 68333,
    unpaidOrders: 4, unpaidNotPaid: 2, unpaidPartial: 2, amountDue: 155000, depositsCount: 3, depositsReceived: 1600000,
    bookingExpectedRemaining: 5500000, bookingRequests: 5,
  },
  series: [
    { bucket: '2026-12-01', revenue: 0, revenueOrders: 0, newOrders: 0, newOrderValue: 0, deposits: 0, depositCount: 0 },
    { bucket: '2026-12-02', revenue: 100000, revenueOrders: 1, newOrders: 2, newOrderValue: 180000, deposits: 500000, depositCount: 1 },
    { bucket: '2026-12-03', revenue: 50000, revenueOrders: 1, newOrders: 0, newOrderValue: 0, deposits: 0, depositCount: 0 },
  ],
  bookings: {
    byStatus: { pending: 2, confirmed: 1, completed: 1, cancelled: 1, total: 5 },
    deposits: { count: 3, amount: 1600000 },
    expectedRemaining: 5500000,
  },
  bySize: [{ key: '13x18', label: '13×18 cm', widthMm: 130, heightMm: 180, quantity: 5, amount: 125000 }],
  byService: [
    { kind: 'print', quantity: 12, amount: 230000 },
    { kind: 'digital', quantity: 4, amount: 180000 },
  ],
  byPackage: [{ name: 'Wedding Basic', requests: 2, value: 5000000 }],
  ...over,
});

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

console.log('\nBáo cáo doanh thu: từ điển vi/en');
{
  const keys = Object.keys(vi).filter(k => k.startsWith('reports_'));
  check('có đủ khoá reports_ mới', keys.length >= 30, String(keys.length));
  check('en có đủ khoá reports_ không rỗng',
    keys.every(k => k in en && String((en as Record<string, string>)[k]).trim() !== ''));
  check('khoá tải CSV có ở cả hai ngôn ngữ',
    'could_not_download_studio_report' in vi && 'could_not_download_studio_report' in en);
  const placeholders = (s: string) => [...s.matchAll(/\{([A-Za-z0-9_]+)\}/g)].map(m => m[1]).sort();
  check('khoá reports_ cùng bộ placeholder ở hai ngôn ngữ',
    keys.every(k => JSON.stringify(placeholders(vi[k as keyof typeof vi])) ===
      JSON.stringify(placeholders(en[k as keyof typeof en]))));
  setLocale('en');
  check('câu tiếng Anh không có dấu Việt',
    keys.every(k => !/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]/i.test(en[k as keyof typeof en])));
  eq('nhãn mục en', t('reports_section'), 'REVENUE REPORT');
  eq('nút CSV en', t('reports_download_csv'), 'Download CSV');
  setLocale('vi');
  eq('nhãn mục vi', t('reports_section'), 'BÁO CÁO DOANH THU');
  eq('nút CSV vi', t('reports_download_csv'), 'Tải CSV');
}

console.log('\nBáo cáo doanh thu: khoảng ngày UTC và hàm thuần');
{
  setLocale('vi');
  const dec = new Date(Date.UTC(2026, 11, 15, 23, 30));
  eq('tháng này', quickRange('this_month', dec), { from: '2026-12-01', to: '2027-01-01' });
  eq('tháng trước', quickRange('last_month', dec), { from: '2026-11-01', to: '2026-12-01' });
  eq('quý này (tháng 12)', quickRange('quarter', dec), { from: '2026-10-01', to: '2027-01-01' });
  eq('quý này (tháng 2)', quickRange('quarter', new Date(Date.UTC(2026, 1, 3))), { from: '2026-01-01', to: '2026-04-01' });
  eq('tháng 1 năm sau không tràn năm', quickRange('this_month', new Date(Date.UTC(2026, 11, 31, 23, 59))).to, '2027-01-01');
  eq('tháng 1 lùi về tháng 12 năm trước', quickRange('last_month', new Date(Date.UTC(2027, 0, 5))), { from: '2026-12-01', to: '2027-01-01' });

  eq('khoảng hợp lệ', validateReportRange('2026-12-01', '2026-12-31'), null);
  eq('đúng 366 ngày hợp lệ', validateReportRange('2026-01-01', '2027-01-01'), null);
  eq('sai định dạng', validateReportRange('01/12/2026', '2026-12-31'), t('reports_range_format'));
  eq('ngày không tồn tại', validateReportRange('2026-02-31', '2026-12-31'), t('reports_range_format'));
  eq('from sau to', validateReportRange('2026-12-31', '2026-12-01'), t('reports_range_order'));
  eq('quá 366 ngày', validateReportRange('2026-01-01', '2027-01-02'), t('reports_range_too_long'));
  eq('from bằng to hợp lệ', validateReportRange('2026-12-01', '2026-12-01'), null);

  eq('gom theo ngày cho tháng', groupByFor('2026-12-01', '2026-12-31'), 'day');
  eq('gom theo tháng cho quý', groupByFor('2026-10-01', '2026-12-31'), 'month');
  eq('32 ngày vẫn theo ngày', groupByFor('2026-01-01', '2026-02-01'), 'day');
  eq('33 ngày chuyển theo tháng', groupByFor('2026-01-01', '2026-02-02'), 'month');

  eq('nhãn cột ngày', bucketLabel('2026-12-05', 'day'), '5');
  setLocale('vi');
  eq('nhãn cột tháng vi', bucketLabel('2026-12', 'month'), 'T12');
  setLocale('en');
  eq('nhãn cột tháng en', bucketLabel('2026-12', 'month'), 'M12');
  setLocale('vi');
  eq('dịch vụ bản in', serviceKindText('print'), 'Bản in');
  eq('dịch vụ bản số', serviceKindText('digital'), 'Bản số');
  eq('dịch vụ lạ giữ nguyên', serviceKindText('other'), 'other');
  eq('chiều cao cột 0', barPercent(0, 100), 0);
  eq('chiều cao cột nửa', barPercent(50, 100), 50);
  eq('chiều cao tối thiểu cho giá trị dương', barPercent(1, 100000), 4);
  eq('chiều cao max', maxBucketRevenue(sampleReport()), 100000);
  eq('chiều cao max khi chưa có báo cáo', maxBucketRevenue(null), 0);
  eq('nhãn khoảng', reportRangeText('quarter'), 'Quý này');
}

console.log('\nBáo cáo doanh thu: controller thuần');
async function controllerTest() {
  setLocale('vi');
  const calls: { ownerId: string; from: string; to: string; groupBy: string }[] = [];
  const now = () => new Date(Date.UTC(2026, 11, 15, 12, 0));
  const ctl = new StudioReportController({
    load: async args => {
      calls.push(args);
      return sampleReport({ groupBy: args.groupBy });
    },
  }, now);
  eq('trạng thái đầu rỗng', IDLE_STUDIO_REPORTS.report, null);

  await ctl.open('studio-1');
  let st = ctl.getSnapshot();
  eq('mở lần đầu nạp tháng này theo ngày', calls[0], { ownerId: 'studio-1', from: '2026-12-01', to: '2027-01-01', groupBy: 'day' });
  check('đã có báo cáo', st.loaded && !!st.report && st.loadedKey === 'studio-1|2026-12-01|2027-01-01|day');
  eq('không có lỗi', st.error, null);

  await ctl.open('studio-1');
  eq('mở lại cùng studio tải lại kỳ đang xem', calls.length, 2);
  eq('lần hai vẫn kỳ cũ', calls[1], calls[0]);

  await ctl.selectRange('quarter');
  st = ctl.getSnapshot();
  eq('quý: khoảng', [st.from, st.to, st.groupBy], ['2026-10-01', '2027-01-01', 'month']);
  eq('quý: gọi API theo tháng', calls[2], { ownerId: 'studio-1', from: '2026-10-01', to: '2027-01-01', groupBy: 'month' });

  await ctl.open('studio-2');
  st = ctl.getSnapshot();
  eq('đổi studio về lại tháng này', [st.ownerId, st.rangeKind, st.from, st.to, st.groupBy], ['studio-2', 'this_month', '2026-12-01', '2027-01-01', 'day']);
  eq('studio mới: nạp lại', calls[3], { ownerId: 'studio-2', from: '2026-12-01', to: '2027-01-01', groupBy: 'day' });

  await ctl.selectRange('custom');
  eq('tuỳ chọn chỉ đổi chế độ, chưa gọi', [ctl.getSnapshot().rangeKind, calls.length], ['custom', 4]);
  ctl.setCustomFrom('2026-12-10');
  ctl.setCustomTo('2026-12-01');
  await ctl.applyCustom();
  st = ctl.getSnapshot();
  eq('khoảng ngược bị chặn tại máy', [st.error, calls.length, st.from, st.to], [t('reports_range_order'), 4, '2026-12-01', '2027-01-01']);

  ctl.setCustomFrom(' 2026-11-15 ');
  ctl.setCustomTo('2026-12-15');
  await ctl.applyCustom();
  st = ctl.getSnapshot();
  eq('khoảng tuỳ chọn hợp lệ', [st.error, st.from, st.to, st.groupBy, calls.length], [null, '2026-11-15', '2026-12-15', 'day', 5]);
  eq('gọi API với khoảng tuỳ chọn', calls[4], { ownerId: 'studio-2', from: '2026-11-15', to: '2026-12-15', groupBy: 'day' });

  ctl.setCustomFrom('2026-01-01');
  ctl.setCustomTo('2026-03-01');
  await ctl.applyCustom();
  eq('khoảng dài tự gom theo tháng', [ctl.getSnapshot().groupBy, calls[5]?.groupBy], ['month', 'month']);

  // Phản hồi cũ về muộn không ghi đè phản hồi mới.
  const first = deferred<StudioReport>();
  const second = deferred<StudioReport>();
  const queued = [first.promise, second.promise];
  const race = new StudioReportController({ load: () => queued.shift()! }, now);
  const p1 = race.open('studio-1');
  const p2 = race.selectRange('last_month');
  second.resolve(sampleReport({ from: 'B', to: 'B' }));
  await p2;
  first.resolve(sampleReport({ from: 'A', to: 'A' }));
  await p1;
  eq('bỏ phản hồi về muộn', race.getSnapshot().report?.from, 'B');
  eq('phản hồi muộn không đổi trạng thái đang xem', race.getSnapshot().loadedKey?.includes('2026-11'), true);

  // Lỗi API theo mã ổn định.
  const failing = (code: string) => new StudioReportController({ load: async () => { throw Object.assign(new Error('x'), { name: 'ApiError', code, status: 403 }); } }, now);
  for (const [code, key] of [['forbidden', 'reports_error_forbidden'], ['not_found', 'reports_error_not_found'], ['invalid_input', 'reports_error_invalid']] as const) {
    const c = failing(code);
    await c.open('studio-1');
    eq(`lỗi ${code} dịch đúng`, c.getSnapshot().error, t(key));
  }
  const rate = failing('rate_limited');
  await rate.open('studio-1');
  eq('lỗi rate_limited dịch theo errorText', rate.getSnapshot().error, t('you_tried_too_many_times_wait_a_few_minutes_and'));

  ctl.reset();
  eq('reset xoá trạng thái', ctl.getSnapshot(), IDLE_STUDIO_REPORTS);
}

console.log('\nBáo cáo doanh thu: client API và nguồn CSV');
async function apiTest() {
  const calls: { m: string; p: string; b: unknown }[] = [];
  const partial = {
    from: '2026-12-01T00:00:00Z', to: '2027-01-01T00:00:00Z', groupBy: 'month',
    summary: { revenueReceived: 235000, newOrders: 6 },
    series: [{ bucket: '2026-12', revenue: 235000, revenueOrders: 4, newOrders: 6, newOrderValue: 410000, deposits: 1600000, depositCount: 3 }],
    bookings: { byStatus: { pending: 2, confirmed: 1, completed: 1, cancelled: 1, total: 5 }, deposits: { count: 3, amount: 1600000 }, expectedRemaining: 5500000 },
    bySize: [{ key: '13x18', label: '13×18 cm', widthMm: 130, heightMm: 180, quantity: 5, amount: 125000 }],
    byService: [{ kind: 'print', quantity: 12, amount: 230000 }],
    byPackage: [{ name: 'Cưới căn bản', requests: 2, value: 5000000 }],
  };
  const api = createFeaturesApi((async <T,>(m: string, p: string, b?: unknown) => {
    calls.push({ m, p, b });
    return partial as T;
  }));
  const rep = await api.getStudioReport('studio-1', { from: '2026-12-01', to: '2026-12-31', groupBy: 'month' });
  eq('gọi đúng đường dẫn và query', calls[0], { m: 'GET', p: '/v1/studios/studio-1/reports?from=2026-12-01&to=2026-12-31&groupBy=month', b: undefined });
  check('chuẩn hoá số liệu', rep.summary.revenueReceived === 235000 && rep.summary.newOrders === 6 &&
    rep.summary.avgOrderValue === 0 && rep.summary.unpaidOrders === 0 && rep.series.length === 1 &&
    rep.byPackage[0]?.name === 'Cưới căn bản' && rep.bookings.byStatus.total === 5, JSON.stringify(rep));
  eq('nhóm theo tháng giữ nguyên', rep.groupBy, 'month');

  const empty = await createFeaturesApi(async () => null as never).getStudioReport('s', {});
  check('phản hồi null chuẩn hoá thành mảng rỗng',
    Array.isArray(empty.series) && empty.series.length === 0 && Array.isArray(empty.bySize) &&
    Array.isArray(empty.byService) && Array.isArray(empty.byPackage) && empty.summary.amountDue === 0);

  const client = new ApiClient({ baseUrl: 'https://api.test/', tokens: memoryTokenStore('tok') });
  eq('nguồn CSV đúng URL + token', client.studioReportCsvSource('studio-1', { from: '2026-12-01', to: '2026-12-31', groupBy: 'month' }), {
    url: 'https://api.test/v1/studios/studio-1/reports.csv?from=2026-12-01&to=2026-12-31&groupBy=month',
    headers: { Authorization: 'Bearer tok' },
  });

  // DeviceExporter tải CSV đúng tên file rồi mở bảng chia sẻ.
  const downloaded: { url: string; headers: Record<string, string>; name: string }[] = [];
  const shared: string[] = [];
  const exporter = new DeviceExporter({
    files: {
      writeJPEG: async () => '',
      download: async (url, headers, name) => {
        downloaded.push({ url, headers, name });
        return `file:///x/${name}`;
      },
      uploadFile: async () => ({ status: 200, body: '{}' }),
      remove: async () => {},
    },
    client: { studioReportCsvSource: client.studioReportCsvSource.bind(client) } as never,
    resolveUri: async () => null,
    render: async () => { throw new Error('không dùng'); },
    share: async (uri, title) => { shared.push(`${uri}|${title}`); },
  });
  await exporter.saveStudioReportCsv('studio-1', '2026-12-01', '2026-12-31', 'day');
  eq('tải CSV đúng nguồn và tên file', downloaded[0], {
    url: 'https://api.test/v1/studios/studio-1/reports.csv?from=2026-12-01&to=2026-12-31&groupBy=day',
    headers: { Authorization: 'Bearer tok' },
    name: 'bao-cao-doanh-thu-2026-12-01-2026-12-31.csv',
  });
  eq('mở bảng chia sẻ với file vừa tải', shared, ['file:///x/bao-cao-doanh-thu-2026-12-01-2026-12-31.csv|bao-cao-doanh-thu-2026-12-01-2026-12-31.csv']);

  const noSource = new DeviceExporter({
    files: { writeJPEG: async () => '', download: async () => '', uploadFile: async () => ({ status: 200, body: '' }), remove: async () => {} },
    client: {} as never,
    resolveUri: async () => null,
    render: async () => { throw new Error('không dùng'); },
    share: async () => {},
  });
  let missingMessage = '';
  try {
    await noSource.saveStudioReportCsv('s', '2026-12-01', '2026-12-31', 'day');
  } catch (e) {
    missingMessage = (e as Error).message;
  }
  eq('thiếu nguồn CSV báo lỗi đã dịch', missingMessage, t('could_not_download_studio_report'));
}

console.log('\nBáo cáo doanh thu: màn hình SSR tiếng Anh/Việt');
async function screenTest() {
  const previewRoot = fileURLToPath(new URL('.', import.meta.url));
  const server = await createServer({
    configFile: join(previewRoot, 'vite.config.ts'),
    root: previewRoot,
    server: { middlewareMode: true },
    appType: 'custom',
    logLevel: 'error',
  });
  try {
    const ssrI18n = (await server.ssrLoadModule('/../mobile/src/i18n/index.ts')) as { setLocale(l: string): void };
    const mod = (await server.ssrLoadModule('/../mobile/src/screens/StudioReportsSection.tsx')) as {
      StudioReportsSection: (p: unknown) => unknown;
    };
    const actions = (over: Partial<StudioReportsActions> = {}): StudioReportsActions => ({
      ownerId: 'studio-1', rangeKind: 'this_month', from: '2026-12-01', to: '2027-01-01', groupBy: 'day',
      customFrom: '2026-12-01', customTo: '2027-01-01', loading: false, loaded: true,
      report: sampleReport(), error: null,
      onSelectRange: () => {}, onSetCustomFrom: () => {}, onSetCustomTo: () => {},
      onApplyCustom: () => {}, onReload: () => {}, onDownloadCsv: async () => {},
      ...over,
    });

    ssrI18n.setLocale('en');
    const htmlEn = renderToStaticMarkup(createElement(mod.StudioReportsSection, { reports: actions() }));
    for (const want of [
      'REVENUE REPORT', 'This month', 'Last month', 'This quarter', 'Custom', 'Received', '235.000 VND',
      'Outstanding', 'Booking deposits', 'New orders', 'Average per order', 'Expected booking balance',
      'BY PRINT SIZE', '13×18 cm', 'BY SERVICE', 'Prints', 'Digital', 'Download CSV',
      'BOOKING REQUESTS BY STATUS', 'Pending confirmation: 2', 'aria-label="2026-12-02: 100.000"',
    ]) {
      check(`màn hình en có "${want}"`, htmlEn.includes(want));
    }
    check('màn hình en không còn chữ Việt', !/[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]/i.test(htmlEn.replace(/Tháng|Tuỳ/g, '')));

    ssrI18n.setLocale('vi');
    const htmlVi = renderToStaticMarkup(createElement(mod.StudioReportsSection, { reports: actions() }));
    for (const want of ['BÁO CÁO DOANH THU', 'Tháng này', 'Đã thu', '235.000 đ', 'Chưa thu', 'Tải CSV', '13×18 cm', 'Bản in']) {
      check(`màn hình vi có "${want}"`, htmlVi.includes(want));
    }

    const htmlCustom = renderToStaticMarkup(createElement(mod.StudioReportsSection, {
      reports: actions({ rangeKind: 'custom', customFrom: '2026-11-15', customTo: '2026-12-15', onDownloadCsv: undefined }),
    }));
    check('chế độ tuỳ chọn hiện ô ngày và nút áp dụng', htmlCustom.includes('2026-11-15') && htmlCustom.includes('2026-12-15') && htmlCustom.includes('Xem báo cáo'));
    check('không có module tải file thì ẩn nút CSV', !htmlCustom.includes('Tải CSV'));

    const htmlEmpty = renderToStaticMarkup(createElement(mod.StudioReportsSection, {
      reports: actions({ rangeKind: 'this_month', report: sampleReport({ series: [{ bucket: '2026-12-01', revenue: 0, revenueOrders: 0, newOrders: 0, newOrderValue: 0, deposits: 0, depositCount: 0 }] }) }),
    }));
    check('biểu đồ rỗng có câu giải thích', htmlEmpty.includes('Chưa có doanh thu đã thu trong khoảng này.'));
  } finally {
    await server.close();
  }
}

async function main() {
  await controllerTest();
  await apiTest();
  await screenTest();
  console.log(`\n${passed} đạt, ${failed} hỏng`);
  if (failed > 0) process.exit(1);
}

void main();
