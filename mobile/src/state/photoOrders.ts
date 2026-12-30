import { t } from '../i18n';
import { toApiError, type ApiError } from '../api/client';
import type {
  PhotoOrder,
  PhotoOrderSettings,
  PhotoOrderSettingsInput,
  PhotoOrderStatus,
  PrintSize,
} from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/** Trùng bảng chuyển trạng thái của backend/internal/gallery/photo_orders.go. */
export function canTransitionOrder(from: PhotoOrderStatus, to: PhotoOrderStatus): boolean {
  switch (from) {
    case 'pending':
      return to === 'confirmed' || to === 'cancelled';
    case 'confirmed':
      return to === 'preparing' || to === 'delivered' || to === 'cancelled';
    case 'preparing':
      return to === 'delivered' || to === 'cancelled';
    default:
      return false;
  }
}

/** Các trạng thái chuyển được từ trạng thái hiện tại, theo thứ tự hiển thị. */
export function nextOrderStatuses(from: PhotoOrderStatus): PhotoOrderStatus[] {
  return (['confirmed', 'preparing', 'delivered', 'cancelled'] as const).filter(to => canTransitionOrder(from, to));
}

const ORDER_STATUS_KEYS = {
  pending: 'order_status_pending',
  confirmed: 'order_status_confirmed',
  preparing: 'order_status_preparing',
  delivered: 'order_status_delivered',
  cancelled: 'order_status_cancelled',
} as const;

const ORDER_ACTION_KEYS = {
  confirmed: 'order_action_confirm',
  preparing: 'order_action_prepare',
  delivered: 'order_action_deliver',
  cancelled: 'order_action_cancel',
} as const;

export type OrderStatusKey = (typeof ORDER_STATUS_KEYS)[PhotoOrderStatus];
export type OrderActionKey = (typeof ORDER_ACTION_KEYS)['confirmed' | 'preparing' | 'delivered' | 'cancelled'];

export function orderStatusKey(status: PhotoOrderStatus): OrderStatusKey {
  return ORDER_STATUS_KEYS[status] ?? ORDER_STATUS_KEYS.pending;
}

export function orderActionKey(status: PhotoOrderStatus): OrderActionKey {
  return toActionKey(status);
}

function toActionKey(status: PhotoOrderStatus): OrderActionKey {
  if (status === 'confirmed' || status === 'preparing' || status === 'delivered') return ORDER_ACTION_KEYS[status];
  return ORDER_ACTION_KEYS.cancelled;
}

export function formatVnd(n: number): string {
  const v = Math.max(0, Math.trunc(Number(n) || 0));
  return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, '.');
}

export function labZipFileName(order: Pick<PhotoOrder, 'code'>): string {
  const code = String(order.code || '').replace(/[^A-Za-z0-9-]/g, '');
  return `goi-lab-${code || 'don'}.zip`;
}

export function orderSheetFileName(order: Pick<PhotoOrder, 'code'>, kind: 'csv' | 'pdf'): string {
  const code = String(order.code || '').replace(/[^A-Za-z0-9-]/g, '');
  return `phieu-don-${code || 'don'}.${kind}`;
}

export function hasPrintItems(order: Pick<PhotoOrder, 'items'>): boolean {
  return (order.items ?? []).some(x => x.kind === 'print');
}

/** Dòng mô tả một ảnh trong đơn: tên file (nếu có) + loại/cỡ. */
export function orderItemText(item: PhotoOrder['items'][number]): string {
  const kind = item.kind === 'digital' ? t('order_kind_digital') : (item.sizeLabel || t('order_kind_print'));
  return item.filename ? `${item.filename} · ${kind}` : kind;
}

export function orderCustomerLine(order: Pick<PhotoOrder, 'customer'>): string {
  const c = order.customer;
  return [c.name, c.phone, c.email].filter(Boolean).join(' · ');
}

export interface PhotoOrderSettingsState {
  settings: PhotoOrderSettings;
  loading: boolean;
  loaded: boolean;
  error: ApiError | null;
  saving: boolean;
}

export const EMPTY_ORDER_SETTINGS: PhotoOrderSettings = {
  enabled: false,
  sizes: [],
  digitalPrice: 0,
  bankBin: '',
  bankAccount: '',
  bankAccountName: '',
  message: '',
};

