import { t } from '../../i18n';

export interface PickedProvenanceImage {
  imageBase64: string;
}

/** Khớp MaxImageBytes của backend/internal/provenance. */
const MAX_PROVENANCE_BYTES = 32 << 20;

/**
 * Chọn ảnh trên bản xem trước: đọc nguyên byte file (không thu nhỏ, không mã
 * hoá lại) vì chữ ký nguồn gốc gắn với đúng ảnh JPEG đã xuất.
 */
export const provenancePicker: (() => Promise<PickedProvenanceImage | null>) | null = () =>
  new Promise((resolve, reject) => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/jpeg,.jpg,.jpeg';
    input.addEventListener('cancel', () => resolve(null));
    input.addEventListener('change', () => {
      const file = input.files?.[0];
      if (!file) return resolve(null);
      if (file.type !== 'image/jpeg') {
        return reject(new Error(t('provenance_pick_jpeg_only')));
      }
      if (file.size > MAX_PROVENANCE_BYTES) {
        return reject(new Error(t('provenance_pick_too_large')));
      }
      const reader = new FileReader();
      reader.onerror = () => reject(new Error(t('provenance_pick_read_error')));
      reader.onload = () => {
        const url = String(reader.result ?? '');
        const comma = url.indexOf(',');
        if (!url.startsWith('data:') || comma < 0) return reject(new Error(t('provenance_pick_read_error')));
        resolve({ imageBase64: url.slice(comma + 1) });
      };
      reader.readAsDataURL(file);
    });
    input.click();
  });
