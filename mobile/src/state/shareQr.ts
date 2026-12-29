import { t } from '../i18n';
import { buildPrintSheet, type PrintSheetInput } from '../features/share/qrSheet';
import { Observable } from './observable';

/** Cách mở/tải phiếu in A6; trình duyệt cài thật, máy thật để `null`. */
export interface PrintSheetActions {
  /** Mở phiếu trong tab mới để in hoặc lưu PDF. */
  open(html: string, filename: string): void | Promise<void>;
  /** Tải phiếu về dưới dạng file HTML tự in được. */
  download(html: string, filename: string): void | Promise<void>;
}

export interface ShareQrTarget extends PrintSheetInput {
  /** Khoá link trong danh sách, để biết thẻ nào đang mở phiếu. */
  id: string;
}

export interface ShareQrState {
  /** Link đang mở khối xem trước A6 ngay trong app. */
  previewId: string | null;
  /** Link đang mở/tải phiếu (null là rảnh). */
  busyId: string | null;
  error: { id: string; message: string } | null;
}

export const IDLE_SHARE_QR: ShareQrState = { previewId: null, busyId: null, error: null };

function messageOf(e: unknown, fallback: string): string {
  return e instanceof Error && e.message ? e.message : fallback;
}

/**
 * Trạng thái khu vực QR + phiếu in của các link album.
 *
 * Tách khỏi React để kiểm thử trong Node, và để cùng một controller phục vụ cả
 * xem trước tại chỗ lẫn mở/tải phiếu trên trình duyệt.
 */
export class ShareQrController extends Observable<ShareQrState> {
  constructor(private readonly actions: PrintSheetActions | null) {
    super({ ...IDLE_SHARE_QR });
  }

  readonly hasPrintActions = (): boolean => this.actions !== null;

  /** Bật/tắt khối xem trước A6 của một link; link lỗi thì báo lỗi thay vì mở khối rỗng. */
  togglePreview(target: ShareQrTarget): void {
    if (this.getSnapshot().previewId === target.id) {
      this.set({ previewId: null, error: null });
      return;
    }
    try {
      buildPrintSheet(target);
      this.set({ previewId: target.id, error: null });
    } catch (e) {
      this.set({
        previewId: null,
        error: { id: target.id, message: messageOf(e, t('could_not_build_the_print_sheet')) },
      });
    }
  }

  closePreview(): void {
    this.set({ previewId: null, error: null });
  }

  async openSheet(target: ShareQrTarget): Promise<void> {
    await this.run(target, 'open', t('could_not_open_the_print_sheet'));
  }

  async downloadSheet(target: ShareQrTarget): Promise<void> {
    await this.run(target, 'download', t('could_not_download_the_print_sheet'));
  }

  private async run(target: ShareQrTarget, kind: 'open' | 'download', fallback: string): Promise<void> {
    // Hai lượt bấm liền nhau không được mở hai tab/tải hai file.
    if (this.getSnapshot().busyId !== null) return;
    if (!this.actions) {
      this.set({
        error: { id: target.id, message: t('this_build_cannot_open_the_print_sheet_in_a_brow') },
      });
      return;
    }
    this.set({ busyId: target.id, error: null });
    try {
      const sheet = buildPrintSheet(target);
      if (kind === 'open') await this.actions.open(sheet.html, sheet.filename);
      else await this.actions.download(sheet.html, sheet.filename);
      this.set({ busyId: null });
    } catch (e) {
      this.set({ busyId: null, error: { id: target.id, message: messageOf(e, fallback) } });
    }
  }
}
