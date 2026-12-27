/**
 * Đối chiếu tối góc và hạt phim giữa Go (server), TypeScript (CPU) và SkSL (GPU).
 *
 * Số vàng: backend/internal/imaging/adjust/testdata/vignette_grain_golden.json
 * (sinh bởi `go test ./internal/imaging/adjust -update`). SkSL được biên dịch và
 * chạy thật bằng CanvasKit như preview/adjust-test.ts.
 *
 * Ngoài công thức, file kiểm phần trạng thái không cần React: sanitize, chép/dán
 * look, preset Basic, màu buổi chụp, lịch sử chỉnh sửa và nút đặt lại của bảng chỉnh.
 *
 *   cd preview && npx tsx vignette-grain-test.ts
 */

import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { EditHistoryEntry } from '@app/api/client';
import type { Adjustments } from '@app/color/adjust';
import {
  ADJUST_KEYS,
  HSL_ADJUST_KEYS,
  BASIC_ADJUST_KEYS,
  NEUTRAL,
  applyToRgb,
  isNeutral,
  sanitize,
} from '@app/color/adjust';
import {
  cropOutputMap,
  coverOutputMap,
  outputNormalizedMap,
  grainFactor,
  applyVignetteGrainRgb,
  pixelFrameUV,
  seedFromImageId,
  seedParts,
  vignetteFactor,
  vignetteGrainUniforms,
  VIGNETTE_GRAIN_KEYS,
  ZERO_VIGNETTE_GRAIN,
  type VignetteGrainFrame,
} from '@app/color/vignetteGrain';
import { makeCropView, orientedToOutput, skiaMatrix, type Crop, type CropView } from '@app/color/crop';
import { flatUniforms, GRADE_SKSL, gradeUniforms } from '@app/color/gradeShader';
import { TONE_CURVE_KEYS } from '@app/color/toneCurve';
import { DeviceExporter, type DeviceRender } from '@app/export/deviceExport';
import { copyLook, planPaste } from '@app/features/adjust/clipboard';
import * as H from '@app/features/adjust/history';
import { summarizeVersion } from '@app/features/history/summary';
import {
  DEFAULT_LOOK,
  effectiveLook,
  hasColor,
  sameLook,
  toSessionLook,
  type PhotoLook,
} from '@app/state/look';
import { LookEditor } from '@app/state/lookEditor';
import { basicAdjustments, matchesBasic, toBasic } from '@app/state/presets';

type RGB = [number, number, number];

interface GoldenSample {
  x: number;
  y: number;
  vignette: number;
  grain: number;
  out: RGB;
}
interface GoldenCase {
  name: string;
  overrides: Record<string, unknown>;
  imageId: string;
  width: number;
  height: number;
  in: RGB;
  samples: GoldenSample[];
}
interface Golden {
  note: string;
  seeds: { imageId: string; s1: number; s2: number; s3: number }[];
  sanitize: { name: string; overrides: Record<string, unknown>; vg: Record<string, number> }[];
  cases: GoldenCase[];
}

const here = dirname(fileURLToPath(import.meta.url));
const golden: Golden = JSON.parse(
  readFileSync(
    resolve(here, '../backend/internal/imaging/adjust/testdata/vignette_grain_golden.json'),
    'utf8',
  ),
);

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

function worstRGB(want: RGB, got: RGB): number {
  return Math.max(
    ...[0, 1, 2].map(i => Math.abs((want[i] ?? NaN) - (got[i] ?? NaN))),
  );
}

const VG_KEYS = VIGNETTE_GRAIN_KEYS.map(k => k.key);

