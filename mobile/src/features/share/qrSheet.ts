import { getLocale, t } from '../../i18n';
import { encodeQr, type QrCode, type QrEcc } from './qr';
import { qrSvg, QR_QUIET_ZONE } from './qrSvg';

/** Kích thước giấy A6 dọc, mm. */
export const A6_WIDTH_MM = 105;
export const A6_HEIGHT_MM = 148;

export interface PrintSheetInput {
  /** Tên buổi chụp, in làm tiêu đề lớn. */
  sessionName: string;
  /** URL đầy đủ nhúng vào mã QR. */
  url: string;
  /** Tiêu đề link khách thấy; vắng hoặc trùng tên buổi thì không in dòng phụ. */
  shareTitle?: string;
  ecc?: QrEcc;
}

export interface BuiltPrintSheet {
  html: string;
  filename: string;
  code: QrCode;
  url: string;
  shortLink: string;
  sessionName: string;
  shareTitle: string;
}

/** Thoát chuỗi để đặt vào nội dung HTML; không bao giờ chèn thẳng chữ người dùng. */
export function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

/**
 * Dạng chữ ngắn gọn in dưới mã: bỏ `https://` và `www.`, giữ đường dẫn để ai không
 * quét được vẫn gõ lại được. Không dùng URL toàn cục vì React Native có bản thiếu.
 */
export function shortLinkText(url: string): string {
  const m = /^https?:\/\/([^/?#]+)(.*)$/i.exec(url.trim());
  if (!m) return url.trim();
  const host = m[1]!.replace(/^www\./i, '');
  return `${host}${m[2] ?? ''}`;
}

/** Slug ASCII an toàn cho tên file, bỏ dấu tiếng Việt. */
export function slugifyName(name: string): string {
  const base = name
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .replace(/đ/g, 'd')
    .replace(/Đ/g, 'D')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
    .replace(/-+$/g, '');
  return base || 'album';
}

export function printSheetFileName(sessionName: string): string {
  return `phieu-qr-${slugifyName(sessionName)}.html`;
}

/**
 * Dựng phiếu in A6 (105×148 mm) tự chứa: tên buổi, mã QR có vùng yên 4 module,
 * chữ hướng dẫn và link dạng gọn. Mọi chữ người dùng đều qua `escapeHtml`; tài liệu
 * cũng đặt CSP chặn script để dù có lỗi thoát ký tự thì file tải về vẫn không chạy
 * mã lạ khi mở trong trình duyệt.
 */
export function buildPrintSheet(input: PrintSheetInput): BuiltPrintSheet {
  const url = input.url.trim();
  if (!url) throw new Error(t('this_link_has_no_address_to_draw_a_qr_code'));
  const sessionName = input.sessionName.trim() || t('shooting_session');
  const shareTitle = input.shareTitle?.trim() ?? '';
  const code = encodeQr(url, { ecc: input.ecc ?? 'M' });
  const shortLink = shortLinkText(url);
  const subHtml =
    shareTitle && shareTitle !== sessionName
      ? `\n    <p class="sub">${escapeHtml(shareTitle)}</p>`
      : '';
  const svg = qrSvg(code, {
    quiet: QR_QUIET_ZONE,
    width: '78mm',
    height: '78mm',
    label: t('album_link_qr_code'),
  });
  const html = `<!doctype html>
<html lang="${getLocale()}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>${escapeHtml(sessionName)}${escapeHtml(t('qr_print_sheet_title_suffix'))}</title>
<style>
  @page { size: A6 portrait; margin: 0; }
  * { box-sizing: border-box; }
  html, body { margin: 0; padding: 0; background: #ffffff; color: #000000; }
  body {
    font-family: -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif;
    -webkit-print-color-adjust: exact;
    print-color-adjust: exact;
  }
  .sheet {
    width: ${A6_WIDTH_MM}mm;
    height: ${A6_HEIGHT_MM}mm;
    padding: 9mm 9mm 8mm;
    margin: 0 auto;
    background: #ffffff;
    color: #000000;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: space-between;
    overflow: hidden;
  }
  .head { max-width: 100%; text-align: center; }
  .title {
    margin: 0;
    font-size: 15pt;
    font-weight: 700;
    line-height: 1.25;
    overflow-wrap: anywhere;
  }
  .sub { margin: 2mm 0 0; font-size: 9pt; line-height: 1.3; color: #333333; overflow-wrap: anywhere; }
  .qr { display: flex; flex-direction: column; align-items: center; }
  .qr svg { display: block; width: 78mm; height: 78mm; }
  .hint { margin: 2mm 0 0; font-size: 9pt; line-height: 1.3; color: #333333; text-align: center; }
  .link {
    margin: 0;
    max-width: 100%;
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 8pt;
    line-height: 1.35;
    text-align: center;
    overflow-wrap: anywhere;
    word-break: break-all;
  }
  @media screen {
    html, body { background: #e6e6e8; }
    .sheet { margin: 8mm auto; box-shadow: 0 0 3mm rgba(0, 0, 0, 0.18); }
  }
  @media print {
    html, body { background: #ffffff; }
    .sheet { margin: 0; box-shadow: none; }
  }
</style>
</head>
<body>
<main class="sheet">
  <div class="head">
    <h1 class="title">${escapeHtml(sessionName)}</h1>${subHtml}
  </div>
  <div class="qr">
    ${svg}
    <p class="hint">${escapeHtml(t('scan_the_code_to_open_the_album'))}</p>
  </div>
  <p class="link">${escapeHtml(shortLink)}</p>
</main>
</body>
</html>
`;
  return {
    html,
    filename: printSheetFileName(sessionName),
    code,
    url,
    shortLink,
    sessionName,
    shareTitle,
  };
}

export function buildPrintSheetHtml(input: PrintSheetInput): string {
  return buildPrintSheet(input).html;
}
