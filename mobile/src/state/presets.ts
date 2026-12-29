import { t } from '../i18n';
import { toApiError, type ApiClient, type ApiError, type PresetBasic, type PresetRecord } from '../api/client';
import { ADJUST_KEYS, sanitize, type Adjustments } from '../color/adjust';
import type { PresetVisual } from '../color/GradedImageProps';
import {
  TONE_CURVE_KEYS,
  sanitizeCurve,
  sameCurve,
  type CurvePoint,
  type ToneCurveFields,
  type ToneCurveKey,
} from '../color/toneCurve';
import { ORIGINAL_PRESET_ID } from './look';
import { Observable } from './observable';

export const ORIGINAL_PRESET: PresetVisual = { id: ORIGINAL_PRESET_ID, get name() { return t('original'); } };

export interface PresetsState {
  /** Luôn bắt đầu bằng "Gốc". */
  presets: readonly PresetVisual[];
  loading: boolean;
  /** Đã đọc danh sách ít nhất một lần. Trước đó, "không thấy preset" chưa có
   *  nghĩa là nó đã bị xoá. */
  loaded: boolean;
  error: ApiError | null;
}

/** Preset của người dùng và ảnh LUT của chúng. */
export class PresetStore extends Observable<PresetsState> {
  private records: PresetRecord[] = [];
  /** Theo id là đủ: nội dung màu của một preset không đổi, chỉ tên đổi được. */
  private readonly luts = new Map<string, string>();
  private generation = 0;

  constructor(private readonly client: ApiClient) {
    super({ presets: [ORIGINAL_PRESET], loading: false, loaded: false, error: null });
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true });
    try {
      const records = await this.client.listPresets();
      if (mine !== this.generation) return;
      this.records = records;
      this.publish({ loading: false, loaded: true, error: null });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, error: toApiError(e) });
      return;
    }
    await this.loadLuts(mine);
  }

  /** Các thao tác ghi NÉM lỗi để form giữ lại thứ người dùng đã nhập. */
  async create(name: string, cube: string): Promise<PresetRecord> {
    return this.add(await this.client.createPreset(name.trim(), cube));
  }

  /** Lưu bộ chỉnh màu đang có trên một tấm ảnh để dùng cho tấm khác. */
  async createFrom(name: string, a: Adjustments): Promise<PresetRecord> {
    return this.add(await this.client.createBasicPreset(name.trim(), toBasic(a), toToneCurveFields(a)));
  }

  /** Đưa preset vừa được máy chủ tạo ở đường khác (khớp màu ảnh mẫu) vào danh sách ngay. */
  adopt(rec: PresetRecord): PresetRecord {
    return this.add(rec);
  }

  private add(rec: PresetRecord): PresetRecord {
    this.records = [...this.records.filter(r => r.id !== rec.id), rec];
    // Tăng thế hệ: một lượt reload đang bay đã đọc danh sách TRƯỚC khi có preset
    // này, để nó ghi đè là preset vừa nhập biến mất.
    const mine = ++this.generation;
    this.publish({ loading: false });
    void this.loadLuts(mine);
    return rec;
  }

  async rename(id: string, name: string): Promise<void> {
    const rec = await this.client.renamePreset(id, name.trim());
    this.records = this.records.map(r => (r.id === id ? rec : r));
    const mine = ++this.generation;
    this.publish({ loading: false });
    void this.loadLuts(mine);
  }

  async remove(id: string): Promise<void> {
    await this.client.deletePreset(id);
    this.records = this.records.filter(r => r.id !== id);
    const mine = ++this.generation;
    this.publish({ loading: false });
    void this.loadLuts(mine);
  }

  /** Tải lần lượt, không song song: đang ở buổi chụp, băng thông để dành cho ảnh. */
  private async loadLuts(mine: number): Promise<void> {
    for (const r of this.records) {
      if (mine !== this.generation) return;
      if (isLookRecord(r) || this.luts.has(r.id)) continue;
      try {
        this.luts.set(r.id, await this.client.presetLutDataUri(r.id));
        this.publish({});
      } catch (e) {
        if (mine === this.generation) this.set({ error: toApiError(e) });
        return;
      }
    }
  }

  private publish(patch: Partial<PresetsState>): void {
    this.set({
      ...patch,
      presets: [
        ORIGINAL_PRESET,
        ...this.records.map(r => ({
          id: r.id,
          name: r.name,
          lutUri: this.luts.get(r.id) ?? null,
          ...(isLookRecord(r) ? { basic: r.basic ?? {} } : {}),
          ...recordCurves(r),
        })),
      ],
    });
  }
}