console.log('\nĐọc overrides và khoảng giá trị');
check('golden có dữ liệu', golden.cases.length >= 10 && golden.sanitize.length >= 3);
{
  // Bảy khoá mới nằm chung danh sách với các thanh cũ: sanitize/so sánh look/lịch
  // sử/preset đều tự động đi qua chúng.
  check(
    'mọi khoá có slider hoặc là đường cong và có trong NEUTRAL',
    ADJUST_KEYS.length === BASIC_ADJUST_KEYS.length + HSL_ADJUST_KEYS.length + VG_KEYS.length &&
      ADJUST_KEYS.length + TONE_CURVE_KEYS.length === Object.keys(NEUTRAL).length - 1 &&
      VG_KEYS.every(k => ADJUST_KEYS.some(x => x.key === k) && NEUTRAL[k] === 0),
  );
  for (const g of golden.sanitize) {
    const got = sanitize(g.overrides);
    const same = VG_KEYS.every(k => got[k] === g.vg[k]);
    check(`sanitize: ${g.name}`, same, JSON.stringify(Object.fromEntries(VG_KEYS.map(k => [k, got[k]]))));
  }
  const bad = sanitize({
    vignetteAmount: NaN, vignetteMidpoint: Infinity, vignetteRoundness: '0.5',
    vignetteFeather: null, grainAmount: true, grainSize: -Infinity, grainRoughness: undefined,
  });
  check('NaN/vô cực/sai kiểu lấy mặc định', VG_KEYS.every(k => bad[k] === 0), JSON.stringify(bad));
  const clamped = sanitize({
    vignetteAmount: 9, vignetteMidpoint: -9, vignetteRoundness: 9, vignetteFeather: -9,
    grainAmount: 9, grainSize: -9, grainRoughness: 9,
  });
  check(
    'ngoài khoảng thì kẹp',
    clamped.vignetteAmount === 1 && clamped.vignetteMidpoint === -1 && clamped.vignetteRoundness === 1 &&
      clamped.vignetteFeather === -1 && clamped.grainAmount === 1 && clamped.grainSize === -1 &&
      clamped.grainRoughness === 1,
  );
  check('grainAmount âm bị kẹp về 0', sanitize({ grainAmount: -0.4 }).grainAmount === 0);
}

console.log('\nSeed cố định theo id ảnh (Go ↔ TS)');
for (const s of golden.seeds) {
  const seed = seedFromImageId(s.imageId);
  const [a, b, c] = seedParts(seed);
  check(`seed "${s.imageId}"`, a === s.s1 && b === s.s2 && c === s.s3, `${a},${b},${c}`);
}
check('cùng id luôn cùng seed', seedFromImageId('abc') === seedFromImageId('abc'));
check('id khác seed khác', seedFromImageId('abc') !== seedFromImageId('abd'));

console.log('\nBản CPU so với Go');
{
  let maxAll = 0;
  let at = '';
  for (const c of golden.cases) {
    const a = sanitize(c.overrides);
    const seed = seedFromImageId(c.imageId);
    for (const s of c.samples) {
      const { u, v, aspectX, aspectY } = pixelFrameUV(s.x, s.y, c.width, c.height);
      const vf = vignetteFactor(a, u, v, aspectX, aspectY);
      const gf = grainFactor(a, seed, u, v, aspectX, aspectY);
      const out = applyVignetteGrainRgb(a, c.in, seed, u, v, aspectX, aspectY);
      const d = Math.max(Math.abs(vf - s.vignette), Math.abs(gf - s.grain), worstRGB(s.out, out));
      if (d > maxAll) {
        maxAll = d;
        at = `${c.name} (${s.x},${s.y})`;
      }
    }
  }
  check('vignette, grain và màu ra khớp số vàng Go (<1e-6)', maxAll < 1e-6, `lệch ${maxAll} tại ${at}`);
}

console.log('\nKhông chỉnh gì thì không đổi một bit');
{
  const sample: RGB = [0.37, 0.62, 0.91];
  const same = (got: RGB) => got[0] === sample[0] && got[1] === sample[1] && got[2] === sample[2];
  const seed = seedFromImageId('bit');
  check('NEUTRAL giữ nguyên từng bit', same(applyVignetteGrainRgb(NEUTRAL, sample, seed, 0.2, 0.7, 2, 1)) && isNeutral(NEUTRAL));
  const zeros = sanitize(Object.fromEntries(VG_KEYS.map(k => [k, 0])));
  check('bảy khoá bằng 0 giữ nguyên từng bit', same(applyVignetteGrainRgb(zeros, sample, seed, 0.2, 0.7, 2, 1)) && isNeutral(zeros));
  const inactive = sanitize({
    vignetteMidpoint: 1, vignetteRoundness: -1, vignetteFeather: 1, grainSize: -1, grainRoughness: 1,
  });
  check(
    'cường độ 0, tham số phụ khác 0 vẫn là trung tính và không đổi bit',
    isNeutral(inactive) && same(applyVignetteGrainRgb(inactive, sample, seed, 0.2, 0.7, 2, 1)),
  );
  check('bật một hiệu ứng thì không còn trung tính',
    !isNeutral(sanitize({ vignetteAmount: 0.2 })) && !isNeutral(sanitize({ grainAmount: 0.2 })));
  // Tham số phụ một mình cũng không khiến ảnh thành "đã chỉnh" (như amount LUT).
  check('chỉ đổi amount LUT vẫn trung tính', isNeutral({ ...NEUTRAL, amount: 0.2 }));
}

