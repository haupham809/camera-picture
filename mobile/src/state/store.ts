import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { AppState } from 'react-native';
import { ApiError, toApiError, type ApiClient } from '../api/client';
import type { AuthProviders, PurchaseAdapter, StorageProvider } from '../account/types';
import type { Observable } from './observable';
import { createFeaturesApi } from '../features/api';
import { AuditLog, IDLE_AUDIT_LOG } from './audit';
import { BatchEditor } from './batchEditor';
import {
  ClientBook,
  ClientDetail,
  IDLE_CLIENT_BOOK,
  IDLE_CLIENT_DETAIL,
  type ClientBookState,
  type ClientDetailState,
} from './clientBook';
import { CullingWatcher } from './cullingReport';
import { DeliveryProfileStore, IDLE_DELIVERY_PROFILE } from './deliveryProfile';
import { EventFeed, pollDelayMs, type FeedState } from './eventFeed';
import { EditHistoryStore, IDLE_EDIT_HISTORY } from './editHistory';
import { ExportTracker } from './exportTracker';
import { ExportRecipeStore, IDLE_EXPORT_RECIPES, RecipeRunTracker } from './exportRecipes';
import { AlbumLayoutController, IDLE_ALBUM_LAYOUT } from './albumLayout';
import { probeFeatures, type FeaturesOff } from './features';
import { ORIGINAL_PRESET, PresetStore, type PresetsState } from './presets';
import { IDLE_STUDIO_PRESETS, StudioPresetStore } from './studioPresets';
import { IDLE_PURCHASES, Purchases } from './purchases';
import { ShareInbox } from './shareInbox';
import { SessionList, type SessionListState } from './sessionList';
import { SessionSync, type EditPatch, type SessionSyncState } from './sessionSync';
import type { QueueStorage } from './durableStore';

/**
 * Tầng trạng thái nối API vào màn hình.
 *
 * Màn hình được giữ THUẦN TRÌNH BÀY: chúng nhận dữ liệu qua props và không biết
 * gì về mạng. Nhờ vậy bản xem trước trong trình duyệt truyền dữ liệu mẫu vào
 * đúng những màn hình đó, và thứ nhìn thấy khi review chính là thứ chạy thật —
 * không phải một bản sao có thể trôi lệch theo thời gian.
 *
 * File này chỉ còn phần dính với React. Logic nằm ở các lớp bên cạnh
 * (sessionSync, sessionList, presets), kiểm thử được trong Node.
 */

export interface AsyncState<T> {
  data: T | null;
  loading: boolean;
  error: ApiError | null;
}

/** `fn = null` nghĩa là chưa đến lúc tải (chưa đăng nhập, màn hình chưa mở). */
function useAsync<T>(
  fn: (() => Promise<T>) | null,
  deps: unknown[],
): AsyncState<T> & { reload: () => void } {
  const [state, setState] = useState<AsyncState<T>>({
    data: null,
    loading: fn !== null,
    error: null,
  });
  const [tick, setTick] = useState(0);

  // Giữ tham chiếu hàm trong ref để không phải đưa nó vào deps — nếu đưa vào,
  // mọi lần render lại của component cha sẽ kích hoạt một lượt tải mới.
  const fnRef = useRef(fn);
  fnRef.current = fn;

  useEffect(() => {
    if (!fnRef.current) {
      setState({ data: null, loading: false, error: null });
      return;
    }
    let cancelled = false;
    setState(s => ({ ...s, loading: true }));

    fnRef
      .current()
      .then(data => {
        // Bỏ qua kết quả nếu component đã unmount hoặc deps đã đổi: ghi vào state
        // sau khi unmount là rò rỉ, và ghi kết quả cũ đè kết quả mới là lỗi hiển
        // thị dữ liệu sai mà rất khó tái hiện.
        if (!cancelled) setState({ data, loading: false, error: null });
      })
      .catch(e => {
        if (!cancelled) setState({ data: null, loading: false, error: toApiError(e) });
      });

    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, tick]);

  return { ...state, reload: useCallback(() => setTick(t => t + 1), []) };
}

