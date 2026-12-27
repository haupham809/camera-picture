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
  if (!input.password) return 'Hãy nhập mật khẩu hiện tại.';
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
      ? 'Đã xoá tài khoản và dữ liệu của bạn trên máy này.'
      : 'Đã xoá tài khoản. Một số ảnh tạm trên máy chưa dọn được; gỡ ứng dụng để xoá hẳn chúng.',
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
      'Bản ứng dụng này chưa đăng nhập lại bằng Apple/Google được nên chưa xác nhận được là bạn. Hãy cập nhật ứng dụng.',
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
        ? 'Mật khẩu hoặc mã xác thực không đúng.'
        : 'Lần xác nhận này không khớp với tài khoản Apple/Google đã dùng để đăng ký. Hãy thử lại.',
    );
  }
  if (code !== 'network') throw e;
  // Mất mạng lúc chờ trả lời: máy chủ vẫn làm tới cùng, nên phải hỏi lại chứ không đoán.
  const alive = await client.sessionAlive().catch(() => {
    throw new UserError(
      'Mất kết nối nên chưa biết tài khoản đã xoá xong chưa. Kiểm tra mạng rồi thử lại.',
    );
  });
  if (alive) {
    throw new UserError('Máy chủ chưa xoá xong. Hãy đợi một phút rồi thử lại.');
  }
}
