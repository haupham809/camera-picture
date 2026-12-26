import { NativeEventEmitter, NativeModules } from 'react-native';
import type { PurchaseAdapter } from '../account/types';
import { createStoreAdapter, STORE_EVENT_NAME, type StoreModule } from './storeAdapter';

/** `null` khi bản dựng không có module (Android, hoặc iOS chưa chạy `pod install`). */
export function createPurchases(): PurchaseAdapter | null {
  const native = NativeModules.Store as
    | (StoreModule & ConstructorParameters<typeof NativeEventEmitter>[0])
    | undefined;
  if (!native) return null;
  const events = new NativeEventEmitter(native);
  return createStoreAdapter(native, listener => {
    const sub = events.addListener(STORE_EVENT_NAME, listener);
    return () => sub.remove();
  });
}
