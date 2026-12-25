import { createContext, useContext, useEffect, useState } from 'react';
import { isAssetUri, type PreviewUrls } from '../state/previewUrls';

/**
 * Nguồn đổi `asset://` ra URL tải.
 *
 * Đi qua context thay vì props vì chỗ duy nhất biết một ô ảnh có đang hiện hay
 * không là chính ô ảnh đó. Đổi URL ở App nghĩa là xin URL cho cả buổi chụp.
 */
export const PreviewUrlsContext = createContext<PreviewUrls | null>(null);

export interface DisplayUri {
  uri: string | null;
  missing: boolean;
  /** Thiếu ảnh vì cần liên kết lại nơi lưu trữ, không phải vì ảnh không còn. */
  unlinked?: boolean;
}

export function useDisplayUri(uri: string): DisplayUri {
  const urls = useContext(PreviewUrlsContext);
  const remote = isAssetUri(uri);
  const [resolved, setResolved] = useState<{ from: string; url: string | null } | null>(null);

  useEffect(() => {
    if (!remote || !urls) return;
    let cancelled = false;
    void urls.resolve(uri).then(url => {
      if (!cancelled) setResolved({ from: uri, url });
    });
    return () => {
      cancelled = true;
    };
  }, [uri, remote, urls]);

  if (!uri) return { uri: null, missing: true };
  if (!remote) return { uri, missing: false };
  if (!urls) return { uri: null, missing: true };
  // `from` chặn việc hiện ảnh của địa chỉ CŨ trong lúc chờ địa chỉ mới.
  if (resolved?.from === uri) {
    const missing = resolved.url === null;
    return { uri: resolved.url, missing, unlinked: missing && urls.needsRelink(uri) };
  }
  return { uri: urls.peek(uri) ?? null, missing: false };
}
