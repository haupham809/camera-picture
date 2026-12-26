import type { PeriodUnit, PurchaseAdapter, PurchaseReceipt, StoreOffer } from '../account/types';
import { UserError } from '../state/messages';

interface NativeReceipt {
  id: string;
  jws: string;
}

/** Phần JavaScript thấy của ios/Store. */
export interface StoreModule {
  offers(
    ids: readonly string[],
  ): Promise<{ id: string; priceLabel: string; periodUnit: string; periodCount: number }[]>;
  purchase(
    productId: string,
    accountId: string,
  ): Promise<{ status: 'bought'; receipt: NativeReceipt } | { status: 'pending' | 'cancelled' }>;
  unfinished(): Promise<NativeReceipt[]>;
  entitlements(): Promise<NativeReceipt[]>;
  sync(): Promise<boolean>;
  finish(transactionId: string): Promise<void>;
  manageSubscriptions(): Promise<void>;
}

/** Tên sự kiện native. Phải khớp `supportedEvents()` trong StoreModule.swift. */
export const STORE_EVENT_NAME = 'purchasesChanged';

const UNITS: readonly string[] = ['day', 'week', 'month', 'year'] satisfies PeriodUnit[];

/** Không import `react-native`, nên chạy được trong Node. Phần nối nằm ở purchases.ts. */
export function createStoreAdapter(
  store: StoreModule,
  subscribe: (listener: () => void) => () => void,
): PurchaseAdapter {
  const receipt = (r: NativeReceipt): PurchaseReceipt => ({
    platform: 'apple',
    receipt: r.jws,
    finish: () => store.finish(r.id),
  });

  return {
    offers: ids =>
      shown(async () =>
        (await store.offers(ids)).flatMap((o): StoreOffer[] =>
          // Không đọc được giá hoặc chu kỳ thì không bán: màn hình phải ghi đủ cả hai
          // trước khi người dùng bấm mua.
          o.priceLabel && UNITS.includes(o.periodUnit) && o.periodCount > 0
            ? [
                {
                  id: o.id,
                  priceLabel: o.priceLabel,
                  period: { unit: o.periodUnit as PeriodUnit, count: o.periodCount },
                },
              ]
            : [],
        ),
      ),
    purchase: (productId, accountId) =>
      shown(async () => {
        const res = await store.purchase(productId, accountId);
        if (res.status === 'bought') return receipt(res.receipt);
        return res.status === 'pending' ? 'pending' : null;
      }),
    unfinished: async () => (await store.unfinished()).map(receipt),
    entitlements: async () => (await store.entitlements()).map(receipt),
    sync: () => shown(() => store.sync()),
    manage: () => shown(() => store.manageSubscriptions()),
    subscribe,
  };
}

/** Đổi lỗi native thành câu cho người dùng; câu của StoreKit theo ngôn ngữ máy và khó hiểu. */
async function shown<T>(work: () => Promise<T>): Promise<T> {
  try {
    return await work();
  } catch (e) {
    const { code, message } = e as { code?: string; message?: string };
    switch (code) {
      case 'store':
        throw new UserError(message || 'App Store báo lỗi.');
      case 'store_network':
        throw new UserError('Không kết nối được App Store. Kiểm tra mạng rồi thử lại.');
      case 'store_not_allowed':
        throw new UserError('Thiết bị này đang chặn mua trong ứng dụng. Kiểm tra mục Thời gian sử dụng trong Cài đặt.');
      default:
        throw new UserError('App Store chưa thực hiện được. Hãy thử lại sau ít phút.');
    }
  }
}
