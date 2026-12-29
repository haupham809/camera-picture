import { t } from '../i18n';
import type { MfaFactor } from '../account/types';

/**
 * Kiểm tra và định dạng đầu vào xác thực hai lớp.
 *
 * Tách khỏi màn hình để kiểm thử được bằng Node: lỗi ở đây là người dùng gõ
 * đúng mã mà nút không chịu gửi, hoặc gửi lên server một chuỗi sai định dạng.
 */

/** Bỏ khoảng trắng (người dùng hay chép "123 456" từ tin nhắn). */
export function normalizeTotpCode(input: string): string {
  return input.replace(/\s+/g, '');
}

export function totpCodeProblem(input: string): string | null {
  if (!/^\d{6}$/.test(normalizeTotpCode(input))) return t('authentication_code_has_6_digits');
  return null;
}

/** Gõ chữ thường hay thiếu gạch ngang vẫn phải nhận. */
export function normalizeBackupCode(input: string): string {
  return input.toUpperCase().replace(/[\s-]+/g, '');
}

export function backupCodeProblem(input: string): string | null {
  const c = normalizeBackupCode(input);
  if (c.length === 0) return t('please_enter_a_backup_code');
  if (c.length !== 16) return t('backup_code_has_16_characters_dashes_optional');
  if (!/^[A-Z2-7]+$/.test(c)) return t('backup_code_only_contains_letters_a_z_and_digits');
  return null;
}

/** Chia nhóm 4-4-4-4 cho dễ đọc và dễ đọc lại từ giấy. */
export function formatBackupCode(code: string): string {
  const c = normalizeBackupCode(code);
  return c.match(/.{1,4}/g)?.join('-') ?? c;
}

export function formatBackupCodes(codes: readonly string[]): string {
  return codes.map(formatBackupCode).join('\n');
}

/** Trả lỗi hiển thị cho người dùng, hoặc null khi mã hợp lệ. */
export function mfaFactorProblem(factor: MfaFactor, input: string): string | null {
  return factor === 'totp' ? totpCodeProblem(input) : backupCodeProblem(input);
}

/** Dựng thân request cho /v1/auth/signin/totp từ yếu tố người dùng chọn. */
export function mfaFactorBody(
  factor: MfaFactor,
  input: string,
): { readonly code: string } | { readonly backupCode: string } {
  return factor === 'totp'
    ? { code: normalizeTotpCode(input) }
    : { backupCode: normalizeBackupCode(input) };
}

/** Mã TOTP tự gửi khi đủ 6 chữ số — chỉ khi bàn phím gõ số, không gửi giữa chừng. */
export function shouldAutoSubmitTotp(input: string, busy: boolean): boolean {
  return !busy && totpCodeProblem(input) === null;
}

/** "XXXX-XXXX-XXXX-XXXX" → dạng hiển thị ở ô nhập? Giữ nguyên những gì gõ. */
export const BACKUP_CODE_LENGTH = 16;
export const TOTP_CODE_LENGTH = 6;
