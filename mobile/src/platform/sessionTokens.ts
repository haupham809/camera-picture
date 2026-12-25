import { NativeModules } from 'react-native';
import { memoryTokenStore, persistentTokenStore, type PersistentTokenStore, type TokenStore } from '../api/client';

/** Phần JavaScript thấy của ios/SecureStore. */
export interface SecureStoreModule {
  read(): Promise<string | null>;
  write(value: string): Promise<void>;
  clear(): Promise<void>;
}

/**
 * Nơi giữ phiên đăng nhập trên máy thật.
 *
 * Thiếu module native (Android chưa có, hoặc iOS quên thêm file vào Xcode) thì quay về
 * RAM: người dùng phải đăng nhập lại mỗi lần mở app. KHÔNG rơi về AsyncStorage hay file
 * thường: token ở đó không được mã hoá.
 */
export function createSessionTokens(
  secure: SecureStoreModule | null | undefined = NativeModules.SecureStore as SecureStoreModule | undefined,
): TokenStore | PersistentTokenStore {
  return secure ? persistentTokenStore(secure) : memoryTokenStore();
}
