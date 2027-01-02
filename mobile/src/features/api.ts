/**
 * Lời gọi API cho xuất ảnh, gợi ý chọn ảnh và chia sẻ cho khách.
 *
 * Nhận một hàm `request` thay vì nhận ApiClient: phần này chỉ cần gửi một request
 * và đọc JSON, còn token, thời hạn và phiên hết hạn là việc của ApiClient. Nhờ vậy
 * kiểm thử được bằng một hàm giả, không phải dựng cả client.
 *
 * Các kiểu phải khớp với backend/internal — không có codegen giữa hai bên.
 */

import type { Client, Session } from '../api/client';

/** Ném lỗi mang `code`/`status` ổn định khi server từ chối (xem ApiError). */
export type FeatureRequest = <T>(method: string, path: string, body?: unknown) => Promise<T>;

// --- xuất ảnh ---

export interface RenderOptions {
  /** Cạnh dài tính bằng pixel. Bỏ trống là giữ nguyên kích thước nguồn. */
  longEdge?: number;
  /** Chất lượng JPEG 1..100. */
  quality?: number;
  /** Dòng chữ đóng lên góc ảnh. */
  watermark?: string;
}

export interface SessionExportOptions extends RenderOptions {
  minRating?: number;
  flaggedOnly?: boolean;
}

/** Kết quả xếp hàng một lượt xuất theo công thức. `runId` rỗng khi không có ảnh nào khớp. */
export interface RecipeRunResult {
  runId: string;
  jobIds: string[];
  count: number;
  skipped: number;
}

export interface RecipeRunOptions {
  minRating?: number;
  flaggedOnly?: boolean;
}

export type JobStatus = 'queued' | 'running' | 'done' | 'failed';

export interface Job {
  id: string;
  kind: string;
  status: JobStatus;
  error?: string;
  imageId: string;
  result?: Record<string, unknown>;
}

// --- dàn trang album in ---

export type AlbumLayoutSize = '20x20' | '30x30' | '30x20' | '20x30';
export type AlbumLayoutOrder = 'capture' | 'filename' | 'rating';

/** Tham số dàn trang gửi server; bỏ trống lấy mặc định của máy chủ. */
export interface AlbumLayoutSpec {
  size?: AlbumLayoutSize;
  spread?: boolean;
  perPage?: number;
  cover?: boolean;
  coverImageId?: string;
  marginMm?: number;
  bleedMm?: number;
  gutterMm?: number;
  order?: AlbumLayoutOrder;
  blankPages?: number;
  minRating?: number;
  flaggedOnly?: boolean;
  imageIds?: string[];
  dpi?: number;
}

export interface AlbumLayoutMissing {
  imageId: string;
  filename: string;
  code: string;
  reason: string;
}

export interface AlbumLayoutWarning {
  imageId: string;
  filename: string;
  page: number;
  cropPercent: number;
}

export interface AlbumLayoutPageSummary {
  index: number;
  kind: string;
  photos: number;
}

/** Tóm tắt bố cục từ máy chủ: số trang, ảnh thiếu và ảnh bị cắt nhiều. */
export interface AlbumLayoutSummary {
  size: string;
  widthMm: number;
  heightMm: number;
  spread: boolean;
  perPage: number;
  cover: boolean;
  marginMm: number;
  bleedMm: number;
  gutterMm: number;
  dpi: number;
  photoCount: number;
  excluded: number;
  pageCount: number;
  physicalPages: number;
  missing: AlbumLayoutMissing[];
  warnings: AlbumLayoutWarning[];
  pages: AlbumLayoutPageSummary[];
}

export interface AlbumLayoutCreated extends AlbumLayoutSummary {
  jobId: string;
  status: JobStatus;
}

export interface AlbumLayoutResult {
  storageKey?: string;
  byteSize?: number;
  pageCount?: number;
  physicalPages?: number;
  perPage?: number;
  missing?: AlbumLayoutMissing[];
  warnings?: AlbumLayoutWarning[];
}

export interface AlbumLayoutJob {
  id: string;
  kind: string;
  status: JobStatus;
  error?: string;
  result?: AlbumLayoutResult;
}

function normalizeAlbumLayoutSummary(raw: Partial<AlbumLayoutSummary> | null | undefined): AlbumLayoutSummary {
  const r = raw ?? {};
  return {
    size: r.size ?? '20x20',
    widthMm: r.widthMm ?? 200,
    heightMm: r.heightMm ?? 200,
    spread: r.spread ?? false,
    perPage: r.perPage ?? 0,
    cover: r.cover ?? false,
    marginMm: r.marginMm ?? 8,
    bleedMm: r.bleedMm ?? 3,
    gutterMm: r.gutterMm ?? 4,
    dpi: r.dpi ?? 300,
    photoCount: r.photoCount ?? 0,
    excluded: r.excluded ?? 0,
    pageCount: r.pageCount ?? 0,
    physicalPages: r.physicalPages ?? 0,
    missing: (r.missing ?? []).map(m => ({
      imageId: m.imageId ?? '', filename: m.filename ?? '', code: m.code ?? '', reason: m.reason ?? '',
    })),
    warnings: (r.warnings ?? []).map(w => ({
      imageId: w.imageId ?? '', filename: w.filename ?? '',
      page: w.page ?? 0, cropPercent: w.cropPercent ?? 0,
    })),
    pages: (r.pages ?? []).map(p => ({
      index: p.index ?? 0, kind: p.kind ?? 'content', photos: p.photos ?? 0,
    })),
  };
}

