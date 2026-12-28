import { t } from '../i18n';
import { toApiError, type ApiClient } from '../api/client';
import type { DeletionInfo, DeleteAccountRequest, OidcAdapter } from '../account/types';
import { UserError } from './messages';
import { backupCodeProblem, normalizeBackupCode, normalizeTotpCode, totpCodeProblem } from './totp';

/** Trang quản lý gói của App Store. App không huỷ hộ được, chỉ mở đúng chỗ. */
export const SUBSCRIPTIONS_URL = 'https://apps.apple.com/account/subscriptions';

export interface DeletionInput {
  password: string;
  /** Mã 6 chữ số hoặc mã dự phòng, tuỳ `useBackup`. */
  code: string;
  useBackup: boolean;
}

export interface DeletionDeps {
  client: Pick<ApiClient, 'deleteAccount' | 'sessionAlive' | 'me' | 'tokens'>;
  oidc: OidcAdapter | null;
  /** Xoá mọi file app đã để lại trên máy. */
  wipeFiles: () => Promise<void>;
  /** Gọi SAU CÙNG, khi máy này không còn gì của tài khoản. */
  onDeleted: (notice: string) => void;
}

/** Vì sao chưa gửi được, hoặc null. */
export function deletionProblem(info: DeletionInfo, input: DeletionInput): string | null {
  if (!info.password) return null;
  if (!input.password) return t('please_enter_your_current_password');
  if (!info.totp) return null;
  return input.useBackup ? backupCodeProblem(input.code) : totpCodeProblem(input.code);
}

/**
 * Xoá tài khoản rồi dọn sạch máy này. Trả `false` khi người dùng tự đóng hộp thoại Apple/Google.
 *
 * Chỉ dọn khi CHẮC tài khoản đã mất: đưa người dùng về màn hình đăng nhập khi máy chủ chưa
 * xoá gì là nói dối về một việc họ không kiểm tra lại được.
 */
export async function deleteAccount(
  deps: DeletionDeps,
  info: DeletionInfo,
  input: DeletionInput,
): Promise<boolean> {
  const problem = deletionProblem(info, input);
  if (problem) throw new UserError(problem);
  const proof = info.password ? passwordProof(info, input) : await providerProof(deps.oidc, info);
  if (!proof) return false;

  try {
    await deps.client.deleteAccount(proof);
  } catch (e) {
    await explain(deps.client, info, e);
  }

  deps.client.tokens.set(null);
  const wiped = await deps.wipeFiles().then(
    () => true,
    () => false,
  );
  deps.onDeleted(
    wiped
      ? t('account_and_data_deleted_on_this_device')
      : t('account_deleted_some_temporary_photos_on_the_dev'),
  );
  return true;
}

function passwordProof(info: DeletionInfo, input: DeletionInput): DeleteAccountRequest {
  const { password } = input;
  if (!info.totp) return { password };
  return input.useBackup
    ? { password, backupCode: normalizeBackupCode(input.code) }
    : { password, code: normalizeTotpCode(input.code) };
}

async function providerProof(
  oidc: OidcAdapter | null,
  info: DeletionInfo,
): Promise<DeleteAccountRequest | null> {
  if (!info.provider || !oidc?.isAvailable(info.provider)) {
    throw new UserError(
      t('this_build_cannot_sign_in_again_with_apple_googl'),
    );
  }
  const c = await oidc.signIn(info.provider);
  return c && { provider: c.provider, idToken: c.idToken, nonce: c.nonce };
}

/** Ném câu giải thích, hoặc trả về bình thường khi hoá ra tài khoản đã bị xoá xong. */
async function explain(client: DeletionDeps['client'], info: DeletionInfo, e: unknown): Promise<void> {
  const { code } = toApiError(e);
  if (code === 'unauthorized') {
    // Hai chuyện cùng mã 401. Phiên mất thật thì `me` ném lỗi và App tự về màn hình đăng nhập.
    await client.me();
    throw new UserError(
      info.password
        ? t('password_or_authentication_code_is_incorrect')
        : t('this_confirmation_does_not_match_the_apple_googl'),
    );
  }
  if (code !== 'network') throw e;
  // Mất mạng lúc chờ trả lời: máy chủ vẫn làm tới cùng, nên phải hỏi lại chứ không đoán.
  const alive = await client.sessionAlive().catch(() => {
    throw new UserError(
      t('no_connection_so_it_is_unknown_whether_the_accou'),
    );
  });
  if (alive) {
    throw new UserError(t('the_server_has_not_finished_deleting_wait_a_minu'));
  }
}
