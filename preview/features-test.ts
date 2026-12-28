/**
 * Kiểm thử phần logic của mobile/src/features — chạy trong Node, không cần trình
 * duyệt, không cần backend.
 *
 * Chạy:
 *   cd preview && npx tsx features-test.ts
 */

import { readFileSync } from 'node:fs';
import type { EditRecord } from '@app/api/client';
import { NEUTRAL } from '@app/color/adjust';
import { NEUTRAL_CROP, dragCrop } from '@app/color/crop';
import { DeviceExporter } from '@app/export/deviceExport';
import { copyLook, planPaste } from '@app/features/adjust/clipboard';
import { effectiveLook, photoLookPatch, sameLook, type PhotoLook } from '@app/state/look';
import { LookEditor } from '@app/state/lookEditor';
import * as H from '@app/features/adjust/history';
import { createFeaturesApi, type Job } from '@app/features/api';
import { runBatch } from '@app/features/batch';
import {
  applyFilter,
  compareNatural,
  countByShow,
  DEFAULT_FILTER,
  isFiltering,
  updateFilter,
  type Cullable,
} from '@app/features/cull/filter';
import { afterCull, nextId, position, previousId } from '@app/features/cull/navigation';
import * as S from '@app/features/cull/selection';
import { flagLabels, rejectable } from '@app/features/cull/suggestions';
import { isTransient, pollJobs, summarize } from '@app/features/export/jobs';
import {
  coverageProblem, DEFAULT_LOGO, downloadHint, expiryText, LOGO_OPACITIES, LOGO_POSITIONS, LOGO_SIZES,
  logoCreateOptions, logoDataUrl, logoPlacementHint, logoProblem, parseSelectionLimit, passwordProblem, rankPicks, shareHasLogo, shareState,
  shareTraits, submissionGap, submissionHeadline, submissionPhotos,
} from '@app/features/share/status';
import type { ShareSummary } from '@app/features/api';
import { ShareInbox } from '@app/state/shareInbox';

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

function edit(imageId: string, patch: Partial<EditRecord> = {}): EditRecord {
  return { imageId, rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '', ...patch };
}
const editMap = (...list: EditRecord[]) => new Map(list.map(e => [e.imageId, e]));

// --- hoàn tác ---
console.log('\nHoàn tác / làm lại');
{
  let h = H.createHistory({ exposure: 0, contrast: 0 });
  for (let i = 1; i <= 60; i++) h = H.change(h, { ...h.present, exposure: i / 60 }, 'exposure');
  h = H.endGesture(h);
  eq('60 lần kéo là một bước', h.past.length, 1);
  eq('hoàn tác về trước khi kéo', H.undo(h).present, { exposure: 0, contrast: 0 });
  eq('làm lại về cuối lần kéo', H.redo(H.undo(h)).present, { exposure: 1, contrast: 0 });

  let two = H.change(h, { ...h.present, exposure: 0.5 }, 'exposure');
  eq('kéo lại cùng slider là bước MỚI', two.past.length, 2);
  two = H.change(two, { ...two.present, contrast: 1 }, 'contrast');
  eq('đổi slider mà quên đóng cử chỉ vẫn tách bước', two.past.length, 3);

  let back = H.change(h, { ...h.present, exposure: 0.2 }, 'exposure');
  back = H.endGesture(H.change(back, { ...back.present, exposure: 1 }, 'exposure'));
  eq('kéo đi kéo về không để lại bước nào', back.past.length, 1);

  eq('ghi đúng giá trị cũ không tạo bước', H.change(h, { ...h.present }).past.length, 1);

  const branched = H.change(H.undo(h), { exposure: 0, contrast: 0.3 });
  check('chỉnh sau khi hoàn tác thì bỏ nhánh cũ', !H.canRedo(branched));

  const mid = H.undo(H.change(h, { ...h.present, contrast: 0.4 }, 'contrast'));
  eq('sau hoàn tác, kéo tiếp cùng slider không gộp vào bước cũ',
    H.change(mid, { ...mid.present, contrast: 0.9 }, 'contrast').past.length, 2);

  const empty = H.createHistory(1);
  check('hoàn tác khi rỗng là vô hại', H.undo(empty) === empty && H.redo(empty) === empty);

  let long = H.createHistory(0);
  for (let i = 1; i <= H.HISTORY_LIMIT + 50; i++) long = H.change(long, i);
  eq('lịch sử có trần', long.past.length, H.HISTORY_LIMIT);
}

