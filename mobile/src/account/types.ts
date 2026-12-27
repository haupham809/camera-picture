/**
 * Hợp đồng xác thực và lựa chọn lưu trữ.
 *
 * Bản đối ứng phía server: backend/internal/auth và backend/internal/storage.
 * Quyết định kiến trúc và các ràng buộc bên ngoài: docs/adr/0002-auth-and-storage.md.
 */

export type AuthProvider = 'apple' | 'google' | 'password';

export interface User {
  readonly id: string;
  /**
   * Có thể RỖNG. Người dùng Sign in with Apple được phép ẩn email hoàn toàn,
   * và khi đó ta không có địa chỉ nào. Đừng viết UI giả định luôn có email.
   */
  readonly email?: string;
  readonly emailVerified: boolean;
  readonly name?: string;
}

/** Phương thức mà máy chủ đã bật (GET /v1/auth/providers). */
export interface AuthProviders {
  readonly password: boolean;
  readonly apple: boolean;
  readonly google: boolean;
  /** Máy chủ gửi được email: quên mật khẩu và xác minh email dùng được. Vắng với máy chủ cũ. */
  readonly email?: boolean;
}

/** GET /v1/me */
export interface AccountStatus extends User {
  /** `false` với tài khoản chỉ đăng nhập bằng Apple/Google. */
  readonly hasPassword: boolean;
}

export interface AuthResult {
  readonly token: string;
  readonly user: User;
}

/** Yếu tố thứ hai có thể nộp ở bước sau khi mật khẩu đúng. */
export type MfaFactor = 'totp' | 'backup_code';

/**
 * Tài khoản đã bật xác thực hai lớp: mật khẩu đúng nhưng CHƯA có phiên.
 *
 * `ticket` ngắn hạn, dùng một lần; đổi nó cùng mã TOTP (hoặc mã dự phòng) ở
 * `POST /v1/auth/signin/totp` để lấy token. Không được lưu ticket lại.
 */
export interface MfaChallenge {
  readonly mfaRequired: true;
  readonly ticket: string;
  readonly methods: readonly MfaFactor[];
}

export type SignInOutcome = AuthResult | MfaChallenge;

export function isMfaChallenge(r: SignInOutcome): r is MfaChallenge {
  return (r as { mfaRequired?: unknown }).mfaRequired === true;
}

// ---------------------------------------------------------------------------
// Xác thực hai lớp (TOTP)
// ---------------------------------------------------------------------------

export interface TotpStatus {
  readonly enabled: boolean;
  readonly pending?: boolean;
  readonly backupCodesRemaining: number;
}

export interface TotpSetup {
  /** Bí mật base32, không padding. Chỉ hiện một lần lúc bật. */
  readonly secret: string;
  /** otpauth://totp/... để ứng dụng xác thực quét hoặc thêm bằng tay. */
  readonly otpauthUri: string;
}

/** Tắt TOTP: nộp ĐÚNG MỘT trong ba yếu tố. */
export interface TotpDisableRequest {
  readonly code?: string;
  readonly backupCode?: string;
  readonly password?: string;
}

export interface BackupCodesResult {
  /** 10 mã dự phòng, chỉ trả một lần. */
  readonly backupCodes: readonly string[];
}

/** Cách xác nhận lại danh tính trước khi xoá tài khoản (GET /v1/me/deletion). */
export interface DeletionInfo {
  readonly password: boolean;
  /** Kèm mã 6 chữ số hoặc mã dự phòng. */
  readonly totp: boolean;
  /** Có khi tài khoản không đặt mật khẩu: phải đăng nhập lại bằng đúng nhà cung cấp này. */
  readonly provider?: 'apple' | 'google';
  /** Còn gói đang chạy. Xoá tài khoản KHÔNG huỷ được gói App Store. */
  readonly activePurchase: boolean;
}

