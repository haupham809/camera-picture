/**
 * Kiểm thử thống kê buổi chụp phía mobile — chạy trong Node, không cần React
 * Native hay backend: hàm dựng biểu đồ, ApiClient.sessionStats, controller và
 * điều hướng nút quay lại. Khớp với server thật là chuyện của itest.ts.
 *
 * Chạy:
 *   cd preview && npx tsx session-stats-test.ts
 */

import { ApiClient, ApiError, memoryTokenStore, type SessionStats } from '@app/api/client';
import {
  activeHours,
  barPercent,
  barWidth,
  formatKeepRate,
  hasMissing,
  hourLabel,
  maxBucketCount,
  missingRows,
  ratingLabel,
} from '@app/features/stats/model';
import { backFrom, sessionIdOf } from '@app/state/navigation';
import {
  IDLE_SESSION_STATS,
  SessionStatsWatcher,
  type SessionStatsClient,
} from '@app/state/sessionStats';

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

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function stats(overrides: Partial<SessionStats> = {}): SessionStats {
  return {
    sessionId: 's1',
    total: 12,
    kept: 10,
    rejected: 2,
    flagged: 3,
    keepRate: 10 / 12,
    byHour: [{ value: '09', count: 2 }],
    byRating: [{ value: '5', count: 1 }],
    byLens: [{ value: 'L85', count: 4 }],
    byFocal: [{ value: '85mm', count: 4 }],
    byISO: [{ value: '400', count: 4 }],
    byShutter: [{ value: '1/250', count: 4 }],
    missing: { noExif: 1, lens: 2, focal: 2, iso: 2, shutter: 2 },
    ...overrides,
  };
}

console.log('\nThống kê: hàm dựng biểu đồ');
{
  eq('max rỗng', maxBucketCount([]), 0);
  eq('max bình thường', maxBucketCount([{ value: 'a', count: 2 }, { value: 'b', count: 5 }]), 5);

  eq('0 ảnh thì thanh rỗng', barPercent(0, 10), 0);
  eq('max 0 thì thanh rỗng', barPercent(3, 0), 0);
  eq('nửa thanh', barPercent(5, 10), 50);
  eq('đầy thanh', barPercent(10, 10), 100);
  eq('thanh nhỏ tối thiểu 2%', barPercent(1, 10000), 2);
  eq('âm không vẽ', barPercent(-1, 10), 0);
  eq('barWidth đúng đơn vị phần trăm', barWidth(5, 10), '50%');

  eq('tỉ lệ giữ làm tròn', formatKeepRate(10 / 12), '83%');
  eq('tỉ lệ giữ 0', formatKeepRate(0), '0%');
  eq('tỉ lệ giữ 1', formatKeepRate(1), '100%');
  eq('tỉ lệ kẹp trên', formatKeepRate(2), '100%');
  eq('tỉ lệ kẹp dưới', formatKeepRate(-1), '0%');
  eq('tỉ lệ không hợp lệ', formatKeepRate(Number.NaN), '0%');

  eq(
    'giờ chỉ giữ giờ có ảnh, đúng thứ tự',
    activeHours([
      { value: '00', count: 0 },
      { value: '09', count: 2 },
      { value: '10', count: 0 },
      { value: '16', count: 3 },
    ]),
    [
      { value: '09', count: 2 },
      { value: '16', count: 3 },
    ],
  );
  eq('nhãn giờ', hourLabel('09'), '09h');
  eq('nhãn sao 0', ratingLabel('0'), 'Chưa chấm');
  eq('nhãn sao', ratingLabel('4'), '4 sao');

  const rows = missingRows({ noExif: 1, lens: 2, focal: 0, iso: 5, shutter: 0 });
  eq('đủ 5 dòng thiếu thông số', rows.map(r => r.key), ['noExif', 'lens', 'focal', 'iso', 'shutter']);
  eq('nhãn dòng thiếu', rows.map(r => r.label), [
    'Không có EXIF', 'Thiếu ống kính', 'Thiếu tiêu cự', 'Thiếu ISO', 'Thiếu tốc độ',
  ]);
  eq('số đếm giữ nguyên', rows.map(r => r.count), [1, 2, 0, 5, 0]);
  check('có thiếu -> bật cảnh báo', hasMissing({ noExif: 0, lens: 1, focal: 0, iso: 0, shutter: 0 }));
  check(
    'không thiếu -> tắt cảnh báo',
    !hasMissing({ noExif: 0, lens: 0, focal: 0, iso: 0, shutter: 0 }),
  );
}

