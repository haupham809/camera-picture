import type { ShareSummary, Submission, SubmissionSummary, WatermarkLogoOptions, WatermarkLogoPosition } from '../api';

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

/** Dòng tóm tắt khách nhận được gì từ link. Rỗng khi link chỉ cho xem ảnh gốc. */
export function shareTraits(share: ShareSummary): string {
  return [
    share.graded ? 'Màu đã chỉnh' : '',
    share.watermark ? `Đóng dấu "${share.watermark}"` : '',
    share.allowDownload ? 'Cho tải ảnh' : '',
    share.selection ? (share.selection.limit ? `Chốt tối đa ${share.selection.limit} ảnh` : 'Cho chốt ảnh') : '',
    share.live ? 'Album trực tiếp' : '',
  ].filter(Boolean).join(' · ');
}

/** Nói rõ khách cầm về file nào, trước khi bật: phát file ra rồi thì không thu lại được. */
export function downloadHint(allow: boolean, watermark: string, hasLogo = false): string {
  if (!allow) return 'Khách chỉ xem được trên trình duyệt.';
  if (hasLogo) {
    return watermark.trim()
      ? 'Khách tải từng ảnh hoặc cả album, đúng bản đang xem và có logo cùng chữ đóng dấu. Không phải file gốc.'
      : 'Khách tải từng ảnh hoặc cả album, đúng bản đang xem và có logo đóng dấu. Không phải file gốc.';
  }
  return watermark.trim()
    ? 'Khách tải từng ảnh hoặc cả album, đúng bản đang xem và có chữ đóng dấu. Không phải file gốc.'
    : 'Khách tải từng ảnh hoặc cả album, đúng bản đang xem và không có chữ đóng dấu. Không phải file gốc.';
}

/** Khớp `MinLogoScale`/`MinLogoOpacity` và mặc định của backend/internal/imaging/watermark. */
export const LOGO_POSITIONS: readonly { value: WatermarkLogoPosition; label: string }[] = [
  { value: 'top-left', label: 'Trên trái' },
  { value: 'top-right', label: 'Trên phải' },
  { value: 'bottom-left', label: 'Dưới trái' },
  { value: 'bottom-right', label: 'Dưới phải' },
  { value: 'center', label: 'Giữa' },
];

export const LOGO_SIZES: readonly { value: number; label: string }[] = [
  { value: 0.15, label: 'Nhỏ' },
  { value: 0.22, label: 'Vừa' },
  { value: 0.4, label: 'Lớn' },
];

export const LOGO_OPACITIES: readonly { value: number; label: string }[] = [
  { value: 0.5, label: 'Mờ' },
  { value: 0.85, label: 'Vừa' },
  { value: 1, label: 'Rõ' },
];

export const DEFAULT_LOGO: WatermarkLogoOptions = { position: 'bottom-left', scale: 0.22, opacity: 0.85 };

/** Link có logo đóng lên ảnh hay không (server trả `hasLogo` và/hoặc `watermarkLogo`). */
export function shareHasLogo(share: Pick<ShareSummary, 'hasLogo' | 'watermarkLogo'>): boolean {
  return !!(share.hasLogo || share.watermarkLogo);
}

/** Ảnh logo để hiện xem trước từ chuỗi base64 máy chủ trả về. */
export function logoDataUrl(pngBase64: string): string {
  return `data:image/png;base64,${pngBase64}`;
}

/** Nói trước vì sao chưa tạo được link khi bật logo mà chưa tải ảnh lên. */
export function logoProblem(enabled: boolean, hasLogo: boolean): string | null {
  return enabled && !hasLogo ? 'Chưa có logo. Hãy chọn ảnh logo trước khi đóng lên ảnh.' : null;
}

/** Trường `watermarkLogo` gửi lên máy chủ; vắng khi tắt logo hoặc chưa có logo. */
export function logoCreateOptions(
  enabled: boolean,
  hasLogo: boolean,
  choice: WatermarkLogoOptions,
): WatermarkLogoOptions | undefined {
  return enabled && hasLogo ? { ...choice } : undefined;
}

/** Chữ đóng dấu luôn ở góc dưới phải; nói rõ khi hai thứ sẽ chồng nhau. */
export function logoPlacementHint(position: WatermarkLogoPosition): string {
  return position === 'bottom-right'
    ? 'Chữ đóng dấu cũng ở góc dưới phải nên hai thứ sẽ chồng lên nhau.'
    : 'Chữ đóng dấu vẫn ở góc dưới phải, tách khỏi logo.';
}

/** Khớp `maxSubmissionPhotos` của backend/internal/gallery. */
export const MAX_SELECTION = 5000;

/** Ô số ảnh khi tạo link: bỏ trống là không giới hạn. */
export function parseSelectionLimit(text: string): { limit?: number; problem: string | null } {
  const t = text.trim();
  if (t === '') return { problem: null };
  const n = /^\d+$/.test(t) ? Number(t) : NaN;
  if (!(n >= 1 && n <= MAX_SELECTION)) {
    return { problem: `Số ảnh phải từ 1 đến ${MAX_SELECTION}. Bỏ trống nếu không giới hạn.` };
  }
  return { limit: n, problem: null };
}

/**
 * Đối chiếu bản chốt với buổi chụp lúc này. Bản chốt là bản chụp, còn ảnh thì có thể đã
 * bị loại hay xoá sau đó; con số trên nút phải là số ảnh thật sự dùng được.
 */
export function submissionPhotos(
  photos: Submission['photos'],
  shotOf: (id: string) => { rejected?: boolean } | undefined,
): { present: string[]; usable: string[]; rejected: number; missing: string[] } {
  const present: string[] = [];
  const usable: string[] = [];
  const missing: string[] = [];
  for (const p of photos) {
    const shot = shotOf(p.imageId);
    if (!shot) missing.push(p.filename);
    else {
      present.push(p.imageId);
      if (!shot.rejected) usable.push(p.imageId);
    }
  }
  return { present, usable, rejected: present.length - usable.length, missing };
}

/** Nói vì sao số ảnh dùng được ít hơn số khách chốt. */
export function submissionGap(p: { rejected: number; missing: readonly string[] }): string | null {
  const parts = [
    p.rejected > 0 ? `${p.rejected} ảnh bạn đã loại sau khi chia sẻ nên không gắn cờ và không xuất` : '',
    p.missing.length > 0 ? `${p.missing.length} ảnh không còn trong buổi chụp (${listed(p.missing)})` : '',
  ].filter(Boolean);
  return parts.length ? `Trong danh sách có ${parts.join('; ')}.` : null;
}

function listed(names: readonly string[]): string {
  return names.length > 5 ? `${names.slice(0, 5).join(', ')}, …` : names.join(', ');
}

export function submissionHeadline(s: Pick<SubmissionSummary, 'name' | 'count'>, limit?: number): string {
  return `${s.name || 'Khách'} đã chốt ${limit ? `${s.count}/${limit}` : s.count} ảnh`;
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
  const where = 'Vào Cài đặt, chọn "Lưu trữ của hfoto" để ảnh chụp từ đó được tải lên.';
  return c.visible === 0
    ? `Khách sẽ thấy album trống: chưa ảnh nào có trên máy chủ. ${where}`
    : `Khách chỉ thấy ${c.visible}/${c.matching} ảnh; số còn lại chưa có trên máy chủ. ${where}`;
}
