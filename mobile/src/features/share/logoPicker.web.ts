import { t } from '../../i18n';
export interface PickedLogo {
  pngBase64: string;
}

/** Khớp MaxLogoBytes của backend/internal/imaging/watermark. */
const MAX_LOGO_BYTES = 2 << 20;

/**
 * Chọn logo trên bản xem trước: đọc File ra data URL rồi bỏ phần đầu đi, vì máy
 * chủ nhận `{"pngBase64": "..."}` chứ không nhận multipart.
 */
export const logoPicker: (() => Promise<PickedLogo | null>) | null = () =>
  new Promise((resolve, reject) => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/png,image/jpeg';
    input.addEventListener('cancel', () => resolve(null));
    input.addEventListener('change', () => {
      const file = input.files?.[0];
      if (!file) return resolve(null);
      if (file.type !== 'image/png' && file.type !== 'image/jpeg') {
        return reject(new Error(t('logo_must_be_a_png_or_jpeg_image')));
      }
      if (file.size > MAX_LOGO_BYTES) {
        return reject(new Error(t('logo_image_is_larger_than_2_mb_choose_a_smaller')));
      }
      const reader = new FileReader();
      reader.onerror = () => reject(new Error(t('could_not_read_the_logo_file')));
      reader.onload = () => {
        const url = String(reader.result ?? '');
        const comma = url.indexOf(',');
        if (!url.startsWith('data:') || comma < 0) return reject(new Error(t('could_not_read_the_logo_file')));
        resolve({ pngBase64: url.slice(comma + 1) });
      };
      reader.readAsDataURL(file);
    });
    input.click();
  });
