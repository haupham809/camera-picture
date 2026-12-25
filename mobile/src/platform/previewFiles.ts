import { NativeModules } from 'react-native';
import type { PreviewFiles } from '../state/previewUrls';

interface ImageExportModule {
  downloadPreview?(url: string, headers: Record<string, string>, filename: string): Promise<string>;
  remove(uri: string): Promise<void>;
}

const native = (NativeModules as { ImageExport?: ImageExportModule }).ImageExport;

/**
 * Tải ảnh cần header về thành file ở phía native, rồi đưa Skia đường dẫn file.
 *
 * Bộ nạp của Skia chỉ nhận một URL trần: trên iOS nó gọi `dataWithContentsOfURL`,
 * không có chỗ nào để gắn header. `null` khi bản build không có module này.
 */
export const previewFiles: PreviewFiles | null = native?.downloadPreview
  ? {
      download: (url, headers, name) => native.downloadPreview!(url, headers, name),
      remove: uri => native.remove(uri),
    }
  : null;