export const IDLE_PHOTO_ORDER_SETTINGS: PhotoOrderSettingsState = {
  settings: EMPTY_ORDER_SETTINGS,
  loading: false,
  loaded: false,
  error: null,
  saving: false,
};

function normalizeSettings(s: Partial<PhotoOrderSettings> | null | undefined): PhotoOrderSettings {
  const sizes: PrintSize[] = Array.isArray(s?.sizes)
    ? s!.sizes.map(x => ({
      key: String(x.key ?? ''),
      label: String(x.label ?? ''),
      widthMm: Number(x.widthMm) || 0,
      heightMm: Number(x.heightMm) || 0,
      price: Number(x.price) || 0,
    }))
    : [];
  return {
    enabled: !!s?.enabled,
    sizes,
    digitalPrice: Number(s?.digitalPrice) || 0,
    bankBin: String(s?.bankBin ?? ''),
    bankAccount: String(s?.bankAccount ?? ''),
    bankAccountName: String(s?.bankAccountName ?? ''),
    message: String(s?.message ?? ''),
    updatedAt: s?.updatedAt,
  };
}

const SIZE_KEY_RE = /^[a-z0-9][a-z0-9-]{0,15}$/;
const BANK_BIN_RE = /^[0-9]{6}$/;
const BANK_ACCOUNT_RE = /^[0-9]{6,19}$/;

/** Cùng luật với ValidateOrderSettings phía Go; trả câu lỗi đã dịch hoặc null. */
export function orderSettingsProblem(input: PhotoOrderSettingsInput): string | null {
  if (input.sizes.length > 20) return t('order_settings_too_many_sizes');
  const seen = new Set<string>();
  for (const s of input.sizes) {
    const key = s.key.trim().toLowerCase();
    if (!SIZE_KEY_RE.test(key)) return t('order_settings_bad_size_key');
    if (seen.has(key)) return t('order_settings_duplicate_size');
    seen.add(key);
    if (!s.label.trim()) return t('order_settings_size_label_required');
    if (!Number.isInteger(s.widthMm) || !Number.isInteger(s.heightMm) ||
      s.widthMm < 20 || s.widthMm > 2000 || s.heightMm < 20 || s.heightMm > 2000) {
      return t('order_settings_bad_size_mm');
    }
    if (!Number.isInteger(s.price) || s.price < 1 || s.price > 100_000_000) {
      return t('order_settings_bad_price');
    }
  }
  if (!Number.isInteger(input.digitalPrice) || input.digitalPrice < 0 || input.digitalPrice > 100_000_000) {
    return t('order_settings_bad_price');
  }
  const bin = input.bankBin.trim();
  if (bin !== '' && (!BANK_BIN_RE.test(bin) || bin === '000000')) return t('order_settings_bad_bin');
  const acct = input.bankAccount.trim();
  if (acct !== '' && !BANK_ACCOUNT_RE.test(acct)) return t('order_settings_bad_account');
  if (input.bankAccountName.trim().length > 50) return t('order_settings_bad_account_name');
  if (input.message.length > 300) return t('order_settings_message_too_long');
  if (input.enabled) {
    if (input.sizes.length === 0 && input.digitalPrice === 0) return t('order_settings_need_price');
    if (bin === '' || acct === '' || !input.bankAccountName.trim()) return t('order_settings_need_bank');
  }
  return null;
}

export interface PhotoOrderSettingsClient {
  getPhotoOrderSettings(): Promise<PhotoOrderSettings>;
  putPhotoOrderSettings(input: PhotoOrderSettingsInput): Promise<PhotoOrderSettings>;
}

/** Cấu hình bán hàng của studio; không import React. */
export class PhotoOrderSettingsStore extends Observable<PhotoOrderSettingsState> {
  private generation = 0;

  constructor(private readonly client: PhotoOrderSettingsClient) {
    super(IDLE_PHOTO_ORDER_SETTINGS);
  }

