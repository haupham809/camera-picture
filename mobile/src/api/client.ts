/**
 * Client gọi backend.
 *
 * Bản đối ứng phía server: backend/internal/api. Các kiểu dữ liệu phải khớp với
 * backend/internal/protocol — không có codegen giữa hai bên, nên sửa một bên thì
 * phải sửa cả bên kia.
 */

import type { DeliveryProfile } from '../export/jpegMeta';
import type { ProvenanceVerifyResult } from '../export/provenance';
import { contactSheetPath, type ContactSheetOptions } from './contactSheet';
import {
  isMfaChallenge,
  type AccountStatus,
  type AuthErrorCode,
  type AuthProviders,
  type AuthResult,
  type BackupCodesResult,
  type BillingPlans,
  type DeleteAccountRequest,
  type DeletionInfo,
  type Entitlement,
  type OIDCSignInRequest,
  type SignInOutcome,
  type StorageOption,
  type StorageProvider,
  type StorageUsage,
  type TotpDisableRequest,
  type TotpSetup,
  type TotpStatus,
  type User,
} from '../account/types';

// ---------------------------------------------------------------------------
// Kiểu dữ liệu đồng bộ — phản chiếu backend/internal/protocol/sync.go
// ---------------------------------------------------------------------------

export type ImageFormat = 'NEF' | 'NRW' | 'JPEG' | 'HEIF' | 'TIFF' | 'MOV' | 'MP4' | 'unknown';
export type AssetTier = 'thumb' | 'preview' | 'proxy' | 'original' | 'export';

export interface Session {
  ID: string;
  UserID: string;
  Name: string;
  ClientName: string;
  /** Khách trong sổ khách hàng; vắng là buổi chụp chỉ có tên khách tự do như cũ. */
  ClientID?: string;
  StartedAt: string;
  Revision: number;
  /** Màu cho ảnh chụp tiếp; null là không đặt. */
  Look?: LookRecord | null;
}

/** Một khách trong sổ khách hàng (trường viết hoa vì server trả thẳng struct Go). */
export interface Client {
  ID: string;
  UserID: string;
  Name: string;
  Phone: string;
  Email: string;
  Note: string;
  CreatedAt: string;
  UpdatedAt: string;
}

export interface ClientInput {
  name: string;
  phone: string;
  email: string;
  note: string;
}

export interface ClientPage {
  clients: Client[];
  /** Con trỏ mờ do server cấp, rỗng khi đã hết. */
  nextBefore: string;
}

/** Màu dùng chung: cùng khoá và đơn vị với `EditRecord`. */
export interface LookRecord {
  presetId?: string;
  overrides?: Record<string, unknown>;
}

/** Buổi chụp trong danh sách, kèm số ảnh CHƯA XOÁ do server đếm. */
export interface SessionSummary extends Session {
  ShotCount: number;
}

export interface SessionPage {
  sessions: SessionSummary[];
  /** Con trỏ mờ do server cấp, rỗng khi đã hết. Đừng tự dựng hay phân tích nó. */
  nextBefore: string;
}

export interface ImageInput {
  clientId: string;
  filename: string;
  format: ImageFormat;
  byteSize: number;
  capturedAt: string;
  isRaw: boolean;
  /** Id do server cấp (`registerCamera`), không phải id của SDK: id lạ là 400 cả lô. */
  cameraId?: string;
  exif?: Record<string, unknown>;
}

/** Tên trường viết hoa vì server trả thẳng struct Go, như `Session`. */
export interface Camera {
  ID: string;
  Manufacturer: string;
  Model: string;
  Firmware: string;
  Transport: 'usb' | 'wifi';
  Capabilities: string[] | null;
  LastSeenAt: string;
}

export interface RegisterCameraRequest {
  manufacturer: string;
  model: string;
  firmware?: string;
  transport: 'usb' | 'wifi';
  /** Do đường capture báo, không suy từ tên hãng. */
  capabilities?: string[];
}

export interface AssetRecord {
  /** File này đang nằm ở đâu; vắng với dữ liệu cũ. */
  provider?: StorageProvider;
  storageKey: string;
  byteSize: number;
  width?: number;
  height?: number;
}

export interface ImageRecord {
  id: string;
  clientId: string;
  filename: string;
  format: ImageFormat;
  byteSize: number;
  capturedAt: string;
  isRaw: boolean;
  /** Có thể RỖNG, và đó là trạng thái bình thường: ảnh vẫn nằm trên thẻ nhớ. */
  assets?: Partial<Record<AssetTier, AssetRecord>>;
  cameraId?: string;
  exif?: Record<string, unknown>;
  /** Màu của buổi chụp lúc ảnh này tới server; hết tác dụng khi ảnh được chỉnh màu
   *  riêng. Đọc qua `effectiveLook`. */
  look?: LookRecord;
  revision: number;
  deleted: boolean;
  updatedAt: string;
}

export interface EditRecord {
  imageId: string;
  presetId?: string;
  overrides?: Record<string, unknown>;
  rating: number;
  flagged: boolean;
  rejected: boolean;
  /** Thẻ tự do của ảnh, đã chuẩn hoá (chữ thường, không trùng, đã sắp xếp).
   *  Vắng mặt nghĩa là ảnh chưa có thẻ. */
  tags?: string[];
  revision: number;
  updatedAt: string;
  updatedByDevice?: string;
}

/** Một trạng thái chỉnh sửa ĐÃ TỪNG được lưu trên máy chủ (không phải bản hiện tại). */
export interface EditHistoryEntry {
  id: string;
  imageId: string;
  revision: number;
  presetId?: string;
  overrides?: Record<string, unknown>;
  rating: number;
  flagged: boolean;
  rejected: boolean;
  tags?: string[];
  updatedByDevice?: string;
  recordedAt: string;
}

export interface BatchImagesResponse {
  ids: Record<string, string>;
  created: number;
  updated: number;
  revision: number;
}

/** Đổi tên hàng loạt theo mẫu. `start` vắng mặt nghĩa là 1. */
export interface RenameImagesRequest {
  pattern: string;
  start?: number;
  /** Vắng mặt hoặc rỗng nghĩa là mọi ảnh chưa xoá của buổi chụp. */
  imageIds?: string[];
}

export interface RenamedImage {
  id: string;
  oldFilename: string;
  newFilename: string;
}

export interface RenameImagesResponse {
  renamed: RenamedImage[];
  count: number;
}

// --- thống kê buổi chụp — phản chiếu backend/internal/protocol/stats.go ---

export interface StatBucket {
  value: string;
  count: number;
}

/** Ảnh thiếu thông số, đếm độc lập theo từng chiều (một ảnh có thể thiếu nhiều chiều). */
export interface SessionStatsMissing {
  /** Ảnh không có khoá EXIF nào. */
  noExif: number;
  lens: number;
  focal: number;
  iso: number;
  shutter: number;
}

/**
 * Thống kê một buổi chụp. Định nghĩa chỉ số và luật thiếu EXIF: docs/session-stats.md.
 * `kept` = ảnh chưa xoá và không bị rejected; `byHour` luôn 24 bucket giờ UTC.
 */
export interface SessionStats {
  sessionId: string;
  total: number;
  kept: number;
  rejected: number;
  flagged: number;
  keepRate: number;
  byHour: StatBucket[];
  byRating: StatBucket[];
  byLens: StatBucket[];
  byFocal: StatBucket[];
  byISO: StatBucket[];
  byShutter: StatBucket[];
  missing: SessionStatsMissing;
}

export interface ChangesResponse {
  images: ImageRecord[];
  edits: EditRecord[];
  revision: number;
  hasMore: boolean;
  /** Màu ĐANG đặt cho ảnh chụp tiếp, có ở mọi trang. */
  sessionLook?: LookRecord | null;
}

