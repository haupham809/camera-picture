import { useCallback, useEffect, useRef, useState } from 'react';
import { errorText } from '../state/messages';

type Context = Parameters<typeof errorText>[1];

/**
 * Chạy một thao tác mạng từ nút bấm: khoá nút trong lúc chờ, hiện lỗi khi hỏng.
 *
 * Tồn tại vì `onPress={() => void save()}` nuốt lỗi: thao tác hỏng, nút im lặng,
 * và người dùng tưởng đã lưu.
 */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Khoá bằng ref: hai lần chạm trong cùng một khung hình đều thấy `busy` cũ.
  const running = useRef(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  /** Trả `true` khi thành công. */
  const run = useCallback(async (fn: () => Promise<unknown>, context?: Context) => {
    if (running.current) return false;
    running.current = true;
    setBusy(true);
    setError(null);
    try {
      await fn();
      return true;
    } catch (e) {
      if (mounted.current) setError(errorText(e, context));
      return false;
    } finally {
      running.current = false;
      if (mounted.current) setBusy(false);
    }
  }, []);

  return { busy, error, setError, run };
}