  reset(): void {
    this.generation++;
    this.set(IDLE_PHOTO_ORDER_SETTINGS);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const s = normalizeSettings(await this.client.getPhotoOrderSettings());
      if (mine !== this.generation) return;
      this.set({ settings: s, loading: false, loaded: true, error: null });
    } catch (e) {
      if (mine !== this.generation) return;
      this.set({ loading: false, loaded: true, error: toApiError(e) });
    }
  }

  async save(input: PhotoOrderSettingsInput): Promise<PhotoOrderSettings> {
    const problem = orderSettingsProblem(input);
    if (problem) throw new Error(problem);
    const mine = ++this.generation;
    this.set({ saving: true, error: null });
    try {
      const saved = normalizeSettings(await this.client.putPhotoOrderSettings({
        enabled: input.enabled,
        sizes: input.sizes.map(s => ({
          key: s.key.trim().toLowerCase(), label: s.label.trim(),
          widthMm: s.widthMm, heightMm: s.heightMm, price: s.price,
        })),
        digitalPrice: input.digitalPrice,
        bankBin: input.bankBin.trim(),
        bankAccount: input.bankAccount.trim(),
        bankAccountName: input.bankAccountName.trim(),
        message: input.message.trim(),
      }));
      if (mine === this.generation) this.set({ settings: saved, loaded: true, error: null });
      return saved;
    } catch (e) {
      if (mine === this.generation) this.set({ error: toApiError(e) });
      throw e;
    } finally {
      this.set({ saving: false });
    }
  }
}

export interface PhotoOrderActions {
  list: (shareId: string) => Promise<PhotoOrder[]>;
  setStatus: (shareId: string, orderId: string, status: PhotoOrderStatus) => Promise<PhotoOrder>;
  setPaid: (shareId: string, orderId: string, paid: boolean) => Promise<PhotoOrder>;
}

export interface PhotoOrdersState {
  orders: readonly PhotoOrder[];
  loading: boolean;
  loaded: boolean;
  /** khoá bận: `${orderId}:status` hoặc `${orderId}:paid`. */
  busyKey: string | null;
  error: { orderId: string; message: string } | null;
  loadError: string | null;
}

export const IDLE_PHOTO_ORDERS: PhotoOrdersState = {
  orders: [], loading: false, loaded: false, busyKey: null, error: null, loadError: null,
};

function orderErrorText(e: unknown): string {
  if ((e as { name?: unknown } | null)?.name === 'UserError') return (e as Error).message;
  const err = toApiError(e);
  if (err.code === 'order_state') return t('order_state_invalid');
  if (err.code === 'orders_closed') return t('order_closed');
  return errorText(e);
}

/** Danh sách đơn của một link và các thao tác đổi trạng thái / xác nhận nhận tiền. */
export class PhotoOrdersController extends Observable<PhotoOrdersState> {
  constructor(private readonly shareId: string, private readonly actions: PhotoOrderActions | null) {
    super(IDLE_PHOTO_ORDERS);
  }

  async reload(): Promise<void> {
    if (!this.actions) return;
    this.set({ loading: true, loadError: null });
    try {
      const orders = await this.actions.list(this.shareId);
      this.set({ orders, loading: false, loaded: true, loadError: null });
    } catch (e) {
      this.set({ loading: false, loaded: true, loadError: orderErrorText(e) });
    }
  }

  async setStatus(order: PhotoOrder, to: PhotoOrderStatus): Promise<void> {
    if (!this.actions || this.getSnapshot().busyKey !== null) return;
    if (!canTransitionOrder(order.status, to)) return;
    await this.run(order.id, 'status', async () => {
      const updated = await this.actions!.setStatus(this.shareId, order.id, to);
      this.replace(updated);
    });
  }

  async setPaid(order: PhotoOrder, paid: boolean): Promise<void> {
    if (!this.actions || this.getSnapshot().busyKey !== null) return;
    await this.run(order.id, 'paid', async () => {
      const updated = await this.actions!.setPaid(this.shareId, order.id, paid);
      this.replace(updated);
    });
  }

  private replace(updated: PhotoOrder): void {
    const cur = this.getSnapshot().orders;
    this.set({
      orders: cur.some(o => o.id === updated.id) ? cur.map(o => (o.id === updated.id ? updated : o)) : [updated, ...cur],
    });
  }

  private async run(orderId: string, kind: 'status' | 'paid', fn: () => Promise<void>): Promise<void> {
    this.set({ busyKey: `${orderId}:${kind}`, error: null });
    try {
      await fn();
      this.set({ busyKey: null });
    } catch (e) {
      this.set({ busyKey: null, error: { orderId, message: orderErrorText(e) } });
    }
  }
}
