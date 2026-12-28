import { t } from '../../i18n';
/**
 * Thao tác thuần trên đường cong cho bảng chỉnh màu: thêm, kéo, xoá, đặt lại.
 *
 * Tách khỏi React để preview/tone-curve-test.ts kiểm được cùng logic mà
 * ToneCurveSection dùng; giao diện chỉ vẽ mảng điểm trả về.
 */

import {
  MAX_TONE_CURVE_POINTS,
  evalCurve,
  isIdentityCurve,
  type CurvePoint,
  type ToneCurveChannel,
  type ToneCurveKey,
} from '../../color/toneCurve';

export interface CurveChannelInfo {
  channel: ToneCurveChannel;
  key: ToneCurveKey;
  /** Tên hiển thị tiếng Việt. */
  label: string;
  colour: string;
}

export const CURVE_CHANNELS: readonly CurveChannelInfo[] = [
  { channel: 'master', key: 'toneCurve', get label() { return t('master'); }, colour: '#f2f2f4' },
  { channel: 'red', key: 'toneCurveRed', get label() { return t('red'); }, colour: '#e5484d' },
  { channel: 'green', key: 'toneCurveGreen', get label() { return t('green_2'); }, colour: '#46a758' },
  { channel: 'blue', key: 'toneCurveBlue', get label() { return t('blue_color'); }, colour: '#3b82f6' },
];

/** Khoảng x tối thiểu giữa hai điểm để kéo không chồng lên nhau. */
export const MIN_CURVE_X_GAP = 0.01;

const clamp01 = (v: number) => Math.min(1, Math.max(0, v));
const round4 = (v: number) => Math.round(v * 1e4) / 1e4;

/** Đường cong để vẽ: rỗng hiển thị thành hai điểm đầu mút của đường y = x. */
export function displayCurve(points: readonly CurvePoint[] | null | undefined): CurvePoint[] {
  if (points && points.length >= 2) return points.map(p => [p[0], p[1]] as CurvePoint);
  return [[0, 0], [1, 1]];
}

/** Thêm một điểm tại (x, y); bỏ qua nếu quá sát điểm có sẵn hoặc đã đủ 8 điểm. */
export function addCurvePoint(raw: readonly CurvePoint[] | null | undefined, x: number, y: number): CurvePoint[] {
  const points = displayCurve(raw);
  if (points.length >= MAX_TONE_CURVE_POINTS) return points;
  const nx = round4(clamp01(x));
  const ny = round4(clamp01(y));
  let at = points.findIndex(p => p[0] > nx);
  if (at < 0) at = points.length;
  const prev = points[at - 1];
  const next = points[at];
  if (prev && nx - prev[0] < MIN_CURVE_X_GAP) return points;
  if (next && next[0] - nx < MIN_CURVE_X_GAP) return points;
  points.splice(at, 0, [nx, ny]);
  return points;
}

/**
 * Kéo điểm `index` tới (x, y). x bị kẹp giữa hai điểm kề để thứ tự theo x không
 * đổi; y kẹp về [0,1]. Điểm đầu/cuối vẫn kéo được trong khoảng của nó.
 */
export function moveCurvePoint(
  raw: readonly CurvePoint[] | null | undefined,
  index: number,
  x: number,
  y: number,
): CurvePoint[] {
  const points = displayCurve(raw);
  if (index < 0 || index >= points.length) return points;
  const prev = points[index - 1];
  const next = points[index + 1];
  const lo = prev ? prev[0] + MIN_CURVE_X_GAP : 0;
  const hi = next ? next[0] - MIN_CURVE_X_GAP : 1;
  const current = points[index]!;
  let nx = round4(clamp01(x));
  if (hi >= lo) nx = round4(Math.min(hi, Math.max(lo, nx)));
  else nx = current[0];
  points[index] = [nx, round4(clamp01(y))];
  return points;
}

/** Xoá một điểm. Còn dưới hai điểm hoặc thành đường thẳng thì coi như đặt lại. */
export function removeCurvePoint(
  raw: readonly CurvePoint[] | null | undefined,
  index: number,
): CurvePoint[] {
  const points = displayCurve(raw);
  if (index < 0 || index >= points.length) return points;
  const rest = points.filter((_, i) => i !== index);
  if (rest.length < 2 || isIdentityCurve(rest)) return [];
  return rest;
}

/** Chèn một điểm giữa khoảng x rộng nhất, nằm trên đường cong hiện tại. */
export function addCurvePointAtMidpoint(raw: readonly CurvePoint[] | null | undefined): CurvePoint[] {
  const points = displayCurve(raw);
  if (points.length >= MAX_TONE_CURVE_POINTS) return points;
  let best = 0;
  for (let i = 1; i < points.length - 1; i++) {
    if (points[i + 1]![0] - points[i]![0] > points[best + 1]![0] - points[best]![0]) best = i;
  }
  const a = points[best]!;
  const b = points[best + 1]!;
  const x = round4((a[0] + b[0]) / 2);
  const y = round4(clamp01(evalCurve(raw && raw.length >= 2 ? raw : [], x)));
  points.splice(best + 1, 0, [x, y]);
  return points;
}

export function resetCurve(): CurvePoint[] {
  return [];
}

export function formatCurvePoint(p: CurvePoint): string {
  return `${p[0].toFixed(2)}, ${p[1].toFixed(2)}`;
}
