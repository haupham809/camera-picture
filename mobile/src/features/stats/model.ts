import { t } from '../../i18n';
import type { SessionStatsMissing, StatBucket } from '../../api/client';

/**
 * Hàm thuần cho biểu đồ thống kê buổi chụp — kiểm thử được trong Node, không
 * phụ thuộc React Native. Mọi con số hiển thị lấy thẳng từ server; ở đây chỉ
 * tính độ dài thanh và nhãn, không suy lại thống kê.
 */

export function maxBucketCount(buckets: readonly StatBucket[]): number {
  let max = 0;
  for (const b of buckets) if (b.count > max) max = b.count;
  return max;
}

/**
 * Bề rộng phần trăm của một thanh. Thanh nhỏ vẫn tối thiểu 2% để nhìn thấy được
 * (biểu đồ chỉ để so tỉ lệ, con số chính xác luôn in cạnh thanh).
 */
export function barPercent(count: number, max: number): number {
  if (!(count > 0) || !(max > 0)) return 0;
  const pct = Math.round((count / max) * 100);
  return Math.min(100, Math.max(2, pct));
}

/** Bề rộng CSS/RN cho thanh ngang, đúng kiểu `${number}%` mà ViewStyle.width nhận. */
export function barWidth(count: number, max: number): `${number}%` {
  return `${barPercent(count, max)}%`;
}

/** Tỉ lệ giữ 0..1 thành phần trăm nguyên, kẹp trong 0..100%. */
export function formatKeepRate(rate: number): string {
  if (!Number.isFinite(rate)) return '0%';
  const clamped = Math.min(1, Math.max(0, rate));
  return `${Math.round(clamped * 100)}%`;
}

/** Giờ chụp có ảnh, giữ thứ tự tăng dần (byHour của server đã sắp "00".."23"). */
export function activeHours(buckets: readonly StatBucket[]): StatBucket[] {
  return buckets.filter(b => b.count > 0);
}

export function hourLabel(value: string): string {
  return `${value}h`;
}

export function ratingLabel(value: string): string {
  return value === '0' ? t('unrated') : t('p0_stars', { p0: value });
}

export interface MissingRow {
  key: keyof SessionStatsMissing;
  label: string;
  count: number;
}

/** Đủ cả năm dòng kể cả khi bằng 0: dòng thiếu EXIF phải luôn hiện rõ ràng. */
export function missingRows(m: SessionStatsMissing): MissingRow[] {
  return [
    { key: 'noExif', label: t('no_exif'), count: m.noExif },
    { key: 'lens', label: t('missing_lens'), count: m.lens },
    { key: 'focal', label: t('missing_focal_length'), count: m.focal },
    { key: 'iso', label: t('missing_iso'), count: m.iso },
    { key: 'shutter', label: t('missing_shutter_speed'), count: m.shutter },
  ];
}

export function hasMissing(m: SessionStatsMissing): boolean {
  return m.noExif > 0 || m.lens > 0 || m.focal > 0 || m.iso > 0 || m.shutter > 0;
}