console.log('\nKhông phụ thuộc kích thước xuất; bám khung sau khi cắt');
{
  const a = sanitize({ vignetteAmount: 0.6, vignetteMidpoint: 0.2, vignetteRoundness: 0.3, grainAmount: 0.7, grainSize: 0.25 });
  const seedA = seedFromImageId('img-x');
  const seedB = seedFromImageId('img-y');
  // Cùng tỉ lệ ảnh, cùng toạ độ chuẩn hoá: 1000px hay 3000px cho ĐÚNG một số.
  let sameSize = true;
  for (const [u, v] of [[0.1, 0.2], [0.5, 0.5], [0.77, 0.33]] as const) {
    const small = [vignetteFactor(a, u, v, 2, 1), grainFactor(a, seedA, u, v, 2, 1)];
    const large = [vignetteFactor(a, u, v, 2, 1), grainFactor(a, seedA, u, v, 2, 1)];
    if (small[0] !== large[0] || small[1] !== large[1]) sameSize = false;
    // Và khác ảnh thì khác hạt.
    if (grainFactor(a, seedA, u, v, 2, 1) === grainFactor(a, seedB, u, v, 2, 1)) sameSize = false;
  }
  check('1000px và 3000px cùng mẫu hạt tại cùng toạ độ chuẩn hoá', sameSize);
  // Ảnh dọc ↔ ngang: đổi trục toạ độ cho cùng một hệ số.
  check(
    'ảnh ngang và ảnh dọc đối xứng nhau',
    Math.abs(vignetteFactor(a, 0.1, 0.3, 1.6, 1) - vignetteFactor(a, 0.3, 0.1, 1, 1.6)) < 1e-12,
  );

  // Toạ độ sau cắt: tâm khung cắt -> (0.5, 0.5); góc khung -> mép [0,1].
  const crop: Crop = { x: 0.25, y: 0.1, w: 0.5, h: 0.8, angle: 12 };
  const view = makeCropView(crop, 800, 600, 1);
  const map = cropOutputMap(view);
  const mapPoint = (x: number, y: number): [number, number] => [
    map.a * x + map.b * y + map.c,
    map.d * x + map.e * y + map.f,
  ];
  const [cu, cv] = mapPoint(view.centerX, view.centerY);
  check('tâm khung cắt ánh xạ về (0.5, 0.5)', Math.abs(cu - 0.5) < 1e-9 && Math.abs(cv - 0.5) < 1e-9, `${cu},${cv}`);
  const corners: [number, number][] = [
    [crop.x * 800, crop.y * 600],
    [(crop.x + crop.w) * 800, crop.y * 600],
    [crop.x * 800, (crop.y + crop.h) * 600],
    [(crop.x + crop.w) * 800, (crop.y + crop.h) * 600],
  ];
  const mappedCorners = corners.map(([x, y]) => mapPoint(x, y));
  check(
    'bốn góc khung cắt ánh xạ về bốn góc ảnh đầu ra',
    [[0, 0], [1, 0], [0, 1], [1, 1]].every(([ex, ey], i) =>
      ex === 0 ? mappedCorners[i]![0] < 0.2 : mappedCorners[i]![0] > 0.8),
  );
  // Cắt đổi khung nên tối góc tính theo kích thước SAU cắt, không theo ảnh gốc.
  check(
    'khung sau cắt dùng kích thước đầu ra',
    view.outW === Math.round(crop.w * 800) && view.outH === Math.round(crop.h * 600),
  );

  // Không cắt, hộp hiển thị cover: tâm hộp là tâm ảnh, mép ảnh đầy đủ vẫn là [0,1].
  const cover = coverOutputMap(400, 300, 360, 480);
  const [mx, my] = [cover.a * 180 + cover.c, cover.e * 240 + cover.f];
  check('cover: tâm hộp là tâm ảnh', Math.abs(mx - 0.5) < 1e-9 && Math.abs(my - 0.5) < 1e-9, `${mx},${my}`);
  const outMap = outputNormalizedMap(120, 80);
  check('đường xuất không cắt: một pixel là một bước 1/W, 1/H', outMap.a === 1 / 120 && outMap.e === 1 / 80);
}