const noSubscription = () => () => {};

export function useObservable<S>(store: Observable<S> | null, idle: S): S {
  const read = store ? store.getSnapshot : () => idle;
  return useSyncExternalStore(store ? store.subscribe : noSubscription, read, read);
}

/** Phương thức đăng nhập máy chủ đã bật. */
export function useAuthProviders(
  client: ApiClient | null,
): AsyncState<AuthProviders> & { reload: () => void } {
  return useAsync(client ? () => client.authProviders() : null, [client]);
}

export function useStorage(client: ApiClient | null) {
  const options = useAsync(client ? () => client.storageOptions() : null, [client]);
  const usage = useAsync(client ? () => client.storageUsage() : null, [client]);
  const { reload: reloadOptions } = options;
  const { reload: reloadUsage } = usage;

  const reload = useCallback(() => {
    reloadOptions();
    reloadUsage();
  }, [reloadOptions, reloadUsage]);

  /** NÉM lỗi: màn hình phải nói được vì sao lựa chọn không đổi. */
  const select = useCallback(
    async (p: StorageProvider) => {
      if (!client) return;
      await client.selectStorage(p);
      reload();
    },
    [client, reload],
  );

  return {
    options: options.data?.options ?? [],
    selected: options.data?.selected ?? ('device' as StorageProvider),
    usage: usage.data,
    loading: options.loading,
    // Lỗi đọc dung lượng không chặn việc chọn nơi lưu, nên không báo ở đây. Phần
    // chưa cấu hình (501) cũng vậy: đó là tính năng chưa bật, không phải lỗi.
    error: options.error?.isNotConfigured ? null : options.error,
    select,
    reload,
  };
}

/**
 * Nhật ký hoạt động của tài khoản. Tải lại mỗi lần màn hình Cài đặt hiện ra để
 * thao tác vừa làm (đổi nơi lưu, bật TOTP...) có mặt ngay.
 */
export function useAuditLog(client: ApiClient | null, visible: boolean) {
  const log = useMemo(() => (client ? new AuditLog(client) : null), [client]);
  const state = useObservable(log, IDLE_AUDIT_LOG);
  useEffect(() => {
    if (visible) void log?.reload();
  }, [log, visible]);
  return {
    ...state,
    reload: useCallback(() => void log?.reload(), [log]),
    loadMore: useCallback(() => void log?.loadMore(), [log]),
  };
}

const IDLE_SYNC: SessionSyncState = {
  images: [],
  edits: new Map(),
  revision: 0,
  loading: false,
  loaded: false,
  error: null,
  editError: null,
  editErrorImageId: null,
  sessionLook: null,
  storageError: null,
};

const IDLE_FEED: FeedState = { status: 'idle' };

