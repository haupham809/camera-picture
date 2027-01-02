import { t } from './i18n';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ActivityIndicator, Linking, StatusBar, StyleSheet, View } from 'react-native';
import { SafeAreaProvider, SafeAreaView } from 'react-native-safe-area-context';
import { ApiClient, memoryTokenStore, toApiError, type LookRecord, type TokenStore } from './api/client';
import type { ContactSheetOptions } from './api/contactSheet';
import { isMfaChallenge, type OidcAdapter, type PurchaseAdapter, type User } from './account/types';
import { createCaptureSource, demoMode as nativeDemoMode, type CaptureSource, type DemoMode } from './capture';
import { PreviewUrlsContext } from './color/previewSource';
import { planPaste, type Look as CopiedLook } from './features/adjust/clipboard';
import { createDeviceExporter, wipeLocalFiles, type DeviceRender } from './export';
import { provenancePicker } from './features/export/provenancePicker';
import { IDLE_PROVENANCE, ProvenanceController } from './state/provenance';
import type { CreateShareOptions, SessionExportOptions, ShareSummary } from './features/api';
import { BatchNotice } from './features/cull/BatchNotice';
import { applyFilter, DEFAULT_FILTER } from './features/cull/filter';
import { afterCull, nextId, position, previousId } from './features/cull/navigation';
import { applyCull, planCull, toPatch, toRequest, type CullAction, type Selection } from './features/cull/selection';
import { ImportScreen } from './screens/ImportScreen';
import { ExportScreen, RenameScreen, ShareScreen, StatsScreen, SuggestScreen } from './screens/SessionTools';
import { IDLE_BATCH } from './state/batchEditor';
import { submissionHeadline } from './features/share/status';
import { settleEdits } from './state/exportTracker';
import { IDLE_INBOX } from './state/shareInbox';
import { albumLayoutDownloadReady } from './state/albumLayout';
import { receiptFileName } from './state/shareReceipt';
import { SignInScreen } from './screens/SignInScreen';
import { SessionsScreen } from './screens/SessionsScreen';
import { ClientDetailScreen, ClientsScreen } from './screens/ClientsScreen';
import { TetherScreen } from './screens/TetherScreen';
import { PhotoScreen } from './screens/PhotoScreen';
import { PresetsScreen, type CubeFile, type StudioPresetsActions } from './screens/PresetsScreen';
import type { ReferenceLookActions } from './features/adjust/ReferenceLookSection';
import { tracePicker } from './features/share/tracePicker';
import { IDLE_REFERENCE_LOOK, ReferenceLookController } from './state/referenceLook';
import { StorageScreen, type DriveActions } from './screens/StorageScreen';
import type { StudioActions } from './screens/StudioSection';
import type { BrandingActions } from './screens/AlbumBrandingSection';
import { logoPicker } from './features/share/logoPicker';
import type { CredentialsActions } from './screens/CredentialsSection';
import type { TotpActions } from './screens/TotpSection';
import type { DeletionActions } from './screens/DeleteAccountSection';
import { ClientReviewScreen } from './screens/ClientReviewScreen';
import { deleteAccount, SUBSCRIPTIONS_URL } from './state/accountDeletion';
import { providerState, submitOidc } from './state/authOptions';
import { parseDriveDeepLink } from './state/driveLink';
import { legalUrl, type LegalPage } from './state/legalLinks';
import {
  DEFAULT_LOOK,
  fromRecord,
  ORIGINAL_PRESET_ID,
  photoLookPatch,
  toSessionLook,
  type PhotoLook,
} from './state/look';
import { errorText, UserError } from './state/messages';
import { backFrom, sessionIdOf, type Route } from './state/navigation';
import { canEditStudio, IDLE_STUDIO, parseStudioInviteToken, StudioController } from './state/studio';
import { basicAdjustments } from './state/presets';
import { mergePresetViews } from './state/studioPresets';
import { AlbumBrandingStore, IDLE_ALBUM_BRANDING } from './state/albumBranding';
import { IDLE_PHOTO_ORDER_SETTINGS, PhotoOrderSettingsStore } from './state/photoOrders';
import { IDLE_PHOTO_PAYMENTS, PhotoPaymentsController } from './state/photoPayments';
import type { PhotoOrderSettingsActions } from './screens/PhotoOrderSettingsSection';
import { BookingController, IDLE_BOOKING } from './state/booking';
import type { BookingActions } from './screens/BookingSection';
import type { PhotoPaymentsSectionActions } from './screens/PhotoPaymentsSection';
import type { StudioReportsActions } from './screens/StudioReportsSection';
import { IDLE_STUDIO_REPORTS, StudioReportController } from './state/studioReports';
import { createFeaturesApi } from './features/api';
import { previewFiles } from './platform/previewFiles';
import { platformQueueStorage } from './platform/queueStorage';
import type { QueueStorage } from './state/durableStore';
import { PreviewUrls, previewUriFor } from './state/previewUrls';
import { SessionStatsWatcher } from './state/sessionStats';
import {
  useAuditLog,
  useAuthProviders,
  useClientBook,
  useClientDetail,
  useDeliveryProfile,
  useEditHistory,
  useAlbumLayout,
  useExportRecipes,
  useObservable,
  usePresets,
  usePurchases,
  useSessions,
  useSessionSync,
  useSessionTools,
  useStorage,
  useStudioPresets,
} from './state/store';
import { useDemoMode } from './state/useDemoMode';
import { useTether } from './state/useTether';
import {
  toClientView,
  toSessionView,
  toShotView,
  type CameraView,
  type ClientView,
  type SessionView,
  type ShotView,
} from './screens/types';
import { Button, EmptyState, Notice } from './ui/components';
import {
  getLocale,
  loadStoredLocale,
  resolveLocale,
  setLocale,
  storeLocale,
  subscribeLocale,
  type Locale,
} from './i18n';
import { deviceLocaleTag } from './platform/deviceLocale';
import { colors, spacing } from './ui/theme';

type AppTokenStore = TokenStore & { hydrate?: () => Promise<void> };

/**
 * Mọi thứ cần SDK native đi vào qua props và đều KHÔNG bắt buộc. Thiếu cái nào
 * thì tính năng đó hiện "chưa bật" kèm lý do — app không giả vờ làm được.
 *
 * Các props này phải giữ nguyên tham chiếu giữa các lần vẽ: dựng ở ngoài
 * component, đừng viết thẳng trong JSX.
 */
export interface AppProps {
  /** Địa chỉ backend. Đổi theo môi trường build. */
  baseUrl?: string;
  /**
   * Nơi giữ token phiên. Mặc định nằm trong RAM: tắt app là phải đăng nhập lại.
   * Trên máy thật, index.js truyền vào bản dùng Keychain (platform/sessionTokens.ts).
   */
  tokens?: AppTokenStore;
  /** Đường capture. Mặc định lấy của nền tảng; `null` là không có tether. */
  captureSource?: CaptureSource | null;
  /** Công tắc máy ảnh giả. Mặc định lấy của nền tảng; `null` là không có. */
  demoMode?: DemoMode | null;
  /** Phiên bản hiện trong Cài đặt. */
  version?: string;
  /** SDK Sign in with Apple / Google. */
  oidc?: OidcAdapter | null;
  /** StoreKit / Play Billing. Trên iOS, index.js truyền vào platform/purchases.ts. */
  purchases?: PurchaseAdapter | null;
  /** Mở trang ngoài app. Mặc định là trình duyệt hệ thống. */
  openUrl?: (url: string) => Promise<unknown>;
  /** Hộp chọn file .cube. Thiếu thì người dùng dán nội dung bằng tay. */
  pickCubeFile?: () => Promise<CubeFile | null>;
  /** Chép chữ vào bộ nhớ tạm. Thiếu thì link chia sẻ hiện dạng chữ chọn được. */
  copyText?: (text: string) => Promise<void>;
  /** Nơi ghi hàng đợi xuống đĩa. Mặc định: Application Support (iOS) / localStorage (web). */
  queueStorage?: QueueStorage | null;
}

const openInBrowser = (url: string): Promise<unknown> => Linking.openURL(url);