/** Bỏ khoá bằng 0 và cường độ: cường độ thuộc về LUT, mà preset loại này không có LUT. */
export function toBasic(a: Adjustments): PresetBasic {
  const out: PresetBasic = {};
  for (const { key } of ADJUST_KEYS) if (a[key] !== 0) out[key] = a[key];
  return out;
}

/** Chỉ gửi đường cong đã chuẩn hoá và khác y = x; đường thẳng thì bỏ hẳn khỏi JSON. */
export function toToneCurveFields(a: Pick<Adjustments, ToneCurveKey>): ToneCurveFields {
  const out: Partial<Record<ToneCurveKey, CurvePoint[]>> = {};
  for (const key of TONE_CURVE_KEYS) {
    const pts = sanitizeCurve(a[key]);
    if (pts.length > 0) out[key] = pts;
  }
  return out;
}

function hasAnyCurve(r: PresetRecord | PresetVisual): boolean {
  return TONE_CURVE_KEYS.some(k => {
    const v = r[k];
    return Array.isArray(v) && v.length > 0;
  });
}

function isLookRecord(r: PresetRecord): boolean {
  return r.basic !== undefined || hasAnyCurve(r);
}

function recordCurves(r: PresetRecord): ToneCurveFields {
  const out: Partial<Record<ToneCurveKey, CurvePoint[]>> = {};
  for (const key of TONE_CURVE_KEYS) {
    const pts = sanitizeCurve(r[key]);
    if (pts.length > 0) out[key] = pts;
  }
  return out;
}

/**
 * Các giá trị mà preset này đặt lên ảnh. Khoá vắng mặt là 0, KHÔNG phải "giữ nguyên":
 * nếu không, cùng một preset cho ra hai màu tuỳ ảnh trước đó đã chỉnh gì.
 */
export function basicAdjustments(
  basic: Readonly<Record<string, number>>,
  curves?: ToneCurveFields,
): Omit<Adjustments, 'amount'> {
  const { amount: _lutOnly, ...rest } = sanitize(basic);
  for (const key of TONE_CURVE_KEYS) rest[key] = sanitizeCurve(curves?.[key]);
  return rest;
}

export function matchesBasic(
  a: Adjustments,
  basic: Readonly<Record<string, number>>,
  curves?: ToneCurveFields,
): boolean {
  const want = basicAdjustments(basic, curves);
  return (
    ADJUST_KEYS.every(({ key }) => a[key] === want[key]) &&
    TONE_CURVE_KEYS.every(key => sameCurve(a[key], want[key]))
  );
}

/** Bắt lỗi rõ ràng trước khi gửi vài MB lên mạng. Server vẫn là bên phán quyết. */
export function cubeProblem(text: string): string | null {
  if (!text.trim()) return t('paste_the_cube_file_contents_into_the_field_abov');
  if (/^\s*LUT_1D_SIZE/m.test(text)) return t('this_is_a_1d_lut_a_3d_cube_file_is_required');
  if (!/^\s*LUT_3D_SIZE\s+\d+/m.test(text)) {
    return t('content_does_not_look_like_a_cube_file_missing_l');
  }
  return null;
}
