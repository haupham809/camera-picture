import { t } from '../i18n';
import { toApiError } from '../api/client';

/**
 * Lỗi mà `message` đã là câu cho người dùng: hỏng ngay trên máy, không có mã của server.
 *
 * Nhận diện bằng `name` chứ không `instanceof`, cùng lý do với `toApiError`.
 */
export class UserError extends Error {
  override name = 'UserError';
}

type Context =
  | 'signin'
  | 'signup'
  | 'oidc'
  | 'link'
  /** Bước nhập mã xác thực / mã dự phòng khi đăng nhập. */
  | 'mfa'
  /** Quản lý xác thực hai lớp trong Cài đặt. */
  | 'totp'
  /** Mã 8 chữ số gửi qua email. */
  | 'code'
  /** Đổi mật khẩu khi đang đăng nhập. */
  | 'password'
  | 'general';

/**
 * Câu báo lỗi cho người dùng, chọn theo MÃ lỗi.
 *
 * Không hiện `message` của server cho mã đã biết: đó là chữ cho lập trình viên và
 * server được phép đổi bất cứ lúc nào. Ngoại lệ là `invalid_input`, nơi chi tiết
 * của server (dòng nào trong .cube hỏng) là thứ duy nhất giúp người dùng sửa.
 */
export function errorText(e: unknown, context: Context = 'general'): string {
  if ((e as { name?: unknown } | null)?.name === 'UserError') return (e as Error).message;
  const err = toApiError(e);
  switch (err.code) {
    case 'network':
      return t('could_not_connect_to_the_server_check_your_netwo');
    case 'unauthorized':
      if (context === 'signin') return t('incorrect_email_or_password');
      if (context === 'mfa') return t('incorrect_authentication_code_or_the_session_has');
      if (context === 'totp') return t('password_or_authentication_code_is_incorrect');
      if (context === 'code') return t('the_code_is_incorrect_or_expired_check_it_or_sen');
      if (context === 'password') return t('current_password_is_incorrect');
      if (context === 'oidc' || context === 'link') {
        return t('could_not_verify_the_account_try_again');
      }
      return t('your_session_has_expired_please_sign_in_again');
    case 'conflict':
      if (context === 'signup') return t('an_account_with_this_email_already_exists_please');
      if (context === 'link') return t('this_account_is_already_linked_to_another_user');
      if (context === 'totp') return t('two_factor_authentication_just_changed_elsewhere');
      return t('data_was_just_changed_elsewhere_try_again');
    case 'link_required':
      return (
        t('this_email_already_has_an_account_with_a_differe') +
        t('then_go_to_settings_account_to_link_it')
      );
    case 'not_configured':
      return t('this_feature_has_not_been_enabled_on_the_server');
    case 'quota_exceeded':
      return t('storage_is_full_buy_more_or_choose_another_stora');
    case 'not_linked':
      return t('google_drive_is_not_connected_tap_link_google_dr');
    case 'rate_limited':
      return t('you_tried_too_many_times_wait_a_few_minutes_and');
    case 'busy':
      return t('the_server_is_busy_try_again_in_a_few_seconds');
    case 'not_found':
      return t('this_item_no_longer_exists');
    case 'booking_state':
      return t('booking_state_invalid');
    case 'slot_full':
      return t('booking_slot_full');
    case 'slot_unavailable':
      return t('booking_slot_unavailable');
    case 'forbidden':
      return t('your_studio_role_is_not_sufficient_for_this_acti');
    case 'invalid_input':
      return err.message ? t('invalid_input_p0', { p0: err.message }) : t('invalid_input');
    default:
      return t('the_server_encountered_an_error_try_again_in_a_f');
  }
}

/** Kiểm tra form trước khi gửi. Trả `null` khi hợp lệ. */
export function credentialProblem(
  email: string,
  password: string,
  isSignUp: boolean,
): string | null {
  if (!/^[^\s@]+@[^\s@]+$/.test(email.trim())) return t('email_format_is_invalid');
  if (!password) return t('please_enter_a_password');
  // Chỉ áp cho đăng ký: tài khoản cũ có thể theo quy định khác, và chặn ở đây sẽ
  // khoá họ ngoài cửa.
  if (isSignUp && [...password].length < 12) return t('password_must_be_at_least_12_characters');
  return null;
}
