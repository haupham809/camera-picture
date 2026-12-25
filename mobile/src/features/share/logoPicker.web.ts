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
        return reject(new Error('Logo phải là ảnh PNG hoặc JPEG.'));
      }
      if (file.size > MAX_LOGO_BYTES) {
        return reject(new Error('Ảnh logo lớn hơn 2 MB. Hãy chọn ảnh nhỏ hơn.'));
      }
      const reader = new FileReader();
      reader.onerror = () => reject(new Error('Không đọc được file logo.'));
      reader.onload = () => {
        const url = String(reader.result ?? '');
        const comma = url.indexOf(',');
        if (!url.startsWith('data:') || comma < 0) return reject(new Error('Không đọc được file logo.'));
        resolve({ pngBase64: url.slice(comma + 1) });
      };
      reader.readAsDataURL(file);
    });
    input.click();
  });
