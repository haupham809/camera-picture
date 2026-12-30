import { t } from '../i18n';
import { toApiError } from '../api/client';
import type {
  PaymentAwaitingOrder,
  PaymentImportOutcome,
  PaymentImportResult,
  PaymentImportRow,
  PaymentListFilter,
  PaymentMatchStatus,
  PaymentSource,
  PaymentTransaction,
} from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/**
 * Đối soát chuyển khoản phía app: state/controller thuần (không import React) để
 * kiểm thử trong Node. Máy chủ là phán quyết cuối về khớp/lệch/trùng; app chỉ
 * chuyển CSV lên, hiển thị kết quả theo mã ổn định (không in `message` tiếng Việt
 * của máy chủ khi giao diện đang tiếng Anh) và gắn thủ công giao dịch vào đơn chờ.
 */

export const PAYMENT_FILTERS: readonly PaymentListFilter[] = ['all', 'unmatched', 'matched', 'duplicate'];

const OUTCOME_KEYS = {
  matched: 'payment_outcome_matched',
  underpaid: 'payment_outcome_underpaid',
  ambiguous: 'payment_outcome_ambiguous',
  not_found: 'payment_outcome_not_found',
  duplicate: 'payment_outcome_duplicate',
  invalid: 'payment_outcome_invalid',
} as const;

const MATCH_KEYS = {
  unmatched: 'payment_match_unmatched',
  ambiguous: 'payment_match_ambiguous',
  underpaid: 'payment_match_underpaid',
  matched: 'payment_match_matched',
  duplicate: 'payment_match_duplicate',
} as const;

const SOURCE_KEYS = {
  csv: 'payment_source_csv',
  webhook: 'payment_source_webhook',
} as const;

const FILTER_KEYS = {
  all: 'payment_filter_all',
  unmatched: 'payment_filter_unmatched',
  matched: 'payment_filter_matched',
  duplicate: 'payment_filter_duplicate',
} as const;

const REASON_KEYS: Record<string, string> = {
  already_imported: 'payment_reason_already_imported',
  other_source: 'payment_reason_other_source',
  suspected_duplicate: 'payment_reason_suspected_duplicate',
  no_code: 'payment_reason_no_code',
  multiple_codes: 'payment_reason_multiple_codes',
  order_not_found: 'payment_reason_order_not_found',
  order_not_pending: 'payment_reason_order_not_pending',
  order_already_paid: 'payment_reason_order_already_paid',
  order_claimed: 'payment_reason_order_claimed',
  amount_short: 'payment_reason_amount_short',
  missing_external_id: 'payment_reason_missing_external_id',
  long_external_id: 'payment_reason_bad_external_id',
  bad_external_id: 'payment_reason_bad_external_id',
  missing_date: 'payment_reason_missing_date',
  bad_date: 'payment_reason_bad_date',
  missing_amount: 'payment_reason_missing_amount',
  bad_amount: 'payment_reason_bad_amount',
  bad_content: 'payment_reason_bad_content',
  bad_row: 'payment_reason_bad_row',
};

export function paymentOutcomeText(status: PaymentImportOutcome): string {
  return t(OUTCOME_KEYS[status] ?? OUTCOME_KEYS.invalid);
}

export function paymentMatchText(status: PaymentMatchStatus): string {
  return t(MATCH_KEYS[status] ?? MATCH_KEYS.unmatched);
}

export function paymentSourceText(source: PaymentSource): string {
  return t(SOURCE_KEYS[source] ?? SOURCE_KEYS.csv);
}

export function paymentFilterText(filter: PaymentListFilter): string {
  return t(FILTER_KEYS[filter] ?? FILTER_KEYS.all);
}

/** Câu giải thích một dòng kết quả theo mã lý do (không dùng `message` của máy chủ). */
export function paymentRowText(row: PaymentImportRow): string {
  if (row.reason && REASON_KEYS[row.reason]) {
    return t(REASON_KEYS[row.reason] as Parameters<typeof t>[0]);
  }
  if (row.status === 'invalid') return t('payment_reason_invalid');
  if (row.status === 'underpaid') return t('payment_reason_amount_short');
  return paymentOutcomeText(row.status);
}

/** Số dòng xem trước sẽ thực sự ghi vào cơ sở dữ liệu. */
export function importableCount(result: PaymentImportResult | null): number {
  if (!result) return 0;
  return result.rows.filter(r => !!r.wouldImport).length;
}

/** `HH:mm dd/mm/yyyy` theo giờ máy; chuỗi hỏng trả nguyên văn. */
export function paymentTimeText(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const p = (n: number) => String(n).padStart(2, '0');
  return `${p(d.getHours())}:${p(d.getMinutes())} ${p(d.getDate())}/${p(d.getMonth() + 1)}/${d.getFullYear()}`;
}

export function paymentAmountText(amount: number, format: (n: number) => string): string {
  return t('payment_amount_vnd', { p0: format(amount) });
}

function paymentErrorText(e: unknown): string {
  if ((e as { name?: unknown } | null)?.name === 'UserError') return (e as Error).message;
  const err = toApiError(e);
  switch (err.code) {
    case 'payment_state':
      return t('payment_error_state');
    case 'not_found':
      return t('payment_error_not_found');
    case 'invalid_input':
      return t('payment_error_invalid');
    default:
      return errorText(e);
  }
}

