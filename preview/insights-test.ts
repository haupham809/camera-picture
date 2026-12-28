/**
 * Kiểm thử phần đo mức chú ý của trang khách (đúng `web/insights.js` được nhúng)
 * và controller/thuật xếp hạng ở app. Không cần trình duyệt hay backend.
 *
 * Chạy:
 *   cd preview && npx tsx insights-test.ts
 */

import { readFileSync } from 'node:fs';
import { createFeaturesApi, type ShareInsights } from '@app/features/api';
import {
  attentionLine, formatDwell, GuestInsights, rankAttention, watchingText,
} from '@app/features/share/insights';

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

type TrackerEvent = { imageId: string; reopen: boolean; dwellMs: number };
type Tracker = {
  start(id: string): void;
  pause(): void;
  resume(): void;
  finish(): TrackerEvent | null;
  active(): string;
  pendingCount(): number;
  takeBatch(): { events: TrackerEvent[]; body: string; bytes: number } | null;
};

const src = readFileSync(new URL('../backend/internal/gallery/web/insights.js', import.meta.url), 'utf8');
const insights = new Function(`${src}; return insights;`)() as {
  MAX_VIEW_MS: number;
  MAX_BATCH: number;
  MAX_BYTES: number;
  FLUSH_EVERY: number;
  PRESENCE_EVERY: number;
  createTracker(now: () => number): Tracker;
  presenceBody(viewer: string, imageId: string): string;
  newViewerId(cryptoObj: unknown): string;
};

console.log('\nTrang khách: đo thời gian dừng');
{
  let t = 0;
  const tr = insights.createTracker(() => t);
  tr.start('a');
  t = 1000;
  tr.pause(); // tab ẩn lúc 1s
  t = 6000; // 5 giây ẩn không được đếm
  tr.resume();
  t = 6500;
  const ev = tr.finish();
  eq('chỉ đếm lúc tab hiện', ev, { imageId: 'a', reopen: false, dwellMs: 1500 });
  eq('đóng ảnh xong không còn lượt đang mở', tr.active(), '');

  t = 7000;
  tr.start('a');
  t = 9000;
  eq('mở lại cùng ảnh là lượt xem lại', tr.finish(), { imageId: 'a', reopen: true, dwellMs: 2000 });

  t = 10000;
  tr.start('b');
  t = 9999999;
  eq('trần thời gian mỗi lượt', tr.finish()!.dwellMs, insights.MAX_VIEW_MS);

  t = 0;
  const tr2 = insights.createTracker(() => t);
  tr2.start('c');
  t = 80000;
  tr2.pause();
  t = 500000;
  tr2.resume();
  t = 500500;
  eq('ẩn lâu không vượt trần và chỉ cộng 500ms lúc hiện lại', tr2.finish()!.dwellMs, 80500);
}

console.log('\nTrang khách: gửi gộp theo lô');
{
  let t = 0;
  const tr = insights.createTracker(() => t);
  for (let i = 0; i < 25; i++) {
    tr.start(`img-${i}`);
    t += 100;
    tr.finish();
  }
  eq('gom thành lô', tr.pendingCount(), 25);
  const first = tr.takeBatch()!;
  eq('lô đầu tối đa MAX_BATCH', first.events.length, insights.MAX_BATCH);
  eq('nội dung JSON khớp sự kiện', JSON.parse(first.body).events, first.events);
  check('kích thước lô không vượt trần', first.bytes <= insights.MAX_BYTES && first.bytes === first.body.length);
  eq('phần còn lại để lô sau', tr.pendingCount(), 5);
  const second = tr.takeBatch()!;
  eq('lô sau mang phần còn lại', [second.events.length, second.events[0]!.imageId], [5, 'img-20']);
  eq('hết sự kiện thì không gửi thêm', tr.takeBatch(), null);

  const small = insights.MAX_BYTES;
  try {
    insights.MAX_BYTES = 120;
    for (let i = 0; i < 4; i++) {
      tr.start(`x-${i}`);
      tr.finish();
    }
    const cut = tr.takeBatch()!;
    check('cắt lô theo kích thước byte', cut.events.length > 0 && cut.events.length < 4 && cut.bytes <= 120,
      `${cut.events.length} sự kiện, ${cut.bytes} byte`);
    tr.takeBatch();
  } finally {
    insights.MAX_BYTES = small;
  }
}

