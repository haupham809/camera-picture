import type { EditRecord, ImageRecord } from '../api/client';
import { sanitize, type Adjustments } from '../color/adjust';
import { savedLook } from '../state/look';
import type { PresetVisual } from '../color/GradedImageProps';
import type { StorageProvider } from '../account/types';

/**
 * Mô hình hiển thị mà các màn hình nhận vào.
 *
 * Màn hình được giữ THUẦN TRÌNH BÀY và không biết gì về mạng. Nhờ vậy bản xem
 * trước trong trình duyệt truyền dữ liệu mẫu vào đúng những màn hình chạy thật —
 * thứ nhìn thấy khi review chính là thứ người dùng sẽ thấy, không phải một bản
 * sao có thể trôi lệch theo thời gian.
 */

export interface ShotView {
  id: string;
  /** Id trên thẻ nhớ, để ghép với ảnh vừa chụp mà máy chủ chưa nhận. */
  clientId?: string;
  filename: string;
  /** URI ảnh để hiển thị. Với RAW là JPEG preview nhúng, không phải bản decode.
   *  Có thể RỖNG hoặc là `asset://` — chỉ GradedImage biết hiển thị đúng. */
  uri: string;
  /** Giờ đã định dạng để hiển thị. Giờ MÁY ẢNH, có thể lệch giờ điện thoại. */
  time: string;
  iso?: number;
  aperture?: string;
  shutter?: string;
  focal?: string;
  rating: number;
  flagged: boolean;
  rejected: boolean;
  /** Bản gốc đã lên máy chủ chưa. `false` là trạng thái BÌNH THƯỜNG — phần lớn
   *  ảnh nằm trên thẻ suốt buổi chụp. Xem docs/adr/0001-capture-strategy.md. */
  originalUploaded: boolean;
  /** Màu đã lưu riêng cho ảnh này. Vắng mặt thì dùng màu chung của buổi chụp. */
  presetId?: string;
  amount?: number;
  /** Phơi sáng, tương phản... của riêng ảnh này. */
  adjustments?: Adjustments;
  /** ISO 8601, để sắp xếp. `time` chỉ dùng để hiển thị. */
  capturedAt?: string;
}

export interface SessionView {
  id: string;
  name: string;
  client: string;
  date: string;
  shots: number;
  live: boolean;
}

export interface CameraView {
  model: string;
  transport: 'usb' | 'wifi';
  /** Không phải máy nào cũng báo pin. */
  battery?: number;
}

export type PresetView = PresetVisual;

export interface StorageOptionView {
  provider: StorageProvider;
  capabilities: readonly string[];
  warning?: string;
}

/**
 * Chuyển bản ghi từ API sang mô hình hiển thị.
 *
 * Đặt ở một chỗ để mọi màn hình hiểu dữ liệu giống nhau — nếu mỗi màn hình tự
 * diễn giải, hai màn hình sẽ hiển thị cùng một ảnh theo hai cách khác nhau.
 */
export function toShotView(
  img: ImageRecord,
  edit: EditRecord | undefined,
  previewUri: string,
): ShotView {
  const exif = img.exif ?? {};
  const look = savedLook(edit);
  return {
    id: img.id,
    clientId: img.clientId,
    filename: img.filename,
    uri: previewUri,
    time: formatTime(img.capturedAt),
    iso: numberOrUndefined(exif.iso),
    aperture: stringOrUndefined(exif.aperture),
    shutter: stringOrUndefined(exif.shutter),
    focal: stringOrUndefined(exif.focal),
    rating: edit?.rating ?? 0,
    flagged: edit?.flagged ?? false,
    rejected: edit?.rejected ?? false,
    // Có bản gốc trên máy chủ nghĩa là asset tier `original` tồn tại. Không có
    // là bình thường, không phải lỗi đồng bộ.
    originalUploaded: !!img.assets?.original,
    presetId: look?.presetId,
    amount: look?.amount,
    adjustments: edit ? sanitize(edit.overrides) : undefined,
    capturedAt: img.capturedAt,
  };
}

/**
 * Dòng thông số dưới tên file, chỉ gồm những gì thật sự biết.
 *
 * EXIF thiếu là chuyện thường: ống kính cơ không báo khẩu, ảnh vừa chụp chưa đọc
 * xong metadata. Trả chuỗi rỗng khi không có gì.
 */
export function exifLine(shot: Pick<ShotView, 'focal' | 'aperture' | 'shutter' | 'iso'>): string {
  return [shot.focal, shot.aperture, shot.shutter, shot.iso === undefined ? '' : `ISO ${shot.iso}`]
    .filter(Boolean)
    .join(' · ');
}

function formatTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function numberOrUndefined(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function stringOrUndefined(v: unknown): string | undefined {
  return typeof v === 'string' && v !== '' ? v : undefined;
}