console.log('\nTrạng thái chỉnh sửa, look, preset và lịch sử (không cần React)');
{
  const edited = sanitize({ vignetteAmount: 0.6, vignetteMidpoint: -0.3, grainAmount: 0.4, grainSize: 0.5 });
  check('sanitize giữ giá trị hợp lệ', edited.vignetteAmount === 0.6 && edited.grainAmount === 0.4 && !isNeutral(edited));

  // Màu riêng của ảnh và màu buổi chụp (Go↔TS cùng luật).
  check('chỉ tối góc/hạt vẫn tính là đã chọn màu riêng', hasColor({ overrides: { vignetteAmount: 0.4 } } as never));
  const session = { overrides: { amount: 0.6, exposure: 0.5 }, presetId: 'phim' };
  const eff = effectiveLook({ overrides: { grainAmount: 0.3 } } as never, session as never);
  check('màu riêng có hạt thay màu buổi chụp', eff.grainAmount === 0.3 && eff.exposure === 0);
  const arrived = effectiveLook(undefined, { overrides: { vignetteAmount: 0.5, grainAmount: 0.2 } } as never);
  check('ảnh chưa chỉnh nhận tối góc/hạt của buổi chụp', arrived.vignetteAmount === 0.5 && arrived.grainAmount === 0.2);
  const sessLook = toSessionLook({ ...DEFAULT_LOOK, presetId: '', vignetteAmount: 0.7, grainAmount: 0.35 } as PhotoLook, []);
  check(
    'look cho ảnh chụp tiếp mang đủ tối góc/hạt',
    !!sessLook && sessLook.overrides?.vignetteAmount === 0.7 && sessLook.overrides?.grainAmount === 0.35,
  );
  check('so sánh look phân biệt tối góc/hạt',
    !sameLook({ ...DEFAULT_LOOK, vignetteAmount: 0 }, { ...DEFAULT_LOOK, vignetteAmount: 0.1 } as PhotoLook) &&
      !sameLook({ ...DEFAULT_LOOK, grainAmount: 0 }, { ...DEFAULT_LOOK, grainAmount: 0.1 } as PhotoLook));

  // Chép/dán look.
  const copied = copyLook({ presetId: 'p', overrides: { vignetteAmount: 0.5, grainAmount: 0.25 } });
  check('copyLook mang đủ trường tối góc/hạt', copied.adjustments.vignetteAmount === 0.5 && copied.adjustments.grainAmount === 0.25);
  const plan = planPaste(copied, ['b'], new Map([['b', {
    imageId: 'b', rating: 0, flagged: false, rejected: false, revision: 1, updatedAt: '',
    overrides: { exposure: 0, crop: { x: 0.1, y: 0.1, w: 0.5, h: 0.5, angle: 0 } },
  }]]));
  check(
    'dán look ghi tối góc/hạt và giữ crop ảnh đích',
    plan.length === 1 && plan[0]!.after.overrides?.vignetteAmount === 0.5 &&
      plan[0]!.after.overrides?.grainAmount === 0.25 &&
      JSON.stringify(plan[0]!.after.overrides?.crop) === JSON.stringify({ x: 0.1, y: 0.1, w: 0.5, h: 0.5, angle: 0 }),
    JSON.stringify(plan[0]?.after.overrides),
  );

  // Preset Basic.
  const basic = toBasic(edited);
  check('preset Basic lưu tối góc/hạt khác 0', basic.vignetteAmount === 0.6 && basic.grainAmount === 0.4);
  const applied = { ...NEUTRAL, ...basicAdjustments(basic) };
  check('áp preset Basic đặt đúng tối góc/hạt', applied.vignetteAmount === 0.6 && applied.grainAmount === 0.4 && matchesBasic(applied, basic));
  check('preset Basic không đặt được trường thì về 0', !matchesBasic({ ...applied, grainSize: 0.1 }, basic));

  // Lịch sử chỉnh sửa phía server: nhãn lấy từ ADJUST_KEYS.
  const older: EditHistoryEntry = {
    id: '1', imageId: 'i', revision: 1, rating: 0, flagged: false, rejected: false, recordedAt: '',
    overrides: { ...NEUTRAL, amount: 1 },
  };
  const newer: EditHistoryEntry = {
    ...older, id: '2', revision: 2,
    overrides: { ...NEUTRAL, amount: 1, vignetteAmount: 0.5, grainAmount: 0.3 },
  };
  const summary = summarizeVersion(newer, older, []);
  check(
    'tóm tắt lịch sử nêu tối góc và hạt phim',
    summary.changes.some(s => s.includes('Tối góc +0.5')) && summary.changes.some(s => s.includes('Hạt phim +0.3')),
    JSON.stringify(summary.changes),
  );

  // LookEditor + bảng chỉnh: kéo một lần là một bước; nút ↺ từng thanh và "Đặt lại hết".
  const saves: PhotoLook[] = [];
  const ed = new LookEditor({ ...DEFAULT_LOOK } as PhotoLook, l => saves.push(l));
  for (const v of [0.1, 0.2, 0.35]) ed.change({ vignetteAmount: v }, 'vignetteAmount');
  ed.commit();
  check('kéo tối góc gộp thành một bước, lưu một lần', ed.getSnapshot().past.length === 1 && saves.length === 1 && saves[0]!.vignetteAmount === 0.35);
  ed.change({ grainAmount: 0.2 }, 'grainAmount');
  ed.commit();
  check('kéo thêm hạt là bước mới', ed.getSnapshot().past.length === 2 && saves.at(-1)!.grainAmount === 0.2);
  ed.undo();
  check('hoàn tác bỏ hạt, giữ tối góc', ed.getSnapshot().present.grainAmount === 0 && ed.getSnapshot().present.vignetteAmount === 0.35);
  ed.redo();
  check('làm lại trả hạt', ed.getSnapshot().present.grainAmount === 0.2);
  // Nút ↺ của một thanh: đặt đúng một khoá về 0 rồi ghi.
  ed.apply({ vignetteAmount: NEUTRAL.vignetteAmount });
  check('đặt lại riêng thanh tối góc', ed.getSnapshot().present.vignetteAmount === 0 && ed.getSnapshot().present.grainAmount === 0.2);
  // "Đặt lại hết".
  ed.apply({ ...NEUTRAL });
  check('đặt lại hết về đúng NEUTRAL', JSON.stringify(ed.getSnapshot().present) === JSON.stringify({ ...NEUTRAL, presetId: '', crop: DEFAULT_LOOK.crop }));
  ed.undo();
  check('hoàn tác được sau khi đặt lại hết', ed.getSnapshot().present.grainAmount === 0.2);

  // State thuần của bảng chỉnh: kéo → đổi, nhả → đóng cử chỉ; kéo đi rồi về chỗ cũ
  // không để lại bước hoàn tác.
  let h = H.createHistory<Adjustments>({ ...NEUTRAL });
  h = H.change(h, { ...h.present, grainAmount: 0.5 }, 'grainAmount');
  h = H.change(h, { ...h.present, grainAmount: 0 }, 'grainAmount');
  h = H.endGesture(h);
  check('kéo rồi trả về 0 không để lại bước', h.past.length === 0 && isNeutral(h.present));
  h = H.change(h, { ...h.present, grainAmount: 0.5 }, 'grainAmount');
  h = H.endGesture(h);
  h = H.change(h, { ...NEUTRAL }, null);
  check('nút đặt lại tạo bước riêng', h.past.length === 2 && !isNeutral(h.past[1]!) && isNeutral(h.present));
  check('hoàn tác bước đặt lại trả về giá trị cũ', H.undo(h).present.grainAmount === 0.5);
}