// --- gợi ý chọn ảnh ---

export interface ExposureStats {
  mean: number;
  /** Tỷ lệ pixel cháy sáng / bết tối, 0..1. */
  clippedHighlights: number;
  clippedShadows: number;
}

export interface ImageAnalysis {
  imageId: string;
  sharpness: number;
  exposure: ExposureStats;
  flags: string[];
}

export interface BurstGroup {
  id: string;
  imageIds: string[];
  bestImageId: string;
  reasons: string[];
}

export interface CullingReport {
  status: { done: number; pending: number; failed: number; skipped: number };
  images: ImageAnalysis[];
  groups: BurstGroup[];
}

// --- chia sẻ ---

export type WatermarkLogoPosition = 'top-left' | 'top-right' | 'bottom-left' | 'bottom-right' | 'center';

/** Vị trí và độ đậm của logo studio đóng lên ảnh album. */
export interface WatermarkLogoOptions {
  position: WatermarkLogoPosition;
  /** Bề rộng logo chia cho cạnh ngắn của ảnh, 0.08..0.5. */
  scale: number;
  /** Độ rõ, 0.1..1. */
  opacity: number;
}

/** Logo hiện tại của tài khoản. `pngBase64` là PNG đã được máy chủ chuẩn hoá. */
export interface WatermarkLogoInfo {
  width: number;
  height: number;
  byteSize: number;
  sha256: string;
  updatedAt: string;
  pngBase64: string;
}

/** Logo đã chụp vào một link, kèm tham số định vị. */
export interface ShareLogoInfo extends WatermarkLogoOptions {
  sha256: string;
}

export interface CreateShareOptions {
  title?: string;
  expiresInDays?: number;
  password?: string;
  minRating?: number;
  flaggedOnly?: boolean;
  showFilenames?: boolean;
  /** Album hiện màu đã chỉnh. Máy chủ mặc định là KHÔNG. */
  graded?: boolean;
  /** Dòng chữ đóng lên góc mọi ảnh trong album. */
  watermark?: string;
  /** Logo studio đóng lên mọi ảnh; cần tải logo lên trước. */
  watermarkLogo?: WatermarkLogoOptions;
  /** Khách tải được ảnh về máy. Máy chủ mặc định là KHÔNG. */
  allowDownload?: boolean;
  /** Có mặt là khách chốt được danh sách ảnh; `limit` vắng là không giới hạn số ảnh. */
  selection?: { limit?: number };
  /** Album trực tiếp: trang khách tự nhận ảnh mới và có chế độ trình chiếu. Mặc định tắt. */
  live?: boolean;
  /** Khách ký xác nhận đã nhận ảnh và tải biên nhận PDF. Mặc định tắt. */
  receipt?: boolean;
  /** Link nhận đặt ảnh in/bản số; cần bật bán hàng trong Cài đặt trước. Mặc định tắt. */
  orders?: boolean;
}

export interface CreatedShare {
  id: string;
  url: string;
  token: string;
  expiresAt?: string;
}

/** Một link trong danh sách. `url` có thể vắng: server có quyền chỉ lưu bản băm
 *  của token, khi đó link chỉ hiện được đúng một lần lúc tạo. */
export interface ShareSummary {
  id: string;
  title?: string;
  url?: string;
  expiresAt?: string;
  createdAt?: string;
  revokedAt?: string;
  hasPassword?: boolean;
  photoCount?: number;
  favouriteCount?: number;
  commentCount?: number;
  graded?: boolean;
  watermark?: string;
  hasLogo?: boolean;
  watermarkLogo?: ShareLogoInfo;
  allowDownload?: boolean;
  selection?: { limit?: number };
  /** Link album trực tiếp. Vắng/false là hành vi cũ. */
  live?: boolean;
  /** Bản khách đã chốt và còn hiệu lực. Vắng là chưa chốt, hoặc đã được mở lại. */
  submission?: SubmissionSummary;
  /** Link bật biên nhận giao ảnh. */
  receipt?: boolean;
  /** Biên nhận hiện hành; vắng khi chưa ai xác nhận hoặc đã mở lại. */
  receiptSummary?: ReceiptSummary;
  /** Link bật nhận đặt ảnh in/bản số. */
  orders?: boolean;
}

export interface PrintSize {
  key: string;
  label: string;
  widthMm: number;
  heightMm: number;
  /** Giá một bản in, số nguyên VND do studio tự đặt. */
  price: number;
}

