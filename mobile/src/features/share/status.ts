import type { ShareSummary } from '../api';

export type ShareState = 'active' | 'expired' | 'revoked';

export function shareState(share: ShareSummary, now: number): ShareState {
  if (share.revokedAt) return 'revoked';
  // Server là nơi quyết định thật; đây chỉ để hiển thị, nên ngày đọc không được thì
  // coi như còn hạn thay vì báo nhầm là link đã chết.
  const t = share.expiresAt ? Date.parse(share.expiresAt) : NaN;
  return t <= now ? 'expired' : 'active';
}

export function expiryText(share: ShareSummary, now: number): string {
  if (shareState(share, now) === 'revoked') return 'Đã thu hồi';
  const t = share.expiresAt ? Date.parse(share.expiresAt) : NaN;
  if (Number.isNaN(t)) return 'Không hết hạn';
  if (t <= now) return 'Đã hết hạn';
  const hours = (t - now) / 3_600_000;
  if (hours < 1) return 'Còn dưới 1 giờ';
  // Làm tròn XUỐNG: báo "còn 2 ngày" khi thật ra còn 1,6 ngày thì khách tới muộn.
  return hours < 24 ? `Còn ${Math.floor(hours)} giờ` : `Còn ${Math.floor(hours / 24)} ngày`;
}

/** Ảnh khách thích, nhiều lượt nhất trước. */
export function rankPicks<T extends { imageId: string; count: number }>(picks: readonly T[]): T[] {
  return picks.filter(p => p.count > 0).sort((a, b) => b.count - a.count);
}

/** Khớp `minPasswordRunes` của backend/internal/gallery. */
export const MIN_PASSWORD = 8;

/** Báo ngay khi gõ thay vì chờ server từ chối. Rỗng là hợp lệ: không đặt mật khẩu. */
export function passwordProblem(password: string): string | null {
  // Đếm theo ký tự người dùng thấy như server, không theo đơn vị UTF-16.
  const n = [...password].length;
  return n > 0 && n < MIN_PASSWORD ? `Mật khẩu cần ít nhất ${MIN_PASSWORD} ký tự.` : null;
}

/**
 * Nói trước khi khách nhận một album trống hoặc thiếu ảnh. Mặc định app chỉ giữ ảnh
 * trên máy, nên đây là chuyện sẽ gặp ngay ở lần chia sẻ đầu tiên.
 */
export function coverageProblem(c: { visible: number; matching: number } | undefined): string | null {
  if (!c || c.matching === 0 || c.visible >= c.matching) return null;
  const where = 'Vào Cài đặt, chọn "Lưu trữ của Camera Picture" để ảnh chụp từ đó được tải lên.';
  return c.visible === 0
    ? `Khách sẽ thấy album trống: chưa ảnh nào có trên máy chủ. ${where}`
    : `Khách chỉ thấy ${c.visible}/${c.matching} ảnh; số còn lại chưa có trên máy chủ. ${where}`;
}