console.log('\nTrang khách: presence và mã khách ẩn danh');
{
  eq('nhịp đang xem mang ảnh đang mở', JSON.parse(insights.presenceBody('viewer-1', 'abc')), {
    viewer: 'viewer-1', imageId: 'abc',
  });
  eq('nhịp đang xem khi chỉ xem lưới', JSON.parse(insights.presenceBody('viewer-1', '')), {
    viewer: 'viewer-1', imageId: '',
  });
  const fakeCrypto = { getRandomValues: (b: Uint8Array) => { for (let i = 0; i < b.length; i++) b[i] = i; return b; } };
  const id = insights.newViewerId(fakeCrypto);
  eq('mã khách ẩn danh dạng base64url', id, 'AAECAwQFBgcICQoLDA0ODw');
  check('mã sinh ngẫu nhiên đúng dạng', /^[A-Za-z0-9_-]{16,}$/.test(insights.newViewerId(null)));
}

console.log('\nApp chủ album: xếp hạng ảnh xem lâu nhất và bị bỏ qua');
{
  const photos = [
    { imageId: 'c', filename: 'C.NEF', opens: 1, reopen: 0, dwellMs: 5000 },
    { imageId: 'a', filename: 'A.NEF', opens: 0, reopen: 0, dwellMs: 0 },
    { imageId: 'b', filename: 'B.NEF', opens: 2, reopen: 1, dwellMs: 5000 },
    { imageId: 'd', filename: 'D.NEF', opens: 1, reopen: 0, dwellMs: 12000 },
    { imageId: 'e', filename: 'E.NEF', opens: 0, reopen: 0, dwellMs: 0 },
  ];
  const sum = rankAttention(photos, 2);
  eq('xem lâu nhất trước, cùng thời gian thì nhiều lượt mở hơn', sum.longest.map(r => r.imageId), ['d', 'b']);
  eq('ảnh chưa ai mở là bị bỏ qua', [sum.skipped.map(r => r.imageId), sum.skippedCount], [['a', 'e'], 2]);
  eq('tổng lượt mở và thời gian', [sum.totalOpens, sum.totalDwellMs], [4, 22000]);
  eq('dòng mức chú ý có lượt mở lại', attentionLine(photos[2]!), '2 lượt mở · xem lại 1 · 5 giây');
  eq('thời gian dừng dễ đọc', [formatDwell(0), formatDwell(45000), formatDwell(60000), formatDwell(90000)],
    ['0 giây', '45 giây', '1 phút', '1 phút 30 giây']);
  eq('câu đang xem', [watchingText(0), watchingText(3)], ['Hiện chưa có khách xem', 'Đang có 3 khách xem']);
}

console.log('\nApp chủ album: controller tải và tự làm mới');
{
  const report: ShareInsights = {
    shareId: 's/1',
    totals: { opens: 1, reopen: 0, dwellMs: 1000 },
    photos: [{ imageId: 'p1', filename: 'A.NEF', opens: 1, reopen: 0, dwellMs: 1000 }],
    hiddenImages: 0,
    watching: { count: 1, images: [{ imageId: 'p1', count: 1 }] },
  };
  let calls = 0;
  let fail = false;
  let clock = 100;
  const ctrl = new GuestInsights({
    getShareInsights: async () => {
      calls++;
      if (fail) throw new Error('hỏng');
      return report;
    },
  }, 's/1', () => clock);
  eq('chưa tải thì chưa có báo cáo', [ctrl.getSnapshot().report, ctrl.getSnapshot().loading], [null, false]);
  const pending = ctrl.reload();
  eq('đang tải', ctrl.getSnapshot().loading, true);
  await pending;
  eq('tải xong có báo cáo và mốc cập nhật', [ctrl.getSnapshot().report, ctrl.getSnapshot().updatedAt, ctrl.getSnapshot().loading],
    [report, 100, false]);
  fail = true;
  await ctrl.reload();
  eq('lỗi giữ báo cáo cũ và báo lỗi', [ctrl.getSnapshot().report === report, !!ctrl.getSnapshot().error], [true, true]);
  fail = false;

  calls = 0;
  ctrl.watch(10);
  await new Promise(r => setTimeout(r, 55));
  ctrl.stop();
  const afterStop = calls;
  await new Promise(r => setTimeout(r, 40));
  check('tự làm mới định kỳ và dừng hẳn khi rời màn hình',
    afterStop >= 2 && calls === afterStop, `sau khi chạy: ${afterStop}, sau khi dừng: ${calls}`);
}

console.log('\nApp chủ album: API chịu được null');
{
  const req = async () => ({
    shareId: null,
    totals: { opens: 2 },
    photos: [{ imageId: 'p1' }],
    hiddenImages: null,
    watching: { count: null, images: null },
  });
  const api = createFeaturesApi(req as never);
  const got = await api.getShareInsights('s/1');
  eq('chuẩn hoá trường thiếu về 0 và mảng rỗng', got, {
    shareId: 's/1',
    totals: { opens: 2, reopen: 0, dwellMs: 0 },
    photos: [{ imageId: 'p1', opens: 0, reopen: 0, dwellMs: 0 }],
    hiddenImages: 0,
    watching: { count: 0, images: [] },
  });
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
