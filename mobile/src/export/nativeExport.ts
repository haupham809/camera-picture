import { NativeModules } from 'react-native';

/** Phần JavaScript thấy của ios/ImageExport. */
export interface ExportFiles {
  /** Ghi ra file trong vùng của app, trả về URI. */
  writeJPEG(base64: string, filename: string): Promise<string>;
  /** Tải về thành file ở phía native: bytes không đi qua JavaScript. */
  download(url: string, headers: Record<string, string>, filename: string): Promise<string>;
  /** Đọc thẳng từ đĩa. Chỉ ném khi hỏng mạng; HTTP lỗi thì trả về trong `status`. */
  uploadFile(
    uri: string,
    url: string,
    method: string,
    headers: Record<string, string>,
  ): Promise<{ status: number; body: string }>;
  remove(uri: string): Promise<void>;
  /** Xoá mọi ảnh app đã ghi ra máy. Vắng ở bản build cũ. */
  removeAll?(): Promise<void>;
}

/** `null` trên Android và trong trình duyệt: ẩn nút thay vì để nút bấm không ăn. */
export const nativeExport: ExportFiles | null =
  (NativeModules as Record<string, ExportFiles | undefined>).ImageExport ?? null;
