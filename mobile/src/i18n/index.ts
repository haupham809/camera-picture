import { en } from './en';
import { vi } from './vi';

export type Locale = 'vi' | 'en';
export type MessageKey = keyof typeof vi;
export type MessageParams = Record<string, string | number>;

/** Nơi lưu lựa chọn ngôn ngữ (cùng kho file Application Support / localStorage, khác hàng đợi đồng bộ). */
export interface LanguageStore {
  read(name: string): Promise<string | null>;
  write(name: string, data: string): Promise<void>;
}

/** Tên file lựa chọn ngôn ngữ; không nằm trong hàng đợi đồng bộ và không gửi lên server. */
export const LANGUAGE_FILE = 'settings/language';

const dictionaries: Record<Locale, Record<MessageKey, string>> = { vi, en };

let current: Locale = 'vi';
const listeners = new Set<() => void>();

export function getLocale(): Locale {
  return current;
}

/** Thẻ BCP 47 để định dạng ngày/số theo ngôn ngữ đang chọn. */
export function localeTag(): string {
  return current === 'en' ? 'en-US' : 'vi-VN';
}

export function setLocale(next: Locale): void {
  if (next !== 'vi' && next !== 'en') return;
  if (next === current) return;
  current = next;
  for (const listener of listeners) listener();
}

export function subscribeLocale(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Chỉ nhận các thẻ bắt đầu bằng vi hoặc en (vi-VN, en_US…), còn lại là null. */
export function normalizeLocaleTag(tag: string | null | undefined): Locale | null {
  if (!tag) return null;
  const primary = tag.trim().toLowerCase().split(/[-_]/)[0];
  if (primary === 'vi') return 'vi';
  if (primary === 'en') return 'en';
  return null;
}

/** Ngôn ngữ theo máy: nhận ra vi/en thì dùng, không nhận ra thì mặc định tiếng Việt. */
export function detectLocale(deviceTag: string | null | undefined): Locale {
  return normalizeLocaleTag(deviceTag) ?? 'vi';
}

/** Lựa chọn đã lưu thắng ngôn ngữ máy; không có lựa chọn thì theo máy rồi mới tới mặc định. */
export function resolveLocale(
  stored: string | null | undefined,
  deviceTag: string | null | undefined,
): Locale {
  return normalizeLocaleTag(stored) ?? normalizeLocaleTag(deviceTag) ?? 'vi';
}

/**
 * Lấy câu đã dịch theo ngôn ngữ hiện tại. Tham số thay theo dạng `{ten}`; thiếu tham
 * số thì giữ nguyên chỗ trống thay vì in `undefined` hay nối chuỗi lỗi.
 */
export function t(key: MessageKey, params?: MessageParams): string {
  const table = dictionaries[current] ?? vi;
  const template: string = table[key] ?? vi[key] ?? key;
  if (!params) return template;
  return template.replace(/\{([A-Za-z0-9_]+)\}/g, (match, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match,
  );
}

export async function loadStoredLocale(store: LanguageStore | null | undefined): Promise<Locale | null> {
  if (!store) return null;
  try {
    return normalizeLocaleTag(await store.read(LANGUAGE_FILE));
  } catch {
    return null;
  }
}

export async function storeLocale(
  store: LanguageStore | null | undefined,
  locale: Locale,
): Promise<void> {
  if (!store) return;
  try {
    await store.write(LANGUAGE_FILE, locale);
  } catch {
    // Không lưu được thì vẫn đổi trong phiên này; lần mở sau theo ngôn ngữ máy.
  }
}