// --- chép / dán look ---
console.log('\nChép và dán look');
{
  const source = edit('a', { presetId: 'warm', overrides: { amount: 0.7, exposure: 1 }, rating: 5, flagged: true });
  const look = copyLook(source);
  (source.overrides as Record<string, unknown>).exposure = -3;
  eq('look không đổi theo ảnh nguồn', look.adjustments.exposure, 1);

  const target = edit('b', { presetId: 'film', overrides: { contrast: 0.5, futureKey: 9 }, rating: 2, rejected: true });
  const [p] = planPaste(look, ['b'], editMap(target));
  eq('giữ sao, cờ, loại của ảnh đích', [p!.after.rating, p!.after.flagged, p!.after.rejected], [2, false, true]);
  eq('nhận preset và chỉnh màu', [p!.after.presetId, p!.after.overrides!.exposure, p!.after.overrides!.amount], ['warm', 1, 0.7]);
  eq('chỉnh màu cũ của ảnh đích bị thay', p!.after.overrides!.contrast, 0);
  eq('giữ khoá lạ của ảnh đích', p!.after.overrides!.futureKey, 9);

  const same = edit('c', { presetId: 'warm', overrides: { amount: 0.7, exposure: 1 } });
  eq('bỏ qua ảnh đã giống hệt', planPaste(look, ['c'], editMap(same)).length, 0);

  const original = copyLook({ presetId: '', overrides: { amount: 1 } });
  eq('dán "Gốc" lên ảnh chưa chọn màu vẫn phải ghi',
    planPaste(original, ['d'], editMap(edit('d'))).length, 1);
  eq('dán "Gốc" gỡ preset', planPaste(original, ['b'], editMap(target))[0]!.after.presetId, '');

  const onlyPreset = planPaste(look, ['b'], editMap(target), { preset: true, adjustments: false })[0]!;
  eq('chỉ dán preset', [onlyPreset.after.presetId, onlyPreset.after.overrides], ['warm', target.overrides]);

  eq('hoàn tác xoá khoá màu của ảnh vốn chưa chỉnh', (() => {
    const [q] = S.invertPlan(planPaste(look, ['d'], editMap(edit('d'))));
    const patch = S.toPatch(q!);
    return [patch.presetId, 'exposure' in patch.overrides!, patch.overrides!.exposure ?? null];
  })(), ['', true, null]);
}

// Bộ HSL là 24 khoá phẳng nên chép/dán phải mang theo như bảy thanh kia.
{
  const source = edit('a', { presetId: '', overrides: { amount: 1, hslGreenHue: -0.5, hslMagentaLum: 0.3 } });
  const look = copyLook(source);
  eq('chép cả bộ HSL', [look.adjustments.hslGreenHue, look.adjustments.hslMagentaLum], [-0.5, 0.3]);
  const [p] = planPaste(look, ['b'], editMap(edit('b', { overrides: { amount: 1 } })));
  eq('dán ghi giá trị HSL', [p!.after.overrides!.hslGreenHue, p!.after.overrides!.hslMagentaLum], [-0.5, 0.3]);
  eq('ảnh đã giống hệt kể cả HSL thì bỏ qua',
    planPaste(look, ['c'], editMap(edit('c', { overrides: { amount: 1, hslGreenHue: -0.5, hslMagentaLum: 0.3 } }))).length, 0);
  eq('chỉ khác HSL cũng là thay đổi',
    planPaste(look, ['d'], editMap(edit('d', { overrides: { amount: 1, hslGreenHue: 0 } }))).length, 1);
}

// --- chọn nhiều và thao tác hàng loạt ---
console.log('\nChọn nhiều');
{
  const order = ['a', 'b', 'c', 'd', 'e'];
  let sel = S.toggle(S.EMPTY_SELECTION, 'd');
  sel = S.selectRange(sel, order, 'b');
  eq('chọn dải ngược chiều', [...sel.ids].sort(), ['b', 'c', 'd']);
  eq('chạm lần nữa để bỏ chọn', [...S.toggle(sel, 'c').ids].sort(), ['b', 'd']);
  check('chạm không sửa tập cũ', sel.ids.has('c') && S.EMPTY_SELECTION.ids.size === 0);
  eq('đổi bộ lọc thì bỏ ảnh khuất', [...S.prune(sel, ['a', 'b']).ids], ['b']);
  eq('mốc bị khuất thì chọn dải chỉ thêm một ảnh', [...S.selectRange(S.prune(sel, ['d', 'e']), ['d', 'e'], 'e').ids].sort(), ['d', 'e']);

  const edits = editMap(
    edit('a', { rating: 3, presetId: 'warm', overrides: { exposure: 1 } }),
    edit('b', { flagged: true }),
    edit('c', { rejected: true }),
  );
  const plan = S.planCull(['a', 'b', 'c', 'moi'], edits, { type: 'reject', value: true });
  eq('ảnh đã loại sẵn thì bỏ qua', plan.map(p => p.imageId), ['a', 'b', 'moi']);
  eq('loại thì gỡ cờ', [plan[1]!.after.rejected, plan[1]!.after.flagged], [true, false]);
  eq('thao tác cull giữ nguyên look', [plan[0]!.after.presetId, plan[0]!.after.overrides], ['warm', { exposure: 1 }]);
  eq('chỉ gửi trường đã đổi', S.toPatch(plan[0]!), { rejected: true });
  eq('hoàn tác trả lại cờ', S.toPatch(S.invertPlan(plan)[1]!), { flagged: true, rejected: false });
  eq('gắn cờ thì gỡ loại', S.applyCull(S.toRequest(edits.get('c')), { type: 'flag', value: true }).rejected, false);
  eq('sao bị kẹp 0..5', S.applyCull(S.toRequest(undefined), { type: 'rate', rating: 9 }).rating, 5);
  eq('tập rỗng không phải "đã gắn cờ hết"', S.selectionState([], edits).allFlagged, false);
  eq('chỉ cần một ảnh chưa cờ là chưa hết', S.selectionState(['a', 'b'], edits).allFlagged, false);
}

// --- chạy hàng loạt ---
console.log('\nChạy hàng loạt');
{
  let live = 0;
  let peak = 0;
  const progress: number[] = [];
  const res = await runBatch([1, 2, 3, 4, 5, 6, 7], async n => {
    peak = Math.max(peak, ++live);
    await new Promise(r => setTimeout(r, 2));
    live--;
    if (n === 3) throw new Error('hỏng');
  }, { concurrency: 3, onProgress: n => progress.push(n) });
  eq('không vượt số request song song', peak, 3);
  eq('một ảnh hỏng không chặn ảnh khác', [res.succeeded.length, res.failed.map(f => f.item)], [6, [3]]);
  eq('tiến độ đếm cả ảnh hỏng', progress[progress.length - 1], 7);

  const signal = { aborted: false };
  const stopped = await runBatch([1, 2, 3, 4], async n => { if (n === 2) signal.aborted = true; }, { concurrency: 1, signal });
  eq('huỷ thì phần chưa chạy nằm ở skipped', [stopped.succeeded, stopped.skipped, stopped.failed], [[1, 2], [3, 4], []]);
  eq('danh sách rỗng', (await runBatch([], async () => {})).succeeded, []);
}

