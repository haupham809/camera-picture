import { t } from '../i18n';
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
      return t('another_sign_in_dialog_is_already_open_finish_or');
    case 'network':
      return t('could_not_connect_to_p0_check_your_network_and_t', { p0: label });
    case 'state_mismatch':
      return t('the_response_from_p0_does_not_match_this_sign_in', { p0: label });
    case 'not_configured':
      return t('this_build_has_not_enabled_p0_sign_in_please_use', { p0: label });
    default:
      return provider === 'apple'
        ? t('apple_sign_in_failed_check_that_this_device_is_s')
        : t('google_sign_in_failed_try_again_or_use_another_m');
  }
}