export type DeleteAccountRequest =
  | { readonly password: string; readonly code?: string; readonly backupCode?: string }
  | { readonly provider: 'apple' | 'google'; readonly idToken: string; readonly nonce: string };

/**
 * Yêu cầu đăng nhập bằng Apple hoặc Google.
 *
 * Hai điểm mà client BẮT BUỘC phải làm đúng, nếu không lớp bảo mật phía server
 * trở nên vô nghĩa:
 */
export interface OIDCSignInRequest {
  readonly provider: 'apple' | 'google';
  readonly idToken: string;

  /**
   * Nonce ngẫu nhiên, sinh MỚI cho mỗi lần đăng nhập.
   *
   * Client phải sinh nonce, băm SHA-256 rồi gửi bản băm cho Apple/Google, và gửi
   * bản GỐC lên server này. Server so khớp với claim `nonce` trong ID token.
   *
   * Không có nonce thì một ID token hợp lệ bị chặn được có thể phát lại để đăng
   * nhập dưới danh nghĩa nạn nhân. Server từ chối mọi yêu cầu thiếu nonce, nên
   * quên là đăng nhập hỏng ngay chứ không âm thầm mất an toàn.
   */
  readonly nonce: string;

  /**
   * Tên người dùng, CHỈ gửi ở lần uỷ quyền ĐẦU TIÊN với Apple.
   *
   * Apple trả tên cho client đúng một lần và không bao giờ trả lại — nó không
   * nằm trong ID token. Không chuyển tiếp ngay lần đầu là mất vĩnh viễn, không
   * có API nào lấy lại được. Đây là lỗi rất hay gặp khi tích hợp Sign in with Apple.
   */
  readonly name?: string;
}

/**
 * Chỗ cắm cho đăng nhập native; bản iOS nằm ở account/nativeSignIn.ts.
 *
 * Thiếu adapter, hoặc bản dựng thiếu cấu hình của một nhà cung cấp, thì giao diện ẩn
 * nút tương ứng thay vì cho bấm rồi hỏng.
 */
export interface OidcAdapter {
  isAvailable(provider: 'apple' | 'google'): boolean;
  /**
   * Mở hộp thoại của nhà cung cấp. Trả `null` khi người dùng tự đóng — đó không
   * phải lỗi và không được hiện thông báo đỏ.
   *
   * Adapter chịu trách nhiệm sinh nonce mới và trả về bản GỐC (xem trên).
   */
  signIn(provider: 'apple' | 'google'): Promise<OIDCSignInRequest | null>;
  /**
   * Gọi khi server đã CHẤP NHẬN yêu cầu. Trước lúc đó adapter phải giữ lại tên Apple
   * trả ở lần đầu và gửi kèm ở lần thử sau, vì Apple không trả tên lần thứ hai.
   */
  delivered?(request: OIDCSignInRequest): void;
}

/** Mã lỗi ổn định từ server. Xử lý theo mã, đừng parse chuỗi thông báo. */
export type AuthErrorCode =
  | 'unauthorized'
  | 'invalid_input'
  | 'conflict'
  /**
   * Email đã có tài khoản với phương thức đăng nhập khác.
   *
   * KHÔNG được tự động ghép — server từ chối là có chủ ý. UI phải yêu cầu người
   * dùng đăng nhập bằng phương thức cũ rồi liên kết tường minh. Xem
   * docs/adr/0002-auth-and-storage.md, mục quy tắc ghép tài khoản.
   */
  | 'link_required'
  /** Thử mật khẩu quá nhiều lần; server gửi kèm Retry-After. */
  | 'rate_limited'
  /** Hàng đợi băm mật khẩu đã đầy; thử lại sau vài giây. */
  | 'busy'
  | 'internal';

// ---------------------------------------------------------------------------
// Lưu trữ
// ---------------------------------------------------------------------------

export type StorageProvider = 'device' | 'managed' | 'google_drive' | 'icloud';