/** Cấu hình bán hàng của studio. `digitalPrice` = 0 nghĩa là không bán bản số. */
export interface PhotoOrderSettings {
  enabled: boolean;
  sizes: PrintSize[];
  digitalPrice: number;
  bankBin: string;
  bankAccount: string;
  bankAccountName: string;
  message: string;
  updatedAt?: string;
}

export type PhotoOrderSettingsInput = Omit<PhotoOrderSettings, 'updatedAt'>;

export type PhotoOrderStatus = 'pending' | 'confirmed' | 'preparing' | 'delivered' | 'cancelled';

export interface PhotoOrderItem {
  imageId: string;
  filename?: string;
  kind: 'print' | 'digital';
  sizeKey?: string;
  sizeLabel?: string;
  widthMm?: number;
  heightMm?: number;
  quantity: number;
  unitPrice: number;
  lineTotal: number;
}

export interface PhotoOrderHistoryEntry {
  status: PhotoOrderStatus;
  at: string;
}

export interface PhotoOrderCustomer {
  name: string;
  phone?: string;
  email?: string;
  note?: string;
}

/** Đơn khách đặt trên một link album (phía studio). */
export interface PhotoOrder {
  id: string;
  code: string;
  shareId: string;
  sessionId: string;
  status: PhotoOrderStatus;
  paid: boolean;
  paidAt?: string;
  /** Số tiền thực nhận ghi từ đối soát chuyển khoản; vắng khi chưa có hoặc xác nhận tay. */
  paidAmount?: number;
  total: number;
  currency: string;
  customer: PhotoOrderCustomer;
  items: PhotoOrderItem[];
  history: PhotoOrderHistoryEntry[];
  createdAt: string;
  updatedAt: string;
}


// --- đặt lịch buổi chụp có cọc ---

/** Thông tin nhận chuyển khoản + lời nhắn của studio cho trang đặt lịch. */
export interface BookingSettings {
  bankBin: string;
  bankAccount: string;
  bankAccountName: string;
  message: string;
  updatedAt?: string;
}

export type BookingSettingsInput = Omit<BookingSettings, 'updatedAt'>;

export interface BookingWorkingHourInput {
  /** ISO: 1 = thứ Hai … 7 = Chủ nhật. */
  weekday: number;
  startTime: string;
  endTime: string;
}

export interface BookingBlackoutInput {
  date: string;
  startTime: string;
  endTime: string;
  reason: string;
}

export interface BookingWorkingHour extends BookingWorkingHourInput {
  id?: string;
}

export interface BookingBlackout extends BookingBlackoutInput {
  id?: string;
}

/** Cấu hình lịch làm việc + khung giờ của studio (TN-25). */
export interface BookingAvailability {
  timezone: string;
  stepMinutes: number;
  capacity: number;
  holdHours: number;
  daysAhead: number;
  /** true: link của studio dùng chế độ chọn khung; false: chế độ tự do như TN-22. */
  slotsEnabled: boolean;
  workingHours: BookingWorkingHour[];
  blackouts: BookingBlackout[];
  updatedAt?: string;
}

export interface BookingAvailabilityInput {
  timezone: string;
  stepMinutes: number;
  capacity: number;
  holdHours: number;
  daysAhead: number;
  slotsEnabled: boolean;
  workingHours: BookingWorkingHourInput[];
  blackouts: BookingBlackoutInput[];
}

export interface BookingPackage {
  id: string;
  name: string;
  description: string;
  durationMinutes: number;
  /** Giá và tiền cọc: số nguyên VND; cọc <= giá. */
  price: number;
  deposit: number;
  active: boolean;
  createdAt?: string;
  updatedAt?: string;
}

export type BookingPackageInput = Omit<BookingPackage, 'id' | 'createdAt' | 'updatedAt'>;

export interface BookingLink {
  id: string;
  title: string;
  enabled: boolean;
  active: boolean;
  expiresAt: string;
  revokedAt?: string;
  createdAt?: string;
  updatedAt?: string;
}

/** Link vừa tạo: URL và token thô chỉ có đúng một lần trong phản hồi này. */
export interface CreatedBookingLink extends BookingLink {
  url: string;
  token: string;
}

export type BookingRequestStatus = 'pending' | 'confirmed' | 'cancelled' | 'completed';

export interface BookingRequestHistoryEntry {
  status: BookingRequestStatus;
  at: string;
}

/** Yêu cầu đặt lịch phía studio, kèm bản chụp gói lúc khách gửi. */
export interface BookingRequest {
  id: string;
  code: string;
  linkId: string;
  packageId?: string;
  packageName: string;
  packageDescription?: string;
  durationMinutes: number;
  price: number;
  deposit: number;
  customer: { name: string; phone?: string; email?: string; note?: string };
  desiredDate: string;
  desiredTime?: string;
  /** Khung giờ đã chọn (chế độ slots); vắng mặt với yêu cầu tự do. */
  slotStart?: string;
  slotEnd?: string;
  slotTimezone?: string;
  holdExpiresAt?: string;
  holdExpiresLocal?: string;
  holdState?: 'held' | 'expired' | 'confirmed' | 'released';
  status: BookingRequestStatus;
  depositPaid: boolean;
  depositPaidAt?: string;
  depositReference?: string;
  history: BookingRequestHistoryEntry[];
  clientId?: string;
  sessionId?: string;
  createdAt: string;
  updatedAt: string;
}

