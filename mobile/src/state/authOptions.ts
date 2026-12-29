import { t } from '../i18n';
import type { AuthProviders, OidcAdapter, OIDCSignInRequest } from '../account/types';

export interface ProviderState {
  /**
   * Có hiện nút hay không. Thiếu cấu hình thì người dùng không làm gì được với một nút
   * mờ, nên ẩn hẳn; chỉ chưa hỏi được máy chủ mới giữ nút mờ kèm lý do.
   */
  visible: boolean;
  enabled: boolean;
  /** Vì sao chưa dùng được. Rỗng khi `enabled`, hoặc khi còn đang hỏi máy chủ. */
  reason: string;
}

/**
 * Nút Apple/Google có bấm được không, và nếu không thì vì sao.
 *
 * Cần CẢ HAI: máy chủ đã cấu hình và bản dựng cũng vậy. Thiếu một bên mà vẫn để
 * nút sáng thì người dùng đi hết hộp thoại của Apple rồi mới nhận lỗi.
 */
export function providerState(
  provider: 'apple' | 'google',
  server: AuthProviders | null,
  loading: boolean,
  adapter: OidcAdapter | null,
): ProviderState {
  if (!adapter?.isAvailable(provider)) {
    return { visible: false, enabled: false, reason: t('this_build_does_not_include_this_sign_in_method') };
  }
  if (!server) {
    return { visible: true, enabled: false, reason: loading ? '' : t('could_not_ask_the_server_check_your_network') };
  }
  if (!server[provider]) return { visible: false, enabled: false, reason: t('this_server_has_not_enabled_it') };
  return { visible: true, enabled: true, reason: '' };
}

/**
 * Mở hộp thoại rồi gửi kết quả lên server. Trả `null` khi người dùng tự đóng.
 *
 * Chỉ báo `delivered` sau khi `send` xong: báo sớm hơn mà mất mạng là mất tên Apple.
 */
export async function submitOidc<T>(
  adapter: OidcAdapter | null,
  provider: 'apple' | 'google',
  send: (request: OIDCSignInRequest) => Promise<T>,
): Promise<T | null> {
  const request = await adapter?.signIn(provider);
  if (!request) return null;
  const result = await send(request);
  adapter?.delivered?.(request);
  return result;
}