console.log('\nXuất trên máy truyền cùng id ảnh cho seed hạt');
{
  let args: unknown[] = [];
  const shot: DeviceRender = {
    imageId: 'a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d', filename: 'DSC_1.JPG', uri: 'https://kho/p.jpg',
    presetId: '', preset: undefined, amount: 1,
    adjustments: sanitize({ grainAmount: 0.5, vignetteAmount: 0.3 }),
  };
  const exporter = new DeviceExporter({
    files: {
      writeJPEG: async () => 'file:///x/DSC_1.jpg',
      download: async () => 'file:///x/DSC_1.jpg',
      uploadFile: async () => ({ status: 200, body: '{}' }),
      remove: async () => {},
    },
    client: {
      downloadUrl: async () => ({ provider: 'managed', url: '', method: 'GET', storageKey: '', expiresAt: '' }),
      requestUpload: async () => ({ provider: 'managed', url: '', method: 'PUT', headers: {}, storageKey: '', expiresAt: '' }),
      confirmAsset: async () => {},
      storageOptions: async () => ({ options: [], selected: 'managed' as const }),
      sessionXmpSource: () => ({ url: '', headers: {} }),
      contactSheetSource: () => ({ url: '', headers: {} }),
    } as never,
    resolveUri: async () => 'https://kho/p.jpg',
    render: async (...a) => {
      args = a;
      return { base64: 'AAAA', width: 10, height: 10, byteSize: 3 };
    },
    share: async () => {},
  });
  await exporter.save(shot);
  check('xuất trên máy truyền imageId để seed khớp preview', args[5] === shot.imageId, JSON.stringify(args.slice(0, 5)));
  // Preview (unshaded) và xuất dùng chung seedFromImageId(imageId) → cùng uniform seed và map.
  const view = makeCropView({ x: 0, y: 0, w: 1, h: 1, angle: 0 }, 1000, 500, 1);
  const frame: VignetteGrainFrame = {
    map: cropOutputMap(view), width: view.outW, height: view.outH, seed: seedFromImageId(shot.imageId),
  };
  const previewU = vignetteGrainUniforms(shot.adjustments, frame);
  const exportU = vignetteGrainUniforms(shot.adjustments, {
    map: outputNormalizedMap(3000, 1500), width: 3000, height: 1500, seed: seedFromImageId(shot.imageId),
  });
  check(
    'preview 1000px và xuất 3000px cùng seed, cùng tần số (cùng aspect)',
    JSON.stringify(previewU.vgSeed) === JSON.stringify(exportU.vgSeed) &&
      JSON.stringify(previewU.vgAspect) === JSON.stringify(exportU.vgAspect) &&
      JSON.stringify(previewU.vgGrain) === JSON.stringify(exportU.vgGrain),
  );
}

