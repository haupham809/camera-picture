/**
 * Kiểm thử luật thuần của album trực tiếp và trình chiếu — chạy đúng đoạn
 * backend/internal/gallery/web/live.js mà trang khách nhúng, không phải bản chép lại.
 *
 * Chạy:
 *   cd preview && npx tsx live-test.ts
 */

import { readFileSync } from 'node:fs';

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

type Photo = { id: string; favourite?: boolean; comments?: number; width?: number };

const i18nSrc = readFileSync(new URL('../backend/internal/gallery/web/i18n.js', import.meta.url), 'utf8');
const src = readFileSync(new URL('../backend/internal/gallery/web/live.js', import.meta.url), 'utf8');
const { live, i18n } = new Function(`${i18nSrc}; ${src}; return { live, i18n: galleryI18n };`)() as {
  live: {
  INTERVAL: number;
  MAX_BACKOFF: number;
  interval(): number;
  backoff(attempt: number, retryAfter?: number): number;
  appendFresh(current: Photo[], incoming: Photo[]): { photos: Photo[]; added: Photo[] };
  reconcile(current: Photo[], fresh: Photo[]): { photos: Photo[]; added: Photo[]; removed: string[]; appendOnly: boolean };
  mismatch(beforeTotal: number, addedCount: number, afterTotal: number): boolean;
  presentNext(index: number, length: number): number;
  presentPrev(index: number, length: number): number;
  wantsPresent(search: string): boolean;
  freshLabel(count: number): string;
};
  i18n: { setLang(lang: string): void };
};

console.log('\nAlbum trực tiếp: nhịp hỏi và backoff');
{
  eq('nhịp bình thường 5 giây', [live.INTERVAL, live.interval()], [5000, 5000]);
  eq('lỗi mạng giãn gấp đôi rồi dừng ở trần', [
    live.backoff(1), live.backoff(2), live.backoff(3), live.backoff(4), live.backoff(5), live.backoff(50),
  ], [4000, 8000, 16000, 32000, 60000, 60000]);
  eq('tôn trọng Retry-After của máy chủ', [live.backoff(1, 30), live.backoff(1, 2), live.backoff(0, 1)], [30000, 4000, 4000]);
  eq('nhãn chỉ báo ảnh mới', [live.freshLabel(1), live.freshLabel(5)], ['Có 1 ảnh mới', 'Có 5 ảnh mới']);
  i18n.setLang('en');
  eq('nhãn chỉ báo ảnh mới bằng tiếng Anh', [live.freshLabel(1), live.freshLabel(5)], ['1 new photos', '5 new photos']);
  i18n.setLang('vi');
}

console.log('\nAlbum trực tiếp: ghép ảnh mới giữ nguyên trạng thái đang có');
{
  const a: Photo = { id: 'a', favourite: true, comments: 2 };
  const b: Photo = { id: 'b', favourite: false };
  const c: Photo = { id: 'c' };
  const inc = live.appendFresh([a, b], [{ ...b, favourite: true }, c]);
  eq('chỉ thêm ảnh chưa có, không ghi đè ảnh cũ', [inc.photos.map(p => p.id), inc.added.map(p => p.id)], [['a', 'b', 'c'], ['c']]);
  check('giữ nguyên đối tượng ảnh cũ (lượt yêu thích, nhận xét không mất)',
    inc.photos[0] === a && inc.photos[1] === b && a.favourite === true && a.comments === 2);

  const appended = live.reconcile([a, b], [{ ...a, favourite: false }, { ...b }, c]);
  check('chỉ thêm cuối thì không phải xáo lưới',
    appended.appendOnly && appended.photos.length === 3 && appended.photos[0] === a && appended.added.length === 1 &&
      appended.removed.length === 0);
  const inserted = live.reconcile([a, b], [a, c, b]);
  check('ảnh lọt giữa danh sách thì phải dựng lại',
    !inserted.appendOnly && inserted.photos.map(p => p.id).join() === 'a,c,b' && inserted.photos[0] === a && inserted.photos[2] === b);
  const removed = live.reconcile([a, b], [b]);
  check('ảnh bị loại/xoá thì biến mất khỏi danh sách', removed.photos.length === 1 && removed.photos[0] === b &&
    removed.removed.join() === 'a' && !removed.appendOnly);
  const none = live.reconcile([], []);
  check('album trống đối chiếu xong vẫn trống', none.photos.length === 0 && none.appendOnly);
}

console.log('\nAlbum trực tiếp: phát hiện thay đổi không nằm ở cuối');
{
  eq('thêm đúng số ảnh mới trả về', live.mismatch(10, 2, 12), false);
  eq('tổng tăng ít hơn ảnh mới trả về (ảnh cũ bị loại?)', live.mismatch(10, 2, 11), true);
  eq('tổng giảm', live.mismatch(10, 0, 9), true);
  eq('ảnh cũ vừa lọt bộ lọc: tổng tăng mà không có ảnh mới', live.mismatch(10, 0, 11), true);
}

console.log('\nTrình chiếu');
{
  eq('đi vòng cuối về đầu', [live.presentNext(0, 3), live.presentNext(1, 3), live.presentNext(2, 3)], [1, 2, 0]);
  eq('đi vòng đầu về cuối', [live.presentPrev(0, 3), live.presentPrev(2, 3)], [2, 1]);
  eq('album rỗng không có vị trí', [live.presentNext(-1, 0), live.presentPrev(0, 0), live.presentNext(0, 1)], [-1, -1, 0]);
  check('nhận ?present=1', live.wantsPresent('?present=1') && !live.wantsPresent('?present=0') && !live.wantsPresent(''));
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