export interface PhotoPaymentsState {
  transactions: readonly PaymentTransaction[];
  filter: PaymentListFilter;
  loading: boolean;
  loaded: boolean;
  loadError: string | null;
  csv: string;
  /** Kết quả xem trước gần nhất; xoá khi sửa CSV. */
  preview: PaymentImportResult | null;
  previewing: boolean;
  applying: boolean;
  error: string | null;
  /** Kết quả áp dụng gần nhất. */
  lastApplied: PaymentImportResult | null;
  awaitingOrders: readonly PaymentAwaitingOrder[];
  awaitingLoading: boolean;
  awaitingLoaded: boolean;
  awaitingError: string | null;
  busyPaymentId: string | null;
  matchError: { paymentId: string; message: string } | null;
}

export const IDLE_PHOTO_PAYMENTS: PhotoPaymentsState = {
  transactions: [], filter: 'all', loading: false, loaded: false, loadError: null,
  csv: '', preview: null, previewing: false, applying: false, error: null, lastApplied: null,
  awaitingOrders: [], awaitingLoading: false, awaitingLoaded: false, awaitingError: null,
  busyPaymentId: null, matchError: null,
};

export interface PhotoPaymentsActions {
  list: (filter: PaymentListFilter) => Promise<PaymentTransaction[]>;
  importCsv: (csv: string, apply: boolean) => Promise<PaymentImportResult>;
  match: (paymentId: string, orderId: string) => Promise<unknown>;
  awaitingOrders: () => Promise<PaymentAwaitingOrder[]>;
}

export class PhotoPaymentsController extends Observable<PhotoPaymentsState> {
  private generation = 0;
  private awaitingGeneration = 0;

  constructor(private readonly actions: PhotoPaymentsActions | null) {
    super(IDLE_PHOTO_PAYMENTS);
  }

  reset(): void {
    this.generation++;
    this.awaitingGeneration++;
    this.set(IDLE_PHOTO_PAYMENTS);
  }

  async reload(): Promise<void> {
    if (!this.actions) return;
    const mine = ++this.generation;
    this.set({ loading: true, loadError: null });
    try {
      const transactions = await this.actions.list(this.getSnapshot().filter);
      if (mine !== this.generation) return;
      this.set({ transactions, loading: false, loaded: true, loadError: null });
    } catch (e) {
      if (mine !== this.generation) return;
      this.set({ loading: false, loaded: true, loadError: paymentErrorText(e) });
    }
  }

  async setFilter(filter: PaymentListFilter): Promise<void> {
    if (this.getSnapshot().filter === filter) return;
    this.set({ filter });
    await this.reload();
  }

  setCsv(csv: string): void {
    this.set({ csv, preview: null, lastApplied: null, error: null });
  }

  async preview(): Promise<void> {
    const { csv, previewing, applying } = this.getSnapshot();
    if (!this.actions || previewing || applying) return;
    if (!csv.trim()) {
      this.set({ error: t('payment_csv_required') });
      return;
    }
    this.set({ previewing: true, error: null, lastApplied: null });
    try {
      const result = await this.actions.importCsv(csv, false);
      this.set({ previewing: false, preview: result });
    } catch (e) {
      this.set({ previewing: false, error: paymentErrorText(e) });
    }
  }

  /** Chỉ ghi đè sau khi đã xem trước; xoá nháp CSV để tránh áp dụng lại. */
  async apply(): Promise<void> {
    const { csv, preview, previewing, applying } = this.getSnapshot();
    if (!this.actions || previewing || applying) return;
    if (!preview) {
      this.set({ error: t('payment_preview_first') });
      return;
    }
    if (!csv.trim()) {
      this.set({ error: t('payment_csv_required') });
      return;
    }
    if (importableCount(preview) === 0) return;
    this.set({ applying: true, error: null });
    try {
      const result = await this.actions.importCsv(csv, true);
      this.set({ applying: false, preview: null, lastApplied: result, csv: '' });
      await this.reload();
    } catch (e) {
      this.set({ applying: false, error: paymentErrorText(e) });
    }
  }

  async loadAwaitingOrders(): Promise<void> {
    if (!this.actions) return;
    const mine = ++this.awaitingGeneration;
    this.set({ awaitingLoading: true, awaitingError: null });
    try {
      const awaitingOrders = await this.actions.awaitingOrders();
      if (mine !== this.awaitingGeneration) return;
      this.set({ awaitingOrders, awaitingLoading: false, awaitingLoaded: true });
    } catch (e) {
      if (mine !== this.awaitingGeneration) return;
      this.set({ awaitingLoading: false, awaitingLoaded: true, awaitingError: paymentErrorText(e) });
    }
  }

  async matchPayment(paymentId: string, orderId: string): Promise<boolean> {
    if (!this.actions || this.getSnapshot().busyPaymentId !== null) return false;
    this.set({ busyPaymentId: paymentId, matchError: null });
    try {
      await this.actions.match(paymentId, orderId);
      this.set({ busyPaymentId: null });
      await this.reload();
      await this.loadAwaitingOrders();
      return true;
    } catch (e) {
      this.set({ busyPaymentId: null, matchError: { paymentId, message: paymentErrorText(e) } });
      return false;
    }
  }
}
