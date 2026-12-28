import type { PrintSheetActions } from '../../state/shareQr';

/**
 * Mở/tải phiếu in A6 cần trình duyệt (Blob URL và hộp thoại in). Trên máy thật
 * chưa có cầu nối file HTML → `null`: SharePanel vẫn xem trước phiếu A6 tại chỗ,
 * còn nút mở/tải chỉ hiện ở bản chạy trên trình duyệt.
 */
export const printSheet: PrintSheetActions | null = null;