export interface PutEditRequest {
  presetId?: string;
  overrides?: Record<string, unknown>;
  rating: number;
  flagged: boolean;
  rejected: boolean;
  /** Ghi đè NGUYÊN trạng thái: bỏ trống hoặc [] là xoá hết thẻ. */
  tags?: string[];
  deviceId?: string;
}

export interface ConfirmAssetRequest {
  tier: AssetTier;
  storageKey: string;
  byteSize: number;
  width?: number;
  height?: number;
}

/**
 * Vé truy cập thẳng vào nơi lưu trữ — file KHÔNG đi qua Go API.
 *
 * `headers` không phải lúc nào cũng rỗng: Google Drive buộc phải kèm
 * Authorization. Bên nhận mà bỏ qua trường này sẽ nhận 401 từ Google.
 */
export interface AssetTicket {
  provider: StorageProvider;
  url: string;
  method: string;
  headers?: Record<string, string>;
  storageKey: string;
  /** ISO 8601. */
  expiresAt: string;
}

/** Khoá và đơn vị theo color/adjust.ts. Đọc phải qua `sanitize`: bản app khác có thể đã ghi. */
export type PresetBasic = Record<string, number>;

export interface PresetRecord {
  id: string;
  name: string;
  /** "studio" là preset trong thư viện dùng chung; vắng mặt là preset cá nhân. */
  scope?: 'personal' | 'studio';
  version: number;
  /** Có khi đây là bộ chỉnh màu người dùng tự lưu; khi đó preset không có LUT. */
  basic?: PresetBasic;
  /** Đường cong tông màu của preset chỉnh màu (xem color/toneCurve.ts). */
  toneCurve?: [number, number][];
  toneCurveRed?: [number, number][];
  toneCurveGreen?: [number, number][];
  toneCurveBlue?: [number, number][];
  createdAt: string;
  updatedAt: string;
}

/** Body tạo preset từ ảnh nguồn + ảnh tham chiếu. Ảnh là base64 thuần JPEG/PNG. */
export interface ReferenceLookRequest {
  name: string;
  sourceImageBase64: string;
  referenceImageBase64: string;
  /** 0..1, vắng thì máy chủ dùng 0.85. 0 là LUT danh tính. */
  strength?: number;
}

/** Độ lệch màu trước/sau trên ảnh nguồn (đơn vị OKLab, càng nhỏ càng gần mẫu). */
export interface ReferenceLookMetrics {
  before: number;
  after: number;
  reduced: number;
}

export interface ReferenceLookResult {
  preset: PresetRecord;
  metrics: ReferenceLookMetrics;
}

// ---------------------------------------------------------------------------
// Công thức xuất — phản chiếu backend/internal/recipe
// ---------------------------------------------------------------------------

export type RecipeLogoPosition = 'top-left' | 'top-right' | 'bottom-left' | 'bottom-right' | 'center';

export interface ExportRecipeLogo {
  position: RecipeLogoPosition;
  /** Bề rộng logo chia cho cạnh ngắn, 0.08..0.5. */
  scale: number;
  /** Độ rõ, 0.1..1. */
  opacity: number;
}

export interface ExportRecipeRecord {
  id: string;
  name: string;
  /** 0 nghĩa là giữ nguyên kích thước nguồn. */
  longEdge: number;
  /** 1..100. */
  quality: number;
  watermark?: string;
  watermarkLogo?: ExportRecipeLogo;
  /** Mẫu tên file: {goc}, {ten}, {ngay}, {so}. */
  filenamePattern: string;
  createdAt: string;
  updatedAt: string;
}

/** Body tạo/sửa: trường vắng nhận mặc định của server. */
export interface ExportRecipeInput {
  name: string;
  longEdge?: number;
  quality?: number;
  watermark?: string;
  watermarkLogo?: { position?: RecipeLogoPosition; scale?: number; opacity?: number };
  filenamePattern?: string;
}

// ---------------------------------------------------------------------------
// Nhật ký hoạt động — phản chiếu backend/internal/audit
// ---------------------------------------------------------------------------

/** Mã ổn định do server cấp; đừng so khớp chữ hiển thị. */
export type AuditAction =
  | 'auth.signup'
  | 'auth.signin'
  | 'auth.signin_totp'
  | 'auth.signin_oidc'
  | 'auth.signout_everywhere'
  | 'auth.totp_enable'
  | 'auth.totp_disable'
  | 'auth.totp_backup_codes'
  | 'session.delete'
  | 'image.delete'
  | 'preset.create'
  | 'preset.delete'
  | 'storage.select'
  | 'payment.import'
  | 'payment.match';

/** Một hoạt động tài khoản. Metadata chỉ gồm các khoá an toàn (provider/factor/kind). */
export interface AuditEvent {
  id: string;
  userId: string;
  action: AuditAction | string;
  targetKind?: string;
  targetId?: string;
  metadata?: Record<string, string>;
  createdAt: string;
}

export interface AuditPage {
  events: AuditEvent[];
  /** Con trỏ mờ cho trang sau; vắng/rỗng khi đã hết. */
  nextBefore?: string;
}

// ---------------------------------------------------------------------------
// Nhóm studio — phản chiếu api/studio_http.go
// ---------------------------------------------------------------------------

export type StudioRole = 'owner' | 'editor' | 'viewer';

export interface StudioMember {
  userId: string;
  role: StudioRole;
  joinedAt?: string;
  name?: string;
  email?: string;
}

export interface StudioInvite {
  id: string;
  role: StudioRole;
  createdAt: string;
  expiresAt: string;
  revokedAt?: string;
  maxUses: number;
  uses: number;
  active: boolean;
}

export interface StudioInfo {
  studioOwnerId: string;
  role: StudioRole;
  members: StudioMember[];
  invites?: StudioInvite[];
}

export interface StudioInviteCreated {
  id: string;
  url: string;
  token: string;
  role: StudioRole;
  expiresAt: string;
  maxUses: number;
}

export interface StudioMembership {
  studioOwnerId: string;
  role: StudioRole;
}

// --- thương hiệu album (phản chiếu gallery/branding.go) ---

export type BrandingImageKind = 'logo' | 'cover';

export interface AlbumBrandingImageInfo {
  width: number;
  height: number;
  byteSize: number;
  sha256: string;
  updatedAt: string;
  /** PNG đã chuẩn hoá (mất EXIF/ICC), base64. */
  pngBase64: string;
}

export interface AlbumBranding {
  studioName: string;
  /** Màu người dùng chọn (#rrggbb) hoặc rỗng = mặc định. */
  accent: string;
  /** Màu máy chủ đã điều chỉnh để đủ tương phản trên nền album khách. */
  resolvedAccent: string;
  /** Màu chữ (#000000 hoặc #ffffff) đặt trên nền màu nhấn. */
  accentInk: string;
  greeting: string;
  logo: AlbumBrandingImageInfo | null;
  cover: AlbumBrandingImageInfo | null;
}

export interface AlbumBrandingInput {
  studioName: string;
  accent: string;
  greeting: string;
}

// ---------------------------------------------------------------------------
// Lỗi
// ---------------------------------------------------------------------------

export type ApiErrorCode =
  | AuthErrorCode
  | 'not_found'
  | 'not_configured'
  | 'quota_exceeded'
  | 'not_linked'
  | 'empty_session'
  | 'forbidden'
  | 'network'
  | 'receipt_invalid'
  | 'order_state'
  | 'orders_closed'
  | 'booking_state'
  | 'payment_state'
  | 'invalid_signature'
  | 'payload_too_large'
  | 'receipt_exists';

