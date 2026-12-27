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
        return reject(new Error('Ảnh phải là JPEG hoặc PNG.'));
      }
      if (file.size > MAX_TRACE_BYTES) {
        return reject(new Error('Ảnh lớn hơn 8 MB. Hãy chọn ảnh nhỏ hơn.'));
      }
      const reader = new FileReader();
      reader.onerror = () => reject(new Error('Không đọc được file ảnh.'));
      reader.onload = () => {
        const url = String(reader.result ?? '');
        const comma = url.indexOf(',');
        if (!url.startsWith('data:') || comma < 0) return reject(new Error('Không đọc được file ảnh.'));
        resolve({ imageBase64: url.slice(comma + 1) });
      };
      reader.readAsDataURL(file);
    });
    input.click();
  });
