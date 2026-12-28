import { NativeModules } from 'react-native';

export interface PickedProvenanceImage {
  imageBase64: string;
}

interface PickerModule {
  pickImage?(): Promise<{ base64: string; mime?: string } | null>;
}

/**
 * Chọn ảnh cần kiểm tra nguồn gốc bằng `ImageExport.pickImage`.
 *
 * Lưu ý thật: bản native hiện dùng chung pickImage với logo/truy vết nên thu ảnh
 * về PNG tối đa 1024 px — mất byte JPEG gốc và đoạn chữ ký. Khi mime không phải
 * JPEG, báo rõ thay vì gửi ảnh đã bị đổi để tránh kết luận "ảnh bị sửa" sai.
 * Bản web/preview đọc nguyên file gốc nên kiểm tra được đầy đủ.
 */
export const provenancePicker: (() => Promise<PickedProvenanceImage | null>) | null = (() => {
  const mod = (NativeModules as { ImageExport?: PickerModule }).ImageExport;
  if (!mod?.pickImage) return null;
  const pick = mod.pickImage.bind(mod);
  return async () => {
    const res = await pick();
    if (!res?.base64) return null;
    if (res.mime && res.mime !== 'image/jpeg') {
      throw new Error(
        'Bản iOS hiện thu ảnh đã chọn về PNG thu nhỏ nên không giữ được chữ ký nguồn gốc. ' +
          'Cần bản build có bộ chọn trả ảnh JPEG gốc.',
      );
    }
    return { imageBase64: res.base64 };
  };
})();
