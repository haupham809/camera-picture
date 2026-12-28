import { getLocale, t } from '../../i18n';
import type { EditHistoryEntry } from '../../api/client';
import { ADJUST_KEYS, NEUTRAL, sanitize, type Adjustments } from '../../color/adjust';
import { TONE_CURVE_KEYS, sameCurve } from '../../color/toneCurve';

/** Đủ để hiện tên preset; đúng hình dạng PresetView nên truyền thẳng danh sách preset được. */
export interface PresetName {
  id: string;
  name: string;
}

export interface VersionSummary {
  rating: number;
  /** "★★★★☆", rỗng khi chưa chấm sao. */
  stars: string;
  /** Tên preset, "Gốc" hoặc "Preset đã xoá". */
  preset: string;
  flags: string[];
  /** Những gì khác so với phiên bản liền trước (hoặc màu gốc nếu là bản cũ nhất). */
  changes: string[];
}

function presetLabel(id: string | undefined, presets: readonly PresetName[]): string {
  if (!id) return t('original');
  return presets.find(p => p.id === id)?.name ?? t('preset_deleted_2');
}

function signed(n: number): string {
  const r = Math.round(n * 100) / 100;
  return r > 0 ? `+${r}` : `${r}`;
}

/**
 * Tóm tắt một phiên bản cho người đọc: sao, preset, cờ, và các thanh chỉnh khác với
 * phiên bản liền trước (older). Bản cũ nhất so với màu gốc.
 */
export function summarizeVersion(
  entry: EditHistoryEntry,
  older: EditHistoryEntry | undefined,
  presets: readonly PresetName[],
): VersionSummary {
  const rating = Math.min(5, Math.max(0, Math.round(entry.rating || 0)));
  const flags: string[] = [];
  if (entry.flagged) flags.push(t('flag'));
  if (entry.rejected) flags.push(t('reject'));

  const now = sanitize(entry.overrides);
  const before: Adjustments = older ? sanitize(older.overrides) : { ...NEUTRAL };
  const changes: string[] = [];

  const fromPreset = older ? older.presetId ?? '' : '';
  const toPreset = entry.presetId ?? '';
  if (fromPreset !== toPreset) {
    changes.push(
      older ? `Preset: ${presetLabel(fromPreset, presets)} → ${presetLabel(toPreset, presets)}`
            : `Preset: ${presetLabel(toPreset, presets)}`,
    );
  }
  // Cường độ không có tác dụng khi không có preset: đừng kể nó ở bản gốc đầu tiên.
  if (now.amount !== before.amount && (older !== undefined || toPreset !== '' || before.amount !== 1)) {
    changes.push(t('strength_p0', { p0: Math.round(now.amount * 100) }));
  }
  for (const { key, label } of ADJUST_KEYS) {
    if (now[key] !== before[key]) changes.push(`${label} ${signed(now[key])}`);
  }
  if (TONE_CURVE_KEYS.some(k => !sameCurve(now[k], before[k]))) {
    changes.push(t('tone_curve'));
  }

  return {
    rating,
    stars: rating > 0 ? '★'.repeat(rating) + '☆'.repeat(5 - rating) : '',
    preset: presetLabel(toPreset, presets),
    flags,
    changes,
  };
}

/** Thời gian tương đối ngắn gọn; quá một tháng thì hiện ngày. */
export function relativeTime(iso: string, now: number = Date.now()): string {
  const parsed = Date.parse(iso);
  if (!Number.isFinite(parsed)) return '';
  const sec = Math.max(0, Math.floor((now - parsed) / 1000));
  if (sec < 45) return t('just_now');
  const min = Math.floor(sec / 60);
  if (min < 60) return t('p0_minutes_ago', { p0: Math.max(1, min) });
  const hr = Math.floor(min / 60);
  if (hr < 24) return t('p0_hours_ago', { p0: hr });
  const day = Math.floor(hr / 24);
  if (day < 30) return t('p0_days_ago', { p0: day });
  return new Date(parsed).toLocaleDateString(getLocale() === 'en' ? 'en-US' : 'vi-VN');
}
