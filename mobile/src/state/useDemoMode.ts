import { useCallback, useEffect, useState } from 'react';
import type { DemoMode } from '../capture';

export interface DemoSwitch {
  on: boolean;
  /** Ném lỗi khi hỏng. */
  set: (on: boolean) => Promise<void>;
}

/** `null` khi nền tảng không có máy ảnh giả, hoặc chưa đọc được trạng thái. */
export function useDemoMode(mode: DemoMode | null): DemoSwitch | null {
  const [on, setOn] = useState<boolean | null>(null);
  useEffect(() => {
    let cancelled = false;
    mode?.get().then(
      v => !cancelled && setOn(v),
      () => {},
    );
    return () => {
      cancelled = true;
    };
  }, [mode]);
  const set = useCallback(
    async (next: boolean) => {
      await mode?.set(next);
      setOn(next);
    },
    [mode],
  );
  return on === null ? null : { on, set };
}
