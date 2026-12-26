/** Kết quả Google gửi về sau màn hình cho phép truy cập. */
export type DriveCallback =
  | { kind: 'ok'; code: string; state: string }
  /** Người dùng bấm từ chối, hoặc Google báo lỗi. */
  | { kind: 'denied'; state: string }
  | null;

/**
 * Địa chỉ trang /v1/storage/drive/callback của máy chủ dùng để mở lại app. Phải khớp
 * `appCallbackURL` ở đó và URL scheme trong Info.plist.
 */
export const DRIVE_LINK_PREFIX = 'hfoto://drive';

/**
 * Như `parseDriveCallback`, nhưng chỉ nhận URL gửi cho luồng Drive: đăng nhập bằng
 * Google cũng quay về app với `state` và `code`, và mã đó không phải của Drive.
 */
export function parseDriveDeepLink(url: string): DriveCallback {
  const [target] = url.split('?');
  return target === DRIVE_LINK_PREFIX || target === `${DRIVE_LINK_PREFIX}/`
    ? parseDriveCallback(url)
    : null;
}

/**
 * Đọc URL chuyển hướng của Google.
 *
 * Không dùng `URL`: bản có sẵn của React Native không đọc được searchParams với
 * mọi scheme, mà deep link lại là scheme tự đặt.
 */
export function parseDriveCallback(text: string): DriveCallback {
  const q = text.trim().split('#')[0]!.split('?')[1];
  if (!q) return null;
  const params = new Map<string, string>();
  for (const pair of q.split('&')) {
    const eq = pair.indexOf('=');
    if (eq < 0) continue;
    try {
      params.set(pair.slice(0, eq), decodeURIComponent(pair.slice(eq + 1).replace(/\+/g, ' ')));
    } catch {
      return null;
    }
  }
  const state = params.get('state');
  if (!state) return null;
  const code = params.get('code');
  if (code) return { kind: 'ok', code, state };
  return params.has('error') ? { kind: 'denied', state } : null;
}