// --- lọc và sắp xếp ---
console.log('\nLọc và sắp xếp');
{
  const it = (id: string, p: Partial<Cullable> = {}): Cullable => ({
    id, filename: `${id}.NEF`, rating: 0, flagged: false, rejected: false, ...p,
  });
  const items = [
    it('DSC_1000', { rating: 5, flagged: true }),
    it('DSC_999', { rating: 3 }),
    it('DSC_1001', { rejected: true }),
    it('DSC_1002', { flagged: true }),
  ];
  const ids = (f: Partial<typeof DEFAULT_FILTER>) => applyFilter(items, { ...DEFAULT_FILTER, ...f }).map(i => i.id);

  eq('từ 3 sao', ids({ minRating: 3 }), ['DSC_1000', 'DSC_999']);
  eq('có cờ', ids({ show: 'flagged' }), ['DSC_1000', 'DSC_1002']);
  eq('đã loại', ids({ show: 'rejected' }), ['DSC_1001']);
  eq('chưa loại', ids({ show: 'kept' }).length, 3);
  eq('chưa chấm không gồm ảnh đã loại', ids({ show: 'unrated' }), ['DSC_1002']);
  eq('cờ và sao cộng dồn', ids({ show: 'flagged', minRating: 4 }), ['DSC_1000']);
  eq('cũ nhất đảo thứ tự store', ids({ sort: 'oldest' })[0], 'DSC_1002');
  eq('nhiều sao trước, ngang nhau giữ thứ tự', ids({ sort: 'rating' }), ['DSC_1000', 'DSC_999', 'DSC_1001', 'DSC_1002']);
  eq('tên file theo số', ids({ sort: 'filename' })[0], 'DSC_999');
  check('so tên tự nhiên', compareNatural('A2', 'A10') < 0 && compareNatural('A', 'B') < 0 && compareNatural('A1', 'A1') === 0);

  const zones = [
    it('tre', { capturedAt: '2026-08-23T10:00:00+07:00' }),
    it('sau', { capturedAt: '2026-08-23T04:00:00Z' }),
  ];
  eq('so theo thời điểm, không so chuỗi', applyFilter(zones, DEFAULT_FILTER).map(i => i.id), ['sau', 'tre']);

  eq('chọn "chưa chấm" gỡ mức sao', updateFilter({ ...DEFAULT_FILTER, minRating: 3 }, { show: 'unrated' }).minRating, 0);
  eq('chọn mức sao gỡ "chưa chấm"', updateFilter({ ...DEFAULT_FILTER, show: 'unrated' }, { minRating: 3 }), { show: 'all', minRating: 3, sort: 'newest' });

  const counts = countByShow(items, 3);
  const truthful = (Object.keys(counts) as (keyof typeof counts)[]).every(show => {
    const f = updateFilter({ ...DEFAULT_FILTER, minRating: 3 }, { show });
    return applyFilter(items, f).length === counts[show];
  });
  check('số trên nút đúng bằng số ảnh hiện ra khi bấm', truthful, JSON.stringify(counts));
}

// --- đi giữa các ảnh ---
console.log('\nTự sang ảnh kế');
{
  const o = ['a', 'b', 'c'];
  const reject = { type: 'reject', value: true } as const;
  eq('ảnh kế / ảnh trước', [nextId(o, 'a'), nextId(o, 'c'), previousId(o, 'a'), previousId(o, 'c')], ['b', null, null, 'b']);
  eq('vị trí', position(o, 'b'), { index: 2, total: 3 });
  eq('loại xong sang ảnh kế', afterCull(o, o, 'a', reject, true), 'b');
  eq('tắt tự chuyển thì ở lại', afterCull(o, o, 'a', reject, false), 'a');
  eq('ảnh biến mất khỏi bộ lọc: sang ảnh kế, không về đầu', afterCull(o, ['a', 'c'], 'b', reject, true), 'c');
  eq('biến mất dù tắt tự chuyển vẫn phải sang ảnh khác', afterCull(o, ['a', 'c'], 'b', reject, false), 'c');
  eq('ảnh cuối biến mất thì lùi', afterCull(o, ['a', 'b'], 'c', reject, true), 'b');
  eq('ảnh cuối còn đó thì ở lại', afterCull(o, o, 'c', reject, true), 'c');
  eq('không còn ảnh nào', afterCull(['a'], [], 'a', reject, true), null);
  eq('bỏ cờ không phải quyết định', afterCull(o, o, 'a', { type: 'flag', value: false }, true), 'a');
  eq('xoá sao không phải quyết định', afterCull(o, o, 'a', { type: 'rate', rating: 0 }, true), 'a');
}

// --- gợi ý ---
console.log('\nGợi ý chọn ảnh');
{
  const st = { a: {}, b: {}, c: { flagged: true }, d: { rating: 4 }, e: { rejected: true } } as Record<string, object>;
  const stateOf = (id: string) => st[id] && { flagged: false, rejected: false, rating: 0, ...st[id] };
  eq('không đụng ảnh người dùng đã quyết định',
    rejectable({ imageIds: ['a', 'b', 'c', 'd', 'e', 'mat'] }, 'a', stateOf), ['b']);
  check('mọi nhãn cờ đều nói "có thể"',
    flagLabels(['blurry', 'overexposed', 'underexposed']).every(l => l.startsWith('Có thể')));
  eq('cờ lạ không hiện mã nội bộ', flagLabels(['x_internal']), []);
}