export function App(props: AppProps) {
  // Xoá tài khoản xong thì dựng lại cả vỏ: mọi thứ còn trong bộ nhớ (sổ ảnh của từng buổi
  // chụp, màu đã chép, bộ lọc) là của người vừa đi, và không sót chỗ nào phải nhớ dọn.
  const [life, setLife] = useState<{ n: number; notice: string | null }>({ n: 0, notice: null });
  const onAccountDeleted = useCallback(
    (notice: string) => setLife(l => ({ n: l.n + 1, notice })),
    [],
  );
  const initialUrlUsed = useRef(false);
  return (
    <SafeAreaProvider>
      <Shell
        key={life.n}
        {...props}
        initialNotice={life.notice}
        initialUrlUsed={initialUrlUsed}
        onAccountDeleted={onAccountDeleted}
      />
    </SafeAreaProvider>
  );
}

interface ShellProps extends AppProps {
  initialNotice: string | null;
  initialUrlUsed: { current: boolean };
  onAccountDeleted: (notice: string) => void;
}

/**
 * Vỏ ứng dụng và điều hướng.
 *
 * Cố ý dùng một máy trạng thái đơn giản (state/navigation.ts) thay vì
 * react-navigation. Luồng tuyến tính và ít màn hình; thêm một thư viện điều hướng
 * đầy đủ là mang theo native module, cấu hình riêng cho từng nền tảng, và mất khả
 * năng xem trước trên trình duyệt — đổi lấy những tính năng chưa cần đến.
 *
 * Khi luồng phức tạp lên (tab, quay lại theo lịch sử), hãy thay bằng
 * react-navigation. Đừng cố kéo dài cái này.
 */
