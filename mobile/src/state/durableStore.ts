import { t } from '../i18n';
/**
 * Kho ghi hàng đợi xuống đĩa.
 *
 * Tách khỏi hệ điều hành để logic hàng đợi kiểm thử được trong Node:
 * bản iOS dùng `ios/ImageExport` (thư mục Application Support của app),
 * bản xem trước dùng `localStorage`, test dùng bộ nhớ có chèn lỗi.
 * File ở đây KHÔNG giữ token/phiên hay byte ảnh — chỉ metadata và đường dẫn file.
 */

export interface QueueStorage {
  /** Trả `null` khi chưa có file. */
  read(name: string): Promise<string | null>;
  /**
   * Ghi ĐÈ NGUYÊN TỬ (file tạm rồi đổi tên). App bị tắt giữa chừng không được
   * để lại bản ghi nửa vời: đọc phải thấy bản cũ hoặc bản mới trọn vẹn.
   */
  write(name: string, data: string): Promise<void>;
  remove(name: string): Promise<void>;
  /** Tên các file bắt đầu bằng `prefix`, các thư mục con ngăn bằng `/`. */
  list(prefix: string): Promise<string[]>;
}

/** Giới hạn mặc định cho một file hàng đợi. Vượt thì báo lỗi, không ghi file dở. */
export const DEFAULT_MAX_RECORD_BYTES = 4 * 1024 * 1024;

export type StorageWarningKind = 'corrupt' | 'too_large' | 'read_failed' | 'write_failed';

export interface StorageWarning {
  readonly kind: StorageWarningKind;
  readonly name: string;
  readonly message: string;
}

export type StorageWarningHandler = (warning: StorageWarning) => void;

/** Bộ nhớ trong RAM dùng cho test; cùng hợp đồng với bản file. */
export function memoryQueueStorage(files = new Map<string, string>()): QueueStorage & {
  files: Map<string, string>;
} {
  return {
    files,
    async read(name) {
      return files.get(name) ?? null;
    },
    async write(name, data) {
      files.set(name, data);
    },
    async remove(name) {
      files.delete(name);
    },
    async list(prefix) {
      return [...files.keys()].filter(k => k.startsWith(prefix)).sort();
    },
  };
}

/**
 * Tên file an toàn: mỗi đoạn chỉ còn ký tự không cần escape, nên `userId` hay
 * `sessionId` có dấu `/`, `..` cũng không thể trỏ ra ngoài thư mục của hàng đợi.
 */
function segment(raw: string): string {
  if (/^[A-Za-z0-9_-]+$/.test(raw)) return raw;
  const encoded = encodeURIComponent(raw);
  let out = '';
  for (let i = 0; i < encoded.length; i++) {
    const c = encoded[i]!;
    if (c === '%') {
      out += encoded.slice(i, i + 3);
      i += 2;
    } else if (/[A-Za-z0-9_-]/.test(c)) out += c;
    else out += `%${c.charCodeAt(0).toString(16).toUpperCase().padStart(2, '0')}`;
  }
  return out;
}

/** Tên file hàng đợi của MỘT tài khoản, tách hẳn theo `accountId`. */
export function recordName(accountId: string, kind: 'edits' | 'uploads', sessionId: string): string {
  return `u/${segment(accountId)}/${kind}/${segment(sessionId)}.json`;
}

/** Byte UTF-8 thật, không dựa vào `Blob`/`TextEncoder` (không có trên mọi engine RN). */
function utf8Bytes(text: string): number {
  let n = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text.charCodeAt(i);
    if (c < 0x80) n += 1;
    else if (c < 0x800) n += 2;
    else if (c >= 0xd800 && c <= 0xdbff && i + 1 < text.length) {
      const d = text.charCodeAt(i + 1);
      if (d >= 0xdc00 && d <= 0xdfff) {
        n += 4;
        i++;
      } else n += 3;
    } else n += 3;
  }
  return n;
}

export interface DurableRecordsOptions {
  maxBytes?: number;
  onWarning?: StorageWarningHandler;
}

/**
 * Đọc/ghi JSON có kiểm tra. File hỏng hoặc quá lớn bị bỏ kèm cảnh báo thay vì
 * ném vào giữa đường đồng bộ — một bản ghi hỏng không được làm app kẹt.
 */