// --- theo dõi việc xuất ---
console.log('\nTheo dõi việc xuất ảnh');
{
  const job = (id: string, status: Job['status'], extra: Partial<Job> = {}): Job => ({ id, kind: 'export', status, imageId: `img-${id}`, ...extra });
  /** Đồng hồ giả: ngủ là tua thời gian. */
  const clock = () => {
    let t = 0;
    const slept: number[] = [];
    return { slept, now: () => t, sleep: async (ms: number) => { slept.push(ms); t += ms; } };
  };

  {
    const c = clock();
    let n = 0;
    const res = await pollJobs(async id => job(id, ++n >= 6 ? 'done' : 'queued'), ['1'], { ...c, initialDelayMs: 100, maxDelayMs: 400 });
    eq('giãn dần và có trần', c.slept, [100, 200, 400, 400, 400]);
    eq('kết thúc', [res.outcome, res.jobs[0]!.status, res.jobs[0]!.imageId], ['finished', 'done', 'img-1']);
  }
  {
    const c = clock();
    const seq: Job['status'][] = ['queued', 'queued', 'running', 'running', 'done'];
    let n = 0;
    await pollJobs(async id => job(id, seq[n++]!), ['1'], { ...c, initialDelayMs: 100, maxDelayMs: 1000 });
    eq('có tiến triển thì hỏi dày trở lại', c.slept, [100, 200, 100, 200]);
  }
  {
    const calls: string[] = [];
    const res = await pollJobs(async id => {
      calls.push(id);
      if (id === 'x') throw { code: 'not_found', status: 404 };
      return job(id, calls.filter(x => x === id).length > 1 ? 'done' : 'running');
    }, ['x', 'y'], clock());
    eq('404 không hỏi lại', calls.filter(x => x === 'x').length, 1);
    eq('không hỏi được là "lost", không phải "failed"', res.jobs.map(j => j.status), ['lost', 'done']);
  }
  {
    let n = 0;
    const res = await pollJobs(async id => {
      if (++n < 3) throw { code: 'network', status: 0 };
      return job(id, 'failed', { error: 'RAW' });
    }, ['1'], clock());
    eq('rớt mạng thì thử lại, và giữ lý do hỏng', [n, res.jobs[0]!.status, res.jobs[0]!.error], [3, 'failed', 'RAW']);
  }
  {
    const res = await pollJobs(async id => job(id, 'running'), ['1'], { ...clock(), stallTimeoutMs: 20_000 });
    eq('đứng im quá lâu thì dừng', res.outcome, 'timeout');
  }
  {
    const signal = { aborted: false };
    const updates: number[] = [];
    let n = 0;
    const res = await pollJobs(async id => {
      if (++n === 2) signal.aborted = true;
      return job(id, n === 1 ? 'running' : 'done');
    }, ['1'], { ...clock(), signal, onUpdate: j => updates.push(j.length) });
    eq('huỷ thì dừng và không báo cập nhật nữa', [res.outcome, n, updates.length], ['cancelled', 2, 1]);
  }
  {
    const ctl = new AbortController();
    const t0 = Date.now();
    setTimeout(() => ctl.abort(), 20);
    const res = await pollJobs(async id => job(id, 'running'), ['1'], { signal: ctl.signal, initialDelayMs: 5000 });
    check('huỷ đánh thức ngay lúc đang chờ', res.outcome === 'cancelled' && Date.now() - t0 < 1000);
  }
  eq('không có việc nào thì xong ngay', (await pollJobs(async id => job(id, 'done'), [])).outcome, 'finished');

  const sum = summarize([{ id: '1', status: 'done' }, { id: '2', status: 'failed' }, { id: '3', status: 'lost' }, { id: '4', status: 'queued' }]);
  eq('tiến độ tính cả việc hỏng', [sum.progress, sum.finished], [0.75, false]);
  check('phân loại lỗi', isTransient({ status: 503 }) && isTransient({ status: 429 }) && !isTransient({ status: 404 }) && !isTransient(new Error('x')));
}

