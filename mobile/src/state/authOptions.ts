import type { AuthProviders, OidcAdapter } from '../account/types';

export interface ProviderState {
  enabled: boolean;
  /** Vì sao chưa dùng được. Rỗng khi `enabled`, hoặc khi còn đang hỏi máy chủ. */
  reason: string;
}

/**
 * Nút Apple/Google có bấm được không, và nếu không thì vì sao.
 *
 * Cần CẢ HAI: máy chủ đã cấu hình và bản dựng có SDK. Thiếu một bên mà vẫn để
 * nút sáng thì người dùng đi hết hộp thoại của Apple rồi mới nhận lỗi.
 */
export function providerState(
  provider: 'apple' | 'google',
  server: AuthProviders | null,
  loading: boolean,
  adapter: OidcAdapter | null,
): ProviderState {
  if (!adapter?.isAvailable(provider)) {
    return { enabled: false, reason: 'Bản ứng dụng này chưa kèm phương thức đăng nhập này.' };
  }
  if (!server) {
    return { enabled: false, reason: loading ? '' : 'Chưa hỏi được máy chủ. Kiểm tra mạng.' };
  }
  if (!server[provider]) return { enabled: false, reason: 'Máy chủ này chưa bật.' };
  return { enabled: true, reason: '' };
}
