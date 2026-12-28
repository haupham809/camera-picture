import { t } from '../i18n';
import type { AccountStatus } from '../account/types';

/**
 * Kiểm tra đầu vào của phần quên mật khẩu, xác minh email và đổi mật khẩu.
 *
 * Tách khỏi màn hình để kiểm thử được bằng Node, như `totp.ts`.
 */

export const EMAIL_CODE_LENGTH = 8;

/** Khoảng nghỉ trước khi cho gửi lại: thư thường tới sau vài giây, và mã mới giết mã cũ. */
export const RESEND_WAIT_MS = 30_000;

/** Bỏ khoảng trắng và gạch nối: người dùng hay chép kèm chúng từ ứng dụng thư. */
export function normalizeEmailCode(input: string): string {
  return input.replace(/[\s-]+/g, '');
}

export function emailCodeProblem(input: string): string | null {
  return /^\d{8}$/.test(normalizeEmailCode(input)) ? null : t('the_code_in_the_email_has_8_digits');
}

export function emailProblem(email: string): string | null {
  return /^[^\s@]+@[^\s@]+$/.test(email.trim()) ? null : t('email_format_is_invalid');
}

/** Số byte UTF-8. Hermes không chắc có `TextEncoder`. */
function utf8Length(text: string): number {
  let n = 0;
  for (const ch of text) {
    const c = ch.codePointAt(0)!;
    n += c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4;
  }
  return n;
}

export function newPasswordProblem(password: string): string | null {
  if ([...password].length < 12) return t('new_password_must_be_at_least_12_characters');
  // Trần của máy chủ. Chữ có dấu tốn 2–3 byte, nên nói theo cách người dùng sửa được.
  if (utf8Length(password) > 72) return t('new_password_is_too_long_shorten_it_especially_a');
  return null;
}

/** Số giây còn phải đợi trước khi gửi lại; 0 là gửi được. */
export function resendWait(sentAt: number | null, now: number): number {
  if (sentAt === null) return 0;
  return Math.max(0, Math.ceil((sentAt + RESEND_WAIT_MS - now) / 1000));
}

export interface CredentialsView {
  /** Hiện lời nhắc xác minh email. */
  verify: boolean;
  /** Hiện mẫu đổi mật khẩu. */
  change: boolean;
}

/** Phần nào của "Email và mật khẩu" có ý nghĩa với tài khoản này, trên máy chủ này. */
export function credentialsView(me: AccountStatus, mailEnabled: boolean): CredentialsView {
  return { verify: mailEnabled && !!me.email && !me.emailVerified, change: me.hasPassword };
}
