import { t } from '../../i18n';
import type { ShareSummary, Submission, SubmissionSummary, WatermarkLogoOptions, WatermarkLogoPosition } from '../api';

export type ShareState = 'active' | 'expired' | 'revoked';

export function shareState(share: ShareSummary, now: number): ShareState {
  if (share.revokedAt) return 'revoked';
  // Server là nơi quyết định thật; đây chỉ để hiển thị, nên ngày đọc không được thì
  // coi như còn hạn thay vì báo nhầm là link đã chết.
  const exp = share.expiresAt ? Date.parse(share.expiresAt) : NaN;
  return exp <= now ? 'expired' : 'active';
}

export function expiryText(share: ShareSummary, now: number): string {
  if (shareState(share, now) === 'revoked') return t('revoked');
  const exp = share.expiresAt ? Date.parse(share.expiresAt) : NaN;
  if (Number.isNaN(exp)) return t('no_expiry');
  if (exp <= now) return t('expired');
  const hours = (exp - now) / 3_600_000;
  if (hours < 1) return t('less_than_1_hour_left');
  // Làm tròn XUỐNG: báo "còn 2 ngày" khi thật ra còn 1,6 ngày thì khách tới muộn.
  return hours < 24 ? t('p0_hours_left', { p0: Math.floor(hours) }) : t('p0_days_left', { p0: Math.floor(hours / 24) });
}

/** Ảnh khách thích, nhiều lượt nhất trước. */
export function rankPicks<T extends { imageId: string; count: number }>(picks: readonly T[]): T[] {
  return picks.filter(p => p.count > 0).sort((a, b) => b.count - a.count);
}

/** Dòng tóm tắt khách nhận được gì từ link. Rỗng khi link chỉ cho xem ảnh gốc. */
export function shareTraits(share: ShareSummary): string {
  return [
    share.graded ? t('edited_color') : '',
    share.watermark ? t('watermark_p0', { p0: share.watermark }) : '',
    share.allowDownload ? t('allow_download') : '',
    share.selection ? (share.selection.limit ? t('finalize_up_to_p0_photos', { p0: share.selection.limit }) : t('allow_finalizing_selection')) : '',
    share.live ? t('live_album') : '',
    share.receipt ? t('photo_delivery_receipt') : '',
    share.orders ? t('photo_orders_trait') : '',
  ].filter(Boolean).join(' · ');
}

/** Nói rõ khách cầm về file nào, trước khi bật: phát file ra rồi thì không thu lại được. */
export function downloadHint(allow: boolean, watermark: string, hasLogo = false): string {
  if (!allow) return t('clients_can_only_view_in_a_browser');
  if (hasLogo) {
    return watermark.trim()
      ? t('clients_download_individual_photos_or_the_whole')
      : t('clients_download_individual_photos_or_the_whole_2');
  }
  return watermark.trim()
    ? t('clients_download_individual_photos_or_the_whole_3')
    : t('clients_download_individual_photos_or_the_whole_4');
}

/** Khớp `MinLogoScale`/`MinLogoOpacity` và mặc định của backend/internal/imaging/watermark. */
export const LOGO_POSITIONS: readonly { value: WatermarkLogoPosition; label: string }[] = [
  { value: 'top-left', get label() { return t('top_left'); } },
  { value: 'top-right', get label() { return t('top_right'); } },
  { value: 'bottom-left', get label() { return t('bottom_left'); } },
  { value: 'bottom-right', get label() { return t('bottom_right'); } },
  { value: 'center', get label() { return t('center'); } },
];

export const LOGO_SIZES: readonly { value: number; label: string }[] = [
  { value: 0.15, get label() { return t('small'); } },
  { value: 0.22, get label() { return t('medium'); } },
  { value: 0.4, get label() { return t('large'); } },
];

export const LOGO_OPACITIES: readonly { value: number; label: string }[] = [
  { value: 0.5, get label() { return t('faint'); } },
  { value: 0.85, get label() { return t('medium'); } },
  { value: 1, get label() { return t('clear'); } },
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
  return enabled && !hasLogo ? t('no_logo_yet_choose_a_logo_image_before_overlayin') : null;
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
    ? t('watermark_text_is_also_in_the_bottom_right_corne')
    : t('watermark_text_stays_in_the_bottom_right_corner');
}

/** Khớp `maxSubmissionPhotos` của backend/internal/gallery. */
export const MAX_SELECTION = 5000;

/** Ô số ảnh khi tạo link: bỏ trống là không giới hạn. */
export function parseSelectionLimit(text: string): { limit?: number; problem: string | null } {
  const trimmed = text.trim();
  if (trimmed === '') return { problem: null };
  const n = /^\d+$/.test(trimmed) ? Number(trimmed) : NaN;
  if (!(n >= 1 && n <= MAX_SELECTION)) {
    return { problem: t('photo_count_must_be_from_1_to_p0_leave_empty_for', { p0: MAX_SELECTION }) };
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
    p.rejected > 0 ? t('p0_photos_you_rejected_after_sharing_so_they_wil', { p0: p.rejected }) : '',
    p.missing.length > 0 ? t('p0_photos_are_no_longer_in_the_session_p1', { p0: p.missing.length, p1: listed(p.missing) }) : '',
  ].filter(Boolean);
  return parts.length ? t('the_list_contains_p0', { p0: parts.join('; ') }) : null;
}

function listed(names: readonly string[]): string {
  return names.length > 5 ? `${names.slice(0, 5).join(', ')}, …` : names.join(', ');
}

export function submissionHeadline(s: Pick<SubmissionSummary, 'name' | 'count'>, limit?: number): string {
  return t('p0_finalized_p1_photos', { p0: s.name || t('client'), p1: limit ? `${s.count}/${limit}` : s.count });
}

/** Khớp `minPasswordRunes` của backend/internal/gallery. */
export const MIN_PASSWORD = 8;

/** Báo ngay khi gõ thay vì chờ server từ chối. Rỗng là hợp lệ: không đặt mật khẩu. */
export function passwordProblem(password: string): string | null {
  // Đếm theo ký tự người dùng thấy như server, không theo đơn vị UTF-16.
  const n = [...password].length;
  return n > 0 && n < MIN_PASSWORD ? t('password_must_be_at_least_p0_characters', { p0: MIN_PASSWORD }) : null;
}

/**
 * Nói trước khi khách nhận một album trống hoặc thiếu ảnh. Mặc định app chỉ giữ ảnh
 * trên máy, nên đây là chuyện sẽ gặp ngay ở lần chia sẻ đầu tiên.
 */
export function coverageProblem(c: { visible: number; matching: number } | undefined): string | null {
  if (!c || c.matching === 0 || c.visible >= c.matching) return null;
  const where = t('go_to_settings_and_choose_hfoto_storage_so_photo');
  return c.visible === 0
    ? t('clients_will_see_an_empty_album_no_photos_on_the', { p0: where })
    : t('clients_will_only_see_p0_p1_photos_the_rest_are', { p0: c.visible, p1: c.matching, p2: where });
}
