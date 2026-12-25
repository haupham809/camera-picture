import { NativeModules } from 'react-native';

export interface PickedLogo {
  pngBase64: string;
}

interface LogoPickerModule {
  pickImage?(): Promise<{ base64: string } | null>;
}

/**
 * Chọn ảnh logo từ thư viện ảnh. `null` trên Android hoặc bản iOS chưa có
 * ImageExport.pickImage: giao diện ẩn nút chọn thay vì để bấm vào không có gì.
 *
 * Ảnh đã được native thu nhỏ và trả dạng base64: React Native không dựng được Blob
 * từ ArrayBuffer để gửi bằng fetch, nên logo đi lên server trong JSON.
 */
export const logoPicker: (() => Promise<PickedLogo | null>) | null = (() => {
  const mod = (NativeModules as { ImageExport?: LogoPickerModule }).ImageExport;
  if (!mod?.pickImage) return null;
  const pick = mod.pickImage.bind(mod);
  return async () => {
    const res = await pick();
    return res?.base64 ? { pngBase64: res.base64 } : null;
  };
})();
