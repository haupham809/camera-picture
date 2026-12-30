import { toApiError, type ApiError, type PresetBasic, type PresetRecord } from '../api/client';
import type { Adjustments } from '../color/adjust';
import type { PresetVisual } from '../color/GradedImageProps';
import {
  TONE_CURVE_KEYS,
  sanitizeCurve,
  type CurvePoint,
  type ToneCurveFields,
  type ToneCurveKey,
} from '../color/toneCurve';
import { Observable } from './observable';
import { ORIGINAL_PRESET, toBasic, toToneCurveFields } from './presets';

/** Phần API mà controller preset studio cần; tách để test trong Node không cần fetch. */
export interface StudioPresetClient {
  listStudioPresets(): Promise<PresetRecord[]>;
  createStudioPreset(name: string, cube: string): Promise<PresetRecord>;
  createStudioBasicPreset(
    name: string,
    basic: PresetBasic,
    curves?: Partial<Record<ToneCurveKey, readonly [number, number][]>>,
  ): Promise<PresetRecord>;
  renameStudioPreset(id: string, name: string): Promise<PresetRecord>;
  deleteStudioPreset(id: string): Promise<void>;
  publishStudioPreset(id: string): Promise<PresetRecord>;
  unpublishStudioPreset(id: string): Promise<PresetRecord>;
  studioPresetLutDataUri(id: string): Promise<string>;
}

export interface StudioPresetView extends PresetVisual {
  scope: 'studio';
}

export interface StudioPresetsState {
  presets: readonly StudioPresetView[];
  loading: boolean;
  /** Đã đọc danh sách ít nhất một lần. */
  loaded: boolean;
  error: ApiError | null;
}

export const IDLE_STUDIO_PRESETS: StudioPresetsState = {
  presets: [],
  loading: false,
  loaded: false,
  error: null,
};

/** Trạng thái "đang dùng" của một preset studio trên ảnh đang mở / ảnh chụp tiếp. */
export interface PresetUsage {
  onImage: boolean;
  forNewShots: boolean;
}

export function presetUsage(
  id: string | null | undefined,
  imagePresetId: string | null | undefined,
  newShotsPresetId: string | null | undefined,
): PresetUsage {
  return {
    onImage: !!id && imagePresetId === id,
    forNewShots: !!id && newShotsPresetId === id,
  };
}

/**
 * Gộp danh sách preset cá nhân và studio để tìm theo id / vẽ ảnh / đặt màu ảnh
 * chụp tiếp. "Gốc" luôn đứng đầu, id trùng chỉ giữ bản đầu tiên.
 */
