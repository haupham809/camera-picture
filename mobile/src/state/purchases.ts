import type { ApiClient } from '../api/client';
import type { PurchaseAdapter, PurchaseReceipt } from '../account/types';

/**
 * Đổi hoá đơn lấy dung lượng rồi mới đóng giao dịch.
 *
 * Thứ tự này là cả ý nghĩa của hàm: đóng trước mà server hỏng thì người dùng mất
 * tiền và cửa hàng không bao giờ giao lại giao dịch.
 */
export async function redeemReceipt(client: ApiClient, receipt: PurchaseReceipt): Promise<void> {
  await client.redeemPurchase(receipt.platform, receipt.receipt);
  // Dung lượng đã được cấp. `finish` hỏng thì cửa hàng giao lại lần sau và server
  // nhận trùng; báo lỗi ở đây chỉ khiến người dùng tưởng mua không thành.
  await receipt.finish().catch(() => {});
}

/** Trả `false` khi người dùng tự huỷ. */
export async function buyStorage(
  client: ApiClient,
  adapter: PurchaseAdapter,
  productId: string,
): Promise<boolean> {
  const receipt = await adapter.purchase(productId);
  if (!receipt) return false;
  await redeemReceipt(client, receipt);
  return true;
}

/** Hoàn tất các giao dịch đã trả tiền mà chưa được cấp dung lượng. */
export async function restorePurchases(
  client: ApiClient,
  adapter: PurchaseAdapter,
): Promise<number> {
  const receipts = await adapter.unfinished();
  for (const r of receipts) await redeemReceipt(client, r);
  return receipts.length;
}
