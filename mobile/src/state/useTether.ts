import { t } from '../i18n';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ApiClient } from '../api/client';
import { CaptureError, type CaptureItemRef, type CaptureSource } from '../capture/types';
import { TetherController, idleSnapshot, sameShot, type CardItem, type TetherSnapshot } from './tetherController';
import { createSessionLedger, type PutFile, type SessionLedger, type UploadClient } from './uploadQueue';
import type { QueueStorage } from './durableStore';

export interface UseTetherOptions {
  /** Thay cách đẩy file. Mặc định: fetch blob theo URI native. */
  putFile?: PutFile;
  /**
   * Ảnh mà server đã có preview, theo `clientId`. Không truyền thì sau khi khởi
   * động lại app, ảnh nhặt lại từ thẻ sẽ được tải lên lần nữa — vô hại nhưng phí
   * băng thông.
   */
  alreadyUploaded?: (clientId: string) => boolean;
  /** Hàng đợi ghi xuống đĩa; thiếu thì chỉ sống trong RAM. */
  storage?: QueueStorage | null;
  /** Tài khoản sở hữu hàng đợi. Đổi tài khoản không dùng lại sổ của người cũ. */
  accountId?: string | null;
}

export interface Tether extends TetherSnapshot {
  /** Nền tảng này có đường tether không. `false` trên Android phase 1. */
  available: boolean;
  /** Không hàm nào reject; lỗi đi ra qua `error`. */
  connect(id: string): Promise<void>;
  /** Nối tới địa chỉ nhập tay. Chỉ có nghĩa khi `manualAddress`. */
  connectAddress(address: string): Promise<void>;
  /** URI file nhật ký kết nối, hoặc null. Chỉ có nghĩa khi `debugLog`. */
  exportDebugLog(): Promise<string | null>;
  disconnect(): Promise<void>;
  retry(): void;
  triggerShutter(): Promise<void>;
  /** Ảnh đang nằm trên thẻ, để người dùng chọn. Hàm duy nhất ở đây có thể NÉM lỗi. */
  browseCard(): Promise<CardItem[]>;
  /** Nhập ảnh đã chọn; trả về số ảnh nhận mới. */
  importItems(ids: readonly string[]): number;
  /** Gọi sau khi đổi nơi lưu trữ mà buổi chụp vẫn đang mở. */
  storageChanged(): void;
}

/**
 * Chốt ở mức kiểu: `ApiClient` thật phải dùng được cho hàng đợi. Đổi chữ ký bên
 * client.ts thì chỗ này gãy lúc biên dịch thay vì lúc đang chụp.
 */
type AssertAssignable<T extends UploadClient> = T;
export type RealUploadClient = AssertAssignable<ApiClient>;

const IDLE = idleSnapshot();

/**
 * Gắn `TetherController` vào vòng đời React. Mọi logic nằm ở controller.
 *
 * `sessionId` null nghĩa là không có buổi chụp nào đang mở: máy ảnh được nhả ra.
 * Vì vậy phía gọi nên GIỮ sessionId khi người dùng mở xem một tấm ảnh trong buổi
 * chụp — ảnh vẫn phải chảy về trong lúc đó.
 */
export function useTether(
  source: CaptureSource | null,
  client: UploadClient | null,
  sessionId: string | null,
  opts: UseTetherOptions = {},
): Tether {
  const [view, setView] = useState<{ owner: TetherController; snapshot: TetherSnapshot } | null>(null);
  const controller = useRef<{ key: string; source: CaptureSource; it: TetherController } | null>(null);
  // Sổ của từng buổi sống lâu hơn controller: xem `SessionLedger`.
  const ledgers = useRef(new Map<string, SessionLedger>());
  const optsRef = useRef(opts);
  optsRef.current = opts;
  const accountId = opts.accountId ?? null;
  const storage = opts.storage ?? null;

  useEffect(() => {
    if (!source || !sessionId) return;

    const all = ledgers.current;
    const owner = accountId ?? '';
    const key = `${owner}\u0000${sessionId}`;
    let ledger = all.get(key);
    if (!ledger) all.set(key, (ledger = createSessionLedger()));

    const it: TetherController = new TetherController({
      source,
      client,
      sessionId,
      ledger,
      putFile: optsRef.current.putFile,
      alreadyUploaded: id => optsRef.current.alreadyUploaded?.(id) ?? false,
      storage,
      accountId,
      isForeign: (item: CaptureItemRef) => {
        for (const [id, other] of all) {
          if (!id.startsWith(`${owner}\u0000`) || id === key) continue;
          const e = other.entries.get(item.id);
          if (e && sameShot(e.item, item)) return true;
        }
        return false;
      },
      onChange: snapshot => setView({ owner: it, snapshot }),
    });
    controller.current = { key: sessionId, source, it };
    it.start();

    return () => {
      controller.current = null;
      it.dispose();
    };
  }, [source, client, sessionId, accountId, storage]);

  const connect = useCallback(async (id: string) => controller.current?.it.connect(id), []);
  const connectAddress = useCallback(async (address: string) => controller.current?.it.connectAddress(address), []);
  const exportDebugLog = useCallback(async () => (await controller.current?.it.exportDebugLog()) ?? null, []);
  const disconnect = useCallback(async () => controller.current?.it.disconnect(), []);
  const triggerShutter = useCallback(async () => controller.current?.it.triggerShutter(), []);
  const retry = useCallback(() => controller.current?.it.retry(), []);
  const browseCard = useCallback(async () => {
    const it = controller.current?.it;
    if (!it) throw new CaptureError('connectionLost', t('session_not_open'));
    return it.browseCard();
  }, []);
  const importItems = useCallback(
    (ids: readonly string[]) => controller.current?.it.importItems(ids) ?? 0,
    [],
  );
  const storageChanged = useCallback(() => controller.current?.it.storageChanged(), []);

  // Ngay sau khi đổi buổi chụp có một lần render TRƯỚC khi effect chạy. Trả ảnh
  // của controller cũ ở lần đó là để ảnh của khách trước loé lên trong buổi mới.
  const live = controller.current;
  const snapshot =
    view && live && view.owner === live.it && live.key === sessionId && live.source === source
      ? view.snapshot
      : IDLE;

  return useMemo(
    () => ({
      ...snapshot,
      available: source !== null,
      connect,
      connectAddress,
      exportDebugLog,
      disconnect,
      retry,
      triggerShutter,
      browseCard,
      importItems,
      storageChanged,
    }),
    [snapshot, source, connect, connectAddress, exportDebugLog, disconnect, retry, triggerShutter, browseCard, importItems, storageChanged],
  );
}
