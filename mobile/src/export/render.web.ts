import type { RenderedImage } from './deviceExport';

/** Trình duyệt chỉ xấp xỉ màu bằng CSS; xuất file từ đó là giao ảnh sai màu. */
export function renderGraded(): Promise<RenderedImage> {
  return Promise.reject(new Error('chỉ xuất ảnh được trên máy thật'));
}
