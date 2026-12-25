import type { PreviewFiles } from '../state/previewUrls';

/** Trình duyệt không có cầu JS: blob nằm trong bộ nhớ của trình duyệt, JS chỉ cầm địa chỉ. */
export const previewFiles: PreviewFiles | null = {
  async download(url, headers) {
    const res = await fetch(url, { headers });
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return URL.createObjectURL(await res.blob());
  },
  async remove(uri) {
    URL.revokeObjectURL(uri);
  },
};
