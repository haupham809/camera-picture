import { t } from '../i18n';
import {
  toApiError,
  type ApiError,
  type AuditAction,
  type AuditEvent,
  type AuditPage,
} from '../api/client';
import { Observable } from './observable';

/**
 * Nhật ký hoạt động tài khoản: nhãn tiếng Việt, định dạng thời gian, và trạng thái
 * tải theo trang. Tách khỏi màn hình để kiểm thử được trong Node.
 */

/** Mã hoạt động → câu người dùng đọc được. Mã lạ giữ nguyên để không giấu sự kiện. */
export const AUDIT_LABELS: Record<AuditAction, string> = {
  get 'auth.signup'() { return t('create_account'); },
  get 'auth.signin'() { return t('signed_in_with_password'); },
  get 'auth.signin_totp'() { return t('signed_in_with_authentication_code'); },
  get 'auth.signin_oidc'() { return t('signed_in_with_apple_or_google'); },
  get 'auth.signout_everywhere'() { return t('signed_out_of_all_devices'); },
  get 'auth.totp_enable'() { return t('enable_two_factor_authentication'); },
  get 'auth.totp_disable'() { return t('turn_off_two_factor_authentication'); },
  get 'auth.totp_backup_codes'() { return t('regenerate_backup_codes'); },
  get 'session.delete'() { return t('delete_session'); },
  get 'image.delete'() { return t('deleted_photo_2'); },
  get 'preset.create'() { return t('created_color_preset'); },
  get 'preset.delete'() { return t('deleted_color_preset'); },
  get 'storage.select'() { return t('changed_photo_storage'); },
  get 'payment.import'() { return t('payment_audit_import'); },
  get 'payment.match'() { return t('payment_audit_match'); },
};

const PROVIDER_LABELS: Record<string, string> = {
  apple: 'Apple',
  google: 'Google',
  get device() { return t('device_only'); },
  get managed() { return t('hfoto_storage'); },
  google_drive: 'Google Drive',
  icloud: 'iCloud',
};

const FACTOR_LABELS: Record<string, string> = {
  get totp() { return t('authentication_code_2'); },
  get backup_code() { return t('backup_code_2'); },
};

const PRESET_KIND_LABELS: Record<string, string> = {
  lut: 'LUT .cube',
  get basic() { return t('adjustment_sliders'); },
};

export function auditLabel(action: string): string {
  return (AUDIT_LABELS as Record<string, string>)[action] ?? action;
}

/**
 * Dòng phụ ngắn: chỉ dịch metadata an toàn (provider/factor/kind). Không bao giờ
 * hiện id hay nội dung người dùng nhập — nhật ký không chứa chúng.
 */
export function auditDetail(e: AuditEvent): string {
  const parts: string[] = [];
  const m = e.metadata;
  if (m?.provider) parts.push(PROVIDER_LABELS[m.provider] ?? m.provider);
  if (m?.factor) parts.push(FACTOR_LABELS[m.factor] ?? m.factor);
  if (m?.kind) parts.push(PRESET_KIND_LABELS[m.kind] ?? m.kind);
  if (!m?.provider && e.targetKind === 'storage' && e.targetId) {
    parts.push(PROVIDER_LABELS[e.targetId] ?? e.targetId);
  }
  return parts.join(' · ');
}

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

/** `HH:mm dd/mm/yyyy` theo giờ máy; chuỗi không hợp lệ trả nguyên văn. */
export function formatAuditTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())} ${pad2(d.getDate())}/${pad2(d.getMonth() + 1)}/${d.getFullYear()}`;
}

/** Phần ApiClient nhật ký cần — tách ra để test bằng client giả. */
export interface AuditClient {
  listAudit(opts?: { limit?: number; before?: string }): Promise<AuditPage>;
}

export interface AuditLogState {
  events: readonly AuditEvent[];
  loading: boolean;
  loadingMore: boolean;
  /** Đã tải xong ít nhất một lần; trước đó "rỗng" chưa có nghĩa gì. */
  loaded: boolean;
  hasMore: boolean;
  /** false khi máy chủ chưa có endpoint (404/501): ẩn cả phần thay vì báo lỗi. */
  available: boolean;
  error: ApiError | null;
}

export const IDLE_AUDIT_LOG: AuditLogState = {
  events: [],
  loading: false,
  loadingMore: false,
  loaded: false,
  hasMore: false,
  available: true,
  error: null,
};

/** Nhật ký hoạt động tải theo trang, mới nhất trước. */
export class AuditLog extends Observable<AuditLogState> {
  private nextBefore = '';
  private generation = 0;

  constructor(
    private readonly client: AuditClient,
    private readonly pageSize = 50,
  ) {
    super({ ...IDLE_AUDIT_LOG });
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, loadingMore: false, error: null });
    try {
      const page = await this.client.listAudit({ limit: this.pageSize });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore ?? '';
      this.set({
        events: page.events,
        loaded: true,
        loading: false,
        loadingMore: false,
        hasMore: this.nextBefore !== '',
        available: true,
        error: null,
      });
    } catch (e) {
      if (mine !== this.generation) return;
      const error = toApiError(e);
      if (error.status === 404 || error.status === 501 || error.code === 'not_configured') {
        this.set({ events: [], loaded: true, loading: false, hasMore: false, available: false, error: null });
        return;
      }
      this.set({ loading: false, error });
    }
  }

  async loadMore(): Promise<void> {
    const { loading, loadingMore, hasMore } = this.getSnapshot();
    if (loading || loadingMore || !hasMore) return;
    const mine = this.generation;
    this.set({ loadingMore: true, error: null });
    try {
      const page = await this.client.listAudit({ limit: this.pageSize, before: this.nextBefore });
      if (mine !== this.generation) return;
      this.nextBefore = page.nextBefore ?? '';
      const seen = new Set(this.getSnapshot().events.map(e => e.id));
      this.set({
        events: [...this.getSnapshot().events, ...page.events.filter(e => !seen.has(e.id))],
        hasMore: this.nextBefore !== '',
        loadingMore: false,
        error: null,
      });
    } catch (e) {
      if (mine !== this.generation) return;
      // Giữ nguyên sự kiện đã có và hasMore=true để người dùng thử lại được.
      this.set({ loadingMore: false, error: toApiError(e) });
    }
  }
}
