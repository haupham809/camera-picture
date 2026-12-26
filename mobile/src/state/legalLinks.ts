export type LegalPage = 'terms' | 'privacy' | 'support';

export const LEGAL_LABEL: Record<LegalPage, string> = {
  terms: 'Điều khoản sử dụng',
  privacy: 'Chính sách quyền riêng tư',
  support: 'Hỗ trợ',
};

export const LEGAL_OPEN_ERROR = 'Không mở được trình duyệt. Hãy thử lại.';

/** Trang nằm trên chính máy chủ app đang dùng: chính sách phải khớp phiên bản đang chạy. */
export function legalUrl(baseUrl: string, page: LegalPage): string {
  return `${baseUrl.replace(/\/+$/, '')}/legal/${page}`;
}
