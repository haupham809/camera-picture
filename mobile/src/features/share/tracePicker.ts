import { NativeModules } from 'react-native';

export interface PickedTraceImage {
  imageBase64: string;
}

interface TracePickerModule {
  pickImage?(): Promise<{ base64: string } | null>;
}

/**
 * Chọn ảnh nghi rò rỉ từ thư viện ảnh. Dùng chung `ImageExport.pickImage` với logo:
 * trên iOS module native thu ảnh về tối đa 1024 px (đôi khi 640 px) và trả PNG
 * base64; máy chủ đọc dấu chìm ở đúng các tỉ lệ thu nhỏ đó. `null` khi bản native
 * chưa có hàm — giao diện nói rõ thay vì để bấm vào không có gì.
 */
export const tracePicker: (() => Promise<PickedTraceImage | null>) | null = (() => {
  const mod = (NativeModules as { ImageExport?: TracePickerModule }).ImageExport;
  if (!mod?.pickImage) return null;
  const pick = mod.pickImage.bind(mod);
  return async () => {
    const res = await pick();
    return res?.base64 ? { imageBase64: res.base64 } : null;
  };
})();