/** Kết quả tạo khách + buổi chụp từ yêu cầu; `created=false` khi đã tạo trước đó. */
export interface BookingConvertResult {
  request: BookingRequest;
  client: Client;
  session: Session;
  created: boolean;
}

// --- đối soát chuyển khoản (TN-20) ---

export type PaymentSource = 'csv' | 'webhook';
export type PaymentMatchStatus = 'unmatched' | 'ambiguous' | 'underpaid' | 'matched' | 'duplicate';
export type PaymentImportOutcome = 'matched' | 'underpaid' | 'ambiguous' | 'not_found' | 'duplicate' | 'invalid';
export type PaymentListFilter = 'all' | 'unmatched' | 'matched' | 'duplicate';

export interface PaymentTransaction {
  id: string;
  source: PaymentSource;
  externalId: string;
  amount: number;
  content: string;
  occurredAt: string;
  matchStatus: PaymentMatchStatus;
  orderId?: string;
  orderCode?: string;
  matchMethod?: 'auto' | 'manual' | '';
  matchedAt?: string;
  createdAt: string;
}

export interface PaymentImportRow {
  line: number;
  status: PaymentImportOutcome;
  reason?: string;
  externalId?: string;
  amount?: number;
  occurredAt?: string;
  content?: string;
  orderId?: string;
  orderCode?: string;
  orderTotal?: number;
  paymentId?: string;
  message?: string;
  /** Xem trước: sẽ ghi mới; áp dụng: đã ghi mới. */
  wouldImport?: boolean;
}

export interface PaymentImportResult {
  dryRun: boolean;
  applied: boolean;
  rows: PaymentImportRow[];
  total: number;
  matched: number;
  underpaid: number;
  ambiguous: number;
  notFound: number;
  duplicate: number;
  invalid: number;
  imported: number;
  skipped: number;
}

/** Đơn còn chờ thanh toán của studio, dùng khi gắn thủ công. */
export interface PaymentAwaitingOrder {
  id: string;
  code: string;
  shareId: string;
  total: number;
  status: PhotoOrderStatus;
  paid: boolean;
  customerName: string;
  createdAt: string;
}

export interface ReceiptSummary {
  id: string;
  name: string;
  confirmedAt: string;
  count: number;
}

export interface ReceiptPhoto {
  imageId: string;
  filename: string;
}

/** Một biên nhận khách đã ký: bản chụp danh sách ảnh, không đổi sau đó. */
export interface Receipt {
  id: string;
  shareId: string;
  name: string;
  note?: string;
  confirmedAt: string;
  reopenedAt?: string;
  count: number;
  photos: ReceiptPhoto[];
  signaturePngBase64: string;
  code: string;
  verified: boolean;
}

export interface SubmissionSummary {
  id: string;
  name: string;
  submittedAt: string;
  count: number;
}

/** Một lần khách chốt: bản chụp, còn nguyên dù ảnh bị xoá hay loại sau đó. */
export interface Submission {
  id: string;
  name: string;
  note: string;
  submittedAt: string;
  /** Có mặt khi đã mở lại: chỉ còn là lịch sử. */
  reopenedAt?: string;
  photos: { imageId: string; filename: string }[];
}

export interface ShareComment {
  imageId: string;
  author: string;
  text: string;
  createdAt: string;
}

export interface ShareFeedback {
  favourites: { imageId: string; count: number }[];
  comments: ShareComment[];
}

/** Tổng hợp mức chú ý của một ảnh trong link, chủ album đọc được. */
export interface ShareInsightPhoto {
  imageId: string;
  filename?: string;
  opens: number;
  reopen: number;
  dwellMs: number;
}

/** Thống kê một link: tổng hợp theo link + ảnh, và số khách đang xem lúc này. */
export interface ShareInsights {
  shareId: string;
  totals: { opens: number; reopen: number; dwellMs: number };
  photos: ShareInsightPhoto[];
  /** Số ảnh có số liệu nhưng đã bị loại/xoá hoặc không còn lọt bộ lọc link. */
  hiddenImages: number;
  watching: { count: number; images: { imageId: string; count: number }[] };
}

/** Link khớp khi xác minh ảnh nghi rò rỉ. `status` thuộc `active`, `revoked`, `expired`. */
export interface LeakTraceShare {
  id: string;
  sessionId: string;
  title: string;
  status: 'active' | 'revoked' | 'expired' | string;
  expiresAt: string;
  revokedAt?: string;
}

export interface LeakTraceResult {
  found: boolean;
  /** Câu giải thích khi không tìm thấy dấu. */
  message?: string;
  share?: LeakTraceShare | null;
}

const seg = encodeURIComponent;

