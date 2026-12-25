import type { Spec } from './NativeCaptureSource';

export type { Spec } from './NativeCaptureSource';

/**
 * Trình duyệt không có Turbo Module, và react-native-web không export
 * `TurboModuleRegistry` — import bản gốc sẽ hỏng ngay lúc nạp trang.
 *
 * `null` đi đúng nhánh "nền tảng chưa có tether" mà app vốn phải xử lý cho
 * Android. Bản xem trước muốn có máy ảnh thì dùng `demoCaptureSource.ts`.
 */
const NativeCaptureSource: Spec | null = null;
export default NativeCaptureSource;
