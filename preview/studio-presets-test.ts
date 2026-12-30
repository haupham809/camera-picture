/**
 * Kiểm thử trạng thái thư viện preset/LUT dùng chung của studio — chạy trong Node,
 * không cần React hay backend. Dùng client giả để kiểm tra logic điều khiển.
 *
 * Chạy:
 *   cd preview && npx tsx studio-presets-test.ts
 */

import { ApiError, type PresetRecord } from '@app/api/client';
import { NEUTRAL } from '@app/color/adjust';
import {
  IDLE_STUDIO_PRESETS,
  mergePresetViews,
  presetUsage,
  StudioPresetStore,
  type StudioPresetClient,
} from '@app/state/studioPresets';
import { ORIGINAL_PRESET } from '@app/state/presets';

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

const settle = () => new Promise(r => setTimeout(r, 15));

function rec(id: string, name: string, extra: Partial<PresetRecord> = {}): PresetRecord {
  return { id, name, version: 1, createdAt: '2026-12-30T00:00:00Z', updatedAt: '2026-12-30T00:00:00Z', ...extra };
}

function fake() {
  const calls: { name: string; args: unknown[] }[] = [];
  let records: PresetRecord[] = [
    rec('lut-1', 'Đảo màu'),
    rec('basic-1', 'Ấm nhẹ', { basic: { exposure: 0.3 }, toneCurveRed: [[0, 0], [1, 0.9]] }),
  ];
  let lutCalls = 0;
  let fail = '';
  const client: StudioPresetClient = {
    async listStudioPresets() {
      calls.push({ name: 'list', args: [] });
      if (fail === 'list') throw new ApiError('internal', 'hỏng');
      return records.map(r => ({ ...r }));
    },
    async createStudioPreset(name, cube) {
      calls.push({ name: 'create', args: [name, cube] });
      const r = rec('new-lut', name);
      records = [...records, r];
      return r;
    },
    async createStudioBasicPreset(name, basic, curves) {
      calls.push({ name: 'createBasic', args: [name, basic, curves] });
      const r = rec('new-basic', name, { basic, ...curves });
      records = [...records, r];
      return r;
    },
    async renameStudioPreset(id, name) {
      calls.push({ name: 'rename', args: [id, name] });
      const r = records.find(x => x.id === id)!;
      const next = { ...r, name, updatedAt: '2026-12-30T00:01:00Z' };
      records = records.map(x => (x.id === id ? next : x));
      return next;
    },
    async deleteStudioPreset(id) {
      calls.push({ name: 'delete', args: [id] });
      records = records.filter(x => x.id !== id);
    },
    async publishStudioPreset(id) {
      calls.push({ name: 'publish', args: [id] });
      const r = rec(id, 'Từ cá nhân', { scope: 'studio' });
      records = [...records, r];
      return r;
    },
    async unpublishStudioPreset(id) {
      calls.push({ name: 'unpublish', args: [id] });
      const r = records.find(x => x.id === id);
      records = records.filter(x => x.id !== id);
      return { ...(r ?? rec(id, 'Đã ngừng')), scope: 'personal' };
    },
    async studioPresetLutDataUri(id) {
      calls.push({ name: 'lut', args: [id] });
      lutCalls++;
      return `data:image/png;base64,${Buffer.from(id).toString('base64')}`;
    },
  };
  return {
    client,
    calls,
    lutCalls: () => lutCalls,
    setFail: (v: string) => {
      fail = v;
    },
  };
}

