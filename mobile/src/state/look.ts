import type { EditRecord, LookRecord } from '../api/client';
import { ADJUST_KEYS, isNeutral, NEUTRAL, sameAdjustments, sanitize, type Adjustments } from '../color/adjust';
import { isNeutralCrop, NEUTRAL_CROP, readCrop, type Crop } from '../color/crop';
import { TONE_CURVE_KEYS } from '../color/toneCurve';
import type { PresetVisual } from '../color/GradedImageProps';
import { UserError } from './messages';
import type { EditPatch } from './sessionSync';

/** "Gốc" là việc KHÔNG áp preset; server biểu diễn nó bằng chuỗi rỗng. */
export const ORIGINAL_PRESET_ID = '';

/**
 * Toàn bộ màu của một tấm ảnh, dạng PHẲNG để so sánh nông và gộp vào lịch sử
 * hoàn tác được: chọn preset và kéo phơi sáng là hai bước trên cùng một dòng.
 *
 * `crop` đi cùng đây vì nó cũng nằm trong `overrides`, nhưng KHÔNG phải màu:
 * xem `hasColor` và `sameLook`.
 */
export type PhotoLook = Adjustments & { presetId: string; crop: Crop };

/**
 * Ảnh chưa ai đụng tới màu. 0.85 là cường độ khi người dùng chọn preset đầu tiên.
 */
export const DEFAULT_LOOK: Readonly<PhotoLook> = Object.freeze({
  ...NEUTRAL,
  presetId: ORIGINAL_PRESET_ID,
  amount: 0.85,
  crop: NEUTRAL_CROP,
});

/** So sánh đầy đủ một PhotoLook, kể cả crop (crop là object nên shallowEqual không đủ). */
export function sameLookState(a: PhotoLook, b: PhotoLook): boolean {
  const ac = a.crop ?? NEUTRAL_CROP;
  const bc = b.crop ?? NEUTRAL_CROP;
  return (
    a.presetId === b.presetId &&
    a.amount === b.amount &&
    sameAdjustments(a, b) &&
    ac.x === bc.x &&
    ac.y === bc.y &&
    ac.w === bc.w &&
    ac.h === bc.h &&
    ac.angle === bc.angle
  );
}

/**
 * Người dùng đã chọn màu cho riêng ảnh này chưa. PHẢI khớp `look.HasColor` phía Go.
 *
 * Có preset, hoặc có bất kỳ khoá màu nào, KỂ CẢ bằng 0: đó là "tôi muốn tấm này màu
 * gốc", khác với "chưa đụng tới". App luôn ghi đủ mọi khoá khi lưu màu.
 */
export function hasColor(edit: EditRecord | undefined): boolean {
  if (edit?.presetId) return true;
  const o = edit?.overrides ?? {};
  if (['amount', ...ADJUST_KEYS.map(k => k.key)].some(k => typeof o[k] === 'number' && Number.isFinite(o[k]))) {
    return true;
  }
  return TONE_CURVE_KEYS.some(k => Array.isArray(o[k]));
}

/**
 * Màu ĐANG HIỂN THỊ của ảnh: màu chỉnh riêng nếu có, không thì màu của buổi chụp lúc
 * ảnh tới máy chủ (`ImageRecord.look`).
 *
 * Không trộn hai nguồn, và PHẢI cho cùng kết quả với `look.Effective` phía Go: file
 * xuất ra và album của khách được dựng bằng bản đó.
 */
export function effectiveLook(edit: EditRecord | undefined, arrived?: LookRecord | null): PhotoLook {
  if (hasColor(edit)) return fromRecord(edit!);
  // Ảnh chỉ cắt/xoay mà chưa chọn màu riêng: màu vẫn theo buổi chụp, crop thì theo ảnh.
  const base = arrived ? fromRecord(arrived) : { ...DEFAULT_LOOK };
  return { ...base, crop: readCrop(edit?.overrides) };
}

export function fromRecord({ presetId, overrides }: LookRecord): PhotoLook {
  return { ...sanitize(overrides), presetId: presetId ?? ORIGINAL_PRESET_ID, crop: readCrop(overrides) };
}

/**
 * Ghi đủ mọi khoá đã biết; khoá lạ trong `overrides` được giữ vì SessionSync gộp
 * theo khoá. Crop trung tính được ghi thành undefined để JSON bỏ khoá đó khi gửi
 * lên server (xoá crop cũ).
 */
export function photoLookPatch({ presetId, crop, ...adjustments }: PhotoLook): EditPatch {
  return {
    presetId,
    overrides: { ...adjustments, crop: isNeutralCrop(crop) ? undefined : crop },
  };
}

// --- màu cho ảnh chụp tiếp ---

/** Không làm gì với ảnh. Đặt màu này cho ảnh chụp tiếp cũng chính là tắt. */
export function isOriginal(look: PhotoLook): boolean {
  return look.presetId === ORIGINAL_PRESET_ID && isNeutral(look);
}

export function sameLook(a: PhotoLook, b: PhotoLook): boolean {
  return (
    a.presetId === b.presetId &&
    // Không có LUT thì cường độ không có tác dụng gì.
    (a.presetId === ORIGINAL_PRESET_ID || a.amount === b.amount) &&
    sameAdjustments(a, b)
  );
}

const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

/**
 * Bản ghi để gửi lên cho ảnh chụp tiếp; null là tắt. NÉM lỗi đọc được khi máy chủ không
 * thể biết màu này là gì.
 *
 * Preset dựng sẵn không có trên máy chủ. Gửi đi mà bỏ preset thì người dùng tin là đã đặt
 * "Phim", còn mọi ảnh sau đó về màu gốc.
 */
export function toSessionLook(look: PhotoLook, presets: readonly PresetVisual[]): LookRecord | null {
  if (isOriginal(look)) return null;
  const { presetId } = look;
  const overrides = { ...sanitize(look) };
  if (presetId === ORIGINAL_PRESET_ID) return { overrides };
  const preset = presets.find(p => p.id === presetId);
  if (!UUID.test(presetId)) {
    throw new UserError(
      `“${preset?.name ?? presetId}” là preset dựng sẵn, máy chủ không có nên chưa dùng cho ảnh chụp tiếp được. ` +
        'Hãy chọn preset bạn đã nhập, hoặc chỉ chỉnh bằng thanh trượt.',
    );
  }
  if (!preset) throw new UserError('Không tìm thấy preset này, có thể nó đã bị xoá. Hãy chọn preset khác cho ảnh chụp tiếp.');
  return { presetId, overrides };
}

/** Một dòng để nhận ra màu nào đang đặt, ví dụ "Phim 85% · đã chỉnh màu". */
export function describeLook(look: PhotoLook, presets: readonly PresetVisual[]): string {
  const parts: string[] = [];
  if (look.presetId !== ORIGINAL_PRESET_ID) {
    const name = presets.find(p => p.id === look.presetId)?.name ?? 'Preset';
    parts.push(`${name} ${Math.round(look.amount * 100)}%`);
  }
  if (!isNeutral(look)) {
    const own = presets.find(p => {
      if (!p.basic) return false;
      const raw: Record<string, unknown> = { ...p.basic };
      for (const k of TONE_CURVE_KEYS) if (p[k]) raw[k] = p[k];
      return sameLook(
        { ...sanitize(raw), presetId: '', crop: NEUTRAL_CROP },
        { ...look, presetId: '', crop: NEUTRAL_CROP },
      );
    });
    parts.push(own ? own.name : 'đã chỉnh màu');
  }
  return parts.join(' · ') || 'Gốc';
}