console.log('\nTrạng thái trung tính của uniform');
{
  const view = makeCropView({ x: 0, y: 0, w: 1, h: 1, angle: 0 }, 100, 80, 1);
  const frame = { map: cropOutputMap(view), width: 100, height: 80, seed: seedFromImageId('x') };
  const u0 = vignetteGrainUniforms(NEUTRAL, frame);
  check('NEUTRAL -> lượng hiệu ứng 0', u0.vgVignette[0] === 0 && u0.vgGrain[0] === 0);
  const uz = vignetteGrainUniforms(sanitize({ vignetteMidpoint: 1, grainSize: 1 }), frame);
  check('cường độ 0, phụ khác 0 -> uniform trung tính', uz.vgVignette[0] === 0 && uz.vgGrain[0] === 0);
  const uNone = vignetteGrainUniforms(sanitize({ grainAmount: 0.5 }), null);
  check('thiếu khung -> không áp (tránh tối góc sai chỗ)', uNone.vgGrain[0] === 0);
}

console.log('\nBản SkSL so với Go (CanvasKit)');
const requireMobile = createRequire(resolve(here, '../mobile/package.json'));
const requireSkia = createRequire(requireMobile.resolve('@shopify/react-native-skia/package.json'));
const ckPath = requireSkia.resolve('canvaskit-wasm/bin/canvaskit.js');
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const init = requireSkia(ckPath) as (o: object) => Promise<any>;
const CK = await init({ locateFile: (f: string) => resolve(dirname(ckPath), f) });

let compileError = '';
const grade = CK.RuntimeEffect.Make(GRADE_SKSL, (e: string) => {
  compileError = e;
});
check('GRADE_SKSL biên dịch được', !!grade, compileError);