/** Đồng bộ delta cho buổi chụp đang mở. */
export function useSessionSync(
  client: ApiClient | null,
  sessionId: string | null,
  accountId: string | null = null,
  storage: QueueStorage | null = null,
) {
  // Giữ lại các buổi đã mở thay vì dựng mới mỗi lần vào: chấm sao, thoát ra rồi
  // vào lại ngay thì lệnh ghi còn đang bay, và một đối tượng mới sẽ đọc điểm CŨ
  // từ server rồi ghi đè điểm mới ở lần gắn cờ kế tiếp.
  // Khoá theo cả tài khoản: đổi tài khoản không được thấy hàng đợi của người cũ.
  const opened = useMemo(() => new Map<string, SessionSync>(), [client, accountId, storage]);

  const session = useMemo(() => {
    if (!client || !sessionId) return null;
    const key = `${accountId ?? ''}\u0000${sessionId}`;
    const have = opened.get(key);
    if (have) return have;
    const made = new SessionSync(client, sessionId, { storage, accountId });
    opened.set(key, made);
    return made;
  }, [client, sessionId, opened, storage, accountId]);

  const state = useObservable(session, IDLE_SYNC);
  // Tách hai nhịp: lời nhắc góp ý là có chuyện thật, còn nhịp hỏi thì thường không.
  const [feedbackTick, setFeedbackTick] = useState(0);
  const [pollTick, setPollTick] = useState(0);
  const feed = useMemo(
    () =>
      client && session
        ? new EventFeed({
            endpoint: () => client.sessionEvents(session.sessionId),
            onHint: kind => {
              void session.sync();
              if (kind === 'feedback' || kind === 'resync') setFeedbackTick(t => t + 1);
            },
          })
        : null,
    [client, session],
  );
  const feedState = useObservable(feed, IDLE_FEED);

  useEffect(() => {
    if (!session) return;
    void session.sync();
  }, [session]);

  // Luồng lời nhắc chỉ sống trong lúc màn hình buổi chụp mở, và nhường pin/mạng
  // khi app vào nền; quay lại thì nối ngay và kéo bù.
  useEffect(() => {
    if (!feed) return;
    if (AppState.currentState && AppState.currentState !== 'active') feed.setForeground(false);
    const sub = AppState.addEventListener('change', next => feed.setForeground(next === 'active'));
    feed.start();
    return () => {
      sub?.remove();
      feed.stop();
    };
  }, [feed]);

  // Có luồng trực tiếp thì nhịp kéo giãn ra; rớt luồng là quay lại 20 giây ngay.
  const pollMs = pollDelayMs(feedState.status);
  useEffect(() => {
    if (!session) return;
    const timer = setInterval(() => {
      void session.sync();
      setPollTick(t => t + 1);
    }, pollMs);
    return () => clearInterval(timer);
  }, [session, pollMs]);

  const sync = useCallback(async () => session?.sync(), [session]);
  const putEdit = useCallback(
    async (imageId: string, patch: EditPatch) => (await session?.putEdit(imageId, patch)) ?? null,
    [session],
  );

  return { ...state, sync, putEdit, session, feed: feedState.status, feedbackTick, pollTick };
}

/**
 * Lịch sử chỉnh sửa của ảnh đang mở. Tạo mới theo ảnh; tải ngay lần đầu để biết
 * máy chủ có endpoint này không (404/501 thì ẩn nút Lịch sử).
 */
export function useEditHistory(
  client: ApiClient | null,
  imageId: string | null,
  sync: SessionSync | null,
) {
  const store = useMemo(
    () => (client && imageId && sync ? new EditHistoryStore(client, sync, imageId) : null),
    [client, imageId, sync],
  );
  const state = useObservable(store, IDLE_EDIT_HISTORY);
  useEffect(() => {
    if (store) void store.load();
  }, [store]);
  const reload = useCallback(() => void store?.load(), [store]);
  const restore = useCallback((entryId: string) => void store?.restore(entryId), [store]);
  const dismissRestoreError = useCallback(() => store?.dismissRestoreError(), [store]);
  return { ...state, reload, restore, dismissRestoreError };
}

const IDLE_LIST: SessionListState = {
  sessions: [],
  loading: false,
  loadingMore: false,
  hasMore: false,
  error: null,
  query: '',
};

/** Danh sách buổi chụp. Tải lại mỗi lần màn hình danh sách hiện ra. */
export function useSessions(client: ApiClient | null, visible: boolean) {
  const list = useMemo(() => (client ? new SessionList(client) : null), [client]);
  const state = useObservable(list, IDLE_LIST);

  // Số ảnh trong danh sách đổi sau mỗi buổi chụp, nên quay lại là phải tải lại.
  useEffect(() => {
    if (visible) void list?.reload();
  }, [list, visible]);

  return {
    ...state,
    reload: useCallback(() => void list?.reload(), [list]),
    loadMore: useCallback(() => void list?.loadMore(), [list]),
    search: useCallback((q: string) => list?.search(q), [list]),
    rename: useCallback(
      async (id: string, name: string, clientName: string, clientId?: string | null) =>
        list?.rename(id, name, clientName, clientId),
      [list],
    ),
    remove: useCallback(async (id: string) => list?.remove(id), [list]),
  };
}

