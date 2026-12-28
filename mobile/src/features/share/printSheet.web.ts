import { t } from '../../i18n';
import type { PrintSheetActions } from '../../state/shareQr';

function blobUrl(html: string): string {
  return URL.createObjectURL(new Blob([html], { type: 'text/html;charset=utf-8' }));
}

function revokeLater(url: string, ms: number): void {
  setTimeout(() => URL.revokeObjectURL(url), ms);
}

/**
 * Bản trình duyệt: dùng Blob URL thay vì `document.write`/`innerHTML` để không
 * dính Trusted Types, và để CSP trong chính phiếu in chặn mọi script nếu có lỗi.
 */
export const printSheet: PrintSheetActions | null = {
  open(html) {
    const url = blobUrl(html);
    const win = window.open(url, '_blank');
    if (!win) {
      URL.revokeObjectURL(url);
      throw new Error(t('the_browser_blocked_the_new_window_allow_it_and'));
    }
    win.opener = null;
    revokeLater(url, 60_000);
  },
  download(html, filename) {
    const url = blobUrl(html);
    const a = document.createElement('a');
    a.href = url;
    a.download = filename;
    a.rel = 'noopener';
    document.body.appendChild(a);
    a.click();
    a.remove();
    revokeLater(url, 10_000);
  },
};
