import { t } from '../i18n';
/**
 * Tham số và đường dẫn của bảng ghép ảnh (proof sheet) do máy chủ dựng.
 *
 * Phản chiếu backend/internal/imaging/contactsheet: cùng mặc định, cùng khoảng,
 * cùng số hàng mỗi trang. Máy chủ từ chối tham số ngoài khoảng bằng 400; client
 * kẹp trước để nút bấm không bao giờ gửi thứ server chắc chắn bác.
 */

export const CONTACT_SHEET = {
  defaultCols: 4,
  minCols: 1,
  maxCols: 8,
  defaultCell: 320,
  minCell: 96,
  maxCell: 640,
  defaultPage: 1,
  rowsPerPage: 4,
} as const;

export interface ContactSheetOptions {
  cols?: number;
  cell?: number;
  page?: number;
}

export interface ContactSheetParams {
  cols: number;
  cell: number;
  page: number;
}

function clampInt(v: number | undefined, def: number, lo: number, hi: number): number {
  if (v === undefined || !Number.isFinite(v)) return def;
  return Math.min(hi, Math.max(lo, Math.trunc(v)));
}

function clampPage(v: number | undefined): number {
  if (v === undefined || !Number.isFinite(v)) return CONTACT_SHEET.defaultPage;
  return Math.max(CONTACT_SHEET.defaultPage, Math.trunc(v));
}

/** Kẹp tham số về khoảng hợp lệ; thiếu, NaN hoặc vô cực thì lấy mặc định. */
export function contactSheetParams(opts: ContactSheetOptions = {}): ContactSheetParams {
  return {
    cols: clampInt(opts.cols, CONTACT_SHEET.defaultCols, CONTACT_SHEET.minCols, CONTACT_SHEET.maxCols),
    cell: clampInt(opts.cell, CONTACT_SHEET.defaultCell, CONTACT_SHEET.minCell, CONTACT_SHEET.maxCell),
    page: clampPage(opts.page),
  };
}

/** Đường dẫn API (không gồm baseUrl) của một trang bảng ghép. */
export function contactSheetPath(sessionId: string, opts: ContactSheetOptions = {}): string {
  const p = contactSheetParams(opts);
  return `/v1/sessions/${encodeURIComponent(sessionId)}/contact-sheet?cols=${p.cols}&cell=${p.cell}&page=${p.page}`;
}

/** Số trang của bảng ghép với total ảnh và số cột; 0 khi chưa có ảnh. */
export function contactSheetPageCount(total: number, cols: number): number {
  if (!Number.isFinite(total) || total <= 0) return 0;
  const c = contactSheetParams({ cols }).cols;
  return Math.ceil(Math.trunc(total) / (c * CONTACT_SHEET.rowsPerPage));
}

/**
 * Tên file gợi ý khi lưu bảng ghép. Cắt theo điểm mã và bỏ ký tự cấm trong tên
 * file vì tên buổi chụp do người dùng đặt.
 */
export function contactSheetFileName(sessionName: string, page = 1): string {
  const clean = sessionName.replace(/[\\/:*?"<>|\u0000-\u001f]/g, ' ').trim();
  const base = Array.from(clean).slice(0, 60).join('').trim() || 'hfoto';
  return t('p0_contact_sheet_page_p1_jpg', { p0: base, p1: clampPage(page) });
}
