/** Kết quả Google gửi về sau màn hình cho phép truy cập. */
export type DriveCallback =
  | { kind: 'ok'; code: string; state: string }
  /** Người dùng bấm từ chối, hoặc Google báo lỗi. */
  | { kind: 'denied'; state: string }
  | null;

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
