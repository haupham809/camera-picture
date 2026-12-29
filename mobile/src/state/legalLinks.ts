import { t } from '../i18n';
export type LegalPage = 'terms' | 'privacy' | 'support';

export const LEGAL_LABEL: Record<LegalPage, string> = {
  get terms() { return t('terms_of_use'); },
  get privacy() { return t('privacy_policy'); },
  get support() { return t('support'); },
};

export function legalOpenError(): string {
  return t('could_not_open_the_browser_try_again');
}

/** Trang nằm trên chính máy chủ app đang dùng: chính sách phải khớp phiên bản đang chạy. */
export function legalUrl(baseUrl: string, page: LegalPage): string {
  return `${baseUrl.replace(/\/+$/, '')}/legal/${page}`;
}