function Shell({
  baseUrl = 'http://127.0.0.1:8420',
  tokens,
  captureSource,
  demoMode = nativeDemoMode,
  version,
  oidc = null,
  purchases = null,
  openUrl = openInBrowser,
  pickCubeFile,
  copyText,
  queueStorage = platformQueueStorage,
  initialNotice,
  initialUrlUsed,
  onAccountDeleted,
}: ShellProps) {
  const [route, setRoute] = useState<Route>({ name: 'boot' });
  const [user, setUser] = useState<User | null>(null);
  const [signInNotice, setSignInNotice] = useState(initialNotice);
  const [bootError, setBootError] = useState<string | null>(null);
  const [bootTick, setBootTick] = useState(0);
  const [locale, setLocaleState] = useState<Locale>(getLocale());

  useEffect(() => subscribeLocale(() => setLocaleState(getLocale())), []);
  useEffect(() => {
    let alive = true;
    void (async () => {
      const stored = await loadStoredLocale(queueStorage);
      const next = resolveLocale(stored, deviceLocaleTag());
      if (!alive) return;
      setLocale(next);
      setLocaleState(next);
    })();
    return () => {
      alive = false;
    };
  }, [queueStorage]);

  const changeLocale = useCallback(
    (next: Locale) => {
      // Áp dụng ngay trong phiên; lưu cục bộ, không gửi server hay hàng đợi đồng bộ.
      setLocale(next);
      setLocaleState(next);
      void storeLocale(queueStorage, next);
    },
    [queueStorage],
  );

  // Nằm ở đây chứ không trong màn hình lưới: mở một tấm rồi quay ra vẫn phải còn bộ
  // lọc, và nút "ảnh kế" đi theo đúng thứ tự đang thấy trên lưới.
  const [filter, setFilter] = useState(DEFAULT_FILTER);
  const [selection, setSelection] = useState<Selection | null>(null);
  const [copied, setCopied] = useState<CopiedLook | null>(null);
  const [autoAdvance, setAutoAdvance] = useState(true);
  const resetSessionView = () => {
    setFilter(DEFAULT_FILTER);
    setSelection(null);
  };

  const [fallbackTokens] = useState(() => memoryTokenStore());
  const [nativeSource] = useState(() =>
    captureSource === undefined ? createCaptureSource() : null,
  );
  const source = captureSource === undefined ? nativeSource : captureSource;
  const tokenStore: AppTokenStore = tokens ?? fallbackTokens;
  const demo = useDemoMode(demoMode);
  const openLegal = (page: LegalPage) => openUrl(legalUrl(baseUrl, page));

  const client = useMemo(
    () =>
      new ApiClient({
        baseUrl,
        tokens: tokenStore,
        // Phiên hết hạn giữa chừng phải đưa người dùng về đăng nhập ngay, không
        // để họ bấm tiếp và nhận lỗi ở từng thao tác.
        onUnauthorized: () => {
          setUser(null);
          setSignInNotice(t('your_session_has_expired_please_sign_in_again'));
          setRoute({ name: 'signin' });
        },
      }),
    [baseUrl, tokenStore],
  );

  const studio = useMemo(() => new StudioController(client), [client]);
  const studioState = useObservable(studio, IDLE_STUDIO);
  const albumBranding = useMemo(() => new AlbumBrandingStore(client), [client]);
  const brandingState = useObservable(albumBranding, IDLE_ALBUM_BRANDING);
  const orderSettingsApi = useMemo(() => createFeaturesApi((m, p, b) => client.request(m, p, b)), [client]);
  const photoOrderSettings = useMemo(() => new PhotoOrderSettingsStore(orderSettingsApi), [orderSettingsApi]);
  const photoOrderSettingsState = useObservable(photoOrderSettings, IDLE_PHOTO_ORDER_SETTINGS);
  const bookingController = useMemo(() => new BookingController(orderSettingsApi), [orderSettingsApi]);
  const bookingState = useObservable(bookingController, IDLE_BOOKING);
  const photoPayments = useMemo(() => new PhotoPaymentsController({
    list: filter => orderSettingsApi.listPhotoPayments(filter),
    importCsv: (csv, apply) => orderSettingsApi.importPhotoPayments(csv, apply),
    match: (paymentId, orderId) => orderSettingsApi.matchPhotoPayment(paymentId, orderId),
    awaitingOrders: () => orderSettingsApi.listPhotoPaymentOrders(),
  }), [orderSettingsApi]);
  const photoPaymentsState = useObservable(photoPayments, IDLE_PHOTO_PAYMENTS);
  const studioReports = useMemo(() => new StudioReportController({
    load: ({ ownerId, from, to, groupBy }) =>
      orderSettingsApi.getStudioReport(ownerId, { from, to, groupBy }),
  }), [orderSettingsApi]);
  const studioReportsState = useObservable(studioReports, IDLE_STUDIO_REPORTS);
  const [pendingInvite, setPendingInvite] = useState<string | null>(null);
  useEffect(() => {
    studio.reset();
    albumBranding.reset();
    photoOrderSettings.reset();
    bookingController.reset();
    photoPayments.reset();
    studioReports.reset();
  }, [studio, albumBranding, photoOrderSettings, bookingController, photoPayments, studioReports, user?.id]);
  useEffect(() => {
    // Cần vai trò studio khi vào danh sách/buổi chụp để giao diện không mời
    // thành viên chỉ xem bấm các thao tác ghi.
    if (user && (route.name === 'storage' || route.name === 'sessions' || 'sessionId' in route)) {
      void studio.reload();
    }
  }, [studio, user, route.name]);
  useEffect(() => {
    if (user && route.name === 'storage') void albumBranding.reload();
  }, [albumBranding, user, route.name]);
  useEffect(() => {
    if (user && route.name === 'storage') void photoOrderSettings.reload();
  }, [photoOrderSettings, user, route.name]);
  useEffect(() => {
    if (user && route.name === 'storage') {
      void bookingController.reload();
      void photoPayments.reload();
    }
  }, [bookingController, photoPayments, user, route.name]);
  useEffect(() => {
    // Báo cáo doanh thu chỉ dành cho chủ studio; studioState tải xong mới biết vai trò.
    if (user && route.name === 'storage' && studioState.role === 'owner' && studioState.ownerId) {
      void studioReports.open(studioState.ownerId);
    }
  }, [studioReports, studioState.role, studioState.ownerId, user, route.name]);

  const enter = useCallback((next: User) => {
    setUser(next);
    setSignInNotice(null);
    // Preset trong look đã chép là của tài khoản trước.
    setCopied(null);
    setRoute({ name: 'sessions' });
  }, []);

  const leave = useCallback(() => {
    setUser(null);
    setSignInNotice(null);
    setRoute({ name: 'signin' });
  }, []);

  // Khôi phục phiên đã lưu. Mất mạng KHÔNG phải lý do bắt đăng nhập lại: token có
  // thể vẫn tốt, và ở sảnh cưới không ai muốn gõ mật khẩu vì WiFi chập chờn.
  useEffect(() => {
    let cancelled = false;
    setBootError(null);
    void (async () => {
      await tokenStore.hydrate?.();
      if (cancelled) return;
      if (!client.tokens.get()) {
        setRoute({ name: 'signin' });
        return;
      }
      try {
        const me = await client.me();
        if (!cancelled) enter(me);
      } catch (e) {
        // 401 thì onUnauthorized đã chuyển màn hình.
        if (!cancelled && !toApiError(e).isUnauthorized) setBootError(errorText(e));
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [client, tokenStore, enter, bootTick]);

  const active = user ? client : null;
  const sessionId = sessionIdOf(route);
  // Chưa tải xong vai trò thì giữ nguyên hành vi cũ; đã biết là chỉ xem thì khoá
  // công cụ sửa (máy chủ vẫn từ chối 403 nếu cố gọi).
  const editable = !studioState.loaded || canEditStudio(studioState.role);

  const totpActions = useMemo<TotpActions | null>(
    () =>
      active
        ? {
            status: async () => {
              try {
                return await active.totpStatus();
              } catch (e) {
                // Máy chủ chưa có khoá mã hoá: ẩn phần xác thực hai lớp thay vì báo lỗi.
                if (toApiError(e).isNotConfigured) return null;
                throw e;
              }
            },
            setup: password => active.totpSetup(password),
            confirm: async code => (await active.totpConfirm(code)).backupCodes,
            disable: req => active.totpDisable(req),
            regenerate: async code => (await active.totpRegenerateBackupCodes(code)).backupCodes,
          }
        : null,
    [active],
  );

  const providers = useAuthProviders(
    route.name === 'signin' || route.name === 'storage' ? client : null,
  );
  const mailEnabled = providers.data?.email === true;
  const credentials = useMemo<CredentialsActions | null>(
    () =>
      active
        ? {
            me: () => active.me(),
            mailEnabled,
            sendVerifyCode: () => active.sendVerifyEmail(),
            verifyEmail: async code => setUser(await active.verifyEmail(code)),
            changePassword: (current, next) => active.changePassword(current, next),
          }
        : null,
    [active, mailEnabled],
  );
  const recovery = useMemo(
    () =>
      mailEnabled
        ? {
            request: (email: string) => client.forgotPassword(email),
            reset: (email: string, code: string, next: string) => client.resetPassword(email, code, next),
          }
        : null,
    [client, mailEnabled],
  );
  const sessions = useSessions(active, route.name === 'sessions');
  const clientsBook = useClientBook(
    active,
    route.name === 'sessions' || route.name === 'clients' || route.name === 'clientDetail',
  );
  const clientDetail = useClientDetail(active, route.name === 'clientDetail' ? route.clientId : null);
  const storage = useStorage(route.name === 'storage' || route.name === 'share' ? active : null);
  const auditLog = useAuditLog(active, route.name === 'storage');
  const presets = usePresets(active);
  const studioPresets = useStudioPresets(active);
  const allPresets = useMemo(
    () => mergePresetViews(presets.presets, studioPresets.presets),
    [presets.presets, studioPresets.presets],
  );
  useEffect(() => {
    // Thư viện studio phụ thuộc studio đang thao tác và vai trò; mở lại màn hình
    // preset thì đọc lại để thấy thay đổi từ thành viên khác / quyền vừa đổi.
    if (user && route.name === 'presets') void studioPresets.store?.reload();
  }, [studioPresets.store, user, route.name]);
  const referenceLook = useMemo(
    () =>
      active
        ? new ReferenceLookController(
            req => active.createReferenceLookPreset(req),
            tracePicker ?? (async () => null),
            res => {
              presets.store?.adopt(res.preset);
            },
          )
        : null,
    [active, presets.store],
  );
  const referenceLookState = useObservable(referenceLook, IDLE_REFERENCE_LOOK);
  const exportRecipes = useExportRecipes(active, route.name === 'export');
  const albumLayout = useAlbumLayout(active, sessionId, route.name === 'export');
  const delivery = useDeliveryProfile(active);
  const provenance = useMemo(
    () =>
      active
        ? new ProvenanceController(
            imageBase64 => active.verifyProvenance(imageBase64),
            provenancePicker ?? (async () => null),
          )
        : null,
    [active],
  );
  const provenanceState = useObservable(provenance, IDLE_PROVENANCE);
  const sync = useSessionSync(active, sessionId, user?.id ?? null, queueStorage);
  const tools = useSessionTools(active, sync.session, sync);
  const statsWatcher = useMemo(
    () => (active && sessionId ? new SessionStatsWatcher(active, sessionId) : null),
    [active, sessionId],
  );
  const batch = useObservable(tools.batch, IDLE_BATCH);
  const inbox = useObservable(tools.inbox, IDLE_INBOX);
  const previewUrls = useMemo(
    () => (active ? new PreviewUrls(active, Date.now, previewFiles) : null),
    [active],
  );
  useEffect(() => () => previewUrls?.dispose(), [previewUrls]);
  const deviceExporter = useMemo(
    () =>
      active && previewUrls
        ? createDeviceExporter(
            active,
            previewUrls,
            () => delivery.store?.getSnapshot().profile ?? null,
          )
        : null,
    [active, previewUrls, delivery.store],
  );

  const deletion = useMemo<DeletionActions | null>(
    () =>
      active
        ? {
            info: async () => {
              try {
                return await active.deletionInfo();
              } catch (e) {
                if (toApiError(e).isNotConfigured) return null;
                throw e;
              }
            },
            remove: (info, input) =>
              deleteAccount(
                { client: active, oidc, wipeFiles: wipeLocalFiles, onDeleted: onAccountDeleted },
                info,
                input,
              ),
            manageSubscriptions: () => openUrl(SUBSCRIPTIONS_URL),
            saveData: deviceExporter ? () => deviceExporter.saveAccountData() : undefined,
          }
        : null,
    [active, oidc, openUrl, deviceExporter, onAccountDeleted],
  );

  const uploaded = useMemo(
    () => new Set(sync.images.filter(i => i.assets?.preview).map(i => i.clientId)),
    [sync.images],
  );
  const onServer = useMemo(() => {
    // Chưa biết nơi nào đọc được (đang hỏi, hoặc hỏi hỏng) thì đừng doạ là khách không
    // thấy ảnh nào.
    const unknown = storage.options.length === 0;
    const readable = new Set<string>(
      storage.options.filter(o => o.capabilities.includes('serverSideRender')).map(o => o.provider),
    );
    return new Set(
      sync.images
        .filter(i => [i.assets?.preview, i.assets?.thumb].some(a => a?.provider && (unknown || readable.has(a.provider))))
        .map(i => i.id),
    );
  }, [sync.images, storage.options]);
  const tether = useTether(source, active, sessionId, {
    alreadyUploaded: id => uploaded.has(id),
    storage: queueStorage,
    accountId: user?.id ?? null,
  });

  // Máy chủ vừa nhận một lô ảnh: kéo về để ảnh có id thật và chấm sao được.
  const { sync: pull } = sync;
  useEffect(() => {
    if (tether.syncTick > 0) void pull();
  }, [tether.syncTick, pull]);

  const shots: ShotView[] = useMemo(
    () =>
      sync.images.map(img =>
        toShotView(img, sync.edits.get(img.id), previewUriFor(img, tether.localPreviews)),
      ),
    [sync.images, sync.edits, tether.localPreviews, locale],
  );

  const camera: CameraView | null = tether.camera
    ? {
        model: tether.camera.model,
        transport: tether.camera.transport,
        battery: tether.battery,
      }
    : null;

  const sessionViews: SessionView[] = useMemo(
    () =>
      sessions.sessions.map(s =>
        // Rời buổi chụp là nhả máy ảnh, nên ở màn hình danh sách không có buổi
        // nào đang tether.
        toSessionView(s, false),
      ),
    [sessions.sessions, locale],
  );
  const clientViews: ClientView[] = useMemo(
    () => clientsBook.clients.map(toClientView),
    [clientsBook.clients, locale],
  );
  const detailSessionViews: SessionView[] = useMemo(
    () => clientDetail.sessions.map(s => toSessionView(s, false)),
    [clientDetail.sessions, locale],
  );
  const detailClient = route.name === 'clientDetail'
    ? clientViews.find(c => c.id === route.clientId) ?? null
    : null;

  const openSession = (id: string) => {
    const found = sessionViews.find(s => s.id === id);
    resetSessionView();
    setRoute({ name: 'tether', sessionId: id, title: found?.name ?? t('shooting_session') });
  };

  const createSession = async (name: string, clientName: string, clientId?: string) => {
    const created = await client.createSession(name, clientName || undefined, undefined, clientId);
    resetSessionView();
    setRoute({ name: 'tether', sessionId: created.ID, title: created.Name });
  };

  const [openError, setOpenError] = useState<string | null>(null);
  const back = () => setRoute(backFrom);

  // --- Google Drive ---

  const [driveStatus, setDriveStatus] = useState<DriveActions['status']>(null);
  const { reload: reloadStorage } = storage;

  const finishDrive = useCallback(
    async (code: string, state: string) => {
      await client.linkDrive(code, state);
      setDriveStatus({ tone: 'info', text: t('google_drive_connected') });
      reloadStorage();
    },
    [client, reloadStorage],
  );

  const onDeepLink = useCallback(
    (url: string | null) => {
      if (url && parseStudioInviteToken(url)) {
        setRoute({ name: 'storage' });
        setPendingInvite(url);
        return;
      }
      const cb = url ? parseDriveDeepLink(url) : null;
      if (!cb) return;
      setRoute({ name: 'storage' });
      if (cb.kind === 'denied') {
        setDriveStatus({ tone: 'danger', text: t('you_did_not_grant_access_to_google_drive') });
        return;
      }
      // Không tự kiểm `state` ở đây: chỉ máy chủ biết nó được ký cho ai. App có
      // thể vừa bị hệ điều hành tắt trong lúc người dùng ở trang Google.
      finishDrive(cb.code, cb.state).catch(e =>
        setDriveStatus({ tone: 'danger', text: errorText(e) }),
      );
    },
    [finishDrive],
  );

  const deepLink = useRef(onDeepLink);
  deepLink.current = onDeepLink;
  const signedIn = user !== null;
  useEffect(() => {
    // Chỉ nghe khi đã đăng nhập: liên kết Drive cần biết là của ai.
    if (!signedIn) return;
    if (!initialUrlUsed.current) {
      initialUrlUsed.current = true;
      Linking.getInitialURL().then(
        url => deepLink.current(url),
        () => {},
      );
    }
    const sub = Linking.addEventListener('url', e => deepLink.current(e.url));
    return () => sub?.remove();
  }, [signedIn, initialUrlUsed]);

  // --- gói dung lượng ---

  const { store: shop, ...plans } = usePurchases(active, purchases, user?.id ?? null);
  useEffect(() => {
    if (plans.changes > 0) reloadStorage();
  }, [plans.changes, reloadStorage]);
  const shopActions = useMemo(
    () =>
      shop
        ? {
            offers: () => shop.offers(),
            buy: (id: string) => shop.buy(id),
            restore: () => shop.restore(),
            manage: () => shop.manage(),
            openLegal: (page: 'terms' | 'privacy') =>
              openUrl(legalUrl(baseUrl, page)),
          }
        : null,
    [shop, openUrl, baseUrl],
  );

  // --- đăng nhập ---

  const apple = providerState('apple', providers.data, providers.loading, oidc);
  const google = providerState('google', providers.data, providers.loading, oidc);

  // --- ảnh đang mở ---

  const imageId = 'imageId' in route ? route.imageId : null;
  const shot = imageId ? shots.find(x => x.id === imageId) : undefined;
  const editHistory = useEditHistory(
    active,
    route.name === 'photo' ? imageId ?? null : null,
    sync.session,
  );

  // Chỉ kết luận "đã xoá" khi danh sách đã về; trước đó mọi preset đều trông như mất.
  const missing = (id: string) =>
    presets.loaded && studioPresets.loaded && !allPresets.some(p => p.id === id);
  const lookOf = (x: ShotView): PhotoLook => ({
    ...DEFAULT_LOOK,
    ...x.adjustments,
    presetId: x.presetId ?? ORIGINAL_PRESET_ID,
    crop: x.crop ?? DEFAULT_LOOK.crop,
  });
  const look = shot ? lookOf(shot) : DEFAULT_LOOK;
  const saveLook = (id: string, next: PhotoLook) => void sync.putEdit(id, photoLookPatch(next));

  const newShotsLook = sync.sessionLook ? fromRecord(sync.sessionLook) : null;
  const { session: openSync } = sync;
  const setNewShotsLook = openSync ? (l: LookRecord | null) => openSync.setSessionLook(l) : undefined;

  // Ảnh đang mở có thể không khớp bộ lọc (vừa bị máy khác sửa). Khi đó đi theo cả
  // buổi chụp, thay vì mất luôn nút trước / sau.
  const filtered = applyFilter(shots, filter).map(x => x.id);
  const order = imageId && !filtered.includes(imageId) ? shots.map(x => x.id) : filtered;
  const goTo = (id: string | null) =>
    id && route.name === 'photo' ? () => setRoute({ ...route, imageId: id }) : undefined;

  const cullShot = (id: string, action: CullAction) => {
    const [plan] = planCull([id], sync.edits, action);
    if (!plan || route.name !== 'photo') return;
    void sync.putEdit(id, toPatch(plan));
    const after = applyFilter(
      shots.map(x => (x.id === id ? { ...x, ...applyCull(toRequest(sync.edits.get(id)), action) } : x)),
      filter,
    ).map(x => x.id);
    const next = afterCull(order, after, id, action, autoAdvance);
    if (next === null) setRoute(backFrom);
    else if (next !== id) setRoute({ ...route, imageId: next });
  };

  const cullMany = (ids: string[], action: CullAction) =>
    void tools.batch?.apply(planCull(ids, sync.edits, action), cullLabel(action));

  const editError = sync.editError
    ? t('could_not_save_p0_p1', { p0: shots.find(x => x.id === sync.editErrorImageId)?.filename ?? t('edit'), p1: errorText(sync.editError) })
    : null;
  const dismissEditError = () => sync.session?.dismissEditError();

  const startExport = async (ids: string[] | null, opts: SessionExportOptions) => {
    if (!tools.exporter || !sync.session || !sessionId) return;
    await settleEdits(sync.session);
    if (ids) {
      await tools.exporter.startImages(ids, {
        longEdge: opts.longEdge,
        quality: opts.quality,
        watermark: opts.watermark,
      });
    } else await tools.exporter.startSession(sessionId, opts);
  };

  const saveSidecars = async (title: string, adjustments: boolean) => {
    if (!deviceExporter || !sync.session || !sessionId) return;
    const pending = await sync.session.flush();
    if (pending) throw pending;
    await deviceExporter.saveSidecars(sessionId, title, adjustments);
  };

  const saveContactSheet = async (title: string, opts: ContactSheetOptions) => {
    if (!deviceExporter || !sync.session || !sessionId) return;
    const pending = await sync.session.flush();
    if (pending) throw pending;
    await deviceExporter.saveContactSheet(sessionId, title, opts);
  };

  const startRecipes = async (recipeIds: string[], opts: SessionExportOptions) => {
    if (!tools.recipeRun || !sync.session || !sessionId) return;
    await settleEdits(sync.session);
    if (route.name === 'export' && route.imageId) {
      await tools.recipeRun.startImage(route.imageId, recipeIds);
    } else {
      await tools.recipeRun.startSession(sessionId, recipeIds, {
        minRating: opts.minRating,
        flaggedOnly: opts.flaggedOnly,
      });
    }
  };

  const saveRecipeZip = async () => {
    if (!deviceExporter || !tools.recipeRun || route.name !== 'export') return;
    const runId = tools.recipeRun.getSnapshot().runId;
    if (!runId) return;
    await deviceExporter.saveRecipeZip(runId, route.title);
  };

  const saveAlbumPdf = async () => {
    if (!deviceExporter || !albumLayout.controller || route.name !== 'export') return;
    const jobId = albumLayout.controller.getSnapshot().jobId;
    if (!jobId) return;
    await deviceExporter.saveAlbumPdf(jobId, route.title);
  };

  const saveReceiptPdf = async (share: ShareSummary) => {
    if (!deviceExporter) throw new UserError(t('could_not_download_receipt_pdf'));
    await deviceExporter.saveReceiptPdf(share.id, receiptFileName(share));
  };

  /** Đúng thứ đang hiện trên màn hình, để bản dựng trên máy không khác màu. */
  const renderOf = (x: ShotView): DeviceRender => {
    const { presetId, amount, crop, ...rest } = lookOf(x);
    return {
      imageId: x.id,
      filename: x.filename,
      uri: x.uri,
      presetId,
      preset: allPresets.find(p => p.id === presetId),
      amount,
      adjustments: { ...rest, amount },
      crop,
    };
  };

  const prepareShare = async (opts: CreateShareOptions) => {
    if (opts.graded && sync.session) await settleEdits(sync.session);
  };

  const batchNotice = (
    <BatchNotice
      batch={batch}
      onUndo={() => void tools.batch?.undo()}
      onRetry={() => void tools.batch?.retry()}
      onDismiss={() => tools.batch?.dismiss()}
    />
  );

  const brandingActions: BrandingActions = {
    branding: brandingState.branding,
    loading: brandingState.loading,
    loaded: brandingState.loaded,
    error: brandingState.error ? errorText(brandingState.error) : null,
    saving: brandingState.saving,
    uploading: brandingState.uploading,
    onRetry: () => void albumBranding.reload(),
    save: async input => {
      await albumBranding.save(input);
    },
    uploadImage: async (kind, pngBase64) => {
      await albumBranding.uploadImage(kind, pngBase64);
    },
    removeImage: async kind => {
      await albumBranding.removeImage(kind);
    },
    pickImage: logoPicker,
  };

  const photoOrderSettingsActions: PhotoOrderSettingsActions = {
    settings: photoOrderSettingsState.settings,
    loading: photoOrderSettingsState.loading,
    loaded: photoOrderSettingsState.loaded,
    error: photoOrderSettingsState.error ? errorText(photoOrderSettingsState.error) : null,
    saving: photoOrderSettingsState.saving,
    onRetry: () => void photoOrderSettings.reload(),
    save: async input => {
      await photoOrderSettings.save(input);
    },
  };

  const bookingActions: BookingActions = {
    settings: bookingState.settings,
    settingsLoading: bookingState.settingsLoading,
    settingsLoaded: bookingState.settingsLoaded,
    settingsSaving: bookingState.settingsSaving,
    packages: bookingState.packages,
    packagesLoading: bookingState.packagesLoading,
    packagesLoaded: bookingState.packagesLoaded,
    links: bookingState.links,
    linksLoading: bookingState.linksLoading,
    linkUrl: bookingState.linkUrl,
    requests: bookingState.requests,
    requestsLoading: bookingState.requestsLoading,
    requestsLoaded: bookingState.requestsLoaded,
    busyKey: bookingState.busyKey,
    error: bookingState.error,
    onReload: () => void bookingController.reload(),
    saveSettings: async input => {
      await bookingController.saveSettings(input);
    },
    savePackage: async (input, id) => {
      await bookingController.savePackage(input, id);
    },
    removePackage: async id => {
      await bookingController.removePackage(id);
    },
    createLink: async (title, days) => {
      await bookingController.createLink(title, days);
    },
    setLinkEnabled: async (link, enabled) => {
      await bookingController.setLinkEnabled(link, enabled);
    },
    revokeLink: async link => {
      await bookingController.revokeLink(link);
    },
    setStatus: async (req, to) => {
      await bookingController.setStatus(req, to);
    },
    setDeposit: async (req, paid, reference) => {
      await bookingController.setDeposit(req, paid, reference);
    },
    convert: async req => {
      await bookingController.convert(req);
    },
    copyText,
  };

  const photoPaymentsActions: PhotoPaymentsSectionActions = {
    transactions: photoPaymentsState.transactions,
    filter: photoPaymentsState.filter,
    loading: photoPaymentsState.loading,
    loaded: photoPaymentsState.loaded,
    loadError: photoPaymentsState.loadError,
    csv: photoPaymentsState.csv,
    preview: photoPaymentsState.preview,
    previewing: photoPaymentsState.previewing,
    applying: photoPaymentsState.applying,
    error: photoPaymentsState.error,
    lastApplied: photoPaymentsState.lastApplied,
    awaitingOrders: photoPaymentsState.awaitingOrders,
    awaitingLoading: photoPaymentsState.awaitingLoading,
    awaitingLoaded: photoPaymentsState.awaitingLoaded,
    awaitingError: photoPaymentsState.awaitingError,
    busyPaymentId: photoPaymentsState.busyPaymentId,
    matchError: photoPaymentsState.matchError,
    onReload: () => void photoPayments.reload(),
    onSetFilter: filter => void photoPayments.setFilter(filter),
    onSetCsv: csv => photoPayments.setCsv(csv),
    onPreview: () => void photoPayments.preview(),
    onApply: () => void photoPayments.apply(),
    onLoadAwaitingOrders: () => void photoPayments.loadAwaitingOrders(),
    onMatch: (paymentId, orderId) => void photoPayments.matchPayment(paymentId, orderId),
  };

  const studioReportsActions: StudioReportsActions | undefined =
    studioState.role === 'owner' && studioState.ownerId
      ? {
          ownerId: studioReportsState.ownerId,
          rangeKind: studioReportsState.rangeKind,
          from: studioReportsState.from,
          to: studioReportsState.to,
          groupBy: studioReportsState.groupBy,
          customFrom: studioReportsState.customFrom,
          customTo: studioReportsState.customTo,
          loading: studioReportsState.loading,
          loaded: studioReportsState.loaded,
          report: studioReportsState.report,
          error: studioReportsState.error,
          onSelectRange: kind => void studioReports.selectRange(kind),
          onSetCustomFrom: value => studioReports.setCustomFrom(value),
          onSetCustomTo: value => studioReports.setCustomTo(value),
          onApplyCustom: () => void studioReports.applyCustom(),
          onReload: () => void studioReports.reload(),
          onDownloadCsv: deviceExporter
            ? async () => {
                const cur = studioReportsState;
                if (!cur.ownerId) return;
                await deviceExporter.saveStudioReportCsv(cur.ownerId, cur.from, cur.to, cur.groupBy);
              }
            : undefined,
        }
      : undefined;

  const studioActions: StudioActions = {
    ownerId: studioState.ownerId,
    role: studioState.role,
    members: studioState.members,
    invites: studioState.invites,
    loading: studioState.loading,
    loaded: studioState.loaded,
    error: studioState.error ? errorText(studioState.error) : null,
    onRetry: () => void studio.reload(),
    createInvite: (role, opts) => studio.createInvite(role, opts),
    revokeInvite: id => studio.revokeInvite(id),
    changeRole: (userId, role) => studio.changeRole(userId, role),
    removeMember: userId => studio.removeMember(userId),
    transferOwnership: userId => studio.transferOwnership(userId),
    acceptInvite: input => studio.acceptInvite(input),
    currentUserId: user?.id,
    copyText,
    initialInvite: pendingInvite,
  };

  return (
    <PreviewUrlsContext.Provider value={previewUrls}>
      {/* Tai thỏ và thanh home xử lý ở ĐÚNG chỗ này, không rải vào từng màn hình. Trình
          duyệt không có tai thỏ nên bản xem trước không bao giờ chỉ ra nếu thiếu. */}
      <SafeAreaView style={s.root} edges={['top', 'bottom', 'left', 'right']}>
        <StatusBar barStyle="light-content" />

        {route.name === 'boot' && (
          <View style={s.center}>
            {bootError ? (
              <>
                <Notice tone="danger">{bootError}</Notice>
                <Button label={t('try_again')} onPress={() => setBootTick(t => t + 1)} />
                <Button
                  label={t('sign_in_with_another_account')}
                  variant="ghost"
                  onPress={() => {
                    client.tokens.set(null);
                    leave();
                  }}
                />
              </>
            ) : (
              <ActivityIndicator color={colors.textMuted} />
            )}
          </View>
        )}

        {route.name === 'signin' && (
          <SignInScreen
            apple={apple}
            google={google}
            onRetryProviders={providers.reload}
            notice={signInNotice}
            recovery={recovery}
            onOpenLegal={openLegal}
            onEmail={async (email, password, isSignUp) => {
              if (isSignUp) {
                enter((await client.signUp(email, password)).user);
                return null;
              }
              const res = await client.signIn(email, password);
              if (isMfaChallenge(res)) return { ticket: res.ticket, methods: res.methods };
              enter(res.user);
              return null;
            }}
            onMfa={async (ticket, factor) => {
              enter((await client.signInWithTOTP(ticket, factor)).user);
            }}
            onOidc={async provider => {
              const res = await submitOidc(oidc, provider, req => client.signInWithOIDC(req));
              if (res) enter(res.user);
            }}
          />
        )}

        {route.name === 'sessions' && (
          <SessionsScreen
            sessions={sessionViews}
            loading={sessions.loading}
            error={sessions.error ? errorText(sessions.error) : null}
            onRetry={sessions.reload}
            hasMore={sessions.hasMore}
            loadingMore={sessions.loadingMore}
            onLoadMore={sessions.loadMore}
            query={sessions.query}
            onSearch={sessions.search}
            onRename={editable ? sessions.rename : undefined}
            onDelete={editable ? sessions.remove : undefined}
            onOpenSession={openSession}
            onCreateSession={editable ? createSession : undefined}
            clients={clientViews}
            onCreateClient={
              clientsBook.book
                ? async input => toClientView(await clientsBook.book!.create(input))
                : undefined
            }
            onOpenClients={() => setRoute({ name: 'clients' })}
            onOpenSettings={() => {
              setDriveStatus(null);
              setRoute({ name: 'storage' });
            }}
          />
        )}

        {route.name === 'clients' && (
          <ClientsScreen
            clients={clientViews}
            loading={clientsBook.loading}
            error={clientsBook.error ? errorText(clientsBook.error) : null}
            onRetry={clientsBook.reload}
            hasMore={clientsBook.hasMore}
            loadingMore={clientsBook.loadingMore}
            onLoadMore={clientsBook.loadMore}
            query={clientsBook.query}
            onSearch={clientsBook.search}
            onCreate={
              clientsBook.book
                ? async input => {
                    await clientsBook.book!.create(input);
                  }
                : undefined
            }
            onOpenClient={id => setRoute({ name: 'clientDetail', clientId: id })}
            onBack={back}
          />
        )}

        {route.name === 'clientDetail' && detailClient && (
          <ClientDetailScreen
            client={detailClient}
            sessions={detailSessionViews}
            loading={clientDetail.loading}
            error={clientDetail.error ? errorText(clientDetail.error) : null}
            onRetry={clientDetail.reload}
            onSave={async input => {
              if (!clientsBook.book) return;
              await clientsBook.book.update(detailClient.id, input);
            }}
            onDelete={async () => {
              if (!clientsBook.book) return;
              await clientsBook.book.remove(detailClient.id);
              setRoute({ name: 'clients' });
            }}
            onDetach={async sessionId => {
              if (clientDetail.detail) await clientDetail.detail.detach(sessionId);
            }}
            onOpenSession={id => {
              const found = detailSessionViews.find(s => s.id === id);
              resetSessionView();
              setRoute({ name: 'tether', sessionId: id, title: found?.name ?? t('shooting_session') });
            }}
            onBack={back}
          />
        )}

        {route.name === 'clientDetail' && !detailClient && (
          <View style={s.center}>
            {clientsBook.loading ? (
              <ActivityIndicator color={colors.textMuted} />
            ) : (
              <EmptyState
                icon="☺"
                title={t('client_not_found')}
                body={t('the_client_may_have_been_deleted_from_another_de')}
                action={<Button label={t('back_to_clients')} onPress={() => setRoute({ name: 'clients' })} />}
              />
            )}
          </View>
        )}

        {/* Không hiện ở chế độ khách xem: máy đang nằm trong tay khách. */}
        {inbox.arrived && sessionId && route.name !== 'share' && route.name !== 'client' && (
          <View style={s.banner}>
            <Notice tone="info">
              {`${submissionHeadline(inbox.arrived.submission, inbox.arrived.limit)}.`}
            </Notice>
            <View style={s.bannerActions}>
              <Button
                label={t('view_list')}
                variant="secondary"
                onPress={() => {
                  if ('sessionId' in route) setRoute({ name: 'share', sessionId: route.sessionId, title: route.title });
                }}
              />
              <Button label={t('later')} variant="ghost" onPress={() => tools.inbox?.dismiss()} />
            </View>
          </View>
        )}

        {route.name === 'tether' && (
          <>
            {sync.error ? (
              <View style={s.banner}>
                <Notice tone="danger">{errorText(sync.error)}</Notice>
              </View>
            ) : null}
            {editError ? (
              <View style={s.banner}>
                <Notice tone="danger">{editError}</Notice>
                <Button label={t('got_it')} variant="ghost" onPress={dismissEditError} />
              </View>
            ) : null}
            {sync.storageError || tether.storageError ? (
              <View style={s.banner}>
                <Notice tone="warning">{sync.storageError ?? tether.storageError}</Notice>
              </View>
            ) : null}
            <TetherScreen
              title={route.title}
              shots={shots}
              camera={editable ? camera : null}
              demo={demo?.on}
              tether={editable ? tether : undefined}
              presets={[...allPresets]}
              newShotsLook={editable ? newShotsLook : null}
              newShotsPresetMissing={editable && !!newShotsLook && missing(newShotsLook.presetId)}
              onSetNewShotsLook={editable ? setNewShotsLook : undefined}
              updates={sync.feed}
              readOnly={!editable}
              tools={editable ? {
                filter,
                onFilterChange: setFilter,
                selection,
                onSelectionChange: setSelection,
                batch,
                onAction: cullMany,
                onPasteLook: copied
                  ? ids => void tools.batch?.apply(planPaste(copied, ids, sync.edits), t('look_pasted_to'))
                  : undefined,
                onUndo: () => void tools.batch?.undo(),
                onRetry: () => void tools.batch?.retry(),
                onDismiss: () => tools.batch?.dismiss(),
                onExport: ids => setRoute({ ...route, name: 'export', ids }),
                onSuggest: () => setRoute({ ...route, name: 'suggest' }),
                onImport: () => setRoute({ ...route, name: 'import' }),
                onShare: () => setRoute({ ...route, name: 'share' }),
                onStats: () => setRoute({ ...route, name: 'stats' }),
                onRename: () => setRoute({ ...route, name: 'rename' }),
                submitted: inbox.shares?.filter(x => x.submission).length,
                off: tools.off,
                sidecars: !!deviceExporter,
              } : undefined}
              onOpenShot={opened => {
                // Ảnh vừa chụp mà máy chủ chưa nhận thì chưa có id để lưu chỉnh sửa.
                const known = shots.find(
                  x => x.id === opened.id || (!!opened.clientId && x.clientId === opened.clientId),
                );
                if (known) {
                  setRoute({
                    name: 'photo',
                    sessionId: route.sessionId,
                    title: route.title,
                    imageId: known.id,
                  });
                }
              }}
              onBack={back}
            />
          </>
        )}

        {(route.name === 'photo' || route.name === 'client') && !shot && (
          <View style={s.center}>
            <EmptyState
              icon="◌"
              title={t('photo_is_no_longer_in_this_session')}
              body={t('the_photo_may_have_just_been_deleted_from_anothe')}
              action={
                <Button
                  label={t('back_to_grid')}
                  onPress={() =>
                    setRoute({ name: 'tether', sessionId: route.sessionId, title: route.title })
                  }
                />
              }
            />
          </View>
        )}

        {route.name === 'photo' && shot && (
          <PhotoScreen
            shot={shot}
            presets={[...allPresets]}
            look={look}
            presetMissing={missing(look.presetId)}
            readOnly={!editable}
            onLookChange={saveLook}
            newShotsLook={editable ? newShotsLook : null}
            onSetNewShotsLook={editable ? setNewShotsLook : undefined}
            copied={copied}
            onCopyLook={editable ? setCopied : undefined}
            error={editError}
            onDismissError={dismissEditError}
            onCull={editable ? action => cullShot(shot.id, action) : undefined}
            onTagsChange={editable ? tags => void sync.putEdit(shot.id, { tags }) : undefined}
            position={position(order, shot.id)}
            onPrevious={goTo(previousId(order, shot.id))}
            onNext={goTo(nextId(order, shot.id))}
            autoAdvance={autoAdvance}
            onAutoAdvanceChange={editable ? setAutoAdvance : undefined}
            onExport={
              !editable || (tools.off.export && !deviceExporter)
                ? undefined
                : () => setRoute({ ...route, name: 'export', ids: [shot.id], imageId: shot.id })
            }
            onManagePresets={editable ? () => setRoute({ ...route, name: 'presets' }) : undefined}
            onSavePreset={editable && presets.store ? (name, a) => presets.store!.createFrom(name, a) : undefined}
            onBack={back}
            onClientMode={() => setRoute({ ...route, name: 'client' })}
            history={editable ? {
              available: editHistory.available,
              entries: editHistory.entries,
              loading: editHistory.loading,
              error: editHistory.error ? errorText(editHistory.error) : null,
              restoringId: editHistory.restoringId,
              restoreError: editHistory.restoreError ? errorText(editHistory.restoreError) : null,
              onOpen: editHistory.reload,
              onRetry: editHistory.reload,
              onRestore: editHistory.restore,
            } : null}
          />
        )}

        {route.name === 'client' && shot && (
          <ClientReviewScreen
            shot={shot}
            presets={[...allPresets]}
            presetId={look.presetId}
            amount={look.amount}
            adjustments={look}
            crop={look.crop}
            onExit={back}
          />
        )}

        {route.name === 'import' && (
          <ImportScreen
            title={route.title}
            cameraId={tether.camera?.id ?? null}
            load={tether.browseCard}
            onImport={ids => {
              if (tether.importItems(ids) > 0) back();
            }}
            error={tether.error}
            onBack={back}
          />
        )}

        {route.name === 'suggest' && tools.culling && (
          <SuggestScreen
            title={route.title}
            shots={shots}
            watcher={tools.culling}
            onAction={cullMany}
            footer={batchNotice}
            onBack={back}
          />
        )}

        {route.name === 'share' && tools.api && tools.inbox && (
          <ShareScreen
            title={route.title}
            shots={shots}
            api={tools.api}
            inbox={tools.inbox}
            sessionId={route.sessionId}
            copyText={copyText}
            onBeforeCreate={prepareShare}
            onServer={onServer}
            onFlagPicks={ids => cullMany(ids, { type: 'flag', value: true })}
            onShowInGrid={(ids, label) => {
              setFilter({ ...DEFAULT_FILTER, only: { label, ids: new Set(ids) } });
              setSelection(null);
              back();
            }}
            onExport={tools.off.export ? undefined : ids => setRoute({ ...route, name: 'export', ids })}
            onDownloadReceiptPdf={deviceExporter ? saveReceiptPdf : undefined}
            photoOrders={{
              orders: {
                list: shareId => tools.api!.listSharePhotoOrders(shareId),
                setStatus: (shareId, orderId, status) => tools.api!.setPhotoOrderStatus(shareId, orderId, status),
                setPaid: (shareId, orderId, paid) => tools.api!.setPhotoOrderPaid(shareId, orderId, paid),
              },
              downloads: deviceExporter
                ? {
                    labZip: async order => {
                      await deviceExporter.savePhotoOrderLabZip(order.shareId, order.id, order.code);
                    },
                    sheet: async (order, kind) => {
                      await deviceExporter.savePhotoOrderSheet(order.shareId, order.id, order.code, kind);
                    },
                  }
                : undefined,
            }}
            footer={batchNotice}
            onBack={back}
          />
        )}

        {route.name === 'stats' && statsWatcher && (
          <StatsScreen title={t('session_statistics')} onBack={back} watcher={statsWatcher} />
        )}

        {route.name === 'rename' && sync.session && (
          <RenameScreen
            title={t('batch_rename')}
            sessionName={route.title}
            shots={shots}
            onBack={back}
            onApply={async ({ pattern, start }) => {
              const res = await sync.session!.renameImages({ pattern, start });
              return { count: res.count };
            }}
          />
        )}

        {route.name === 'export' && tools.exporter && (
          <ExportScreen
            title={route.title}
            shots={shots}
            exporter={tools.exporter}
            ids={route.ids}
            single={!!route.imageId}
            serverOff={!!tools.off.export}
            onStart={startExport}
            onOpenResult={job => {
              if (!job.imageId) return;
              client
                .downloadUrl(job.imageId, 'export')
                .then(ticket => {
                  // Trình duyệt không gửi kèm header được, mở ra chỉ thấy lỗi của Google.
                  if (ticket.headers && Object.keys(ticket.headers).length > 0) {
                    throw new UserError(
                      t('the_export_is_in_your_storage_in_the_session_s_d'),
                    );
                  }
                  return openUrl(ticket.url);
                })
                .catch(e => setOpenError(errorText(e)));
            }}
            onSaveResult={
              deviceExporter
                ? async job => {
                    if (!job.imageId) return;
                    const name = shots.find(x => x.id === job.imageId)?.filename ?? 'anh';
                    await deviceExporter.saveExported(job.imageId, name);
                  }
                : undefined
            }
            device={
              deviceExporter && shot
                ? {
                    save: () => deviceExporter.save(renderOf(shot)),
                    upload: () => deviceExporter.upload(renderOf(shot)),
                  }
                : undefined
            }
            sidecars={
              deviceExporter
                ? {
                    count: shots.filter(x => sync.edits.has(x.id)).length,
                    save: adjustments => saveSidecars(route.title, adjustments),
                  }
                : undefined
            }
            contactSheet={
              deviceExporter ? { save: opts => saveContactSheet(route.title, opts) } : undefined
            }
            recipes={
              exportRecipes.store
                ? {
                    recipes: exportRecipes.recipes,
                    loading: exportRecipes.loading,
                    loaded: exportRecipes.loaded,
                    enabled: exportRecipes.enabled,
                    error: exportRecipes.error ? errorText(exportRecipes.error) : null,
                    onRetry: () => void exportRecipes.store?.reload(),
                    onCreate: draft => exportRecipes.store!.create(draft),
                    onUpdate: (id, draft) => exportRecipes.store!.update(id, draft),
                    onDelete: id => exportRecipes.store!.remove(id),
                  }
                : undefined
            }
            recipeRun={tools.recipeRun ?? undefined}
            onStartRecipes={startRecipes}
            onSaveRecipeZip={deviceExporter ? saveRecipeZip : undefined}
            albumLayout={
              albumLayout.controller
                ? {
                    draft: albumLayout.draft,
                    preview: albumLayout.preview,
                    previewing: albumLayout.previewing,
                    previewError: albumLayout.previewError,
                    enabled: albumLayout.enabled,
                    status: albumLayout.status,
                    error: albumLayout.error,
                    result: albumLayout.result,
                    jobId: albumLayout.jobId,
                    downloadReady: albumLayoutDownloadReady(albumLayout),
                    onDraft: patch => albumLayout.controller!.update(patch),
                    onRetryPreview: () => void albumLayout.controller!.preview(),
                    onCreate: () => albumLayout.controller!.start(),
                    onSavePdf: deviceExporter ? saveAlbumPdf : undefined,
                  }
                : undefined
            }
            openError={openError}
            onBack={() => {
              setOpenError(null);
              back();
            }}
          />
        )}

        {route.name === 'presets' && presets.store && (
          <PresetsScreen
            presets={presets.presets}
            studio={
              studioPresets.store
                ? ({
                    presets: studioPresets.presets,
                    loading: studioPresets.loading,
                    loaded: studioPresets.loaded,
                    error: studioPresets.error ? errorText(studioPresets.error) : null,
                    canManage: editable,
                    canApply: editable && !!shot,
                    canSetNewShots: editable && !!setNewShotsLook,
                    imagePresetId: shot ? lookOf(shot).presetId : undefined,
                    newShotsPresetId: newShotsLook?.presetId,
                    onRetry: () => void studioPresets.store?.reload(),
                    onCreate: (name, cube) => studioPresets.store!.create(name, cube),
                    onCreateFromCurrent:
                      editable && shot
                        ? async name => {
                            await studioPresets.store!.createFrom(name, lookOf(shot));
                          }
                        : undefined,
                    onRename: (id, name) => studioPresets.store!.rename(id, name),
                    onDelete: id => studioPresets.store!.remove(id),
                    onUnpublish: async id => {
                      await studioPresets.store!.unpublish(id);
                      await presets.store?.reload();
                    },
                    onPublishPersonal: async id => {
                      await studioPresets.store!.publish(id);
                      await presets.store?.reload();
                    },
                    onDownloadLut: id => studioPresets.store!.ensureLut(id),
                    onApplyToImage:
                      editable && shot
                        ? async preset => {
                            const cur = lookOf(shot);
                            saveLook(
                              shot.id,
                              preset.basic
                                ? {
                                    ...cur,
                                    ...basicAdjustments(preset.basic, preset),
                                    presetId: ORIGINAL_PRESET_ID,
                                  }
                                : { ...cur, presetId: preset.id, amount: 1 },
                            );
                          }
                        : undefined,
                    onUseForNewShots:
                      editable && shot && setNewShotsLook
                        ? async preset => {
                            const cur = lookOf(shot);
                            const next = preset.basic
                              ? {
                                  ...cur,
                                  ...basicAdjustments(preset.basic, preset),
                                  presetId: ORIGINAL_PRESET_ID,
                                }
                              : { ...cur, presetId: preset.id, amount: 1 };
                            await setNewShotsLook(toSessionLook(next, allPresets));
                          }
                        : undefined,
                  } satisfies StudioPresetsActions)
                : undefined
            }
            loading={presets.loading}
            error={presets.error ? errorText(presets.error) : null}
            onRetry={() => void presets.store?.reload()}
            onCreate={(name, cube) => presets.store!.create(name, cube)}
            onRename={(id, name) => presets.store!.rename(id, name)}
            onDelete={id => presets.store!.remove(id)}
            pickCubeFile={pickCubeFile}
            referenceLook={
              referenceLook
                ? ({
                    state: referenceLookState,
                    canPick: !!tracePicker,
                    canApply: !!shot,
                    onPickSource: () => void referenceLook.pickSource(),
                    onPickReference: () => void referenceLook.pickReference(),
                    onStrengthChange: v => referenceLook.setStrength(v),
                    onSubmit: name => void referenceLook.submit(name),
                    onReset: () => referenceLook.reset(),
                    onApply:
                      shot && referenceLookState.result
                        ? async () => {
                            const res = referenceLookState.result!;
                            saveLook(shot.id, { ...lookOf(shot), presetId: res.preset.id, amount: 1 });
                          }
                        : undefined,
                    onUseForNewShots:
                      shot && setNewShotsLook && referenceLookState.result
                        ? async () => {
                            const res = referenceLookState.result!;
                            const list = allPresets.some(p => p.id === res.preset.id)
                              ? allPresets
                              : [...allPresets, { id: res.preset.id, name: res.preset.name }];
                            const next = { ...lookOf(shot), presetId: res.preset.id, amount: 1 };
                            await setNewShotsLook(toSessionLook(next, list));
                          }
                        : undefined,
                  } satisfies ReferenceLookActions)
                : undefined
            }
            onBack={back}
          />
        )}

        {route.name === 'storage' && (
          <StorageScreen
            locale={locale}
            onChangeLocale={changeLocale}
            options={storage.options}
            selected={storage.selected}
            usage={storage.usage}
            loading={storage.loading}
            error={storage.error ? errorText(storage.error) : null}
            onRetry={storage.reload}
            onSelect={storage.select}
            purchases={shopActions && { ...plans, ...shopActions }}
            drive={{
              open: async () => {
                setDriveStatus(null);
                const { url } = await client.driveAuthUrl();
                await openUrl(url);
              },
              finish: finishDrive,
              status: driveStatus,
            }}
            credentials={credentials}
            totp={totpActions}
            deletion={deletion}
            clients={
              active ? { open: () => setRoute({ name: 'clients' }) } : undefined
            }
            studio={studioActions}
            branding={brandingState.enabled ? brandingActions : undefined}
            photoOrders={photoOrderSettingsActions}
            booking={bookingActions}
            photoPayments={photoPaymentsActions}
            reports={studioReportsActions}
            audit={{
              events: auditLog.events,
              loading: auditLog.loading,
              loadingMore: auditLog.loadingMore,
              loaded: auditLog.loaded,
              hasMore: auditLog.hasMore,
              available: auditLog.available,
              error: auditLog.error ? errorText(auditLog.error) : null,
              onRetry: auditLog.reload,
              onLoadMore: auditLog.loadMore,
            }}
            copyText={copyText}
            demo={demo}
            about={{ version, open: openLegal }}
            account={{
              email: user?.email,
              name: user?.name,
              linkable: [
                ...(apple.enabled ? (['apple'] as const) : []),
                ...(google.enabled ? (['google'] as const) : []),
              ],
              link: async provider => {
                const done = await submitOidc(oidc, provider, async req => {
                  await client.linkIdentity(req);
                  return true;
                });
                return done ?? false;
              },
              signOut: () => {
                // Đưa về đăng nhập ngay; máy chủ có trả lời hay không thì token
                // cục bộ cũng đã bị xoá.
                client.signOut().catch(() => {});
                leave();
              },
              signOutEverywhere: async () => {
                await client.signOutEverywhere();
                leave();
              },
            }}
            delivery={
              delivery.store && delivery.enabled
                ? {
                    profile: delivery.profile,
                    loading: delivery.loading,
                    error: delivery.error ? errorText(delivery.error) : null,
                    onRetry: () => void delivery.store?.reload(),
                    save: p => delivery.store!.save(p),
                  }
                : undefined
            }
            provenance={
              provenance
                ? {
                    state: provenanceState,
                    canPick: !!provenancePicker,
                    onRun: () => void provenance.run(),
                  }
                : undefined
            }
            onBack={back}
          />
        )}
      </SafeAreaView>
    </PreviewUrlsContext.Provider>
  );
}

function cullLabel(action: CullAction): string {
  switch (action.type) {
    case 'rate':
      return action.rating > 0 ? t('rated_p0_stars_on', { p0: action.rating }) : t('cleared_rating_of');
    case 'flag':
      return action.value ? t('flagged') : t('unflagged');
    case 'reject':
      return action.value ? t('rejected') : t('unrejected');
  }
}

const s = StyleSheet.create({
  root: { flex: 1, backgroundColor: colors.background },
  center: { flex: 1, justifyContent: 'center', padding: spacing.xl, gap: spacing.md },
  banner: { paddingHorizontal: spacing.lg, paddingTop: spacing.md },
  bannerActions: { flexDirection: 'row', gap: spacing.sm, paddingTop: spacing.sm },
});
