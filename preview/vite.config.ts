import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// Bản xem trước trên trình duyệt cho giao diện mobile.
//
// Tồn tại vì máy phát triển là Windows, không có iOS Simulator — nếu không có
// nó thì cách duy nhất để "kiểm tra" giao diện là đọc code và tin tưởng. Ở đây
// màn hình chạy thật, bấm được, và chụp màn hình được.
//
// KHÔNG phải một phiên bản web của sản phẩm. Nó nạp thẳng cùng bộ mã nguồn ở
// mobile/src, chỉ thay react-native bằng react-native-web. Màn hình nào chạy
// lệch ở đây so với trên máy thật là dấu hiệu của lỗi, không phải chuyện bình thường.
export default defineConfig({
  plugins: [react()],
  resolve: {
    // Đường dẫn TUYỆT ĐỐI chứ không phải tên gói: mã nguồn nằm ở mobile/src, nên
    // tên gói trần sẽ được tìm từ mobile/node_modules — nơi không có
    // react-native-web — và `vite build` hỏng.
    alias: [
      // Khớp CHÍNH XÁC: khớp theo tiền tố sẽ nuốt luôn `react-native-safe-area-context`.
      {
        find: /^react-native$/,
        replacement: fileURLToPath(new URL('./node_modules/react-native-web', import.meta.url).href),
      },
      { find: '@app', replacement: fileURLToPath(new URL('../mobile/src', import.meta.url).href) },
    ],
    // mobile/ có bản React riêng của nó. Hai bản React trong một trang thì mọi
    // hook đều ném lỗi.
    dedupe: ['react', 'react-dom'],
    // `.web.js` dành cho thư viện đã build sẵn: thiếu nó thì Vite lấy bản native của
    // react-native-safe-area-context và hỏng ở một file trong node_modules.
    extensions: ['.web.tsx', '.web.ts', '.web.js', '.tsx', '.ts', '.jsx', '.js'],
  },
  // Bước gói sẵn phụ thuộc của Vite không theo `resolve.extensions` ở trên.
  optimizeDeps: { exclude: ['react-native-safe-area-context'] },
  server: { port: 5199, host: '127.0.0.1' },
});
