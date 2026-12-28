import { Canvas, Fill, Group, Path } from '@shopify/react-native-skia';
import { qrPathData, QR_QUIET_ZONE } from './qrSvg';
import type { QrViewProps } from './QrViewProps';

/**
 * Vẽ mã QR bằng Skia trên máy thật: một path duy nhất thay vì hàng nghìn `View`
 * (lưới View nặng và giật khi SharePanel vẽ lại). Bản trình duyệt ở QrView.web.tsx.
 */
export function QrView({ code, size, quiet = QR_QUIET_ZONE }: QrViewProps) {
  const total = code.size + quiet * 2;
  const scale = size / total;
  return (
    <Canvas style={{ width: size, height: size }}>
      <Fill color="#ffffff" />
      <Group transform={[{ scale }]}>
        <Path path={qrPathData(code, { quiet })} color="#000000" />
      </Group>
    </Canvas>
  );
}
