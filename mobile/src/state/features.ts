import { toApiError, type ApiError } from '../api/client';
import type { FeaturesApi } from '../features/api';

export type Feature = 'export' | 'culling' | 'shares';
/** Tính năng nào máy chủ báo là CHƯA BẬT. Vắng mặt nghĩa là dùng được, hoặc chưa biết. */
export type FeaturesOff = Partial<Record<Feature, true>>;

/** Không có thật. Tính năng đã bật trả 404 cho id này, tính năng chưa bật trả 501. */
const NOBODY = '00000000-0000-0000-0000-000000000000';

/**
 * Hỏi máy chủ đã bật những gì, để nút nói đúng ngay từ đầu.
 *
 * Mất mạng thì coi như bật: khoá nhầm một nút đang dùng được tệ hơn để người dùng
 * bấm rồi thấy lý do.
 */
export async function probeFeatures(
  api: Pick<FeaturesApi, 'getJob' | 'getCulling' | 'listShares'>,
): Promise<FeaturesOff> {
  const off = (p: Promise<unknown>) =>
    p.then(
      () => false,
      (e: unknown) => (toApiError(e) as ApiError).isNotConfigured,
    );
  const [exporting, culling, shares] = await Promise.all([
    off(api.getJob(NOBODY)),
    off(api.getCulling(NOBODY)),
    off(api.listShares(NOBODY)),
  ]);
  return {
    ...(exporting ? { export: true as const } : {}),
    ...(culling ? { culling: true as const } : {}),
    ...(shares ? { shares: true as const } : {}),
  };
}
