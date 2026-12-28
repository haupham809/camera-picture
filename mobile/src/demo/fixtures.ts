/**
 * Dữ liệu mẫu cho bản xem trước giao diện.
 *
 * CHỈ dùng cho preview và Storybook-style development. Không được import từ mã
 * sản phẩm — nếu một màn hình cần dữ liệu mẫu để chạy, đó là dấu hiệu nó đang
 * thiếu trạng thái rỗng tử tế.
 */

import type { StorageUsage } from '../account/types';
import type { SessionStats } from '../api/client';
import type { CameraView, PresetView, SessionView, ShotView, StorageOptionView } from '../screens/types';

/** Dữ liệu mẫu dùng ĐÚNG các kiểu mà màn hình nhận từ API thật. Nếu tách kiểu
 *  riêng cho bản xem trước, hai bên sẽ trôi lệch và bản xem trước sẽ nói dối. */
export type DemoShot = ShotView;

const SHUTTERS = ['1/200', '1/250', '1/400', '1/160', '1/320', '1/500'];
const APERTURES = ['f/1.8', 'f/2.0', 'f/2.8', 'f/1.4', 'f/4.0'];
const FOCALS = ['85mm', '50mm', '35mm', '135mm', '24mm'];

export function demoShots(count = 12): ShotView[] {
  return Array.from({ length: count }, (_, i) => {
    const n = 4821 + i;
    return {
      id: `img-${i}`,
      filename: `DSC_${n}.NEF`,
      uri: `/shot-${String(i % 12).padStart(2, '0')}.jpg`,
      time: `16:${String(12 + i * 2).padStart(2, '0')}:${String((i * 17) % 60).padStart(2, '0')}`,
      iso: [100, 200, 400, 640, 1250][i % 5]!,
      aperture: APERTURES[i % APERTURES.length]!,
      shutter: SHUTTERS[i % SHUTTERS.length]!,
      focal: FOCALS[i % FOCALS.length]!,
      rating: i === 0 ? 5 : i === 3 ? 4 : 0,
      flagged: i === 0 || i === 3,
      rejected: i === 7,
      tags: i % 4 === 0 ? ['chọn', 'cưới'] : i % 4 === 1 ? ['cưới'] : i % 4 === 2 ? ['gia đình'] : [],
      originalUploaded: i < 2,
    };
  });
}

/** Thống kê mẫu cho bản xem trước màn hình thống kê buổi chụp. */
export const demoSessionStats: SessionStats = {
  sessionId: 's1',
  total: 12,
  kept: 10,
  rejected: 2,
  flagged: 3,
  keepRate: 10 / 12,
  byHour: [
    { value: '09', count: 2 },
    { value: '10', count: 3 },
    { value: '11', count: 1 },
    { value: '14', count: 2 },
    { value: '15', count: 1 },
    { value: '16', count: 3 },
  ],
  byRating: [
    { value: '0', count: 3 },
    { value: '1', count: 0 },
    { value: '2', count: 2 },
    { value: '3', count: 1 },
    { value: '4', count: 2 },
    { value: '5', count: 4 },
  ],
  byLens: [
    { value: 'NIKKOR Z 85mm f/1.8 S', count: 4 },
    { value: 'NIKKOR Z 50mm f/1.8 S', count: 3 },
    { value: 'NIKKOR Z 24-70mm f/2.8 S', count: 3 },
  ],
  byFocal: [
    { value: '85mm', count: 4 },
    { value: '50mm', count: 3 },
    { value: '35mm', count: 2 },
    { value: '24mm', count: 1 },
  ],
  byISO: [
    { value: '100', count: 4 },
    { value: '400', count: 3 },
    { value: '800', count: 2 },
    { value: '1600', count: 1 },
  ],
  byShutter: [
    { value: '1/250', count: 4 },
    { value: '1/500', count: 3 },
    { value: '1/125', count: 2 },
    { value: '1/1000', count: 1 },
  ],
  missing: { noExif: 1, lens: 2, focal: 2, iso: 2, shutter: 2 },
};

/**
 * Preset mẫu.
 *
 * `webFilter` là xấp xỉ bằng CSS filter, CHỈ để bản xem trước trên trình duyệt
 * có gì đó nhìn được. Trên máy thật, màu do LUT hald 3D chạy trong shader Skia
 * quyết định — xem docs/hald-lut-format.md. Hai thứ này KHÔNG khớp nhau và
 * không nhằm khớp.
 */
export const demoPresets: PresetView[] = [
  { id: 'none', name: 'Gốc', webFilter: 'none' },
  { id: 'warm', name: 'Wedding Warm', webFilter: 'saturate(1.12) sepia(0.18) contrast(1.05)' },
  { id: 'film', name: 'Film 400', webFilter: 'saturate(0.88) contrast(1.12) brightness(1.04)' },
  { id: 'airy', name: 'Airy', webFilter: 'brightness(1.12) saturate(0.94) contrast(0.94)' },
  { id: 'moody', name: 'Moody', webFilter: 'brightness(0.92) saturate(0.9) contrast(1.18)' },
  { id: 'red', name: 'RED Cine', webFilter: 'saturate(1.05) contrast(1.14) hue-rotate(-6deg)' },
];

export const demoCamera: CameraView = {
  model: 'Nikon Z8',
  transport: 'wifi',
  battery: 78,
};

export const demoSessions: SessionView[] = [
  { id: 's1', name: 'Minh & Lan — Tiệc cưới', client: 'Minh', date: 'Hôm nay', shots: 247, live: true },
  { id: 's2', name: 'Ảnh cưới ngoại cảnh — Đà Lạt', client: 'Huy & Trang', date: '22/08', shots: 1284, live: false },
  { id: 's3', name: 'Studio — Áo dài', client: 'Ngọc', date: '19/08', shots: 386, live: false },
  { id: 's4', name: 'Kỷ yếu THPT Lê Quý Đôn', client: 'Lớp 12A3', date: '15/08', shots: 902, live: false },
];

export const demoStorageOptions: StorageOptionView[] = [
  {
    provider: 'device',
    capabilities: [],
    warning: 'Ảnh chỉ nằm trên thẻ nhớ và điện thoại. Mất máy hoặc mất thẻ là mất ảnh.',
  },
  {
    provider: 'managed',
    capabilities: ['serverSideRender', 'enforcedQuota', 'durable'],
  },
  {
    provider: 'google_drive',
    capabilities: ['serverSideRender'],
    warning:
      'Ảnh lưu trong Google Drive của bạn. Nếu bạn hết dung lượng Drive, thu hồi quyền truy cập, ' +
      'hoặc xoá file trực tiếp trong Drive, ảnh sẽ biến mất khỏi ứng dụng và không khôi phục được.',
  },
];

export const demoUsage: StorageUsage = {
  provider: 'managed',
  usedBytes: 1.4 * 1024 ** 3,
  limitBytes: 2 * 1024 ** 3,
  enforced: true,
};