// --- chia sẻ ---
console.log('\nChia sẻ');
{
  const now = Date.parse('2026-08-23T00:00:00Z');
  const at = (h: number) => ({ id: '1', expiresAt: new Date(now + h * 3_600_000).toISOString() });
  eq('làm tròn xuống số ngày', expiryText(at(38), now), 'Còn 1 ngày');
  eq('dưới một ngày tính theo giờ', expiryText(at(5.5), now), 'Còn 5 giờ');
  eq('đúng giờ hết hạn là hết hạn', [shareState(at(0), now), expiryText(at(0), now)], ['expired', 'Đã hết hạn']);
  eq('thu hồi thắng còn hạn', shareState({ ...at(50), revokedAt: '2026-08-22T00:00:00Z' }, now), 'revoked');
  check('mật khẩu ngắn bị chặn, bỏ trống thì không', passwordProblem('1234567') !== null && passwordProblem('') === null && passwordProblem('đủtámkýtự') === null);
  eq('tóm tắt link', [
    shareTraits({ id: 'a' }),
    shareTraits({ id: 'a', allowDownload: false, graded: true }),
    shareTraits({ id: 'a', allowDownload: true, watermark: 'Hậu' }),
    shareTraits({ id: 'a', live: true }),
    shareTraits({ id: 'a', live: false }),
  ], ['', 'Màu đã chỉnh', 'Đóng dấu "Hậu" · Cho tải ảnh', 'Album trực tiếp', '']);
  check('nói trước ảnh khách tải về có đóng dấu hay không',
    downloadHint(true, ' Hậu ').includes('có chữ đóng dấu') &&
      downloadHint(true, '  ').includes('không có chữ đóng dấu') && !downloadHint(false, '').includes('tải'));
  check('gợi ý tải ảnh nói có logo',
    downloadHint(true, '', true).includes('có logo') && downloadHint(true, 'Hậu', true).includes('logo cùng chữ') &&
      downloadHint(true, '').includes('không có chữ'));
  eq('link có logo để hiện Pill', [
    shareHasLogo({}),
    shareHasLogo({ hasLogo: true }),
    shareHasLogo({ watermarkLogo: { position: 'center', scale: 0.22, opacity: 0.85, sha256: 'x' } }),
  ], [false, true, true]);
  check('thiếu logo mà bật thì báo trước',
    logoProblem(true, false) !== null && logoProblem(true, true) === null && logoProblem(false, false) === null);
  eq('chỉ gửi watermarkLogo khi bật và có logo', [
    logoCreateOptions(false, true, DEFAULT_LOGO),
    logoCreateOptions(true, false, DEFAULT_LOGO),
    logoCreateOptions(true, true, { position: 'top-left', scale: 0.4, opacity: 1 }),
  ], [undefined, undefined, { position: 'top-left', scale: 0.4, opacity: 1 }]);
  check('lựa chọn logo nằm trong giới hạn máy chủ và chứa mặc định',
    LOGO_SIZES.every(o => o.value >= 0.08 && o.value <= 0.5) &&
      LOGO_OPACITIES.every(o => o.value >= 0.1 && o.value <= 1) &&
      LOGO_POSITIONS.length === 5 &&
      LOGO_SIZES.some(o => o.value === DEFAULT_LOGO.scale) &&
      LOGO_OPACITIES.some(o => o.value === DEFAULT_LOGO.opacity) &&
      LOGO_POSITIONS.some(o => o.value === DEFAULT_LOGO.position));
  check('logo góc dưới phải thì nói trước chồng chữ',
    logoPlacementHint('bottom-right').includes('chồng') && !logoPlacementHint('top-left').includes('chồng'));
  check('ảnh xem trước là data URL PNG', logoDataUrl('AAA') === 'data:image/png;base64,AAA');
  check('album trống hoặc thiếu ảnh thì báo trước',
    !!coverageProblem({ visible: 0, matching: 5 })?.includes('trống') && !!coverageProblem({ visible: 2, matching: 5 })?.includes('2/5'));
  check('đủ ảnh hoặc chưa có ảnh nào khớp thì im lặng',
    coverageProblem({ visible: 5, matching: 5 }) === null && coverageProblem({ visible: 0, matching: 0 }) === null && coverageProblem(undefined) === null);
  eq('xếp ảnh khách thích', rankPicks([{ imageId: 'a', count: 1 }, { imageId: 'b', count: 3 }, { imageId: 'c', count: 0 }]).map(p => p.imageId), ['b', 'a']);
}

