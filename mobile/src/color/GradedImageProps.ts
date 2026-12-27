import type { StyleProp, ViewStyle } from 'react-native';
import type { Adjustments } from './adjust';
import type { Crop } from './crop';
import type { ToneCurveFields } from './toneCurve';

/** Một preset màu, ở dạng mà cả hai nền tảng đều dùng được. */
export interface PresetVisual extends ToneCurveFields {
  /** Bộ chỉnh màu người dùng tự lưu. Có nó thì preset không mang LUT: chọn preset là
   *  chép các giá trị này sang ảnh. */
  basic?: Readonly<Record<string, number>>;
  id: string;
  name: string;
  /** Đường dẫn ảnh hald 512x512, sinh bằng backend/cmd/lutconv. Dùng trên máy thật. */
  lutUri?: string | null;
  /** Chuỗi CSS filter xấp xỉ, CHỈ dùng cho bản xem trước trên trình duyệt. */
  webFilter?: string;
}

/**
 * Props dùng chung cho cả bản native lẫn bản web của GradedImage.
 *
 * Cố ý để chung một kiểu: nếu hai bản có chữ ký khác nhau, mọi màn hình gọi
 * chúng sẽ phải rẽ nhánh theo nền tảng, và loại rẽ nhánh đó lan rất nhanh.
 * Mỗi bản chỉ dùng phần nó cần trong PresetVisual.
 */
export interface GradedImageProps {
  /** Với file RAW, đây là JPEG preview nhúng — KHÔNG decode RAW trên điện thoại.
   *  Xem docs/adr/0001-capture-strategy.md.
   *
   *  Rỗng nghĩa là chưa có gì để xem: hiện ô trống. `asset://` là ảnh trên máy
   *  chủ, được đổi ra URL tải khi ô ảnh hiện ra — xem state/previewUrls.ts. */
  uri: string;
  preset?: PresetVisual | null;
  /** Cường độ 0..1. Khớp tham số `amount` của lut.Apply phía Go, nên slider trên
   *  app và bản render của server cho cùng kết quả. */
  amount?: number;
  /** Phơi sáng, tương phản... áp TRƯỚC preset, kể cả khi không có preset nào.
   *  `amount` bên trong bị bỏ qua: cường độ LUT là prop `amount` ở trên. */
  adjustments?: Adjustments | null;
  /** Cắt và xoay thẳng. Vắng mặt hoặc trung tính là hiện ảnh đầy đủ như cũ;
   *  có thì hiện đúng vùng đã cắt (giữ tỉ lệ khung cắt) — cùng hình học với bản
   *  xuất của server (xem color/crop.ts). */
  crop?: Crop | null;
  /** Id ổn định của ảnh (ImageRecord.id), dùng làm seed hạt phim. Phải là cùng id
   *  bản xuất server dùng để hạt trên màn hình khớp hạt trong file xuất. */
  imageId?: string;
  /** Chế độ đang kéo khung cắt: vẫn vẽ cả ảnh đầy đủ cover vào hộp, nhưng nội
   *  dung xoay và tự phóng to ngay dưới khung cắt để thấy trước kết quả. */
  cropFrame?: boolean;
  /** Kích thước ảnh đã xoay đúng chiều (pixel), báo một lần khi ảnh nạp xong.
   *  Khung cắt trên màn hình cần nó để đặt tay nắm đúng chỗ. */
  onImageSize?: (width: number, height: number) => void;
  width: number;
  height: number;
  style?: StyleProp<ViewStyle>;
  /** Nhãn nhắc màu là xấp xỉ. Chỉ có tác dụng ở bản web. */
  showApproximationBadge?: boolean;
}
