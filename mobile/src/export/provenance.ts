/**
 * Kiểu dữ liệu và nhãn cho kết quả xác minh chữ ký nguồn gốc ảnh xuất.
 * Tên trường khớp backend/internal/provenance (PublicManifest, VerifyResult).
 */

export interface ProvenanceManifest {
  version: number;
  algorithm: string;
  keyId: string;
  /** Tên studio lấy từ hồ sơ giao ảnh lúc xuất; rỗng nếu chưa đặt tác giả. */
  studio: string;
  /** Mã buổi/ảnh công khai rút gọn, không phải UUID đầy đủ. */
  session: string;
  image: string;
  exportedAt: string;
  digestKind: string;
  digest: string;
}

export interface ProvenanceVerifyResult {
  valid: boolean;
  /** ok | no_signature | bad_signature | bad_manifest | modified | corrupt */
  reason: string;
  message: string;
  manifest?: ProvenanceManifest | null;
}

export const PROVENANCE_REASON_LABEL: Record<string, string> = {
  ok: 'Hợp lệ',
  no_signature: 'Không có chữ ký',
  bad_signature: 'Chữ ký sai',
  bad_manifest: 'Manifest hỏng',
  modified: 'Ảnh bị sửa sau khi xuất',
  corrupt: 'Không đọc được ảnh',
};

export function provenanceReasonLabel(reason: string): string {
  return PROVENANCE_REASON_LABEL[reason] ?? reason;
}

function str(v: unknown): string {
  return typeof v === 'string' ? v : '';
}

function numberOr(v: unknown, def: number): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : def;
}

function normalizeManifest(raw: unknown): ProvenanceManifest | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  return {
    version: numberOr(o.version, 0),
    algorithm: str(o.algorithm),
    keyId: str(o.keyId),
    studio: str(o.studio),
    session: str(o.session),
    image: str(o.image),
    exportedAt: str(o.exportedAt),
    digestKind: str(o.digestKind),
    digest: str(o.digest),
  };
}

/** Bỏ trường lạ, đảm bảo kết quả luôn đủ khoá để giao diện không phải đoán. */
export function normalizeProvenanceResult(raw: unknown): ProvenanceVerifyResult {
  const o = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const valid = o.valid === true;
  return {
    valid,
    reason: str(o.reason) || (valid ? 'ok' : 'unknown'),
    message: str(o.message),
    manifest: valid ? normalizeManifest(o.manifest) : null,
  };
}

/** Thời điểm xuất dạng người đọc được; ISO hỏng thì giữ nguyên chuỗi server trả. */
export function formatProvenanceTime(iso: string): string {
  if (!iso) return '';
  return iso.replace('T', ' ').replace(/Z$/, ' UTC');
}
