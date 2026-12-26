import { NativeModules } from 'react-native';
import { createOidcAdapter, type SignInModule } from '../account/nativeSignIn';

/** Đăng nhập Apple/Google trên máy thật. `null` khi bản build không có module này. */
export const nativeOidc = createOidcAdapter(
  (NativeModules as { SignIn?: SignInModule }).SignIn,
);
