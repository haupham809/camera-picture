import { NativeModules } from 'react-native';
import type { QueueStorage } from '../state/durableStore';

/** Phần JavaScript thấy của hàng đợi trong ios/ImageExport. */
interface QueueFilesModule {
  queueRead?(name: string): Promise<string | null>;
  queueWrite?(name: string, data: string): Promise<void>;
  queueRemove?(name: string): Promise<void>;
  queueList?(prefix: string): Promise<string[]>;
}

/**
 * Hàng đợi ghi vào thư mục Application Support của app (bản iOS).
 *
 * Thiếu module (Android phase 1, hoặc bản build cũ) thì trả `null` — hàng đợi
 * quay về RAM thay vì làm app hỏng. File ở đây không chứa token hay byte ảnh.
 */
export function createQueueStorage(
  mod: QueueFilesModule | null | undefined = NativeModules.ImageExport as QueueFilesModule | undefined,
): QueueStorage | null {
  if (!mod?.queueRead || !mod.queueWrite || !mod.queueRemove || !mod.queueList) return null;
  return {
    read: name => mod.queueRead!(name),
    write: (name, data) => mod.queueWrite!(name, data),
    remove: name => mod.queueRemove!(name),
    list: prefix => mod.queueList!(prefix),
  };
}

export const platformQueueStorage: QueueStorage | null = createQueueStorage();