// --- khách chốt ảnh ---
console.log('\nKhách chốt ảnh');
{
  eq('số ảnh được chọn: trống là không giới hạn', [parseSelectionLimit(' '), parseSelectionLimit('30')],
    [{ problem: null }, { limit: 30, problem: null }]);
  check('số ảnh sai bị chặn trước khi gửi',
    ['0', '-1', '1.5', '5001', 'ba', '1e3'].every(t => parseSelectionLimit(t).problem !== null));
  eq('tóm tắt link nhận chốt', [
    shareTraits({ id: 'a', selection: { limit: 30 } }), shareTraits({ id: 'a', selection: {} }),
  ], ['Chốt tối đa 30 ảnh', 'Cho chốt ảnh']);
  eq('tiêu đề bản chốt', [submissionHeadline({ name: 'Lan', count: 28 }, 30), submissionHeadline({ name: '', count: 2 })],
    ['Lan đã chốt 28/30 ảnh', 'Khách đã chốt 2 ảnh']);

  const shots = new Map([['a', { rejected: false }], ['b', { rejected: true }]]);
  const photos = ['a', 'b', 'x'].map(id => ({ imageId: id, filename: `${id}.NEF` }));
  const got = submissionPhotos(photos, id => shots.get(id));
  eq('ảnh bị loại vẫn xem được nhưng không đem gắn cờ hay xuất', got,
    { present: ['a', 'b'], usable: ['a'], rejected: 1, missing: ['x.NEF'] });
  check('nói rõ ảnh nào thiếu', /1 ảnh bạn đã loại.*1 ảnh không còn.*x\.NEF/.test(submissionGap(got) ?? ''));
  eq('đủ ảnh thì im lặng', submissionGap(submissionPhotos([photos[0]!], id => shots.get(id))), null);

  const item = (id: string, patch: Partial<Cullable> = {}): Cullable =>
    ({ id, filename: `${id}.NEF`, rating: 0, flagged: false, rejected: false, ...patch });
  const all = [item('a', { rating: 5 }), item('b', { rejected: true }), item('c', { rating: 5 })];
  const only = { label: 'Ảnh khách chốt', ids: new Set(['a', 'b']) };
  const f = { ...DEFAULT_FILTER, only };
  eq('lưới lọc đúng danh sách khách chốt', applyFilter(all, f).map(x => x.id), ['a', 'b']);
  check('đang lọc theo danh sách thì phải báo trên lưới', isFiltering(f));
  eq('đổi sao không làm rơi danh sách', applyFilter(all, updateFilter(f, { minRating: 5 })).map(x => x.id), ['a']);
  eq('số trên nút lọc chỉ tính trong danh sách', countByShow(all, 0, { only }).all, 2);

  // Hộp thư: bản chốt mới phải báo đúng một lần.
  const sub = (id: string) => ({ id, name: 'Lan', submittedAt: '2026-08-23T00:00:00Z', count: 2 });
  let reply: ShareSummary[] | Error = [{ id: 's', selection: { limit: 3 }, submission: sub('cu') }];
  let asked = 0;
  const inbox = new ShareInbox({
    listShares: async () => {
      asked++;
      if (reply instanceof Error) throw reply;
      return reply;
    },
  }, 'buoi');
  const arrived = () => inbox.getSnapshot().arrived?.submission.id ?? null;
  await inbox.reload();
  eq('bản chốt có sẵn từ trước không báo như mới', arrived(), null);
  reply = [{ id: 's', selection: { limit: 3 } }];
  await inbox.reload();
  reply = [{ id: 's', selection: { limit: 3 }, submission: sub('moi') }];
  await inbox.poll();
  eq('khách chốt thì báo, kèm số ảnh của gói', [arrived(), inbox.getSnapshot().arrived?.limit], ['moi', 3]);
  reply = new Error('mất mạng');
  await inbox.reload();
  check('tải hỏng vẫn giữ danh sách và thông báo',
    arrived() === 'moi' && inbox.getSnapshot().shares?.length === 1 && inbox.getSnapshot().error !== null);
  reply = [{ id: 's', selection: { limit: 3 }, submission: sub('moi') }];
  inbox.dismiss();
  await inbox.reload();
  eq('đã đọc rồi thì không báo lại', [arrived(), inbox.getSnapshot().error], [null, null]);
  reply = [{ id: 's', selection: {}, submission: sub('nua') }];
  await inbox.reload();
  reply = [{ id: 's', selection: {} }];
  await inbox.reload();
  eq('mở lại từ máy khác thì thông báo cũ biến mất', arrived(), null);

  asked = 0;
  await Promise.all([inbox.reload(), inbox.reload(), inbox.reload()]);
  eq('gọi chồng nhau gộp thành một lượt chạy thêm', asked, 2);
  reply = [{ id: 's', selection: {}, revokedAt: '2026-08-23T00:00:00Z' }, { id: 't' }];
  await inbox.reload();
  asked = 0;
  await inbox.poll();
  eq('không link nào chờ chốt thì nhịp hỏi không tốn request', asked, 0);
}

// Đúng đoạn mã trang khách chạy, không phải bản chép lại.
console.log('\nTrang khách: câu chữ khi chốt');
{
  const i18nSrc = readFileSync(new URL('../backend/internal/gallery/web/i18n.js', import.meta.url), 'utf8');
  const src = readFileSync(new URL('../backend/internal/gallery/web/picks.js', import.meta.url), 'utf8');
  const { picks, i18n } = new Function(`${i18nSrc}; ${src}; return { picks, i18n: galleryI18n };`)() as {
    picks: {
      bar(count: number, limit: number): { ready: boolean; over: boolean; text: string };
      confirm(count: number, limit: number): string;
      locked(sub: { mine: boolean; name: string; count: number; shown: number }, when: string): string;
    };
    i18n: { setLang(lang: string): void; t(key: string, params?: Record<string, string | number>): string; messages: Record<string, Record<string, string>> };
  };
  eq('đếm sống', picks.bar(28, 30), { ready: true, over: false, text: 'Đã chọn 28/30 ảnh' });
  eq('đúng bằng số ảnh thì chốt được', picks.bar(30, 30).ready, true);
  eq('vượt thì chặn và nói bỏ bớt mấy ảnh', picks.bar(32, 30),
    { ready: false, over: true, text: 'Đã chọn 32/30 ảnh. Hãy bỏ bớt 2 ảnh.' });
  eq('không giới hạn', [picks.bar(500, 0).text, picks.bar(500, 0).ready, picks.bar(0, 0).ready], ['Đã chọn 500 ảnh', true, false]);
  check('chọn thiếu thì nhắc, chọn đủ hoặc không giới hạn thì không',
    picks.confirm(28, 30).includes('thêm 2 ảnh') && !picks.confirm(30, 30).includes('thêm') && !picks.confirm(5, 0).includes('thêm'));
  check('ảnh rời album sau khi chốt được nói ra',
    picks.locked({ mine: false, name: 'Lan', count: 28, shown: 27 }, 'X').startsWith('Lan đã chốt 28 ảnh lúc X. 1 ảnh') &&
      picks.locked({ mine: true, name: 'Lan', count: 2, shown: 2 }, 'X').startsWith('Bạn đã chốt 2 ảnh lúc X. Muốn'));

  i18n.setLang('en');
  eq('tiếng Anh: đếm sống', picks.bar(28, 30), { ready: true, over: false, text: 'Selected 28/30 photos' });
  eq('tiếng Anh: vượt giới hạn nói bỏ bớt mấy ảnh', picks.bar(32, 30),
    { ready: false, over: true, text: 'Selected 32/30 photos. Remove 2 photos.' });
  check('tiếng Anh: chọn thiếu nhắc thêm ảnh', picks.confirm(28, 30).includes('2 more photos') && !picks.confirm(30, 30).includes('more'));
  check('tiếng Anh: đã chốt nói rõ người chốt', picks.locked({ mine: true, name: 'Lan', count: 2, shown: 2 }, 'X')
    .startsWith('You finalized 2 photos at X. To change it'));
  const enKeys = Object.keys(i18n.messages.en).sort();
  const viKeys = Object.keys(i18n.messages.vi).sort();
  eq('từ điển trang khách en/vi đủ khoá như nhau', enKeys, viKeys);
  i18n.setLang('vi');
}