/**
 * Lỗi từ API.
 *
 * `code` là chuỗi ổn định do server cấp — xử lý theo nó, đừng bao giờ so khớp
 * `message`. Message dành cho con người đọc và server được phép đổi bất cứ lúc nào.
 */
export class ApiError extends Error {
  constructor(
    readonly code: ApiErrorCode,
    message: string,
    readonly status: number = 0,
  ) {
    super(message);
    this.name = 'ApiError';
  }

  /** Phiên hết hạn hoặc bị thu hồi — giao diện phải đưa người dùng về đăng nhập. */
  get isUnauthorized(): boolean {
    return this.code === 'unauthorized';
  }

  /** Tính năng chưa được bật trên máy chủ này. Giao diện nên ẩn nút, không báo lỗi. */
  get isNotConfigured(): boolean {
    return this.code === 'not_configured';
  }
}

// ---------------------------------------------------------------------------
// Client
// ---------------------------------------------------------------------------

export interface TokenStore {
  get(): string | null;
  set(token: string | null): void;
}

/**
 * Bộ nhớ token bền, nạp bất đồng bộ.
 *
 * Mọi thư viện Keychain/Keystore đều bất đồng bộ, còn ApiClient cần đọc token
 * ngay lúc dựng request. `hydrate` nối hai bên: App gọi nó MỘT lần lúc khởi động
 * để kéo token vào RAM, sau đó `get` là đồng bộ.
 */
export interface PersistentTokenStore extends TokenStore {
  hydrate(): Promise<void>;
}

/**
 * Dựng TokenStore bền từ một kho an toàn.
 *
 * `secure` là chỗ cắm phần native; bản iOS nằm ở platform/sessionTokens.ts.
 */
export function persistentTokenStore(secure: {
  read(): Promise<string | null>;
  write(token: string): Promise<unknown>;
  clear(): Promise<unknown>;
}): PersistentTokenStore {
  let token: string | null = null;
  // Ghi nối đuôi: đăng nhập ngay sau khi đăng xuất mà hai lệnh ghi chạy song song
  // thì lệnh xoá có thể về sau cùng, và lần mở app kế tiếp mất phiên.
  let tail: Promise<unknown> = Promise.resolve();
  let touched = false;
  return {
    get: () => token,
    set: t => {
      token = t;
      touched = true;
      // Kho hỏng thì phiên vẫn dùng được trong RAM; chỉ mất việc nhớ đăng nhập.
      tail = tail.then(() => (t === null ? secure.clear() : secure.write(t))).catch(() => {});
    },
    hydrate: async () => {
      const saved = await secure.read().catch(() => null);
      if (!touched) token = saved;
    },
  };
}

/**
 * Bộ nhớ token đơn giản trong RAM.
 *
 * Bản dùng thật phải lưu vào Keychain (iOS) hoặc Keystore (Android), KHÔNG phải
 * AsyncStorage: AsyncStorage không được mã hoá, và token phiên ở đó đọc được bởi
 * bất kỳ tiến trình nào truy cập được thư mục của app trên máy đã jailbreak/root.
 */
export function memoryTokenStore(initial: string | null = null): TokenStore {
  let token = initial;
  return {
    get: () => token,
    set: t => {
      token = t;
    },
  };
}

export interface ClientOptions {
  baseUrl: string;
  tokens?: TokenStore;
  /** Tách ra để test được mà không cần mạng thật. */
  fetchImpl?: typeof fetch;
  /** Bị gọi khi server trả 401 — giao diện dùng để đưa về màn hình đăng nhập. */
  onUnauthorized?: () => void;
  /**
   * Thời hạn mỗi request, mili giây.
   *
   * `fetch` không có thời hạn mặc định. Ở sảnh cưới, WiFi hay nối được mà không
   * có mạng: request treo vô hạn và giao diện quay mãi, không lỗi, không thử lại.
   */
  timeoutMs?: number;
}

const DEFAULT_TIMEOUT_MS = 20_000;

interface RequestOptions {
  /** 401 ở đây nghĩa là "thông tin vừa gửi sai", không phải "phiên đã hết hạn". */
  credentialCheck?: boolean;
  /** Thay thời hạn chung, cho thao tác mà máy chủ cần nhiều thời gian. */
  timeoutMs?: number;
}

/** Máy chủ tự dừng sau 4 phút. */
const DELETE_ACCOUNT_TIMEOUT_MS = 250_000;

/** Khớp màu phải giải mã hai ảnh và dựng LUT 33³; 20 giây mặc định hơi sát. */
const REFERENCE_LOOK_TIMEOUT_MS = 60_000;

export class ApiClient {
  readonly tokens: TokenStore;
  private readonly baseUrl: string;
  private readonly doFetch: typeof fetch;
  private readonly onUnauthorized?: () => void;
  private readonly timeoutMs: number;

  constructor(opts: ClientOptions) {
    this.baseUrl = opts.baseUrl.replace(/\/+$/, '');
    this.tokens = opts.tokens ?? memoryTokenStore();
    // Bọc lại thay vì gán thẳng: gọi `this.doFetch(...)` với fetch của trình duyệt
    // sẽ đổi `this` và ném "Illegal invocation".
    this.doFetch = opts.fetchImpl ?? ((input, init) => fetch(input, init));
    this.onUnauthorized = opts.onUnauthorized;
    this.timeoutMs = opts.timeoutMs ?? DEFAULT_TIMEOUT_MS;
  }

  // --- xác thực ---

  /** Phương thức đăng nhập mà máy chủ này đã bật. Công khai, không cần token. */
  authProviders(): Promise<AuthProviders> {
    return this.request<AuthProviders>('GET', '/v1/auth/providers');
  }

  async signUp(email: string, password: string, name?: string): Promise<AuthResult> {
    const res = await this.request<AuthResult>(
      'POST',
      '/v1/auth/signup',
      { email, password, name },
      { credentialCheck: true },
    );
    this.tokens.set(res.token);
    return res;
  }

  /**
   * Đăng nhập email + mật khẩu.
   *
   * Tài khoản bật xác thực hai lớp trả `MfaChallenge` thay vì token: phải gọi
   * `signInWithTOTP` với ticket + mã. CHỈ lưu token khi thực sự có token.
   */
  async signIn(email: string, password: string): Promise<SignInOutcome> {
    const res = await this.request<SignInOutcome>(
      'POST',
      '/v1/auth/signin',
      { email, password },
      { credentialCheck: true },
    );
    if (!isMfaChallenge(res)) this.tokens.set(res.token);
    return res;
  }

  /**
   * Hoàn tất đăng nhập hai lớp: đổi ticket + mã TOTP hoặc mã dự phòng lấy phiên.
   *
   * `credentialCheck` để 401 (mã sai, ticket hết hạn) không bị hiểu là phiên hết
   * hạn và đá người dùng đi nơi khác.
   */
  async signInWithTOTP(
    ticket: string,
    factor: { readonly code: string } | { readonly backupCode: string },
  ): Promise<AuthResult> {
    const body = 'code' in factor ? { ticket, code: factor.code } : { ticket, backupCode: factor.backupCode };
    const res = await this.request<AuthResult>('POST', '/v1/auth/signin/totp', body, {
      credentialCheck: true,
    });
    this.tokens.set(res.token);
    return res;
  }

  /** Trạng thái xác thực hai lớp. Ném `not_configured` khi máy chủ chưa có khoá mã hoá. */
  totpStatus(): Promise<TotpStatus> {
    return this.request<TotpStatus>('GET', '/v1/auth/totp');
  }

