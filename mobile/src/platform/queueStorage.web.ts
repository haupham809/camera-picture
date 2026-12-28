import type { QueueStorage } from '../state/durableStore';

const PREFIX = 'hfoto.queue:';

/**
 * Bản xem trước trên trình duyệt: `localStorage` chỉ để thử luồng tắt/mở lại
 * trang. Không phải kho bền của sản phẩm — trên máy thật là Application Support.
 */
export function createQueueStorage(store: Storage | null = browserStorage()): QueueStorage | null {
  if (!store) return null;
  return {
    async read(name) {
      return store.getItem(PREFIX + name);
    },
    async write(name, data) {
      // setItem ghi trọn giá trị hoặc ném (quota), không để lại nửa vời.
      store.setItem(PREFIX + name, data);
    },
    async remove(name) {
      store.removeItem(PREFIX + name);
    },
    async list(prefix) {
      const out: string[] = [];
      for (let i = 0; i < store.length; i++) {
        const key = store.key(i);
        if (key?.startsWith(PREFIX)) {
          const name = key.slice(PREFIX.length);
          if (name.startsWith(prefix)) out.push(name);
        }
      }
      return out.sort();
    },
  };
}

function browserStorage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

export const platformQueueStorage: QueueStorage | null = createQueueStorage();
