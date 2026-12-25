import { persistentTokenStore } from '@app/api/client';
import type { CubeFile } from '@app/screens/PresetsScreen';

/**
 * Các mảnh ghép mà trên máy thật do thư viện native đảm nhiệm.
 *
 * CHỈ dùng cho bản xem trước. sessionStorage không phải chỗ an toàn để giữ token;
 * ở đây nó chỉ để tải lại trang mà không phải đăng nhập lại, và để luồng khôi
 * phục phiên chạy được trong trình duyệt.
 */
const KEY = 'camera-picture-token';

export const tabTokenStore = persistentTokenStore({
  read: async () => sessionStorage.getItem(KEY),
  write: async t => sessionStorage.setItem(KEY, t),
  clear: async () => sessionStorage.removeItem(KEY),
});

export function pickCubeFile(): Promise<CubeFile | null> {
  return new Promise((resolve, reject) => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = '.cube';
    input.addEventListener('cancel', () => resolve(null));
    input.addEventListener('change', () => {
      const f = input.files?.[0];
      if (!f) return resolve(null);
      f.text().then(text => resolve({ name: f.name.replace(/\.cube$/i, ''), text }), reject);
    });
    input.click();
  });
}

/** Ném lỗi khi trình duyệt từ chối (trang không phải https/localhost), để nút "Chép"
 *  không báo thành công giả. */
export async function copyText(text: string): Promise<void> {
  await navigator.clipboard.writeText(text);
}
