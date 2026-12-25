import { useMemo, useRef } from 'react';
import { PanResponder, type GestureResponderHandlers } from 'react-native';

export interface DragHandlers {
  onStart?: () => void;
  /** `dx` là quãng đã kéo kể từ lúc bắt đầu, tính bằng điểm. */
  onMove: (dx: number) => void;
  onEnd?: () => void;
}

/**
 * Kéo ngang, dùng chung cho slider chỉnh màu và vạch so sánh.
 *
 * Trả quãng kéo TƯƠNG ĐỐI thay vì toạ độ chạm: toạ độ chạm tính theo phần tử con
 * nằm dưới ngón tay hoặc theo cả màn hình, nên đặt slider lệch khỏi mép trái là
 * giá trị nhảy lung tung. Kéo tương đối còn cho phép nhích từng chút mà không bị
 * giật về chỗ vừa chạm.
 *
 * Chỉ nhận cử chỉ khi hướng kéo rõ là ngang: các slider nằm trong danh sách cuộn
 * dọc, giành cử chỉ ngay khi chạm thì cuộn trang là vô tình đổi màu ảnh.
 */
export function useHorizontalDrag(
  handlers: DragHandlers,
  opts: { claimOnTouch?: boolean } = {},
): GestureResponderHandlers {
  // PanResponder chỉ dựng một lần; đọc qua ref để luôn gọi đúng bản handler mới
  // nhất thay vì bản của lần render đầu tiên.
  const latest = useRef(handlers);
  latest.current = handlers;
  const claimOnTouch = opts.claimOnTouch ?? false;

  return useMemo(() => {
    const end = () => latest.current.onEnd?.();
    return PanResponder.create({
      onStartShouldSetPanResponder: () => claimOnTouch,
      onMoveShouldSetPanResponder: (_e, g) =>
        Math.abs(g.dx) > 3 && Math.abs(g.dx) > Math.abs(g.dy),
      onPanResponderGrant: () => latest.current.onStart?.(),
      onPanResponderMove: (_e, g) => latest.current.onMove(g.dx),
      onPanResponderRelease: end,
      onPanResponderTerminate: end,
      // Đang kéo thì không nhường cho ScrollView bên ngoài.
      onPanResponderTerminationRequest: () => false,
    }).panHandlers;
  }, [claimOnTouch]);
}

/**
 * Phím mũi tên cho phần tử dạng slider.
 *
 * `onKeyDown` chỉ có trên web nên kiểu của React Native không khai báo nó; trên
 * máy thật prop này bị bỏ qua, và trình đọc màn hình dùng `accessibilityActions`.
 */
export function arrowKeys(step: (direction: 1 | -1) => void): object {
  return {
    onKeyDown: (e: { key?: string; preventDefault?: () => void }) => {
      const dir =
        e.key === 'ArrowRight' || e.key === 'ArrowUp'
          ? 1
          : e.key === 'ArrowLeft' || e.key === 'ArrowDown'
            ? -1
            : 0;
      if (dir === 0) return;
      e.preventDefault?.();
      step(dir);
    },
  };
}
