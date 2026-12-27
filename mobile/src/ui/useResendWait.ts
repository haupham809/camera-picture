import { useEffect, useState } from 'react';
import { resendWait } from '../state/recovery';

/** Đếm ngược tới lúc được gửi lại mã. Gọi `restart` mỗi khi vừa gửi. */
export function useResendWait(): { wait: number; restart: () => void } {
  const [sentAt, setSentAt] = useState<number | null>(null);
  const [now, setNow] = useState(0);
  const wait = resendWait(sentAt, now);
  useEffect(() => {
    if (wait <= 0) return;
    const t = setTimeout(() => setNow(Date.now()), 1000);
    return () => clearTimeout(t);
  }, [wait, now]);
  return {
    wait,
    restart: () => {
      const at = Date.now();
      setSentAt(at);
      setNow(at);
    },
  };
}
