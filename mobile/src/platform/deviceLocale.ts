import { NativeModules } from 'react-native';

/**
 * Thẻ ngôn ngữ của thiết bị. Dùng Intl có sẵn của Hermes trước, rồi mới tới các
 * thuộc tính native có sẵn — không thêm module hay dependency nào.
 */
export function deviceLocaleTag(): string | null {
  try {
    if (typeof Intl !== 'undefined' && typeof Intl.DateTimeFormat === 'function') {
      const tag = Intl.DateTimeFormat().resolvedOptions().locale;
      if (tag) return tag;
    }
  } catch {
    // Hermes bản không có Intl: thử đường native.
  }
  try {
    const modules = NativeModules as {
      SettingsManager?: { settings?: { AppleLocale?: string; AppleLanguages?: string[] } };
      I18nManager?: { localeIdentifier?: string };
    };
    const settings = modules.SettingsManager?.settings;
    const apple = settings?.AppleLocale || settings?.AppleLanguages?.[0];
    if (typeof apple === 'string' && apple) return apple;
  } catch {
    // Module không có trên nền tảng này.
  }
  try {
    const modules = NativeModules as { I18nManager?: { localeIdentifier?: string } };
    const id = modules.I18nManager?.localeIdentifier;
    if (typeof id === 'string' && id) return id;
  } catch {
    // Bỏ qua, dùng mặc định tiếng Việt.
  }
  return null;
}
