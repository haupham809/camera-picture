import { t } from '../../i18n';
export interface PickedTraceImage {
  imageBase64: string;
}

/** Khớp MaxBytes của backend/internal/imaging/trace. */
const MAX_TRACE_BYTES = 8 << 20;

/**
 * Chọn ảnh trên bản xem trước: đọc File ra data URL rồi bỏ phần đầu đi, gửi
 * nguyên ảnh gốc (không thu nhỏ) để dấu chìm còn nguyên tỉ lệ.
 */
export const tracePicker: (() => Promise<PickedTraceImage | null>) | null = () =>
  new Promise((resolve, reject) => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/png,image/jpeg';
    input.addEventListener('cancel', () => resolve(null));
    input.addEventListener('change', () => {
      const file = input.files?.[0];
      if (!file) return resolve(null);
      if (file.type !== 'image/png' && file.type !== 'image/jpeg') {
        return reject(new Error(t('photo_must_be_jpeg_or_png')));
      }
      if (file.size > MAX_TRACE_BYTES) {
        return reject(new Error(t('image_is_larger_than_8_mb_choose_a_smaller_image')));
      }
      const reader = new FileReader();
      reader.onerror = () => reject(new Error(t('could_not_read_the_image_file')));
      reader.onload = () => {
        const url = String(reader.result ?? '');
        const comma = url.indexOf(',');
        if (!url.startsWith('data:') || comma < 0) return reject(new Error(t('could_not_read_the_image_file')));
        resolve({ imageBase64: url.slice(comma + 1) });
      };
      reader.readAsDataURL(file);
    });
    input.click();
  });
