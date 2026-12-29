import { t } from '../../i18n';
/** Diễn giải kết quả phân tích từ máy chủ thành thứ hiển thị được. */

import type { BurstGroup, ImageAnalysis } from '../api';

export type FlagTone = 'warning' | 'neutral';

const FLAG_TEXT: Record<string, string> = {
  get blurry() { return t('may_be_blurry'); },
  get overexposed() { return t('may_be_blown_out'); },
  get underexposed() { return t('may_be_underexposed'); },
};

/** Luôn là "có thể": ngưỡng của máy chủ là kinh nghiệm, chưa hiệu chỉnh trên buổi
 *  chụp thật. Cờ lạ từ server mới hơn thì bỏ qua thay vì hiện mã nội bộ. */
export function flagLabels(flags: readonly string[]): string[] {
  return flags.flatMap(f => (FLAG_TEXT[f] ? [FLAG_TEXT[f]] : []));
}

export function flaggedImages(images: readonly ImageAnalysis[]): ImageAnalysis[] {
  return images.filter(i => flagLabels(i.flags).length > 0);
}

export interface CullState {
  flagged: boolean;
  rejected: boolean;
  rating: number;
}

/**
 * Các tấm sẽ bị loại nếu người dùng đồng ý giữ `keepId`.
 *
 * Bỏ qua ảnh người dùng ĐÃ gắn cờ hoặc chấm sao: quyết định của người luôn thắng
 * gợi ý của máy, kể cả khi chính họ bấm nút áp dụng gợi ý — họ có thể không nhớ
 * tấm thứ bảy trong loạt đã được khách chọn.
 */
export function rejectable(
  group: Pick<BurstGroup, 'imageIds'>,
  keepId: string,
  stateOf: (id: string) => CullState | undefined,
): string[] {
  return group.imageIds.filter(id => {
    if (id === keepId) return false;
    const st = stateOf(id);
    return !!st && !st.flagged && !st.rejected && st.rating === 0;
  });
}