// --- API ---
console.log('\nLời gọi API');
{
  const calls: [string, string, unknown][] = [];
  let reply: unknown = {};
  const api = createFeaturesApi((async (m: string, p: string, b?: unknown) => {
    calls.push([m, p, b]);
    return reply;
  }) as never);
  const last = () => calls[calls.length - 1];

  await api.exportImage('a/b', { longEdge: 2048, quality: undefined });
  eq('xuất một ảnh: mã hoá id, bỏ trường trống', last(), ['POST', '/v1/images/a%2Fb/export', { longEdge: 2048 }]);

  reply = { jobIds: null, count: 0 };
  eq('jobIds null thành mảng rỗng', await api.exportSession('s', { minRating: 0, flaggedOnly: false }), { jobIds: [], count: 0, skipped: 0 });
  eq('0 và false vẫn được gửi', last()![2], { minRating: 0, flaggedOnly: false });

  reply = { status: { done: 1 }, images: [{ imageId: 'x', flags: null }], groups: [{ id: 'g', imageIds: ['x'], bestImageId: 'x', reasons: null }] };
  const rep = await api.getCulling('s');
  eq('báo cáo culling chịu được null', [rep.status, rep.images[0]!.flags, rep.groups[0]!.reasons], [{ done: 1, pending: 0, failed: 0, skipped: 0 }, [], []]);

  reply = {};
  await api.createShare('s', { title: 'T', password: '' });
  eq('mật khẩu rỗng không được gửi', last(), ['POST', '/v1/sessions/s/shares', { title: 'T' }]);

  await api.createShare('s', { graded: false, watermark: '© Hậu' });
  eq('tắt màu phải được gửi đi, không rơi mất', last()![2], { graded: false, watermark: '© Hậu' });

  await api.createShare('s', { allowDownload: true });
  eq('cho tải ảnh được gửi đi', last()![2], { allowDownload: true });

  await api.createShare('s', { live: true });
  eq('album trực tiếp được gửi đi', last()![2], { live: true });
  await api.createShare('s', { live: false });
  eq('tắt live phải được gửi đi, không rơi mất', last()![2], { live: false });

  reply = { shares: null };
  eq('danh sách link null', await api.listShares('s'), []);
  reply = [{ id: '1' }];
  eq('danh sách link dạng mảng trần', (await api.listShares('s')).length, 1);
  reply = { favourites: null, comments: null };
  eq('góp ý null', await api.getFeedback('1'), { favourites: [], comments: [] });
  reply = { submissions: [{ id: 'b', photos: null }] };
  eq('bản chốt chịu được null', (await api.listSubmissions('a/b'))[0]!.photos, []);
  eq('đường dẫn bản chốt', last()!.slice(0, 2), ['GET', '/v1/shares/a%2Fb/submissions']);
  await api.reopenSubmission('1', 'b');
  eq('mở lại đúng bản đang xem', last()!.slice(0, 2), ['POST', '/v1/shares/1/submissions/b/reopen']);
  await api.createShare('s', { selection: { limit: 30 } });
  eq('số ảnh được chọn được gửi đi', last()![2], { selection: { limit: 30 } });
  await api.revokeShare('1');
  eq('thu hồi', last()!.slice(0, 2), ['DELETE', '/v1/shares/1']);
  await api.getJob('j');
  eq('hỏi một việc', last()!.slice(0, 2), ['GET', '/v1/jobs/j']);
  await api.analyzeSession('s');
  eq('phân tích', last()!.slice(0, 2), ['POST', '/v1/sessions/s/culling/analyze']);

  await api.createShare('s', { watermarkLogo: { position: 'center', scale: 0.22, opacity: 0.85 } });
  eq('tạo link gửi watermarkLogo', last()![2], { watermarkLogo: { position: 'center', scale: 0.22, opacity: 0.85 } });

  const logoCalls: [string, string, unknown][] = [];
  let failure: unknown = null;
  const logoApi = createFeaturesApi((async (m: string, p: string, b?: unknown) => {
    logoCalls.push([m, p, b]);
    if (failure) throw failure;
    return { width: 10, height: 5, byteSize: 40, sha256: 'sha', updatedAt: '2026-08-23T00:00:00Z', pngBase64: 'QUJD' };
  }) as never);
  failure = { status: 404 };
  eq('chưa có logo trả null', await logoApi.getWatermarkLogo(), null);
  failure = { status: 500, code: 'internal' };
  let threw = false;
  try {
    await logoApi.getWatermarkLogo();
  } catch {
    threw = true;
  }
  check('lỗi khác 404 khi đọc logo thì ném ra', threw);
  failure = null;
  eq('gửi logo base64', (await logoApi.putWatermarkLogo('QUJD')).width, 10);
  eq('đúng đường dẫn và body gửi logo', logoCalls.at(-1), ['PUT', '/v1/me/watermark-logo', { pngBase64: 'QUJD' }]);
  eq('đọc logo', (await logoApi.getWatermarkLogo())?.sha256, 'sha');
  await logoApi.deleteWatermarkLogo();
  eq('xoá logo', logoCalls.at(-1)!.slice(0, 2), ['DELETE', '/v1/me/watermark-logo']);
}

