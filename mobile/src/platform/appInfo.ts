import { NativeModules } from 'react-native';

/** Phần JavaScript thấy của ios/AppInfo. */
interface AppInfoModule {
  getConstants?(): { apiBaseUrl?: string; version?: string; build?: string };
}

export interface AppInfo {
  /** Vắng khi bản build không khai; App tự dùng địa chỉ dev. */
  apiBaseUrl?: string;
  /** "1.0 (1)": đủ để người dùng đọc lại khi cần hỗ trợ. */
  version?: string;
}

export function readAppInfo(
  native: AppInfoModule | undefined = NativeModules.AppInfo as AppInfoModule | undefined,
): AppInfo {
  const c = native?.getConstants?.() ?? {};
  return {
    apiBaseUrl: c.apiBaseUrl || undefined,
    version: c.version ? (c.build ? `${c.version} (${c.build})` : c.version) : undefined,
  };
}
