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
      return 'Không kết nối được máy chủ. Kiểm tra mạng rồi thử lại.';
    case 'unauthorized':
      if (context === 'signin') return 'Email hoặc mật khẩu không đúng.';
      if (context === 'mfa') return 'Mã xác thực không đúng hoặc phiên đăng nhập đã hết hạn. Hãy đăng nhập lại.';
      if (context === 'totp') return 'Mật khẩu hoặc mã xác thực không đúng.';
      if (context === 'code') return 'Mã không đúng hoặc đã hết hạn. Kiểm tra lại, hoặc gửi mã mới.';
      if (context === 'password') return 'Mật khẩu hiện tại không đúng.';
      if (context === 'oidc' || context === 'link') {
        return 'Không xác minh được tài khoản. Hãy thử lại.';
      }
      return 'Phiên đăng nhập đã hết hạn. Hãy đăng nhập lại.';
    case 'conflict':
      if (context === 'signup') return 'Email này đã có tài khoản. Hãy đăng nhập.';
      if (context === 'link') return 'Tài khoản này đã liên kết với một người dùng khác.';
      if (context === 'totp') return 'Xác thực hai lớp vừa thay đổi ở nơi khác. Hãy tải lại rồi thử lại.';
      return 'Dữ liệu vừa bị thay đổi ở nơi khác. Hãy thử lại.';
    case 'link_required':
      return (
        'Email này đã có tài khoản với cách đăng nhập khác. Hãy đăng nhập bằng cách cũ, ' +
        'rồi vào Cài đặt → Tài khoản để liên kết.'
      );
    case 'not_configured':
      return 'Tính năng này chưa được bật trên máy chủ.';
    case 'quota_exceeded':
      return 'Đã hết dung lượng lưu trữ. Mua thêm hoặc chọn nơi lưu khác.';
    case 'not_linked':
      return 'Chưa liên kết Google Drive. Bấm "Liên kết Google Drive" trước.';
    case 'rate_limited':
      return 'Bạn đã thử quá nhiều lần. Hãy đợi vài phút rồi thử lại.';
    case 'busy':
      return 'Máy chủ đang bận. Hãy thử lại sau vài giây.';
    case 'not_found':
      return 'Mục này không còn tồn tại.';
    case 'forbidden':
      return 'Vai trò của bạn trong studio không đủ cho thao tác này.';
    case 'invalid_input':
      return err.message ? `Dữ liệu không hợp lệ: ${err.message}` : 'Dữ liệu không hợp lệ.';
    default:
      return 'Máy chủ gặp sự cố. Hãy thử lại sau ít phút.';
  }
}

/** Kiểm tra form trước khi gửi. Trả `null` khi hợp lệ. */
export function credentialProblem(
  email: string,
  password: string,
  isSignUp: boolean,
): string | null {
  if (!/^[^\s@]+@[^\s@]+$/.test(email.trim())) return 'Email chưa đúng định dạng.';
  if (!password) return 'Hãy nhập mật khẩu.';
  // Chỉ áp cho đăng ký: tài khoản cũ có thể theo quy định khác, và chặn ở đây sẽ
  // khoá họ ngoài cửa.
  if (isSignUp && [...password].length < 12) return 'Mật khẩu cần ít nhất 12 ký tự.';
  return null;
}