// --- cắt và xoay: nằm trong overrides nhưng KHÔNG phải màu ---
console.log('\nCắt và xoay');
{
  const cropOnly = { x: 0.1, y: 0.2, w: 0.6, h: 0.7, angle: 4 };
  const arrived = { presetId: 'buoi', overrides: { exposure: 0.5, amount: 0.9 } };
  const eff = effectiveLook(edit('a', { overrides: { crop: cropOnly } }), arrived);
  check(
    'chỉ crop: màu vẫn theo buổi, crop theo ảnh',
    eff.presetId === 'buoi' && eff.exposure === 0.5 && eff.crop.angle === 4 && eff.crop.w === 0.6,
    JSON.stringify(eff),
  );
  const both = effectiveLook(edit('b', { presetId: 'x', overrides: { exposure: 1, crop: cropOnly } }), arrived);
  check('có màu riêng thì giữ cả màu riêng lẫn crop', both.presetId === 'x' && both.exposure === 1 && both.crop.x === 0.1);

  const p = photoLookPatch({ ...NEUTRAL, presetId: '', crop: cropOnly });
  check('patch ghi crop vào overrides', JSON.stringify(p.overrides?.crop) === JSON.stringify(cropOnly));
  const pn = photoLookPatch({ ...NEUTRAL, presetId: '', crop: { ...NEUTRAL_CROP } });
  const wire = JSON.parse(JSON.stringify(pn.overrides ?? {})) as Record<string, unknown>;
  check('crop trung tính không được gửi lên server', !('crop' in wire) && pn.overrides?.crop === undefined);

  const srcEdit = edit('src', { presetId: 'x', overrides: { exposure: 0.5, crop: cropOnly } });
  const copied = copyLook(srcEdit);
  check('chép look không mang crop (chỉ màu)', !('crop' in copied.adjustments) && copied.adjustments.exposure === 0.5);
  const target = edit('dst', { overrides: { crop: { x: 0, y: 0, w: 0.5, h: 0.5, angle: 0 } } });
  const [plan] = planPaste(copied, ['dst'], editMap(target));
  check(
    'dán look giữ crop của ảnh đích',
    JSON.stringify(plan!.after.overrides.crop) === JSON.stringify(target.overrides!.crop) &&
      plan!.after.overrides.exposure === 0.5,
    JSON.stringify(plan!.after.overrides),
  );
  check('sameLook bỏ qua crop', sameLook({ ...NEUTRAL, presetId: '', crop: cropOnly }, { ...NEUTRAL, presetId: '', crop: { ...NEUTRAL_CROP } }));

  // Kéo tay nắm nhiều lần trong một cử chỉ là MỘT bước hoàn tác, thả tay mới lưu.
  const initial: PhotoLook = { ...NEUTRAL, presetId: '', crop: { ...NEUTRAL_CROP } };
  const saves: PhotoLook[] = [];
  const ed = new LookEditor(initial, l => saves.push(l));
  let cur = initial.crop;
  for (const d of [0.05, 0.1, 0.15]) {
    cur = dragCrop(initial.crop, 'nw', d, d);
    ed.change({ crop: cur }, 'crop-nw');
  }
  check('đang kéo: chưa lưu gì, một bước hoàn tác', saves.length === 0 && ed.getSnapshot().past.length === 1, JSON.stringify(ed.getSnapshot()));
  ed.commit();
  check(
    'thả tay: lưu một lần, crop đúng',
    saves.length === 1 && saves[0]!.crop.x === 0.15 && saves[0]!.crop.w === 0.85 &&
      JSON.stringify(photoLookPatch(saves[0]!).overrides?.crop) === JSON.stringify({ ...cur }),
    JSON.stringify(saves),
  );
  ed.undo();
  check('hoàn tác cũng lưu crop cũ', saves.length === 2 && JSON.stringify(saves[1]!.crop) === JSON.stringify(NEUTRAL_CROP));
  ed.redo();
  check('làm lại khôi phục crop', saves.length === 3 && saves[2]!.crop.w === 0.85 && saves[2]!.crop.x === 0.15);
  // Máy khác gửi lại cùng crop nhưng object khác: không được làm rơi lịch sử.
  const before = ed.getSnapshot();
  ed.receive({ ...before.present, crop: { ...before.present.crop } });
  check('crop bằng giá trị từ server không phá lịch sử', ed.getSnapshot() === before);

  // Xuất trên máy phải chuyển crop xuống đường dựng ảnh.
  const seen: unknown[] = [];
  const files = {
    writeJPEG: async () => 'file://x',
    download: async () => 'file://y',
    uploadFile: async () => ({ status: 200, body: '' }),
    remove: async () => {},
  };
  const exporter = new DeviceExporter({
    files,
    client: {} as never,
    resolveUri: async () => 'https://x/a.jpg',
    render: async (_u, _l, _a, _adj, c) => {
      seen.push(c);
      return { base64: 'AA==', width: 10, height: 10, byteSize: 1 };
    },
    share: async () => {},
  });
  await exporter.save({
    imageId: 'i',
    filename: 'a.NEF',
    uri: 'u',
    presetId: '',
    preset: undefined,
    amount: 1,
    adjustments: { ...NEUTRAL },
    crop: cropOnly,
  });
  check('xuất trên máy dùng crop của ảnh', JSON.stringify(seen[0]) === JSON.stringify(cropOnly));
}

check('NEUTRAL không bị sửa bởi bất kỳ thao tác nào', NEUTRAL.amount === 1 && NEUTRAL.exposure === 0);

console.log(`\n${passed} đạt, ${failed} hỏng`);
if (failed > 0) process.exit(1);