console.log('\nThống kê: ApiClient.sessionStats');
{
  const seen: { url: string; method: string; auth: string | null }[] = [];
  let reply: unknown = stats();
  const client = new ApiClient({
    baseUrl: 'http://may-chu:8080/',
    tokens: memoryTokenStore('bi-mat'),
    fetchImpl: (async (url: string, init: RequestInit) => {
      seen.push({
        url,
        method: init.method!,
        auth: (init.headers as Record<string, string>).Authorization ?? null,
      });
      return new Response(JSON.stringify(reply), { status: 200 });
    }) as unknown as typeof fetch,
  });

  const full = await client.sessionStats('buoi 1');
  eq('mã hoá sessionId trong đường dẫn', seen[0]!.url, 'http://may-chu:8080/v1/sessions/buoi%201/stats');
  eq('dùng GET', seen[0]!.method, 'GET');
  eq('gửi token', seen[0]!.auth, 'Bearer bi-mat');
  eq('giữ nguyên số liệu', [full.total, full.kept, full.rejected, full.flagged], [12, 10, 2, 3]);
  eq('giữ bucket', full.byLens, [{ value: 'L85', count: 4 }]);
  eq('giữ missing', full.missing, { noExif: 1, lens: 2, focal: 2, iso: 2, shutter: 2 });

  reply = {
    sessionId: 's2',
    total: 3,
    byHour: null,
    byRating: null,
    byLens: null,
    byFocal: null,
    byISO: null,
    byShutter: null,
    missing: null,
  };
  const sparse = await client.sessionStats('s2');
  eq('mảng null thành []', [sparse.byHour, sparse.byRating, sparse.byLens, sparse.byFocal, sparse.byISO, sparse.byShutter], [[], [], [], [], [], []]);
  eq('missing thiếu thành 0', sparse.missing, { noExif: 0, lens: 0, focal: 0, iso: 0, shutter: 0 });
  eq('số vắng mặt thành 0', [sparse.kept, sparse.rejected, sparse.flagged, sparse.keepRate], [0, 0, 0, 0]);

  reply = { missing: { iso: 7 } };
  const bare = await client.sessionStats('buoi-2');
  eq('sessionId thiếu lấy id đã hỏi', bare.sessionId, 'buoi-2');
  eq('missing thiếu từng phần', bare.missing, { noExif: 0, lens: 0, focal: 0, iso: 7, shutter: 0 });

  reply = null;
  const empty = await client.sessionStats('buoi-3');
  eq('thân null vẫn trả cấu trúc rỗng', [empty.sessionId, empty.total, empty.byHour], ['buoi-3', 0, []]);
}

console.log('\nThống kê: controller');
{
  const watcher = new SessionStatsWatcher(
    { sessionStats: async () => stats() },
    's1',
  );
  const asked: string[] = [];
  const fake: SessionStatsClient = {
    sessionStats: async id => {
      asked.push(id);
      return stats({ sessionId: id });
    },
  };
  const direct = new SessionStatsWatcher(fake, 's9');
  eq('trạng thái ban đầu rỗng', direct.getSnapshot(), IDLE_SESSION_STATS);

  let notified = 0;
  const unsub = direct.subscribe(() => {
    notified++;
  });
  await direct.reload();
  eq('hỏi đúng sessionId', asked, ['s9']);
  check(
    'tải xong: có dữ liệu, không loading, loaded, không lỗi',
    direct.getSnapshot().stats?.sessionId === 's9' &&
      !direct.getSnapshot().loading &&
      direct.getSnapshot().loaded &&
      direct.getSnapshot().error === null,
    JSON.stringify(direct.getSnapshot()),
  );
  check('có thông báo cho người nghe', notified >= 2, `${notified}`);
  unsub();
  await watcher.stop();

  const failing = new SessionStatsWatcher(
    {
      sessionStats: async () => {
        throw new ApiError('network', 'đứt mạng');
      },
    },
    's1',
  );
  await failing.reload();
  check(
    'lỗi mạng: báo lỗi tiếng Việt, vẫn chưa loaded',
    failing.getSnapshot().error !== null &&
      failing.getSnapshot().error!.includes('Không kết nối được máy chủ') &&
      !failing.getSnapshot().loaded &&
      !failing.getSnapshot().loading,
    JSON.stringify(failing.getSnapshot()),
  );

  // Tải lại hỏng sau khi đã có dữ liệu: giữ số cũ để màn hình không trắng, kèm lỗi.
  let failNext = false;
  const flaky = new SessionStatsWatcher(
    {
      sessionStats: async () => {
        if (failNext) throw new ApiError('network', 'đứt mạng');
        return stats();
      },
    },
    's1',
  );
  await flaky.reload();
  failNext = true;
  await flaky.reload();
  check(
    'lỗi khi làm mới giữ số cũ',
    flaky.getSnapshot().stats?.total === 12 && flaky.getSnapshot().error !== null && flaky.getSnapshot().loaded,
    JSON.stringify(flaky.getSnapshot()),
  );

  // Kết quả về muộn của lượt cũ không được đè lên lượt mới.
  const d1 = deferred<SessionStats>();
  const d2 = deferred<SessionStats>();
  let calls = 0;
  const racing = new SessionStatsWatcher(
    {
      sessionStats: () => (++calls === 1 ? d1.promise : d2.promise),
    },
    's1',
  );
  const run1 = racing.reload();
  const run2 = racing.reload();
  d2.resolve(stats({ total: 20 }));
  await run2;
  d1.resolve(stats({ total: 99 }));
  await run1;
  eq('chỉ kết quả lượt mới nhất được nhận', racing.getSnapshot().stats?.total, 20);

  // Rời bảng rồi kết quả mới về: bỏ, không ghi vào trạng thái.
  const d3 = deferred<SessionStats>();
  const leaving = new SessionStatsWatcher(
    { sessionStats: () => d3.promise },
    's1',
  );
  const run3 = leaving.reload();
  leaving.stop();
  d3.resolve(stats({ total: 7 }));
  await run3;
  check(
    'sau stop không nhận kết quả muộn',
    leaving.getSnapshot().stats === null && !leaving.getSnapshot().loaded,
    JSON.stringify(leaving.getSnapshot()),
  );
}

console.log('\nThống kê: điều hướng');
{
  const route = { name: 'stats' as const, sessionId: 's1', title: 'Tiệc cưới' };
  eq('sessionIdOf lấy đúng buổi chụp', sessionIdOf(route), 's1');
  eq('quay lại về lưới ảnh của buổi', backFrom(route), {
    name: 'tether',
    sessionId: 's1',
    title: 'Tiệc cưới',
  });
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
