import { t } from '../../i18n';
import { useRef, type ReactNode } from 'react';
import { PanResponder, StyleSheet, View, type StyleProp, type ViewStyle } from 'react-native';
import { dragCrop, layoutFrame, type Crop, type CropHandle, type FrameLayout } from '../../color/crop';
import { colors } from '../../ui/theme';

/** Kích thước vùng chạm của tay nắm (pixel). Lớn hơn hình vẽ để ngón tay dễ trúng. */
const HIT = 36;

type Nat = { w: number; h: number };
type Box = { width: number; height: number };

/**
 * Lớp phủ kéo khung cắt trong chế độ cắt & xoay.
 *
 * Khung cắt đứng yên trong hệ toạ độ ảnh đã xoay (cover vào hộp hiển thị), còn
 * nội dung ảnh bên dưới (GradedImage cropFrame) tự xoay và phóng to — nên thứ
 * nhìn thấy trong khung đúng là kết quả sẽ lưu.
 */
export function CropOverlay({
  crop,
  nat,
  box,
  onChange,
  onCommit,
}: {
  crop: Crop;
  /** Kích thước ảnh đã xoay đúng chiều (pixel). */
  nat: Nat;
  box: Box;
  /** `gesture` gom cả một lần kéo thành một bước hoàn tác. */
  onChange: (next: Crop, gesture: string | null) => void;
  onCommit: () => void;
}) {
  const layout = layoutFrame(crop, nat.w, nat.h, box.width, box.height);
  const f = layout.frame;
  const handles: { id: CropHandle; x: number; y: number }[] = [
    { id: 'nw', x: f.x, y: f.y },
    { id: 'n', x: f.x + f.w / 2, y: f.y },
    { id: 'ne', x: f.x + f.w, y: f.y },
    { id: 'e', x: f.x + f.w, y: f.y + f.h / 2 },
    { id: 'se', x: f.x + f.w, y: f.y + f.h },
    { id: 's', x: f.x + f.w / 2, y: f.y + f.h },
    { id: 'sw', x: f.x, y: f.y + f.h },
    { id: 'w', x: f.x, y: f.y + f.h / 2 },
  ];
  return (
    <View style={StyleSheet.absoluteFill} pointerEvents="box-none">
      {/* Che phần ngoài khung để mắt chỉ tập trung vào vùng giữ lại. */}
      <View pointerEvents="none" style={[s.mask, { left: 0, top: 0, width: box.width, height: Math.max(0, f.y) }]} />
      <View
        pointerEvents="none"
        style={[s.mask, { left: 0, top: f.y + f.h, width: box.width, height: Math.max(0, box.height - f.y - f.h) }]}
      />
      <View pointerEvents="none" style={[s.mask, { left: 0, top: f.y, width: Math.max(0, f.x), height: f.h }]} />
      <View
        pointerEvents="none"
        style={[s.mask, { left: f.x + f.w, top: f.y, width: Math.max(0, box.width - f.x - f.w), height: f.h }]}
      />

      {/* Kéo bên trong khung để dời cả khung. */}
      <DragArea
        handle="move"
        crop={crop}
        layout={layout}
        nat={nat}
        onChange={onChange}
        onCommit={onCommit}
        style={{ position: 'absolute', left: f.x, top: f.y, width: f.w, height: f.h }}
      >
        <View pointerEvents="none" style={s.border} />
        {/* Đường chia ba phần: ngắm bằng mắt, không tương tác. */}
        <View pointerEvents="none" style={[s.vline, { left: '33.333%' }]} />
        <View pointerEvents="none" style={[s.vline, { left: '66.666%' }]} />
        <View pointerEvents="none" style={[s.hline, { top: '33.333%' }]} />
        <View pointerEvents="none" style={[s.hline, { top: '66.666%' }]} />
      </DragArea>

      {handles.map(h => (
        <DragArea
          key={h.id}
          handle={h.id}
          crop={crop}
          layout={layout}
          nat={nat}
          onChange={onChange}
          onCommit={onCommit}
          style={[s.handleHit, { left: h.x - HIT / 2, top: h.y - HIT / 2 }]}
          a11y={t('drag_handle_p0', { p0: h.id })}
        >
          <View pointerEvents="none" style={s.knob} />
        </DragArea>
      ))}
    </View>
  );
}

/**
 * Một vùng kéo: bắt đầu thì chụp lại khung gốc và tỉ lệ hộp, mỗi lần di chuyển
 * áp quãng kéo luỹ kế lên khung gốc đó (không cộng dồn lên giá trị vừa đổi).
 */
function DragArea({
  handle,
  crop,
  layout,
  nat,
  onChange,
  onCommit,
  style,
  a11y,
  children,
}: {
  handle: CropHandle;
  crop: Crop;
  layout: FrameLayout;
  nat: Nat;
  onChange: (next: Crop, gesture: string | null) => void;
  onCommit: () => void;
  style?: StyleProp<ViewStyle>;
  a11y?: string;
  children?: ReactNode;
}) {
  const cb = useRef({ crop, layout, nat, onChange, onCommit });
  cb.current = { crop, layout, nat, onChange, onCommit };
  const start = useRef<{ crop: Crop; scale: number } | null>(null);
  const responder = useRef(
    PanResponder.create({
      onStartShouldSetPanResponder: () => true,
      onMoveShouldSetPanResponder: () => true,
      onPanResponderTerminationRequest: () => false,
      onPanResponderGrant: () => {
        start.current = { crop: cb.current.crop, scale: cb.current.layout.scale };
      },
      onPanResponderMove: (_e, g) => {
        const st = start.current;
        if (!st) return;
        const { nat: n, onChange: change } = cb.current;
        // Quãng kéo tính theo tỉ lệ hiển thị lúc bắt đầu, không theo layout đang đổi.
        const du = g.dx / (n.w * st.scale);
        const dv = g.dy / (n.h * st.scale);
        change(dragCrop(st.crop, handle, du, dv), `crop-${handle}`);
      },
      onPanResponderRelease: () => cb.current.onCommit(),
      onPanResponderTerminate: () => cb.current.onCommit(),
    }),
  ).current;
  return (
    <View
      {...responder.panHandlers}
      style={style}
      accessible={!!a11y}
      accessibilityRole={a11y ? 'adjustable' : undefined}
      accessibilityLabel={a11y}
    >
      {children}
    </View>
  );
}

const s = StyleSheet.create({
  mask: { position: 'absolute', backgroundColor: 'rgba(0,0,0,0.55)' },
  border: {
    ...StyleSheet.absoluteFillObject,
    borderWidth: 2,
    borderColor: colors.text,
  },
  vline: { position: 'absolute', top: 0, bottom: 0, width: 1, backgroundColor: 'rgba(255,255,255,0.35)' },
  hline: { position: 'absolute', left: 0, right: 0, height: 1, backgroundColor: 'rgba(255,255,255,0.35)' },
  handleHit: { position: 'absolute', width: HIT, height: HIT, alignItems: 'center', justifyContent: 'center' },
  knob: {
    width: 16,
    height: 16,
    borderRadius: 8,
    backgroundColor: colors.text,
    borderWidth: 3,
    borderColor: colors.canvas,
  },
});
