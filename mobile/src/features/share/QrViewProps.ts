import type { QrCode } from './qr';

export interface QrViewProps {
  code: QrCode;
  /** Cạnh hiển thị trong app, tính bằng pixel. */
  size: number;
  /** Vùng yên quanh mã, tính bằng module; mặc định 4 theo chuẩn. */
  quiet?: number;
}