/** Bỏ trường rỗng: server giải mã nghiêm ngặt, và `password: ""` có nghĩa khác
 *  hẳn "không đặt mật khẩu". */
function compact<T extends object>(o: T): Partial<T> {
  return Object.fromEntries(
    Object.entries(o).filter(([, v]) => v !== undefined && v !== '' && v !== null),
  ) as Partial<T>;
}

export type FeaturesApi = ReturnType<typeof createFeaturesApi>;

export function createFeaturesApi(request: FeatureRequest) {
  return {
    exportImage: (imageId: string, opts: RenderOptions = {}) =>
      request<{ jobId: string; status: JobStatus }>(
        'POST',
        `/v1/images/${seg(imageId)}/export`,
        compact(opts),
      ),

    exportSession: async (sessionId: string, opts: SessionExportOptions = {}) => {
      const res = await request<{ jobIds: string[] | null; count: number; skipped?: number }>(
        'POST',
        `/v1/sessions/${seg(sessionId)}/export`,
        compact(opts),
      );
      // Slice rỗng trong Go ra JSON là `null`; chuẩn hoá ở đây để giao diện không
      // phải nhớ điều đó. Áp dụng cho mọi mảng bên dưới.
      // `skipped`: ảnh khớp bộ lọc nhưng máy chủ chưa có bản JPEG nào để xuất.
      return { jobIds: res.jobIds ?? [], count: res.count, skipped: res.skipped ?? 0 };
    },

    getJob: (jobId: string) => request<Job>('GET', `/v1/jobs/${seg(jobId)}`),

    exportImageRecipes: async (imageId: string, recipeIds: readonly string[]): Promise<RecipeRunResult> => {
      const res = await request<{
        runId?: string;
        jobIds?: string[] | null;
        count?: number;
        skipped?: number;
      }>('POST', `/v1/images/${seg(imageId)}/export-recipes`, { recipeIds });
      return {
        runId: res.runId ?? '',
        jobIds: res.jobIds ?? [],
        count: res.count ?? (res.jobIds?.length ?? 0),
        skipped: res.skipped ?? 0,
      };
    },

    exportSessionRecipes: async (
      sessionId: string,
      recipeIds: readonly string[],
      opts: RecipeRunOptions = {},
    ): Promise<RecipeRunResult> => {
      const res = await request<{
        runId?: string;
        jobIds?: string[] | null;
        count?: number;
        skipped?: number;
      }>(
        'POST',
        `/v1/sessions/${seg(sessionId)}/export-recipes`,
        compact({ recipeIds, ...opts }),
      );
      return {
        runId: res.runId ?? '',
        jobIds: res.jobIds ?? [],
        count: res.count ?? (res.jobIds?.length ?? 0),
        skipped: res.skipped ?? 0,
      };
    },

    analyzeSession: (sessionId: string) =>
      request<{ queued: number }>('POST', `/v1/sessions/${seg(sessionId)}/culling/analyze`),

    getCulling: async (sessionId: string): Promise<CullingReport> => {
      const res = await request<{
        status?: Partial<CullingReport['status']>;
        images?: (Omit<ImageAnalysis, 'flags'> & { flags?: string[] | null })[] | null;
        groups?:
          | (Omit<BurstGroup, 'reasons' | 'imageIds'> & {
              reasons?: string[] | null;
              imageIds?: string[] | null;
            })[]
          | null;
      }>('GET', `/v1/sessions/${seg(sessionId)}/culling`);
      return {
        status: { done: 0, pending: 0, failed: 0, skipped: 0, ...res.status },
        images: (res.images ?? []).map(i => ({ ...i, flags: i.flags ?? [] })),
        groups: (res.groups ?? []).map(g => ({
          ...g,
          imageIds: g.imageIds ?? [],
          reasons: g.reasons ?? [],
        })),
      };
    },

    createShare: (sessionId: string, opts: CreateShareOptions = {}) =>
      request<CreatedShare>('POST', `/v1/sessions/${seg(sessionId)}/shares`, compact(opts)),

    listShares: async (sessionId: string): Promise<ShareSummary[]> => {
      const res = await request<{ shares?: ShareSummary[] | null } | ShareSummary[] | null>(
        'GET',
        `/v1/sessions/${seg(sessionId)}/shares`,
      );
      if (Array.isArray(res)) return res;
      return res?.shares ?? [];
    },

    revokeShare: (shareId: string) => request<void>('DELETE', `/v1/shares/${seg(shareId)}`),

    /** Mọi lần khách chốt của một link, mới nhất trước. */
    listSubmissions: async (shareId: string): Promise<Submission[]> => {
      const res = await request<{
        submissions?: (Omit<Submission, 'photos'> & { photos?: Submission['photos'] | null })[] | null;
      }>('GET', `/v1/shares/${seg(shareId)}/submissions`);
      return (res.submissions ?? []).map(x => ({ ...x, photos: x.photos ?? [] }));
    },

    /** Cho khách chọn lại. Gửi id của bản đang xem để không mở nhầm bản khách vừa chốt sau đó. */
    reopenSubmission: (shareId: string, submissionId: string) =>
      request<void>('POST', `/v1/shares/${seg(shareId)}/submissions/${seg(submissionId)}/reopen`),

    /** Mọi lần khách xác nhận biên nhận của một link, mới nhất trước. */
    listReceipts: async (shareId: string): Promise<Receipt[]> => {
      const res = await request<{
        receipts?: (Omit<Receipt, 'photos'> & { photos?: Receipt['photos'] | null })[] | null;
      }>('GET', `/v1/shares/${seg(shareId)}/receipts`);
      return (res.receipts ?? []).map(x => ({ ...x, photos: x.photos ?? [] }));
    },

    /** Mở lại biên nhận hiện hành để khách xác nhận lần nữa; bản cũ thành lịch sử. */
    reopenReceipt: (shareId: string, receiptId: string) =>
      request<void>('POST', `/v1/shares/${seg(shareId)}/receipts/${seg(receiptId)}/reopen`),

    /** Cấu hình bán hàng của studio. Chưa đặt thì máy chủ trả mặc định (enabled=false). */
    getPhotoOrderSettings: async (): Promise<PhotoOrderSettings> => {
      const res = await request<Partial<PhotoOrderSettings> | null>('GET', '/v1/me/photo-orders');
      return {
        enabled: !!res?.enabled,
        sizes: (res?.sizes ?? []).map(x => ({
          key: String(x.key ?? ''), label: String(x.label ?? ''),
          widthMm: Number(x.widthMm) || 0, heightMm: Number(x.heightMm) || 0, price: Number(x.price) || 0,
        })),
        digitalPrice: Number(res?.digitalPrice) || 0,
        bankBin: String(res?.bankBin ?? ''),
        bankAccount: String(res?.bankAccount ?? ''),
        bankAccountName: String(res?.bankAccountName ?? ''),
        message: String(res?.message ?? ''),
        updatedAt: res?.updatedAt,
      };
    },

    putPhotoOrderSettings: (input: PhotoOrderSettingsInput) =>
      request<PhotoOrderSettings>('PUT', '/v1/me/photo-orders', input),

    /** Đơn khách đã đặt trên một link, mới nhất trước. */
    listSharePhotoOrders: async (shareId: string): Promise<PhotoOrder[]> => {
      const res = await request<{ orders?: (Omit<PhotoOrder, 'items' | 'history'> & {
        items?: PhotoOrder['items'] | null; history?: PhotoOrder['history'] | null;
      })[] | null }>('GET', `/v1/shares/${seg(shareId)}/photo-orders`);
      return (res.orders ?? []).map(o => ({ ...o, items: o.items ?? [], history: o.history ?? [] }));
    },

    /** Đơn của mọi link trong một buổi chụp. */
    listSessionPhotoOrders: async (sessionId: string): Promise<PhotoOrder[]> => {
      const res = await request<{ orders?: PhotoOrder[] | null }>('GET', `/v1/sessions/${seg(sessionId)}/photo-orders`);
      return res.orders ?? [];
    },

    getPhotoOrder: (shareId: string, orderId: string) =>
      request<PhotoOrder>('GET', `/v1/shares/${seg(shareId)}/photo-orders/${seg(orderId)}`),

    setPhotoOrderStatus: (shareId: string, orderId: string, status: PhotoOrderStatus) =>
      request<PhotoOrder>('POST', `/v1/shares/${seg(shareId)}/photo-orders/${seg(orderId)}/status`, { status }),

    /** Xác nhận đã nhận tiền THỦ CÔNG; app không tự đối soát ngân hàng. */
    setPhotoOrderPaid: (shareId: string, orderId: string, paid: boolean) =>
      request<PhotoOrder>('PUT', `/v1/shares/${seg(shareId)}/photo-orders/${seg(orderId)}/paid`, { paid }),

    /** Giao dịch đã nhập của studio, mới nhất theo thời điểm giao dịch trước. */
    listPhotoPayments: async (filter: PaymentListFilter = 'all'): Promise<PaymentTransaction[]> => {
      const q = filter && filter !== 'all' ? `?status=${encodeURIComponent(filter)}` : '';
      const res = await request<{ payments?: PaymentTransaction[] | null }>('GET', `/v1/me/photo-payments${q}`);
      return res.payments ?? [];
    },

    /** Nhập sao kê CSV: apply=false là xem trước, apply=true mới ghi và khớp đơn. */
    importPhotoPayments: async (csv: string, apply: boolean): Promise<PaymentImportResult> => {
      const res = await request<Partial<PaymentImportResult> | null>('POST', '/v1/me/photo-payments/import', { csv, apply });
      return {
        dryRun: res?.dryRun ?? !apply,
        applied: res?.applied ?? apply,
        rows: res?.rows ?? [],
        total: Number(res?.total) || 0,
        matched: Number(res?.matched) || 0,
        underpaid: Number(res?.underpaid) || 0,
        ambiguous: Number(res?.ambiguous) || 0,
        notFound: Number(res?.notFound) || 0,
        duplicate: Number(res?.duplicate) || 0,
        invalid: Number(res?.invalid) || 0,
        imported: Number(res?.imported) || 0,
        skipped: Number(res?.skipped) || 0,
      };
    },

    /** Gắn thủ công giao dịch vào đơn đang chờ của studio. */
    matchPhotoPayment: (paymentId: string, orderId: string) =>
      request<{ payment: PaymentTransaction; order: PhotoOrder }>(
        'POST', `/v1/me/photo-payments/${seg(paymentId)}/match`, { orderId },
      ),

    /** Đơn còn chờ thanh toán của studio (chọn khi gắn thủ công). */
    listPhotoPaymentOrders: async (): Promise<PaymentAwaitingOrder[]> => {
      const res = await request<{ orders?: PaymentAwaitingOrder[] | null }>('GET', '/v1/me/photo-payments/orders');
      return res.orders ?? [];
    },

    /** Logo studio hiện tại của tài khoản, `null` khi chưa tải lên. */
    getWatermarkLogo: async (): Promise<WatermarkLogoInfo | null> => {
      try {
        return await request<WatermarkLogoInfo>('GET', '/v1/me/watermark-logo');
      } catch (e) {
        if ((e as { status?: unknown } | null)?.status === 404) return null;
        throw e;
      }
    },

    /** Gửi logo dạng base64 thuần (không có tiền tố `data:`). Máy chủ chuẩn hoá lại PNG. */
    putWatermarkLogo: (pngBase64: string) =>
      request<WatermarkLogoInfo>('PUT', '/v1/me/watermark-logo', { pngBase64 }),

    deleteWatermarkLogo: () => request<void>('DELETE', '/v1/me/watermark-logo'),

    getFeedback: async (shareId: string): Promise<ShareFeedback> => {
      const res = await request<{
        favourites?: ShareFeedback['favourites'] | null;
        comments?: ShareComment[] | null;
      }>('GET', `/v1/shares/${seg(shareId)}/feedback`);
      return { favourites: res.favourites ?? [], comments: res.comments ?? [] };
    },

    /** Thống kê khách xem một link của chính chủ album (người khác nhận 404). */
    getShareInsights: async (shareId: string): Promise<ShareInsights> => {
      const res = (await request<{
        shareId?: string;
        totals?: Partial<ShareInsights['totals']> | null;
        photos?: (Omit<ShareInsightPhoto, 'opens' | 'reopen' | 'dwellMs'> & Partial<ShareInsightPhoto>)[] | null;
        hiddenImages?: number | null;
        watching?: { count?: number | null; images?: { imageId: string; count?: number | null }[] | null } | null;
      } | null>('GET', `/v1/shares/${seg(shareId)}/insights`)) ?? {};
      return {
        shareId: res.shareId ?? shareId,
        totals: { opens: 0, reopen: 0, dwellMs: 0, ...res.totals },
        photos: (res.photos ?? []).map(p => ({
          ...p,
          opens: p.opens ?? 0,
          reopen: p.reopen ?? 0,
          dwellMs: p.dwellMs ?? 0,
        })),
        hiddenImages: res.hiddenImages ?? 0,
        watching: {
          count: res.watching?.count ?? 0,
          images: (res.watching?.images ?? []).map(x => ({ imageId: x.imageId, count: x.count ?? 0 })),
        },
      };
    },

    /** Gửi ảnh nghi rò rỉ (base64 thuần, JPEG hoặc PNG) để máy chủ đọc dấu chìm. Ảnh không được lưu. */
    verifyLeak: (imageBase64: string) =>
      request<LeakTraceResult>('POST', '/v1/leak-trace', { imageBase64 }),

    /** Xem trước bố cục album (không kết xuất ảnh): số trang, cảnh báo crop, ảnh thiếu. */
    previewAlbumLayout: async (sessionId: string, spec: AlbumLayoutSpec = {}) =>
      normalizeAlbumLayoutSummary(
        await request<Partial<AlbumLayoutSummary> | null>(
          'POST',
          `/v1/sessions/${seg(sessionId)}/album-layout/preview`,
          compact(spec),
        ),
      ),

    /** Xếp việc dàn trang + xuất PDF; theo dõi bằng `getAlbumLayoutJob`. */
    createAlbumLayout: async (sessionId: string, spec: AlbumLayoutSpec = {}): Promise<AlbumLayoutCreated> => {
      const res = await request<
        (Partial<AlbumLayoutSummary> & { jobId?: string; status?: JobStatus }) | null
      >('POST', `/v1/sessions/${seg(sessionId)}/album-layout`, compact(spec));
      return {
        ...normalizeAlbumLayoutSummary(res),
        jobId: res?.jobId ?? '',
        status: res?.status ?? 'queued',
      };
    },

    getAlbumLayoutJob: (jobId: string) =>
      request<AlbumLayoutJob>('GET', `/v1/album-layouts/${seg(jobId)}`),

    /** Cấu hình nhận chuyển khoản + lời nhắn của trang đặt lịch. */
    getBookingSettings: async (): Promise<BookingSettings> => {
      const res = await request<Partial<BookingSettings> | null>('GET', '/v1/me/booking/settings');
      return {
        bankBin: String(res?.bankBin ?? ''),
        bankAccount: String(res?.bankAccount ?? ''),
        bankAccountName: String(res?.bankAccountName ?? ''),
        message: String(res?.message ?? ''),
        updatedAt: res?.updatedAt,
      };
    },

    putBookingSettings: (input: BookingSettingsInput) =>
      request<BookingSettings>('PUT', '/v1/me/booking/settings', input),

    getBookingAvailability: async (): Promise<BookingAvailability> => {
      const res = await request<Partial<BookingAvailability> | null>('GET', '/v1/me/booking/availability');
      return {
        timezone: String(res?.timezone ?? 'Asia/Ho_Chi_Minh'),
        stepMinutes: Number(res?.stepMinutes ?? 60),
        capacity: Number(res?.capacity ?? 1),
        holdHours: Number(res?.holdHours ?? 24),
        daysAhead: Number(res?.daysAhead ?? 14),
        slotsEnabled: !!res?.slotsEnabled,
        workingHours: (res?.workingHours ?? []).map(w => ({
          id: w.id, weekday: Number(w.weekday), startTime: String(w.startTime ?? ''), endTime: String(w.endTime ?? ''),
        })),
        blackouts: (res?.blackouts ?? []).map(b => ({
          id: b.id, date: String(b.date ?? ''), startTime: String(b.startTime ?? ''),
          endTime: String(b.endTime ?? ''), reason: String(b.reason ?? ''),
        })),
        updatedAt: res?.updatedAt,
      };
    },

    putBookingAvailability: (input: BookingAvailabilityInput) =>
      request<BookingAvailability>('PUT', '/v1/me/booking/availability', input),

    listBookingPackages: async (): Promise<BookingPackage[]> => {
      const res = await request<{ packages?: BookingPackage[] | null }>('GET', '/v1/booking/packages');
      return (res.packages ?? []).map(p => ({
        ...p,
        description: p.description ?? '',
        active: !!p.active,
      }));
    },

    createBookingPackage: (input: BookingPackageInput) =>
      request<BookingPackage>('POST', '/v1/booking/packages', input),

    updateBookingPackage: (id: string, input: BookingPackageInput) =>
      request<BookingPackage>('PUT', `/v1/booking/packages/${seg(id)}`, input),

    deleteBookingPackage: (id: string) =>
      request<void>('DELETE', `/v1/booking/packages/${seg(id)}`),

    listBookingLinks: async (): Promise<BookingLink[]> => {
      const res = await request<{ links?: BookingLink[] | null }>('GET', '/v1/booking/links');
      return (res.links ?? []).map(l => ({ ...l, title: l.title ?? '' }));
    },

    createBookingLink: async (opts: { title?: string; expiresInDays?: number } = {}): Promise<CreatedBookingLink> =>
      request<CreatedBookingLink>('POST', '/v1/booking/links', compact(opts)),

    updateBookingLink: (id: string, patch: { title?: string; enabled?: boolean }) =>
      request<BookingLink>('PATCH', `/v1/booking/links/${seg(id)}`, patch),

    revokeBookingLink: (id: string) =>
      request<void>('DELETE', `/v1/booking/links/${seg(id)}`),

    /** Yêu cầu đặt lịch của studio, mới nhất trước; lọc theo link/khách/buổi chụp. */
    listBookingRequests: async (filter: { linkId?: string; clientId?: string; sessionId?: string } = {}): Promise<BookingRequest[]> => {
      const q = Object.entries(compact(filter)).map(([k, v]) => `${k}=${seg(String(v))}`);
      const res = await request<{ requests?: (Omit<BookingRequest, 'history'> & { history?: BookingRequest['history'] | null })[] | null }>(
        'GET', `/v1/booking/requests${q.length ? '?' + q.join('&') : ''}`);
      return (res.requests ?? []).map(r => ({ ...r, history: r.history ?? [], customer: r.customer ?? { name: '' } }));
    },

    getBookingRequest: (id: string) =>
      request<BookingRequest>('GET', `/v1/booking/requests/${seg(id)}`),

    setBookingRequestStatus: (id: string, status: BookingRequestStatus) =>
      request<BookingRequest>('POST', `/v1/booking/requests/${seg(id)}/status`, { status }),

    /** Xác nhận đã nhận cọc THỦ CÔNG; app không tự đối soát ngân hàng. */
    setBookingRequestDeposit: (id: string, paid: boolean, reference = '') =>
      request<BookingRequest>('PUT', `/v1/booking/requests/${seg(id)}/deposit`, compact({ paid, reference })),

    /** Tạo khách + buổi chụp từ yêu cầu; gọi lại trả nguyên bản cũ (created=false). */
    convertBookingRequest: (id: string) =>
      request<BookingConvertResult>('POST', `/v1/booking/requests/${seg(id)}/convert`),
  };
}