/**
 * Khả năng của một nhà cung cấp lưu trữ.
 *
 * Cùng khuôn mẫu với `CameraCapability` trong src/capture: rẽ nhánh theo KHẢ NĂNG
 * chứ không theo tên nhà cung cấp. `if (provider === 'icloud')` rải rác trong UI
 * là cách chắc chắn để bỏ sót một nhánh khi thêm nhà cung cấp thứ năm.
 */
export type StorageCapability =
  /**
   * Server đọc được bytes nên kết xuất RAW chất lượng cao phía máy chủ khả dụng.
   *
   * KHÔNG phải nhà cung cấp nào cũng có. Với `icloud` và `device`, server không
   * bao giờ thấy file — bản xuất chất lượng cao phải kết xuất trên thiết bị hoặc
   * không có. Đây là khác biệt tính năng thật, phải hiển thị TRƯỚC khi người dùng
   * chọn, không phải để họ phát hiện lúc bấm nút xuất file.
   */
  | 'serverSideRender'
  /** Hạn mức do app cưỡng chế. Chỉ đúng với `managed`. */
  | 'enforcedQuota'
  /** Dữ liệu không biến mất khi người dùng thu hồi quyền ở dịch vụ bên thứ ba. */
  | 'durable';

export interface StorageOption {
  readonly provider: StorageProvider;
  readonly capabilities: readonly StorageCapability[];
  /**
   * Cảnh báo mất dữ liệu, phải hiển thị NGAY tại màn hình chọn.
   *
   * Đây là yêu cầu sản phẩm, không phải trang trí. Với Drive và iCloud, dữ liệu
   * nằm ngoài tầm kiểm soát của app: người dùng hết dung lượng, thu hồi quyền,
   * hoặc xoá file trực tiếp thì ảnh biến mất và không khôi phục được. Giấu điều
   * này trong điều khoản sử dụng là khác biệt giữa một sản phẩm trung thực và
   * một vụ mất ảnh cưới.
   */
  readonly warning?: string;
}

export function hasCapability(o: StorageOption, c: StorageCapability): boolean {
  return o.capabilities.includes(c);
}

export interface StorageUsage {
  readonly provider: StorageProvider;
  readonly usedBytes: number;
  /**
   * 0 nghĩa là KHÔNG BIẾT hoặc không áp dụng — không phải "bằng không".
   * Với Drive và iCloud, ta chỉ biết nếu nhà cung cấp cho biết.
   */
  readonly limitBytes: number;
  readonly enforced: boolean;
}

/** Trả về số byte còn lại, hoặc `null` khi không xác định được. */
export function remainingBytes(u: StorageUsage): number | null {
  if (!u.enforced || u.limitBytes <= 0) return null;
  return Math.max(0, u.limitBytes - u.usedBytes);
}

// ---------------------------------------------------------------------------
// Mua dung lượng
// ---------------------------------------------------------------------------

/** Một gói máy chủ bán được. Không có giá: chỉ cửa hàng biết giá của người mua. */
export interface StoragePlan {
  readonly productId: string;
  readonly name: string;
  readonly storageBytes: number;
}

export interface CurrentPlan extends StoragePlan {
  readonly platform: 'apple' | 'google';
  /** ISO 8601, đã tính thời gian ân hạn. */
  readonly expiresAt: string;
  /** Cửa hàng chưa trừ được tiền kỳ mới. */
  readonly inGrace: boolean;
}

export interface BillingPlans {
  readonly plans: readonly StoragePlan[];
  /** Thường rỗng hoặc một gói; hai gói chỉ khi mua trên cả hai nền tảng. */
  readonly current: readonly CurrentPlan[];
  readonly freeBytes: number;
}

/**
 * Đổi hoá đơn IAP lấy quyền lợi.
 *
 * Client CHỈ gửi hoá đơn thô. Không gửi kèm "gói này bao nhiêu GB" — server là
 * nơi duy nhất biết mỗi mã sản phẩm đáng bao nhiêu, và tự xác minh hoá đơn với
 * Apple/Google. Client tự khai đã mua là giả mạo được ngay.
 */
