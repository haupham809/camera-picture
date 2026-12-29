import { t } from '../../i18n';
import { QR_QUIET_ZONE, type QrCode } from './qr';

export { QR_QUIET_ZONE };

export interface QrPathOptions {
  quiet?: number;
  /** Đổi đơn vị toạ độ (ví dụ pixel khi vẽ bằng Skia); mặc định 1 = module. */
  scale?: number;
}

/**
 * Đường SVG của các ô đen, một hình chữ nhật 1×1 cho mỗi module.
 *
 * Giữ toạ độ theo module (kèm vùng yên) để SVG dùng viewBox và Skia tự scale; mỗi
 * module là một lệnh `M x y h1v1h-1z` nên test cũng đọc lại được từ chuỗi SVG mà
 * không cần biết gì về bộ mã hoá.
 */
export function qrPathData(code: QrCode, opts: QrPathOptions = {}): string {
  const quiet = opts.quiet ?? QR_QUIET_ZONE;
  const scale = opts.scale ?? 1;
  const parts: string[] = [];
  for (let row = 0; row < code.size; row++) {
    const cells = code.modules[row]!;
    for (let col = 0; col < cells.length; col++) {
      if (!cells[col]) continue;
      const x = (quiet + col) * scale;
      const y = (quiet + row) * scale;
      parts.push(`M${x} ${y}h${scale}v${scale}h-${scale}z`);
    }
  }
  return parts.join('');
}

/** Cạnh viewBox: số module cộng vùng yên hai bên. */
export function qrViewBoxSize(code: QrCode, quiet: number = QR_QUIET_ZONE): number {
  return code.size + quiet * 2;
}

function escapeXml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export interface QrSvgOptions {
  quiet?: number;
  /** Kích thước CSS/SVG, ví dụ `78mm`; vắng thì chỉ có viewBox. */
  width?: string;
  height?: string;
  label?: string;
}

/** Chuỗi SVG độc lập của mã QR, nền trắng, vùng yên mặc định 4 module. */
export function qrSvg(code: QrCode, opts: QrSvgOptions = {}): string {
  const quiet = opts.quiet ?? QR_QUIET_ZONE;
  const box = qrViewBoxSize(code, quiet);
  const label = escapeXml(opts.label ?? t('album_link_qr_code'));
  const dims =
    opts.width && opts.height ? ` width="${escapeXml(opts.width)}" height="${escapeXml(opts.height)}"` : '';
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${box} ${box}"${dims}` +
    ` shape-rendering="crispEdges" role="img" aria-label="${label}">` +
    `<rect width="${box}" height="${box}" fill="#ffffff"/>` +
    `<path d="${qrPathData(code, { quiet })}" fill="#000000"/></svg>`
  );
}
