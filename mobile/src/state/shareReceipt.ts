import { t } from '../i18n';
import { toApiError } from '../api/client';
import type { ReceiptSummary, ShareSummary } from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

/** Việc làm được với biên nhận của một link; thiếu `downloadPdf` thì ẩn nút tải. */
export interface ReceiptActions {
  downloadPdf?: (share: ShareSummary) => Promise<void>;
  reopen: (shareId: string, receiptId: string) => Promise<void>;
}

export interface ShareReceiptState {
  busyId: string | null;
  busyKind: 'download' | 'reopen' | null;
  error: { id: string; message: string } | null;
}

export const IDLE_SHARE_RECEIPT: ShareReceiptState = { busyId: null, busyKind: null, error: null };

/** Câu tóm tắt biên nhận hiện hành của một link. */
export function receiptHeadline(summary: ReceiptSummary, when: string): string {
  return t('p0_confirmed_receipt_of_p1_photos_at_p2', {
    p0: summary.name || t('client'),
    p1: summary.count,
    p2: when,
  });
}

/** Tên file PDF an toàn, ổn định theo id link. */
export function receiptFileName(share: Pick<ShareSummary, 'id'>): string {
  const id = String(share.id || '').replace(/[^a-zA-Z0-9-]/g, '').slice(0, 8);
  return `bien-nhan-${id || 'giao-anh'}.pdf`;
}

function receiptErrorText(e: unknown): string {
  if ((e as { name?: unknown } | null)?.name === 'UserError') return (e as Error).message;
  const err = toApiError(e);
  if (err.code === 'receipt_invalid') return t('receipt_invalid');
  if (err.code === 'receipt_exists') return t('receipt_already_exists');
  return errorText(e);
}

/**
 * Trạng thái tải PDF / mở lại biên nhận của các link album. Tách khỏi React để
 * kiểm thử trong Node và để hai nút trên thẻ link dùng chung một khoá bận.
 */
export class ShareReceiptController extends Observable<ShareReceiptState> {
  constructor(private readonly actions: ReceiptActions | null) {
    super({ ...IDLE_SHARE_RECEIPT });
  }

  canDownload(share: ShareSummary): boolean {
    return !!(this.actions?.downloadPdf && share.receiptSummary);
  }

  canReopen(share: ShareSummary): boolean {
    return !!(this.actions && share.receiptSummary);
  }

  download(share: ShareSummary): Promise<void> {
    if (!this.actions?.downloadPdf) return Promise.resolve();
    const run = this.actions.downloadPdf;
    return this.run(share, 'download', () => run(share));
  }

  reopen(share: ShareSummary): Promise<void> {
    const summary = share.receiptSummary;
    if (!this.actions || !summary) return Promise.resolve();
    const { reopen } = this.actions;
    return this.run(share, 'reopen', () => reopen(share.id, summary.id));
  }

  private async run(share: ShareSummary, kind: 'download' | 'reopen', fn: () => Promise<void>): Promise<void> {
    // Hai lượt bấm liền nhau không được tải hai lần / gửi hai lệnh mở lại.
    if (this.getSnapshot().busyId !== null) return;
    this.set({ busyId: share.id, busyKind: kind, error: null });
    try {
      await fn();
      this.set({ busyId: null, busyKind: null });
    } catch (e) {
      this.set({
        busyId: null,
        busyKind: null,
        error: { id: share.id, message: receiptErrorText(e) },
      });
    }
  }
}
