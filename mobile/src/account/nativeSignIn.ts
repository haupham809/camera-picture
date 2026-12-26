import { UserError } from '../state/messages';
import type { OidcAdapter, OIDCSignInRequest } from './types';

type OidcProvider = 'apple' | 'google';

/** Phần JavaScript thấy của ios/SignIn. */
export interface SignInModule {
  /** Bản dựng có cấu hình cho nhà cung cấp này hay không. */
  readonly apple: boolean;
  readonly google: boolean;
  /** Trả `null` khi người dùng tự đóng hộp thoại. */
  signIn(provider: OidcProvider): Promise<NativeCredential | null>;
  nameDelivered(user: string): void;
}

interface NativeCredential {
  readonly idToken: string;
  /** Bản GỐC; nhà cung cấp chỉ nhận bản băm. */
  readonly nonce: string;
  /** Định danh Apple. Chỉ để native biết tên nào đã gửi xong. */
  readonly user?: string;
  readonly name?: string;
}

const LABEL = { apple: 'Apple', google: 'Google' } as const;

/** Nối module native vào hợp đồng `OidcAdapter`. `null` khi bản dựng không có module. */
export function createOidcAdapter(native: SignInModule | null | undefined): OidcAdapter | null {
  if (!native) return null;
  // Để ngoài yêu cầu gửi server: server không cần định danh này.
  const appleUsers = new WeakMap<OIDCSignInRequest, string>();

  return {
    isAvailable: provider => native[provider] === true,

    async signIn(provider) {
      let credential: NativeCredential | null;
      try {
        credential = await native.signIn(provider);
      } catch (e) {
        throw new UserError(failureText(provider, (e as { code?: unknown } | null)?.code));
      }
      if (!credential) return null;
      const { idToken, nonce, name, user } = credential;
      const request: OIDCSignInRequest = { provider, idToken, nonce, ...(name ? { name } : {}) };
      if (user) appleUsers.set(request, user);
      return request;
    },

    delivered(request) {
      const user = appleUsers.get(request);
      if (user) native.nameDelivered(user);
    },
  };
}

function failureText(provider: OidcProvider, code: unknown): string {
  const label = LABEL[provider];
  switch (code) {
    case 'busy':
      return 'Đang có một hộp thoại đăng nhập khác mở. Hãy hoàn tất hoặc đóng nó trước.';
    case 'network':
      return `Không kết nối được ${label}. Kiểm tra mạng rồi thử lại.`;
    case 'state_mismatch':
      return `Phản hồi của ${label} không khớp với lần đăng nhập này. Hãy thử lại từ đầu.`;
    case 'not_configured':
      return `Bản ứng dụng này chưa bật đăng nhập ${label}. Hãy dùng cách khác.`;
    default:
      return provider === 'apple'
        ? 'Đăng nhập Apple không thành công. Kiểm tra máy đã đăng nhập Tài khoản Apple trong Cài đặt rồi thử lại.'
        : 'Đăng nhập Google không thành công. Hãy thử lại hoặc dùng cách khác.';
  }
}