export function useClientBook(client: ApiClient | null, visible: boolean) {
  const book = useMemo(() => (client ? new ClientBook(client) : null), [client]);
  const state = useObservable<ClientBookState>(book, IDLE_CLIENT_BOOK);
  useEffect(() => {
    if (visible) void book?.reload();
  }, [book, visible]);
  return {
    ...state,
    book,
    reload: useCallback(() => void book?.reload(), [book]),
    loadMore: useCallback(() => void book?.loadMore(), [book]),
    search: useCallback((q: string) => book?.search(q), [book]),
  };
}

export function useClientDetail(client: ApiClient | null, clientId: string | null) {
  const detail = useMemo(
    () => (client && clientId ? new ClientDetail(client, clientId) : null),
    [client, clientId],
  );
  const state = useObservable<ClientDetailState>(detail, IDLE_CLIENT_DETAIL);
  useEffect(() => {
    if (detail) void detail.reload();
  }, [detail]);
  return {
    ...state,
    detail,
    reload: useCallback(() => void detail?.reload(), [detail]),
  };
}

/**
 * Hồ sơ giao ảnh được nhúng vào bản xuất. Tải một lần khi đăng nhập, giữ trong
 * state: app và màn hình Cài đặt dùng chung một bản, lưu xong là bản xuất kế tiếp
 * thấy ngay hồ sơ mới.
 */
export function useDeliveryProfile(client: ApiClient | null) {
  const store = useMemo(() => (client ? new DeliveryProfileStore(client) : null), [client]);
  const state = useObservable(store, IDLE_DELIVERY_PROFILE);
  useEffect(() => {
    void store?.reload();
  }, [store]);
  return { ...state, store };
}

/** Giao dịch được quét ngay khi đăng nhập, không đợi người dùng mở màn hình gói. */
export function usePurchases(
  client: ApiClient | null,
  adapter: PurchaseAdapter | null,
  accountId: string | null,
) {
  const store = useMemo(
    () => (client && adapter && accountId ? new Purchases(client, adapter, accountId) : null),
    [client, adapter, accountId],
  );
  const state = useObservable(store, IDLE_PURCHASES);
  useEffect(() => {
    if (!store) return;
    const stop = store.start();
    const sub = AppState.addEventListener('change', s => {
      if (s === 'active') void store.settle();
    });
    return () => {
      sub.remove();
      stop();
    };
  }, [store]);
  return { ...state, store };
}

const IDLE_PRESETS: PresetsState = {
  presets: [ORIGINAL_PRESET],
  loading: false,
  loaded: false,
  error: null,
};

export function usePresets(client: ApiClient | null) {
  const store = useMemo(() => (client ? new PresetStore(client) : null), [client]);
  const state = useObservable(store, IDLE_PRESETS);
  useEffect(() => {
    void store?.reload();
  }, [store]);
  return { ...state, store };
}

/** Thư viện preset/LUT dùng chung của studio đang thao tác. */
export function useStudioPresets(client: ApiClient | null) {
  const store = useMemo(() => (client ? new StudioPresetStore(client) : null), [client]);
  const state = useObservable(store, IDLE_STUDIO_PRESETS);
  useEffect(() => {
    void store?.reload();
  }, [store]);
  return { ...state, store };
}

/** Công thức xuất: tải khi mở bảng xuất, giữ giữa các lần mở trong cùng phiên. */
export function useExportRecipes(client: ApiClient | null, visible: boolean) {
  const store = useMemo(() => (client ? new ExportRecipeStore(client) : null), [client]);
  const state = useObservable(store, IDLE_EXPORT_RECIPES);
  useEffect(() => {
    if (visible) void store?.reload();
  }, [store, visible]);
  return { ...state, store };
}

