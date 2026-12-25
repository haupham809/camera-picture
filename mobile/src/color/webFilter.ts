import { isNeutral, type Adjustments } from './adjust';

/**
 * Xấp xỉ chỉnh màu bằng CSS filter, CHỈ cho bản xem trước trên trình duyệt.
 *
 * Đủ để thấy kéo thanh nào thì ảnh đổi theo hướng nào; không khớp với shader và
 * không nhằm khớp. CSS không tách được vùng sáng với vùng tối, nên hai thanh đó chỉ
 * còn là đổi độ sáng nhẹ; bộ HSL theo dải màu cũng không có cách xấp xỉ bằng CSS.
 *
 * Trả chuỗi rỗng khi không chỉnh gì.
 */
export function cssAdjustFilter(a: Adjustments | null | undefined): string {
  if (!a || isNeutral(a)) return '';
  const out: string[] = [];
  const add = (name: string, value: number, unit = '') => {
    if (Number.isFinite(value)) out.push(`${name}(${Math.round(value * 1000) / 1000}${unit})`);
  };
  // brightness() nhân trên giá trị ĐÃ mã hoá sRGB, nên chia số mũ cho gamma ~2.2.
  const light = 2 ** (a.exposure / 2.2) * (1 + 0.12 * a.shadows + 0.12 * a.highlights);
  if (light !== 1) add('brightness', light);
  if (a.contrast) add('contrast', 1 + a.contrast * 0.5);
  if (a.temperature > 0) add('sepia', a.temperature * 0.4);
  if (a.temperature < 0) add('hue-rotate', a.temperature * -12, 'deg');
  if (a.tint) add('hue-rotate', a.tint * -10, 'deg');
  if (a.saturation) add('saturate', 1 + a.saturation);
  return out.join(' ');
}