export class DurableRecords {
  private readonly maxBytes: number;
  private readonly warn: StorageWarningHandler;
  private lastWarningKey = '';

  constructor(
    private readonly storage: QueueStorage,
    opts: DurableRecordsOptions = {},
  ) {
    this.maxBytes = Math.max(1024, opts.maxBytes ?? DEFAULT_MAX_RECORD_BYTES);
    this.warn =
      opts.onWarning ??
      (w => {
        if (typeof console !== 'undefined') console.warn(t('queue_p0', { p0: w.message }));
      });
  }

  emit(warning: StorageWarning): void {
    const key = `${warning.kind}:${warning.name}:${warning.message}`;
    // Đĩa đầy sẽ hỏng mọi lần ghi liên tiếp; đừng dội cùng một cảnh báo trăm lần.
    if (key === this.lastWarningKey) return;
    this.lastWarningKey = key;
    this.warn(warning);
  }

  async read<T>(name: string, validate: (raw: unknown) => T | null): Promise<T | null> {
    let text: string | null;
    try {
      text = await this.storage.read(name);
    } catch (e) {
      this.emit({
        kind: 'read_failed',
        name,
        message: t('could_not_read_the_saved_queue_p0', { p0: shortError(e) }),
      });
      return null;
    }
    if (text === null) return null;
    if (utf8Bytes(text) > this.maxBytes) {
      this.emit({
        kind: 'too_large',
        name,
        message: t('queue_record_exceeded_the_size_limit_and_was_dro'),
      });
      await this.removeQuietly(name);
      return null;
    }
    let raw: unknown;
    try {
      raw = JSON.parse(text);
    } catch {
      this.emit({
        kind: 'corrupt',
        name,
        message: t('queue_record_was_corrupt_not_valid_json_and_was'),
      });
      await this.removeQuietly(name);
      return null;
    }
    let value: T | null;
    try {
      value = validate(raw);
    } catch {
      value = null;
    }
    if (value === null) {
      this.emit({
        kind: 'corrupt',
        name,
        message: t('queue_record_had_the_wrong_format_and_was_droppe'),
      });
      await this.removeQuietly(name);
    }
    return value;
  }

  /** Trả `false` (đã báo cảnh báo) nếu không ghi được; file cũ còn nguyên. */
  async write(name: string, value: unknown): Promise<boolean> {
    let text: string;
    try {
      text = JSON.stringify(value);
    } catch (e) {
      this.emit({
        kind: 'write_failed',
        name,
        message: t('could_not_serialize_the_queue_p0', { p0: shortError(e) }),
      });
      return false;
    }
    if (utf8Bytes(text) > this.maxBytes) {
      this.emit({
        kind: 'too_large',
        name,
        message: t('queue_exceeded_the_size_limit_so_the_new_record'),
      });
      return false;
    }
    try {
      await this.storage.write(name, text);
    } catch (e) {
      this.emit({
        kind: 'write_failed',
        name,
        message: t('could_not_write_the_queue_to_disk_p0_the_queue_i', { p0: shortError(e) }),
      });
      return false;
    }
    this.lastWarningKey = '';
    return true;
  }

  async remove(name: string): Promise<boolean> {
    try {
      await this.storage.remove(name);
      return true;
    } catch (e) {
      this.emit({
        kind: 'write_failed',
        name,
        message: t('could_not_delete_the_completed_queue_record_p0', { p0: shortError(e) }),
      });
      return false;
    }
  }

  private async removeQuietly(name: string): Promise<void> {
    try {
      if (name !== '') await this.storage.remove(name);
    } catch {
      // Bản ghi hỏng đã bị bỏ khỏi luồng xử lý; lần dọn sau sẽ thử lại.
    }
  }
}

function shortError(e: unknown): string {
  const msg = e instanceof Error ? e.message : String(e);
  return msg.length > 120 ? `${msg.slice(0, 117)}...` : msg;
}

/** Kiểm tra cấu trúc tối thiểu để dữ liệu đĩa không làm logic rơi vào trạng thái lạ. */
export function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v);
}
export function isStr(v: unknown): v is string {
  return typeof v === 'string';
}
export function isNum(v: unknown): v is number {
  return typeof v === 'number' && Number.isFinite(v);
}
export function isBool(v: unknown): v is boolean {
  return typeof v === 'boolean';
}