export interface RedeemPurchaseRequest {
  readonly platform: 'apple' | 'google';
  readonly receipt: string;
}

export interface Entitlement {
  readonly productId: string;
  readonly storageBytes: number;
  /** ISO 8601. */
  readonly expiresAt: string;
  /** `false`: hoá đơn thật nhưng kỳ đó đã hết hạn hoặc đã hoàn tiền. */
  readonly active: boolean;
}

export type PeriodUnit = 'day' | 'week' | 'month' | 'year';

/** Phần chỉ cửa hàng biết. */
export interface StoreOffer {
  readonly id: string;
  /** Giá ĐÃ định dạng theo cửa hàng, ví dụ "49.000 ₫". App không tự tính giá. */
  readonly priceLabel: string;
  readonly period: { readonly unit: PeriodUnit; readonly count: number };
}

export interface PurchaseOffer extends StoreOffer {
  readonly name: string;
  readonly storageBytes: number;
}

export interface PurchaseReceipt extends RedeemPurchaseRequest {
  /**
   * Báo cửa hàng là đã giao hàng. CHỈ gọi sau khi server chấp nhận hoá đơn.
   *
   * Gọi sớm hơn thì khi server hỏng, cửa hàng coi như xong và không bao giờ giao
   * lại giao dịch: người dùng mất tiền mà không có dung lượng.
   */
  finish(): Promise<void>;
}

/** Chỗ cắm cho StoreKit / Play Billing. iOS: platform/purchases.ts. */
export interface PurchaseAdapter {
  offers(productIds: readonly string[]): Promise<StoreOffer[]>;
  /**
   * `accountId` được cửa hàng ký kèm giao dịch, để hoá đơn không dùng được cho tài
   * khoản khác. Trả `null` khi người dùng tự huỷ, `'pending'` khi còn chờ người khác
   * duyệt hoặc chờ ngân hàng.
   */
  purchase(productId: string, accountId: string): Promise<PurchaseReceipt | 'pending' | null>;
  /** Giao dịch đã trả tiền nhưng chưa `finish`, ví dụ app bị tắt giữa chừng. */
  unfinished(): Promise<PurchaseReceipt[]>;
  /** Gói đang có hiệu lực trên tài khoản cửa hàng, kể cả đã `finish`. */
  entitlements(): Promise<PurchaseReceipt[]>;
  /** Hỏi lại cửa hàng, có thể bắt đăng nhập. `false` khi người dùng đóng hộp đăng nhập. */
  sync(): Promise<boolean>;
  /** Mở trang quản lý thuê bao của cửa hàng, trả về khi trang đó đóng. */
  manage(): Promise<void>;
  /** Báo khi có giao dịch tới ngoài lúc bấm mua: gia hạn, được duyệt, hoàn tiền. */
  subscribe(listener: () => void): () => void;
}

/**
 * Ghi chú thương mại quan trọng, không phải chi tiết kỹ thuật:
 *
 * Bán dung lượng do app quản lý là dịch vụ số, nên ở mọi storefront TRỪ Hoa Kỳ
 * thì bắt buộc qua In-App Purchase và Apple thu 15–30%. Con số đó phải nằm trong
 * mô hình giá ngay từ đầu.
 *
 * Liên kết Drive là lời giải CẤU TRÚC cho vấn đề này chứ không phải mẹo lách:
 * khi người dùng dùng Drive của chính họ, app không bán dung lượng nào cả — họ
 * mua từ Google, app chỉ bán chức năng. Vì vậy màn hình chọn nơi lưu trữ nên
 * trình bày Drive như một lựa chọn ngang hàng, không phải như phương án dự phòng.
 */
export const IAP_COMMISSION_NOTE = 'docs/adr/0002-auth-and-storage.md';