  /**
   * Bắt đầu bật TOTP. Trả bí mật + URI; tài khoản có mật khẩu phải gửi mật khẩu
   * hiện tại. Gọi lại thay bí mật đang chờ.
   */
  totpSetup(password?: string): Promise<TotpSetup> {
    return this.request<TotpSetup>(
      'POST',
      '/v1/auth/totp/setup',
      password ? { password } : {},
      // 401 ở đây là sai mật khẩu hiện tại, không phải phiên hết hạn.
      { credentialCheck: true },
    );
  }

  /** Xác nhận đã cài bí mật; trả 10 mã dự phòng — lần duy nhất thấy chúng. */
  totpConfirm(code: string): Promise<BackupCodesResult> {
    return this.request<BackupCodesResult>(
      'POST',
      '/v1/auth/totp/confirm',
      { code },
      { credentialCheck: true },
    );
  }

  /** Tắt TOTP bằng mã hiện tại, mã dự phòng hoặc mật khẩu. */
  totpDisable(req: TotpDisableRequest): Promise<void> {
    return this.request<void>(
      'POST',
      '/v1/auth/totp/disable',
      req,
      { credentialCheck: true },
    );
  }

  /** Tạo lại 10 mã dự phòng; mã cũ mất hiệu lực ngay. */
  totpRegenerateBackupCodes(code: string): Promise<BackupCodesResult> {
    return this.request<BackupCodesResult>(
      'POST',
      '/v1/auth/totp/backup-codes',
      { code },
      { credentialCheck: true },
    );
  }

  /**
   * Đăng nhập bằng Apple hoặc Google.
   *
   * `nonce` là BẮT BUỘC và phải là chuỗi ngẫu nhiên MỚI cho mỗi lần đăng nhập.
   * Client sinh nonce, gửi bản băm SHA-256 cho Apple/Google, và gửi bản GỐC lên
   * đây. Server từ chối mọi yêu cầu thiếu nonce, nên quên là đăng nhập hỏng ngay
   * chứ không âm thầm mất an toàn.
   */
  async signInWithOIDC(req: OIDCSignInRequest): Promise<AuthResult> {
    const res = await this.request<AuthResult>('POST', '/v1/auth/oidc', req, {
      credentialCheck: true,
    });
    this.tokens.set(res.token);
    return res;
  }

  /**
   * Gắn thêm một danh tính Apple/Google vào tài khoản ĐANG đăng nhập.
   *
   * Đây là lối ra tường minh cho lỗi `link_required`: server không tự ghép hai
   * tài khoản cùng email, nên người dùng phải đăng nhập cách cũ rồi bấm liên kết.
   */
  linkIdentity(req: OIDCSignInRequest): Promise<void> {
    return this.request<void>(
      'POST',
      '/v1/auth/link',
      { provider: req.provider, idToken: req.idToken, nonce: req.nonce },
      { credentialCheck: true },
    );
  }

  async signOut(): Promise<void> {
    const pending = this.request<void>('POST', '/v1/auth/signout');
    // Xoá token cục bộ NGAY, không chờ server: người dùng bấm đăng xuất thì phải
    // được đăng xuất, kể cả khi mất mạng. Request trên đã cầm sẵn token cũ.
    this.tokens.set(null);
    await pending;
  }

  /**
   * Thu hồi mọi phiên. Khác `signOut`: hỏng thì GIỮ token và ném lỗi.
   *
   * Người dùng bấm nút này vì mất máy. Đưa họ về màn hình đăng nhập khi server
   * chưa thu hồi gì là nói dối rằng chiếc máy bị mất đã bị khoá.
   */
  async signOutEverywhere(): Promise<void> {
    await this.request<void>('POST', '/v1/auth/signout-everywhere');
    this.tokens.set(null);
  }

  me(): Promise<AccountStatus> {
    return this.request<AccountStatus>('GET', '/v1/me');
  }

  // --- quên mật khẩu, xác minh email, đổi mật khẩu ---

  /** Xin mã đặt lại. Server trả lời như nhau dù email có tài khoản hay không. */
  forgotPassword(email: string): Promise<void> {
    return this.request<void>('POST', '/v1/auth/password/forgot', { email });
  }

  /** Không trả phiên: phải `signIn` lại, và tài khoản bật TOTP vẫn qua bước hai. */
  resetPassword(email: string, code: string, newPassword: string): Promise<void> {
    return this.request<void>(
      'POST',
      '/v1/auth/password/reset',
      { email, code, newPassword },
      { credentialCheck: true },
    );
  }

  /** Thu hồi mọi phiên KHÁC; phiên này giữ nguyên. */
  changePassword(currentPassword: string, newPassword: string): Promise<void> {
    return this.request<void>(
      'POST',
      '/v1/auth/password/change',
      { currentPassword, newPassword },
      { credentialCheck: true },
    );
  }

  sendVerifyEmail(): Promise<void> {
    return this.request<void>('POST', '/v1/auth/email/verify/send');
  }

  verifyEmail(code: string): Promise<User> {
    return this.request<User>('POST', '/v1/auth/email/verify', { code }, { credentialCheck: true });
  }

  /** Như `me`, nhưng phiên đã mất là một câu trả lời chứ không đá về màn hình đăng nhập. */
  async sessionAlive(): Promise<boolean> {
    try {
      await this.request<User>('GET', '/v1/me', undefined, { credentialCheck: true });
      return true;
    } catch (e) {
      if (toApiError(e).isUnauthorized) return false;
      throw e;
    }
  }

  /** Phải xác nhận bằng gì trước khi xoá tài khoản. */
  deletionInfo(): Promise<DeletionInfo> {
    return this.request<DeletionInfo>('GET', '/v1/me/deletion');
  }

  /** Xoá hẳn tài khoản. KHÔNG tự xoá token cục bộ: xem state/accountDeletion.ts. */
  deleteAccount(req: DeleteAccountRequest): Promise<void> {
    return this.request<void>('POST', '/v1/me/delete', req, {
      credentialCheck: true,
      timeoutMs: DELETE_ACCOUNT_TIMEOUT_MS,
    });
  }