async function main() {
  console.log('\nPreset studio: tải danh sách và LUT');
  {
    const f = fake();
    const store = new StudioPresetStore(f.client);
    eq('trạng thái đầu rỗng', store.getSnapshot(), IDLE_STUDIO_PRESETS);
    await store.reload();
    await settle();
    const snap = store.getSnapshot();
    eq('đọc đủ thư viện studio', snap.presets.map(p => p.id), ['lut-1', 'basic-1']);
    check('đánh dấu đã tải và không lỗi', snap.loaded && !snap.loading && snap.error === null);
    check('chỉ tải LUT cho preset LUT', f.lutCalls() === 1, `${f.lutCalls()}`);
    check(
      'LUT được gắn vào preset studio',
      snap.presets[0]!.lutUri === `data:image/png;base64,${Buffer.from('lut-1').toString('base64')}` &&
        snap.presets[0]!.scope === 'studio',
      JSON.stringify(snap.presets[0]),
    );
    const basic = snap.presets[1]!;
    check(
      'preset Basic studio giữ bộ chỉnh màu và đường cong, không có LUT',
      basic.basic?.exposure === 0.3 && basic.toneCurveRed?.length === 2 && basic.lutUri === null,
      JSON.stringify(basic),
    );
    eq('ensureLut trả bản đã tải', await store.ensureLut('lut-1'), snap.presets[0]!.lutUri);
    eq('ensureLut cho preset Basic là null, không gọi mạng', await store.ensureLut('basic-1'), null);
    check('ensureLut không tải lại LUT đã có', f.lutCalls() === 1, `${f.lutCalls()}`);
    eq('đánh dấu LUT đã tải', [store.lutLoaded('lut-1'), store.lutLoaded('basic-1')], [true, false]);

    // Tải lại danh sách: LUT cũ còn thì giữ, preset bị xoá khỏi thư viện thì bỏ LUT.
    await store.reload();
    await settle();
    check('tải lại không hỏi lại LUT đã có', f.lutCalls() === 1, `${f.lutCalls()}`);

    // Lỗi danh sách hiện lên trạng thái, không ném.
    f.setFail('list');
    const fresh = new StudioPresetStore(f.client);
    await fresh.reload();
    check(
      'lỗi tải danh sách được báo',
      !fresh.getSnapshot().loaded && fresh.getSnapshot().error?.code === 'internal',
      JSON.stringify(fresh.getSnapshot()),
    );
  }

  console.log('\nPreset studio: tạo, đổi tên, xoá');
  {
    const f = fake();
    const store = new StudioPresetStore(f.client);
    await store.reload();
    await settle();

    const lut = await store.create('  Chuẩn cưới  ', 'LUT_3D_SIZE 2\n0 0 0');
    const createCall = f.calls.find(c => c.name === 'create')!;
    eq('tạo LUT gửi tên đã cắt khoảng trắng và cube', createCall.args, ['Chuẩn cưới', 'LUT_3D_SIZE 2\n0 0 0']);
    check('tạo LUT thêm ngay vào danh sách', store.getSnapshot().presets.some(p => p.id === lut.id && p.name === 'Chuẩn cưới'));
    await settle();
    check('tạo LUT xong tải LUT mới', f.lutCalls() === 2, `${f.lutCalls()}`);

    const look = { ...NEUTRAL, amount: 0.4, exposure: 1.2, tint: -0.3, toneCurveBlue: [[0, 0], [0.5, 0.6], [1, 1]] as [number, number][] };
    const basic = await store.createFrom('  Màu studio ', look);
    const basicCall = f.calls.find(c => c.name === 'createBasic')!;
    eq('tạo Basic gửi phần đã chỉnh, bỏ cường độ và giá trị 0', basicCall.args[0], 'Màu studio');
    eq('Basic chỉ gồm khoá khác 0 và đường cong', basicCall.args[1], { exposure: 1.2, tint: -0.3 });
    check('Basic gửi kèm đường cong', JSON.stringify(basicCall.args[2]) === JSON.stringify({ toneCurveBlue: [[0, 0], [0.5, 0.6], [1, 1]] }));
    check('tạo Basic xong hiện ngay, không hỏi LUT', (await store.ensureLut(basic.id)) === null);
    check('Basic thêm vào cuối danh sách', store.getSnapshot().presets.at(-1)?.id === basic.id);

    await store.rename('lut-1', '  Đảo màu mới ');
    const renameCall = f.calls.find(c => c.name === 'rename')!;
    eq('đổi tên gửi tên đã cắt khoảng trắng', renameCall.args, ['lut-1', 'Đảo màu mới']);
    const renamed = store.getSnapshot().presets.find(p => p.id === 'lut-1')!;
    check('đổi tên cập nhật tên và giữ LUT', renamed.name === 'Đảo màu mới' && !!renamed.lutUri);
    const before = f.lutCalls();
    await settle();
    check('đổi tên không tải lại LUT', f.lutCalls() === before, `${f.lutCalls()}`);

    await store.remove('lut-1');
    check('xoá bỏ preset khỏi thư viện studio', !store.getSnapshot().presets.some(p => p.id === 'lut-1'));
    check('xoá gọi endpoint studio', f.calls.some(c => c.name === 'delete' && c.args[0] === 'lut-1'));

    // Thao tác ghi ném lỗi cho form; store không tự nuốt.
    const broken: StudioPresetClient = {
      ...f.client,
      createStudioPreset: async () => {
        throw new ApiError('conflict', 'đầy');
      },
    };
    const s2 = new StudioPresetStore(broken);
    let code = '';
    try {
      await s2.create('x', 'y');
    } catch (e) {
      code = (e as ApiError).code;
    }
    eq('lỗi tạo nổi lên cho form', code, 'conflict');
  }

  console.log('\nPreset studio: đăng, ngừng chia sẻ, tải lại');
  {
    const f = fake();
    const store = new StudioPresetStore(f.client);
    await store.reload();
    await settle();

    const moved = await store.publish('personal-9');
    eq('đăng gọi endpoint publish', f.calls.find(c => c.name === 'publish')?.args, ['personal-9']);
    check('preset đăng lên có mặt trong thư viện studio', moved.scope === 'studio' && store.getSnapshot().presets.some(p => p.id === 'personal-9'));
    await settle();
    check('đăng xong tải LUT qua đường studio', f.lutCalls() === 2, `${f.lutCalls()}`);

    const back = await store.unpublish('personal-9');
    eq('ngừng chia sẻ gọi endpoint unpublish', f.calls.find(c => c.name === 'unpublish')?.args, ['personal-9']);
    check('ngừng chia sẻ trả preset về scope cá nhân', back.scope === 'personal');
    check('ngừng chia sẻ bỏ khỏi thư viện studio', !store.getSnapshot().presets.some(p => p.id === 'personal-9'));
    check('LUT của preset ngừng chia sẻ bị bỏ khỏi bộ nhớ', !store.lutLoaded('personal-9'));

    store.adopt(rec('adopt-1', 'Nhập từ ngoài', { basic: { contrast: 0.2 } }));
    check('adopt thêm preset vào danh sách ngay', store.getSnapshot().presets.some(p => p.id === 'adopt-1'));
  }

  console.log('\nGộp danh sách và trạng thái đang dùng');
  {
    const personal = [ORIGINAL_PRESET, { id: 'p1', name: 'Cá nhân' }];
    const studio = [
      { id: 's1', name: 'Studio', scope: 'studio' as const },
      { id: 'p1', name: 'Trùng id' },
    ];
    const merged = mergePresetViews(personal, studio);
    eq('Gốc đứng đầu, gộp cá nhân + studio, không trùng id', merged.map(p => p.id), ['', 'p1', 's1']);
    eq('bản cá nhân thắng khi trùng id', merged.find(p => p.id === 'p1')?.name, 'Cá nhân');
    const onlyStudio = mergePresetViews([], [{ id: 's1', name: 'Studio', scope: 'studio' as const }]);
    eq('thiếu Gốc thì tự thêm lên đầu', onlyStudio.map(p => p.id), ['', 's1']);
    const shifted = mergePresetViews([{ id: 'p1', name: 'Cá nhân' }, ORIGINAL_PRESET], []);
    eq('Gốc luôn được kéo lên đầu', shifted.map(p => p.id), ['', 'p1']);

    eq('đang dùng cho ảnh', presetUsage('s1', 's1', ''), { onImage: true, forNewShots: false });
    eq('đang dùng cho ảnh chụp tiếp', presetUsage('s1', '', 's1'), { onImage: false, forNewShots: true });
    eq('đang dùng cả hai', presetUsage('s1', 's1', 's1'), { onImage: true, forNewShots: true });
    eq('không dùng', presetUsage('s1', 'khac', 'khac'), { onImage: false, forNewShots: false });
    eq('id rỗng không tính là đang dùng', presetUsage('', '', ''), { onImage: false, forNewShots: false });
  }

  console.log(`\n${passed} đạt, ${failed} hỏng`);
  process.exit(failed > 0 ? 1 : 0);
}

void main();