export function mergePresetViews(
  personal: readonly PresetVisual[],
  studio: readonly PresetVisual[],
): PresetVisual[] {
  const seen = new Set<string>();
  const out: PresetVisual[] = [];
  for (const p of [...personal, ...studio]) {
    if (seen.has(p.id)) continue;
    seen.add(p.id);
    out.push(p);
  }
  if (!seen.has(ORIGINAL_PRESET.id)) out.unshift(ORIGINAL_PRESET);
  else {
    const i = out.findIndex(p => p.id === ORIGINAL_PRESET.id);
    if (i > 0) {
      const [original] = out.splice(i, 1);
      out.unshift(original!);
    }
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

/** Thư viện preset/LUT dùng chung của studio; không import React. */
export class StudioPresetStore extends Observable<StudioPresetsState> {
  private records: PresetRecord[] = [];
  private readonly luts = new Map<string, string>();
  private generation = 0;

  constructor(private readonly client: StudioPresetClient) {
    super(IDLE_STUDIO_PRESETS);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true });
    try {
      const records = await this.client.listStudioPresets();
      if (mine !== this.generation) return;
      this.records = records;
      // Bỏ LUT của preset không còn trong thư viện để không giữ màu cũ sau khi
      // preset bị xoá/ngừng chia sẻ rồi đăng lại cùng id.
      const live = new Set(records.map(r => r.id));
      for (const id of [...this.luts.keys()]) if (!live.has(id)) this.luts.delete(id);
      this.emit({ loading: false, loaded: true, error: null });
    } catch (e) {
      if (mine === this.generation) this.set({ loading: false, error: toApiError(e) });
      return;
    }
    await this.loadLuts(mine);
  }

  /** Các thao tác ghi NÉM lỗi để form giữ lại thứ người dùng đã nhập. */
  async create(name: string, cube: string): Promise<PresetRecord> {
    return this.add(await this.client.createStudioPreset(name.trim(), cube));
  }

  async createFrom(name: string, a: Adjustments): Promise<PresetRecord> {
    return this.add(await this.client.createStudioBasicPreset(name.trim(), toBasic(a), toToneCurveFields(a)));
  }

  adopt(rec: PresetRecord): PresetRecord {
    return this.add(rec);
  }

  async rename(id: string, name: string): Promise<void> {
    const rec = await this.client.renameStudioPreset(id, name.trim());
    this.records = this.records.map(r => (r.id === id ? rec : r));
    const mine = ++this.generation;
    this.emit({ loading: false, error: null });
    void this.loadLuts(mine);
  }

  async remove(id: string): Promise<void> {
    await this.client.deleteStudioPreset(id);
    this.records = this.records.filter(r => r.id !== id);
    this.luts.delete(id);
    const mine = ++this.generation;
    this.emit({ loading: false, error: null });
    void this.loadLuts(mine);
  }

  /** Đăng preset cá nhân lên thư viện studio; preset chuyển sang danh sách này. */
  async publish(personalId: string): Promise<PresetRecord> {
    return this.add(await this.client.publishStudioPreset(personalId));
  }

  /** Ngừng chia sẻ: preset về danh sách cá nhân và rời thư viện studio. */
  async unpublish(id: string): Promise<PresetRecord> {
    const rec = await this.client.unpublishStudioPreset(id);
    this.records = this.records.filter(r => r.id !== id);
    this.luts.delete(id);
    const mine = ++this.generation;
    this.emit({ loading: false, error: null });
    void this.loadLuts(mine);
    return rec;
  }

  /** Tải LUT theo yêu cầu (nút "Tải LUT"); preset chỉnh màu trả null vì không có LUT. */
  async ensureLut(id: string): Promise<string | null> {
    const rec = this.records.find(r => r.id === id);
    if (rec && isLookRecord(rec)) return null;
    const cached = this.luts.get(id);
    if (cached) return cached;
    const uri = await this.client.studioPresetLutDataUri(id);
    this.luts.set(id, uri);
    this.emit({});
    return uri;
  }

  lutLoaded(id: string): boolean {
    return this.luts.has(id);
  }

  private add(rec: PresetRecord): PresetRecord {
    this.records = [...this.records.filter(r => r.id !== rec.id), rec];
    const mine = ++this.generation;
    this.emit({ loading: false, error: null });
    void this.loadLuts(mine);
    return rec;
  }

  private async loadLuts(mine: number): Promise<void> {
    for (const r of this.records) {
      if (mine !== this.generation) return;
      if (isLookRecord(r) || this.luts.has(r.id)) continue;
      try {
        this.luts.set(r.id, await this.client.studioPresetLutDataUri(r.id));
        this.emit({});
      } catch (e) {
        if (mine === this.generation) this.set({ error: toApiError(e) });
        return;
      }
    }
  }

  private view(rec: PresetRecord): StudioPresetView {
    const look = isLookRecord(rec);
    return {
      id: rec.id,
      name: rec.name,
      scope: 'studio',
      lutUri: look ? null : this.luts.get(rec.id) ?? null,
      ...(look ? { basic: rec.basic ?? {} } : {}),
      ...recordCurves(rec),
    };
  }

  private emit(patch: Partial<StudioPresetsState>): void {
    this.set({
      ...patch,
      presets: this.records.map(r => this.view(r)),
    });
  }
}