  /** Địa chỉ file dữ liệu cá nhân, để phía native tự tải: file có thể tới hàng trăm MB. */
  accountExportSource(): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/me/export`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** Hồ sơ giao ảnh được nhúng vào mọi bản xuất. Chưa đặt thì server trả hồ sơ rỗng. */
  deliveryProfile(): Promise<DeliveryProfile> {
    return this.request<DeliveryProfile>('GET', '/v1/me/delivery-profile');
  }

  /** Lưu đè cả hồ sơ; server cắt khoảng trắng và từ chối trường không hợp lệ bằng 400. */
  putDeliveryProfile(profile: DeliveryProfile): Promise<DeliveryProfile> {
    return this.request<DeliveryProfile>('PUT', '/v1/me/delivery-profile', profile);
  }

  /**
   * Xác minh chữ ký nguồn gốc của một ảnh JPEG đã xuất (base64 thuần).
   * Ảnh chỉ gửi để kiểm tra, server không lưu. Ném not_configured khi server chưa có khoá.
   */
  verifyProvenance(imageBase64: string): Promise<ProvenanceVerifyResult> {
    return this.request<ProvenanceVerifyResult>('POST', '/v1/provenance/verify', { imageBase64 });
  }

  // --- studio / nhóm ---

  studioInfo(): Promise<StudioInfo> {
    return this.request<StudioInfo>('GET', '/v1/studio');
  }

  async listStudioInvites(): Promise<StudioInvite[]> {
    const res = await this.request<{ invites: StudioInvite[] | null }>('GET', '/v1/studio/invites');
    return res.invites ?? [];
  }

  createStudioInvite(
    role: 'editor' | 'viewer',
    opts: { maxUses?: number; expiresInDays?: number } = {},
  ): Promise<StudioInviteCreated> {
    const body: Record<string, unknown> = { role };
    if (opts.maxUses !== undefined) body.maxUses = opts.maxUses;
    if (opts.expiresInDays !== undefined) body.expiresInDays = opts.expiresInDays;
    return this.request<StudioInviteCreated>('POST', '/v1/studio/invites', body);
  }

  revokeStudioInvite(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/studio/invites/${encodeURIComponent(id)}`);
  }

  changeStudioMemberRole(userId: string, role: StudioRole): Promise<void> {
    return this.request<void>('PATCH', `/v1/studio/members/${encodeURIComponent(userId)}`, { role });
  }

  removeStudioMember(userId: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/studio/members/${encodeURIComponent(userId)}`);
  }

  transferStudioOwnership(userId: string): Promise<void> {
    return this.request<void>('POST', '/v1/studio/transfer-owner', { userId });
  }

  acceptStudioInvite(token: string): Promise<StudioMembership> {
    return this.request<StudioMembership>('POST', '/v1/studio/invites/accept', { token });
  }

  // --- thương hiệu album ---

  albumBranding(): Promise<AlbumBranding> {
    return this.request<AlbumBranding>('GET', '/v1/me/album-branding');
  }

  putAlbumBranding(input: AlbumBrandingInput): Promise<AlbumBranding> {
    return this.request<AlbumBranding>('PUT', '/v1/me/album-branding', input);
  }

  deleteAlbumBranding(): Promise<void> {
    return this.request<void>('DELETE', '/v1/me/album-branding');
  }

  putAlbumBrandingImage(kind: BrandingImageKind, pngBase64: string): Promise<AlbumBrandingImageInfo> {
    return this.request<AlbumBrandingImageInfo>('PUT', `/v1/me/album-branding/${kind}`, { pngBase64 });
  }

  deleteAlbumBrandingImage(kind: BrandingImageKind): Promise<void> {
    return this.request<void>('DELETE', `/v1/me/album-branding/${kind}`);
  }

  /** Nhật ký hoạt động của tài khoản, mới nhất trước. `before` là `nextBefore` trang trước. */
  async listAudit(opts: { limit?: number; before?: string } = {}): Promise<AuditPage> {
    const q = [`limit=${opts.limit ?? 50}`];
    if (opts.before) q.push(`before=${encodeURIComponent(opts.before)}`);
    const page = await this.request<AuditPage>('GET', `/v1/audit?${q.join('&')}`);
    return { events: page.events ?? [], nextBefore: page.nextBefore ?? '' };
  }

  // --- buổi chụp và đồng bộ ---

  /** Một trang buổi chụp, mới nhất trước. `before` là `nextBefore` của trang trước. */
  async listSessions(opts: { limit?: number; before?: string; query?: string } = {}): Promise<SessionPage> {
    const q = [`limit=${opts.limit ?? 50}`];
    if (opts.before) q.push(`before=${encodeURIComponent(opts.before)}`);
    if (opts.query) q.push(`q=${encodeURIComponent(opts.query)}`);
    const page = await this.request<SessionPage>('GET', `/v1/sessions?${q.join('&')}`);
    return { sessions: page.sessions ?? [], nextBefore: page.nextBefore ?? '' };
  }

  /**
   * Thay CẢ HAI trường: `clientName` rỗng nghĩa là xoá tên khách.
   * `clientId` vắng mặt giữ liên kết hiện có; `null` hoặc `''` gỡ liên kết;
   * id cụ thể gắn buổi chụp vào khách đó (server lấy tên khách từ sổ).
   */
  renameSession(id: string, name: string, clientName: string, clientId?: string | null): Promise<Session> {
    return this.request<Session>('PATCH', `/v1/sessions/${encodeURIComponent(id)}`, {
      name,
      clientName,
      ...(clientId === undefined ? {} : { clientId: clientId ?? '' }),
    });
  }

  /** Đặt màu cho ảnh chụp tiếp. Ảnh đã có trong buổi không đổi màu. */
  async setSessionLook(id: string, look: LookRecord): Promise<LookRecord | null> {
    const saved = await this.request<Session>('PUT', `/v1/sessions/${encodeURIComponent(id)}/look`, look);
    return saved.Look ?? null;
  }

  clearSessionLook(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/sessions/${encodeURIComponent(id)}/look`);
  }

  /** Xoá hẳn, cùng mọi ảnh, chỉnh sửa và link chia sẻ. Không có đường hoàn tác. */
  deleteSession(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/sessions/${encodeURIComponent(id)}`);
  }

  createSession(name: string, clientName?: string, startedAt?: Date, clientId?: string): Promise<Session> {
    return this.request<Session>('POST', '/v1/sessions', {
      name,
      ...(clientName ? { clientName } : {}),
      ...(clientId ? { clientId } : {}),
      startedAt: (startedAt ?? new Date()).toISOString(),
    });
  }

  // --- sổ khách hàng ---

  /** Một trang khách hàng, mới nhất trước. `before` là `nextBefore` của trang trước. */
  async listClients(opts: { limit?: number; before?: string; query?: string } = {}): Promise<ClientPage> {
    const q = [`limit=${opts.limit ?? 50}`];
    if (opts.before) q.push(`before=${encodeURIComponent(opts.before)}`);
    if (opts.query) q.push(`q=${encodeURIComponent(opts.query)}`);
    const page = await this.request<ClientPage>('GET', `/v1/clients?${q.join('&')}`);
    return { clients: page.clients ?? [], nextBefore: page.nextBefore ?? '' };
  }

  getClient(id: string): Promise<Client> {
    return this.request<Client>('GET', `/v1/clients/${encodeURIComponent(id)}`);
  }

  /** Server chuẩn hoá tên/điện thoại/email/ghi chú và trả bản đã lưu. */
  createClient(input: ClientInput): Promise<Client> {
    return this.request<Client>('POST', '/v1/clients', input);
  }

  updateClient(id: string, input: ClientInput): Promise<Client> {
    return this.request<Client>('PATCH', `/v1/clients/${encodeURIComponent(id)}`, input);
  }

  /** Xoá khách khỏi sổ; các buổi chụp đã gắn vẫn còn, chỉ gỡ liên kết. */
  deleteClient(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/clients/${encodeURIComponent(id)}`);
  }

  /** Các buổi chụp đang gắn với khách, mới nhất trước. */
  async listClientSessions(id: string): Promise<SessionPage> {
    const page = await this.request<SessionPage>('GET', `/v1/clients/${encodeURIComponent(id)}/sessions`);
    return { sessions: page.sessions ?? [], nextBefore: page.nextBefore ?? '' };
  }

  attachClientSession(clientId: string, sessionId: string): Promise<Session> {
    return this.request<Session>(
      'PUT',
      `/v1/clients/${encodeURIComponent(clientId)}/sessions/${encodeURIComponent(sessionId)}`,
    );
  }

  detachClientSession(clientId: string, sessionId: string): Promise<void> {
    return this.request<void>(
      'DELETE',
      `/v1/clients/${encodeURIComponent(clientId)}/sessions/${encodeURIComponent(sessionId)}`,
    );
  }

  /**
   * Đẩy metadata một lô ảnh.
   *
   * Idempotent theo `clientId`, nên gửi lại lô đã gửi là an toàn — và client
   * PHẢI tận dụng điều đó: buổi chụp thật hay rớt mạng, và cách xử lý đúng là
   * gửi lại mù chứ không cố đoán lần trước đã tới nơi chưa.
   */
  batchImages(sessionId: string, images: ImageInput[]): Promise<BatchImagesResponse> {
    return this.request<BatchImagesResponse>(
      'POST',
      `/v1/sessions/${encodeURIComponent(sessionId)}/images/batch`,
      { images },
    );
  }

  /**
   * Đổi tên hàng loạt ảnh theo mẫu (xem docs/batch-rename.md).
   *
   * Nguyên tử: hoặc mọi ảnh đổi tên, hoặc không ảnh nào. Tên mới tới mọi thiết
   * bị qua /changes như mọi thay đổi khác.
   */
  async renameImages(sessionId: string, req: RenameImagesRequest): Promise<RenameImagesResponse> {
    const res = await this.request<RenameImagesResponse>(
      'POST',
      `/v1/sessions/${encodeURIComponent(sessionId)}/rename-images`,
      req,
    );
    return { renamed: res.renamed ?? [], count: res.count ?? 0 };
  }

  changes(sessionId: string, since: number, limit = 200): Promise<ChangesResponse> {
    const q = `?since=${since}&limit=${limit}`;
    return this.request<ChangesResponse>(
      'GET',
      `/v1/sessions/${encodeURIComponent(sessionId)}/changes${q}`,
    );
  }

  /**
   * Thống kê một buổi chụp (chỉ đọc; chủ, editor, viewer của studio).
   * Chuẩn hoá mảng null của Go thành [] để màn hình không vấp `null.length`.
   */
  async sessionStats(sessionId: string): Promise<SessionStats> {
    const res =
      (await this.request<{
        sessionId?: string;
        total?: number;
        kept?: number;
        rejected?: number;
        flagged?: number;
        keepRate?: number;
        byHour?: StatBucket[] | null;
        byRating?: StatBucket[] | null;
        byLens?: StatBucket[] | null;
        byFocal?: StatBucket[] | null;
        byISO?: StatBucket[] | null;
        byShutter?: StatBucket[] | null;
        missing?: Partial<SessionStatsMissing> | null;
      } | null>('GET', `/v1/sessions/${encodeURIComponent(sessionId)}/stats`)) ?? {};
    return {
      sessionId: res.sessionId ?? sessionId,
      total: res.total ?? 0,
      kept: res.kept ?? 0,
      rejected: res.rejected ?? 0,
      flagged: res.flagged ?? 0,
      keepRate: res.keepRate ?? 0,
      byHour: res.byHour ?? [],
      byRating: res.byRating ?? [],
      byLens: res.byLens ?? [],
      byFocal: res.byFocal ?? [],
      byISO: res.byISO ?? [],
      byShutter: res.byShutter ?? [],
      missing: {
        noExif: res.missing?.noExif ?? 0,
        lens: res.missing?.lens ?? 0,
        focal: res.missing?.focal ?? 0,
        iso: res.missing?.iso ?? 0,
        shutter: res.missing?.shutter ?? 0,
      },
    };
  }

  /**
   * Địa chỉ gói sidecar XMP của buổi chụp, để phía native tự tải thành file.
   *
   * Trả cả token vì ZIP là dữ liệu nhị phân: `request` chỉ đọc JSON, và React Native
   * không ghi được file từ ArrayBuffer.
   */
  sessionXmpSource(sessionId: string, adjustments: boolean): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/sessions/${encodeURIComponent(sessionId)}/xmp?adjustments=${adjustments}`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /**
   * Địa chỉ bảng ghép ảnh JPEG của buổi chụp, để phía native tự tải thành file.
   *
   * Cùng lý do với gói XMP: `request` chỉ đọc JSON, còn ảnh bảng ghép (vài trăm KB
   * tới vài MB) đi thẳng từ máy chủ vào file qua `download` của module native —
   * pixel không bao giờ nằm trong state React.
   */
  contactSheetSource(
    sessionId: string,
    opts: ContactSheetOptions = {},
  ): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}${contactSheetPath(sessionId, opts)}`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  putEdit(imageId: string, edit: PutEditRequest): Promise<EditRecord> {
    return this.request<EditRecord>('PUT', `/v1/images/${encodeURIComponent(imageId)}/edit`, edit);
  }

  /** Lịch sử chỉnh sửa của ảnh, mới nhất trước. Không có bản nào thì trả mảng rỗng. */
  async editHistory(imageId: string, limit?: number): Promise<EditHistoryEntry[]> {
    const q = limit === undefined ? '' : `?limit=${limit}`;
    const res = await this.request<{ entries: EditHistoryEntry[] | null }>(
      'GET',
      `/v1/images/${encodeURIComponent(imageId)}/edits${q}`,
    );
    return res.entries ?? [];
  }

  /**
   * Khôi phục một phiên bản cũ thành trạng thái hiện tại.
   *
   * Máy chủ ghi nó như một lần PUT edit mới (revision mới), nên bản trả về đi tiếp qua
   * đường đồng bộ bình thường. Khôi phục cũng là một phiên bản trong lịch sử.
   */
  restoreEdit(imageId: string, entryId: string): Promise<EditRecord> {
    return this.request<EditRecord>(
      'POST',
      `/v1/images/${encodeURIComponent(imageId)}/edits/${encodeURIComponent(entryId)}/restore`,
    );
  }

  /**
   * Xin vé tải lên cho một tier. Server chọn khoá lưu trữ và nhà cung cấp.
   *
   * Tải xong BẮT BUỘC gọi `confirmAsset`: chưa xác nhận thì với server ảnh đó
   * chưa tồn tại, và hạn mức cũng chỉ được cưỡng chế ở bước xác nhận.
   */
  requestUpload(
    imageId: string,
    req: { tier: AssetTier; byteSize: number },
  ): Promise<AssetTicket> {
    return this.request<AssetTicket>(
      'POST',
      `/v1/images/${encodeURIComponent(imageId)}/assets/upload-url`,
      req,
    );
  }

  /** Xin vé tải về. 404 `not_found` nếu tier đó chưa được tải lên. */
  downloadUrl(imageId: string, tier: AssetTier): Promise<AssetTicket> {
    return this.request<AssetTicket>(
      'GET',
      `/v1/images/${encodeURIComponent(imageId)}/assets/${tier}/download-url`,
    );
  }

  /** Báo đã tải lên xong. Với Drive, `storageKey` là fileId Google trả về. */
  confirmAsset(imageId: string, asset: ConfirmAssetRequest): Promise<void> {
    return this.request<void>(
      'POST',
      `/v1/images/${encodeURIComponent(imageId)}/assets/confirm`,
      asset,
    );
  }

  deleteImage(imageId: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/images/${encodeURIComponent(imageId)}`);
  }

  // --- máy ảnh ---

  /** Idempotent theo (hãng, model): cắm lại cùng thân máy trả về đúng id cũ. */
  registerCamera(req: RegisterCameraRequest): Promise<Camera> {
    return this.request<Camera>('POST', '/v1/cameras', req);
  }

  // --- preset màu ---

  async listPresets(): Promise<PresetRecord[]> {
    const res = await this.request<{ presets: PresetRecord[] | null }>('GET', '/v1/presets');
    return res.presets ?? [];
  }

  /** Gửi NGUYÊN VĂN file .cube; server là nơi duy nhất chuyển sang ảnh hald. */
  createPreset(name: string, cube: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', '/v1/presets', { name, cube });
  }

  /** Lưu một bộ chỉnh màu thành preset, không kèm LUT. Đường cong vắng nghĩa là y = x. */
  createBasicPreset(
    name: string,
    basic: PresetBasic,
    curves: Partial<Record<'toneCurve' | 'toneCurveRed' | 'toneCurveGreen' | 'toneCurveBlue', readonly [number, number][]>> = {},
  ): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', '/v1/presets', { name, basic, ...curves });
  }

  /**
   * Dựng preset LUT từ ảnh nguồn và ảnh tham chiếu. Máy chủ phân tích màu trên
   * hai ảnh rồi lưu preset; ảnh chỉ nằm trong RAM của lượt gọi.
   */
  createReferenceLookPreset(req: ReferenceLookRequest): Promise<ReferenceLookResult> {
    return this.request<ReferenceLookResult>('POST', '/v1/presets/reference-look', req, {
      timeoutMs: REFERENCE_LOOK_TIMEOUT_MS,
    });
  }

  renamePreset(id: string, name: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('PUT', `/v1/presets/${encodeURIComponent(id)}`, { name });
  }

  deletePreset(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/presets/${encodeURIComponent(id)}`);
  }

  // --- preset studio: thư viện dùng chung của studio đang thao tác ---

  async listStudioPresets(): Promise<PresetRecord[]> {
    const res = await this.request<{ presets: PresetRecord[] | null }>('GET', '/v1/studio/presets');
    return res.presets ?? [];
  }

  createStudioPreset(name: string, cube: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', '/v1/studio/presets', { name, cube });
  }

  createStudioBasicPreset(
    name: string,
    basic: PresetBasic,
    curves: Partial<Record<'toneCurve' | 'toneCurveRed' | 'toneCurveGreen' | 'toneCurveBlue', readonly [number, number][]>> = {},
  ): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', '/v1/studio/presets', { name, basic, ...curves });
  }

  renameStudioPreset(id: string, name: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('PUT', `/v1/studio/presets/${encodeURIComponent(id)}`, { name });
  }

  deleteStudioPreset(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/studio/presets/${encodeURIComponent(id)}`);
  }

  publishStudioPreset(id: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', `/v1/studio/presets/${encodeURIComponent(id)}/publish`);
  }

  unpublishStudioPreset(id: string): Promise<PresetRecord> {
    return this.request<PresetRecord>('POST', `/v1/studio/presets/${encodeURIComponent(id)}/unpublish`);
  }

  studioPresetLutDataUri(id: string): Promise<string> {
    return this.send('GET', `/v1/studio/presets/${encodeURIComponent(id)}/lut`, undefined, {}, async res =>
      toBase64DataUri(await res.arrayBuffer(), 'image/png'),
    );
  }

  // --- công thức xuất ---

  async listExportRecipes(): Promise<ExportRecipeRecord[]> {
    const res = await this.request<{ recipes: ExportRecipeRecord[] | null }>('GET', '/v1/export-recipes');
    return res.recipes ?? [];
  }

  createExportRecipe(input: ExportRecipeInput): Promise<ExportRecipeRecord> {
    return this.request<ExportRecipeRecord>('POST', '/v1/export-recipes', input);
  }

  updateExportRecipe(id: string, input: ExportRecipeInput): Promise<ExportRecipeRecord> {
    return this.request<ExportRecipeRecord>(
      'PUT',
      `/v1/export-recipes/${encodeURIComponent(id)}`,
      input,
    );
  }

  deleteExportRecipe(id: string): Promise<void> {
    return this.request<void>('DELETE', `/v1/export-recipes/${encodeURIComponent(id)}`);
  }

  /**
   * Địa chỉ ZIP của một lượt xuất theo công thức, để phía native tự tải thành file.
   * ZIP là dữ liệu nhị phân: `request` chỉ đọc JSON còn ảnh không qua cầu JS.
   */
  exportRunZipSource(runId: string): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/export-runs/${encodeURIComponent(runId)}/zip`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** Địa chỉ PDF album đã dàn trang, để phía native tự tải thành file. */
  albumLayoutPdfSource(jobId: string): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/album-layouts/${encodeURIComponent(jobId)}/pdf`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** PDF biên nhận giao ảnh của một link, để phía native tự tải thành file. */
  receiptPdfSource(shareId: string): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/shares/${encodeURIComponent(shareId)}/receipt/pdf`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** Gói ZIP ảnh in cho lab của một đơn, để phía native tự tải thành file. */
  photoOrderLabZipSource(shareId: string, orderId: string): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/shares/${encodeURIComponent(shareId)}/photo-orders/${encodeURIComponent(orderId)}/lab.zip`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** Phiếu đơn CSV/PDF để gửi lab hoặc khách. */
  photoOrderSheetSource(
    shareId: string,
    orderId: string,
    kind: 'csv' | 'pdf',
  ): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/shares/${encodeURIComponent(shareId)}/photo-orders/${encodeURIComponent(orderId)}/sheet.${kind}`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /** CSV báo cáo doanh thu của studio (chỉ chủ studio), để phía native tự tải thành file. */
  studioReportCsvSource(
    studioId: string,
    filter: { from?: string; to?: string; groupBy?: 'day' | 'month' } = {},
  ): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    const q = Object.entries(filter)
      .filter(([, v]) => v !== undefined && v !== '')
      .map(([k, v]) => `${k}=${encodeURIComponent(String(v))}`);
    return {
      url: `${this.baseUrl}/v1/studios/${encodeURIComponent(studioId)}/reports.csv${q.length ? '?' + q.join('&') : ''}`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  /**
   * Ảnh hald của preset, dạng data URI.
   *
   * Endpoint cần token mà `useImage` của Skia không gửi header được, nên phải tải
   * bằng tay. Đây KHÔNG vi phạm luật "pixel không qua cầu JS": luật đó nhằm vào
   * ảnh chụp 50-60MB, còn LUT là một file 512x512 cố định, tải một lần mỗi preset.
   */
  presetLutDataUri(id: string): Promise<string> {
    return this.send('GET', `/v1/presets/${encodeURIComponent(id)}/lut`, undefined, {}, async res =>
      toBase64DataUri(await res.arrayBuffer(), 'image/png'),
    );
  }

  // --- lưu trữ và mua dung lượng ---

  async storageOptions(): Promise<{ options: StorageOption[]; selected: StorageProvider }> {
    const res = await this.request<{ options: StorageOption[] | null; selected: StorageProvider }>(
      'GET',
      '/v1/storage/options',
    );
    return {
      // Slice rỗng trong Go ra JSON là `null`, và `null.length` làm sập màn hình.
      options: (res.options ?? []).map(o => ({ ...o, capabilities: o.capabilities ?? [] })),
      selected: res.selected || 'device',
    };
  }

  storageUsage(): Promise<StorageUsage> {
    return this.request<StorageUsage>('GET', '/v1/storage/usage');
  }

  selectStorage(provider: StorageProvider): Promise<{ selected: StorageProvider; note: string }> {
    return this.request('POST', '/v1/storage/select', { provider });
  }

  driveAuthUrl(): Promise<{ url: string }> {
    return this.request('GET', '/v1/storage/drive/auth-url');
  }

  /** `state` lấy nguyên từ URL Google chuyển hướng về; server kiểm chữ ký và chủ sở hữu. */
  linkDrive(code: string, state: string): Promise<void> {
    return this.request<void>('POST', '/v1/storage/drive/link', { code, state });
  }

  async billingPlans(): Promise<BillingPlans> {
    const res = await this.request<BillingPlans>('GET', '/v1/billing/plans');
    return { ...res, plans: res.plans ?? [], current: res.current ?? [] };
  }

  redeemPurchase(platform: 'apple' | 'google', receipt: string): Promise<Entitlement> {
    return this.request<Entitlement>('POST', '/v1/billing/redeem', { platform, receipt });
  }

  /**
   * Địa chỉ và header để mở kết nối nhận lời nhắc của buổi chụp (api/eventStream.ts).
   * Đọc lại mỗi lần nối: token có thể đã đổi.
   */
  sessionEvents(sessionId: string): { url: string; headers: Record<string, string> } {
    const token = this.tokens.get();
    return {
      url: `${this.baseUrl}/v1/sessions/${encodeURIComponent(sessionId)}/events`,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    };
  }

  // --- lõi ---

  /**
   * Gửi một request JSON có kèm phiên đăng nhập.
   *
   * Công khai để các nhóm API tách riêng (features/api.ts) dùng chung token, thời
   * hạn và xử lý 401 thay vì tự gọi `fetch`.
   */
  request<T>(
    method: string,
    path: string,
    body?: unknown,
    opts: RequestOptions = {},
  ): Promise<T> {
    return this.send(method, path, body, opts, async res => {
      if (res.status === 204) return undefined as T;
      const text = await res.text();
      if (!text) return undefined as T;
      return JSON.parse(text) as T;
    });
  }

  private async send<T>(
    method: string,
    path: string,
    body: unknown,
    opts: RequestOptions,
    read: (res: Response) => Promise<T>,
  ): Promise<T> {
    const headers: Record<string, string> = {};
    const token = this.tokens.get();
    if (token) headers.Authorization = `Bearer ${token}`;
    if (body !== undefined) headers['Content-Type'] = 'application/json';

    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    // Đua với đồng hồ chứ không chỉ trông vào `signal`: có lớp mạng native lờ tín
    // hiệu huỷ, và khi đó lời gọi vẫn phải kết thúc.
    const deadline = new Promise<never>((_, reject) => {
      timer = setTimeout(() => {
        reject(new ApiError('network', 'máy chủ không phản hồi kịp'));
        abort.abort();
      }, opts.timeoutMs ?? this.timeoutMs);
    });

    // Đồng hồ bao cả việc đọc thân: mạng rớt giữa chừng thì header đã về từ lâu
    // còn thân thì không bao giờ tới.
    const exchange = async (): Promise<T> => {
      let res: Response;
      try {
        res = await this.doFetch(`${this.baseUrl}${path}`, {
          method,
          headers,
          body: body === undefined ? undefined : JSON.stringify(body),
          signal: abort.signal,
        });
      } catch (e) {
        // Lỗi mạng khác hẳn lỗi từ server và giao diện xử lý khác nhau: mất mạng
        // thì thử lại được, còn 400 thì thử lại bao nhiêu lần cũng vậy.
        throw new ApiError('network', e instanceof Error ? e.message : 'lỗi mạng');
      }

      if (!res.ok) {
        const error = await readError(res);
        // So lại token: 401 của một request CŨ về muộn không được xoá phiên mà
        // người dùng vừa đăng nhập lại.
        if (res.status === 401 && !opts.credentialCheck && this.tokens.get() === token) {
          this.tokens.set(null);
          this.onUnauthorized?.();
        }
        throw error;
      }

      try {
        return await read(res);
      } catch (e) {
        if (e instanceof SyntaxError) {
          throw new ApiError('internal', 'máy chủ trả dữ liệu không đọc được', res.status);
        }
        throw new ApiError('network', e instanceof Error ? e.message : 'lỗi mạng', res.status);
      }
    };

    try {
      return await Promise.race([exchange(), deadline]);
    } finally {
      clearTimeout(timer);
    }
  }
}

async function readError(res: Response): Promise<ApiError> {
  let code: ApiErrorCode = 'internal';
  let message = `HTTP ${res.status}`;
  try {
    const parsed = (await res.json()) as { code?: string; message?: string };
    if (parsed.code) code = parsed.code as ApiErrorCode;
    if (parsed.message) message = parsed.message;
  } catch {
    // Server trả thứ không phải JSON (proxy lỗi, gateway timeout). Giữ thông báo
    // mặc định thay vì để lỗi phân tích JSON che mất lỗi thật.
  }
  return new ApiError(code, message, res.status);
}

const BASE64 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';

/** Tự mã hoá vì `btoa` chỉ nhận chuỗi, còn `Buffer` không có trên React Native. */
export function toBase64DataUri(buf: ArrayBuffer, mime: string): string {
  const b = new Uint8Array(buf);
  const parts: string[] = [];
  let chunk = '';
  for (let i = 0; i < b.length; i += 3) {
    const n = (b[i]! << 16) | ((b[i + 1] ?? 0) << 8) | (b[i + 2] ?? 0);
    chunk +=
      BASE64[(n >> 18) & 63]! +
      BASE64[(n >> 12) & 63]! +
      (i + 1 < b.length ? BASE64[(n >> 6) & 63]! : '=') +
      (i + 2 < b.length ? BASE64[n & 63]! : '=');
    if (chunk.length > 8192) {
      parts.push(chunk);
      chunk = '';
    }
  }
  parts.push(chunk);
  return `data:${mime};base64,${parts.join('')}`;
}

/** Ép mọi thứ ném ra về ApiError, để giao diện chỉ phải biết một kiểu lỗi. */
export function toApiError(e: unknown): ApiError {
  // Nhận theo hình dạng, không chỉ `instanceof`: `tsx` nạp file này hai lần (ESM
  // và CJS) nên có thể tồn tại hai lớp ApiError. Xem ghi chú ở capture-test.ts.
  if (e instanceof ApiError) return e;
  const o = e as { name?: unknown; code?: unknown; message?: unknown; status?: unknown } | null;
  if (o && o.name === 'ApiError' && typeof o.code === 'string') {
    return new ApiError(o.code as ApiErrorCode, String(o.message ?? ''), Number(o.status ?? 0));
  }
  return new ApiError('internal', e instanceof Error ? e.message : String(e));
}

/**
 * Kéo hết delta từ một con trỏ.
 *
 * Vòng lặp phân trang nằm ở ĐÂY chứ không rải trong các màn hình. Hợp đồng của
 * server là "gọi lại với since = revision khi hasMore"; viết sai vòng lặp này
 * nghĩa là mất ảnh một cách âm thầm, nên nó chỉ được tồn tại ở một chỗ duy nhất.
 *
 * `maxRounds` là chốt an toàn: nếu server có lỗi khiến con trỏ không tiến, vòng
 * lặp phải dừng và báo thay vì quay mãi và làm nóng máy người dùng.
 */
export async function pullAllChanges(
  client: ApiClient,
  sessionId: string,
  since: number,
  opts: { limit?: number; maxRounds?: number } = {},
): Promise<{
  images: ImageRecord[];
  edits: EditRecord[];
  revision: number;
  rounds: number;
  sessionLook: LookRecord | null;
}> {
  const limit = opts.limit ?? 200;
  const maxRounds = opts.maxRounds ?? 500;

  const images: ImageRecord[] = [];
  const edits: EditRecord[] = [];
  let cursor = since;
  let rounds = 0;
  let sessionLook: LookRecord | null = null;

  for (;;) {
    rounds++;
    if (rounds > maxRounds) {
      throw new ApiError(
        'internal',
        `đồng bộ không hội tụ sau ${maxRounds} vòng — con trỏ có thể không tiến`,
      );
    }

    const page = await client.changes(sessionId, cursor, limit);
    images.push(...page.images);
    edits.push(...page.edits);
    sessionLook = page.sessionLook ?? null;

    if (page.revision <= cursor && (page.images.length > 0 || page.edits.length > 0)) {
      throw new ApiError('internal', 'con trỏ đồng bộ không tiến nhưng vẫn có bản ghi');
    }
    cursor = page.revision;

    if (!page.hasMore) break;
  }

  return { images, edits, revision: cursor, rounds, sessionLook };
}