/** Dàn trang album in của buổi chụp đang mở; tải tóm tắt khi mở bảng xuất. */
export function useAlbumLayout(
  client: ApiClient | null,
  sessionId: string | null,
  visible: boolean,
) {
  const api = useMemo(
    () => (client ? createFeaturesApi((m, p, b) => client.request(m, p, b)) : null),
    [client],
  );
  const controller = useMemo(
    () => (api && sessionId ? new AlbumLayoutController(api, sessionId) : null),
    [api, sessionId],
  );
  const state = useObservable(controller, IDLE_ALBUM_LAYOUT);
  useEffect(() => {
    if (visible && controller) void controller.preview();
  }, [controller, visible, state.draft]);
  useEffect(() => () => controller?.stop(), [controller]);
  return { ...state, controller };
}

/**
 * Xuất ảnh, gợi ý, chia sẻ và sửa hàng loạt cho buổi chụp đang mở.
 *
 * Chỉ dựng đối tượng, KHÔNG đăng ký theo dõi: mỗi lượt hỏi tiến độ mà vẽ lại cả lưới
 * vài trăm ảnh thì đang chụp cũng giật. Màn hình nào cần thì tự `useObservable`.
 */
export function useSessionTools(
  client: ApiClient | null,
  session: SessionSync | null,
  { feedbackTick, pollTick }: { feedbackTick: number; pollTick: number },
) {
  const api = useMemo(
    () => (client ? createFeaturesApi((m, p, b) => client.request(m, p, b)) : null),
    [client],
  );

  const [off, setOff] = useState<FeaturesOff>({});
  const inSession = session !== null;
  useEffect(() => {
    if (!api || !inSession) return;
    let cancelled = false;
    void probeFeatures(api).then(found => {
      if (!cancelled) setOff(found);
    });
    return () => {
      cancelled = true;
    };
  }, [api, inSession]);

  // Giữ theo buổi chụp: ra danh sách rồi quay lại vẫn thấy lượt xuất đang chạy.
  const trackers = useMemo(() => new Map<string, ExportTracker>(), [api]);
  // Đăng xuất là phải thôi hỏi, nếu không câu 401 về muộn sẽ báo "phiên hết hạn" cho
  // người vừa chủ động thoát.
  useEffect(() => () => trackers.forEach(t => t.stop()), [trackers]);
  const exporter = useMemo(() => {
    if (!api || !session) return null;
    const have = trackers.get(session.sessionId);
    if (have) return have;
    const made = new ExportTracker(api);
    trackers.set(session.sessionId, made);
    return made;
  }, [api, session, trackers]);

  // Giữ theo buổi chụp như lượt xuất thường: rời bảng xuất rồi quay lại vẫn thấy tiến độ và tải được ZIP.
  const recipeTrackers = useMemo(() => new Map<string, RecipeRunTracker>(), [api]);
  useEffect(() => () => recipeTrackers.forEach(t => t.stop()), [recipeTrackers]);
  const recipeRun = useMemo(() => {
    if (!api || !session) return null;
    const have = recipeTrackers.get(session.sessionId);
    if (have) return have;
    const made = new RecipeRunTracker(api);
    recipeTrackers.set(session.sessionId, made);
    return made;
  }, [api, session, recipeTrackers]);

  const culling = useMemo(
    () => (api && session ? new CullingWatcher(api, session.sessionId) : null),
    [api, session],
  );
  useEffect(() => () => culling?.stop(), [culling]);

  const inbox = useMemo(
    () => (api && session ? new ShareInbox(api, session.sessionId) : null),
    [api, session],
  );
  useEffect(() => void inbox?.reload(), [inbox, feedbackTick]);
  useEffect(() => void inbox?.poll(), [inbox, pollTick]);

  const batch = useMemo(
    () =>
      session
        ? new BatchEditor(async (id, patch) => {
            const error = await session.putEdit(id, patch);
            // Lô tự báo số ảnh hỏng; để lại lỗi riêng lẻ là báo hai lần.
            if (error) session.dismissEditError();
            return error;
          })
        : null,
    [session],
  );

  return { api, off, exporter, recipeRun, culling, batch, inbox };
}
