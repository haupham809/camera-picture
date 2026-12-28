import { t } from '../../i18n';
import type { CSSProperties } from 'react';
import { qrPathData, QR_QUIET_ZONE } from './qrSvg';
import type { QrViewProps } from './QrViewProps';

/**
 * Bản xem trước trên trình duyệt: SVG thật dựng bằng phần tử React, không dùng
 * `innerHTML` nên không vướng Trusted Types/CSP.
 */
export function QrView({ code, size, quiet = QR_QUIET_ZONE }: QrViewProps) {
  const total = code.size + quiet * 2;
  const style: CSSProperties = {
    display: 'block',
    width: size,
    height: size,
    backgroundColor: '#ffffff',
  };
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox={`0 0 ${total} ${total}`}
      width={size}
      height={size}
      shapeRendering="crispEdges"
      role="img"
      aria-label={t('album_link_qr_code')}
      style={style}
    >
      <rect width={total} height={total} fill="#ffffff" />
      <path d={qrPathData(code, { quiet })} fill="#000000" />
    </svg>
  );
}