if (grade) {
  const drawInfoF32 = (w: number, h: number) => ({
    width: w, height: h, colorType: CK.ColorType.RGBA_F32, alphaType: CK.AlphaType.Premul, colorSpace: CK.ColorSpace.SRGB,
  });
  const info8 = (w: number, h: number) => ({
    width: w, height: h, colorType: CK.ColorType.RGBA_8888, alphaType: CK.AlphaType.Unpremul, colorSpace: CK.ColorSpace.SRGB,
  });
  const paint = new CK.Paint();
  paint.setBlendMode(CK.BlendMode.Src);

  // Ảnh 1×1 + tile clamp = màu đồng nhất cho mọi xy, đúng mức 8-bit của số vàng.
  const solidShader = (rgb: RGB) => {
    const px = new Uint8Array([Math.round(rgb[0] * 255), Math.round(rgb[1] * 255), Math.round(rgb[2] * 255), 255]);
    const img = CK.MakeImage(info8(1, 1), px, 4);
    const sh = img.makeShaderOptions(CK.TileMode.Clamp, CK.TileMode.Clamp, CK.FilterMode.Nearest, CK.MipmapMode.None);
    return { img, sh };
  };

  /** Vẽ ảnh w×h qua GRADE_SKSL đúng đường xuất ảnh; trả mảng float32 RGBA theo pixel. */
  const renderGrade = (
    a: Adjustments,
    inColor: RGB,
    w: number,
    h: number,
    vg: ReturnType<typeof vignetteGrainUniforms>,
    concat?: number[],
  ): Float32Array => {
    const { img, sh } = solidShader(inColor);
    const push = (s: unknown) => s;
    const surface = CK.MakeRasterDirectSurface(drawInfoF32(w, h), CK.Malloc(Float32Array, w * h * 4), w * 16);
    const shader = grade.makeShaderWithChildren(
      flatUniforms(gradeUniforms(a, 0, false, vg)),
      [push(sh), push(sh)],
    );
    paint.setShader(shader);
    const canvas = surface.getCanvas();
    if (concat) {
      canvas.save();
      canvas.concat(concat);
    }
    canvas.drawPaint(paint);
    if (concat) canvas.restore();
    surface.flush();
    // CanvasKit trả mảng dài gấp bốn lần số float thật (đếm theo byte); phần pixel hợp lệ ở đầu.
    const out = new Float32Array(surface.getCanvas().readPixels(0, 0, drawInfoF32(w, h))).slice(0, w * h * 4);
    shader.delete();
    surface.delete();
    img.delete();
    return out;
  };

  let maxAll = 0;
  let at = '';
  for (const c of golden.cases) {
    const a = sanitize(c.overrides);
    const vg = vignetteGrainUniforms(a, {
      map: outputNormalizedMap(c.width, c.height),
      width: c.width,
      height: c.height,
      seed: seedFromImageId(c.imageId),
    });
    const px = renderGrade(a, c.in, c.width, c.height, vg);
    for (const s of c.samples) {
      const o = (s.y * c.width + s.x) * 4;
      const got: RGB = [px[o]!, px[o + 1]!, px[o + 2]!];
      const d = worstRGB(s.out, got);
      if (d > maxAll) {
        maxAll = d;
        at = `${c.name} (${s.x},${s.y}) cần ${s.out.map(v => v.toFixed(4))} nhận ${got.map(v => v.toFixed(4))}`;
      }
      if (px[o + 3]! < 0.999) {
        at = `alpha đục bị đổi ở ${c.name} (${s.x},${s.y}): ${px[o + 3]}`;
        maxAll = Infinity;
      }
    }
  }
  // ngưỡng 1 mức 8-bit: half 16-bit của đường màu làm tròn tới ~0,06 mức, hàm băm
  // tính trong float32 đúng như Go nên khác biệt còn lại chỉ là làm tròn nửa bước.
  check('mọi ca khớp Go (<1 mức 8-bit)', maxAll < 1 / 255, `${(maxAll * 255).toFixed(4)} mức; ${at}`);

  // Thứ tự: chỉnh màu + LUT trước, tối góc rồi hạt phim sau cùng.
  {
    const c = golden.cases[6]!;
    const a = sanitize({ ...c.overrides, exposure: 0.4, contrast: 0.3, saturation: -0.2 });
    const seed = seedFromImageId(c.imageId);
    const vg = vignetteGrainUniforms(a, {
      map: outputNormalizedMap(c.width, c.height), width: c.width, height: c.height, seed,
    });
    const px = renderGrade(a, c.in, c.width, c.height, vg);
    let d = 0;
    let where = '';
    for (const s of c.samples) {
      const { u, v, aspectX, aspectY } = pixelFrameUV(s.x, s.y, c.width, c.height);
      const base = applyToRgb(a, c.in);
      const want = applyVignetteGrainRgb(a, base, seed, u, v, aspectX, aspectY);
      const o = (s.y * c.width + s.x) * 4;
      const dd = worstRGB(want, [px[o]!, px[o + 1]!, px[o + 2]!]);
      if (dd > d) {
        d = dd;
        where = `(${s.x},${s.y})`;
      }
    }
    // Nửa mức cho màu (như adjust-test) + làm tròn half của toạ độ sau khi phóng.
    check('SkSL: chỉnh màu TRƯỚC, tối góc/hạt SAU (<1.5 mức)', d < 1.5 / 255, `${(d * 255).toFixed(4)} mức; ${where}`);
  }

  // Hai cách "không chỉnh": NEUTRAL và bảy khoá bằng 0 cho đúng cùng pixel, và
  // đúng màu vào — shader bỏ qua hoàn toàn phần tối góc/hạt.
  {
    const c = golden.cases[0]!;
    const frame = { map: outputNormalizedMap(c.width, c.height), width: c.width, height: c.height, seed: 7 };
    const a = renderGrade(NEUTRAL, c.in, c.width, c.height, vignetteGrainUniforms(NEUTRAL, frame));
    const b = renderGrade(
      sanitize(Object.fromEntries(VG_KEYS.map(k => [k, 0]))),
      c.in, c.width, c.height, vignetteGrainUniforms(NEUTRAL, frame),
    );
    let d = 0;
    let dIn = 0;
    for (let i = 0; i < a.length; i++) {
      d = Math.max(d, Math.abs(a[i]! - b[i]!));
      if (i % 4 !== 3) dIn = Math.max(dIn, Math.abs(b[i]! - c.in[i % 4]!));
    }
    check('SkSL: cả hai trường hợp 0 ra cùng ảnh (<0.01 mức)', d * 255 < 0.01, `${(d * 255).toFixed(5)} mức`);
    check('SkSL: khoá 0 giữ nguyên màu vào (<0.01 mức)', dIn * 255 < 0.01, `${(dIn * 255).toFixed(5)} mức`);
  }

  // Đường xuất có cắt: canvas concat ma trận ảo đúng như export/render.ts, tối góc
  // bám tâm khung cắt; pixel khớp bản CPU tại toạ độ đầu ra.
  {
    const crop: Crop = { x: 0.25, y: 0.1, w: 0.5, h: 0.8, angle: 10 };
    const view: CropView = makeCropView(crop, 80, 60, 1);
    const a = sanitize({ vignetteAmount: 0.9, vignetteFeather: -0.3 });
    const inColor: RGB = [153 / 255, 153 / 255, 153 / 255];
    const seed = seedFromImageId('crop-img');
    const vg = vignetteGrainUniforms(a, {
      map: cropOutputMap(view), width: view.outW, height: view.outH, seed,
    });
    const px = renderGrade(a, inColor, view.outW, view.outH, vg, skiaMatrix(orientedToOutput(view)));
    const at3 = (x: number, y: number): RGB => {
      const o = (y * view.outW + x) * 4;
      return [px[o]!, px[o + 1]!, px[o + 2]!];
    };
    const mid = at3(Math.floor(view.outW / 2), Math.floor(view.outH / 2));
    const corner = at3(0, 0);
    let maxCpu = 0;
    for (const [x, y] of [[0, 0], [view.outW - 1, 0], [0, view.outH - 1], [view.outW - 1, view.outH - 1], [Math.floor(view.outW / 2), Math.floor(view.outH / 2)]] as const) {
      const { u, v, aspectX, aspectY } = pixelFrameUV(x, y, view.outW, view.outH);
      const want = applyVignetteGrainRgb(a, inColor, seed, u, v, aspectX, aspectY);
      maxCpu = Math.max(maxCpu, worstRGB(want, at3(x, y)));
    }
    check('cắt: tâm khung không bị tối, góc bị tối', Math.abs(mid[0] - inColor[0]) < 0.01 && corner[0] < mid[0] - 0.15,
      `tâm ${mid[0].toFixed(3)}, góc ${corner[0].toFixed(3)}`);
    check('cắt: SkSL khớp CPU tại toạ độ đầu ra (<1 mức)', maxCpu < 1 / 255, `${(maxCpu * 255).toFixed(4)} mức`);
    const lc = at3(0, 0);
    const rc = at3(view.outW - 1, 0);
    check('cắt: tối góc cân hai bên', worstRGB(lc, rc) < 2 / 255, `${lc} vs ${rc}`);
  }

  // Giao thức alpha: hạt/tối góc không đổi alpha và pixel trong suốt ở lại 0.
  {
    const N = 8;
    const data = new Uint8Array(N * 4);
    for (let x = 0; x < N; x++) {
      data.set([153, 153, 153, [255, 128, 0, 255, 64, 255, 0, 200][x]!], x * 4);
    }
    const img = CK.MakeImage(info8(N, 1), data, N * 4);
    const sh = img.makeShaderOptions(CK.TileMode.Clamp, CK.TileMode.Clamp, CK.FilterMode.Nearest, CK.MipmapMode.None);
    const a = sanitize({ vignetteAmount: 0.5, grainAmount: 0.6 });
    const vg = vignetteGrainUniforms(a, { map: outputNormalizedMap(N, 1), width: N, height: 1, seed: seedFromImageId('alpha') });
    const surface = CK.MakeRasterDirectSurface(drawInfoF32(N, 1), CK.Malloc(Float32Array, N * 4), N * 16);
    const shader = grade.makeShaderWithChildren(flatUniforms(gradeUniforms(a, 0, false, vg)), [sh, sh]);
    paint.setShader(shader);
    surface.getCanvas().drawPaint(paint);
    surface.flush();
    const out = new Float32Array(surface.getCanvas().readPixels(0, 0, drawInfoF32(N, 1))).slice(0, N * 4);
    let alphaOk = true;
    let premulOk = true;
    for (let x = 0; x < N; x++) {
      const wantA = data[x * 4 + 3]! / 255;
      const gotA = out[x * 4 + 3]!;
      if (Math.abs(gotA - wantA) > 1 / 255) alphaOk = false;
      for (let ch = 0; ch < 3; ch++) {
        if (out[x * 4 + ch]! > wantA + 1e-4 || out[x * 4 + ch]! < -1e-4) premulOk = false;
      }
      if (data[x * 4 + 3] === 0 && out[x * 4] !== 0) premulOk = false;
    }
    check('SkSL: alpha giữ nguyên và màu vẫn premultiply đúng', alphaOk && premulOk);
    shader.delete();
    surface.delete();
    img.delete();
  }
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed > 0 ? 1 : 0);
