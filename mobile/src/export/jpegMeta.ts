/**
 * Nhúng thông tin giao ảnh vào JPEG xuất trên máy: APP1 XMP và APP13 IPTC-IIM.
 *
 * Sinh đúng từng byte như backend/internal/imaging/jpegmeta để ảnh xuất trên máy
 * và ảnh máy chủ kết xuất mang cùng metadata. Phần này chạy trên chuỗi base64 của
 * file JPEG ĐÃ mã hoá xong — chỉ chèn đoạn header vào byte của file, không giải mã
 * hay đọc pixel ảnh cho hiển thị (pixel không đi qua cầu JS).
 *
 * Không phụ thuộc react-native hay Buffer để chạy được trong Node test.
 */

/** Hồ sơ giao ảnh. Tên trường khớp backend/internal/delivery.Profile. */
export interface DeliveryProfile {
  creator: string;
  copyright: string;
  credit: string;
  email: string;
  website: string;
  usageTerms: string;
  licenseUrl: string;
  caption: string;
  /** Ký nguồn gốc cho bản xuất phía máy chủ; mặc định tắt. */
  provenance: boolean;
}

export type DeliveryTextField = Exclude<keyof DeliveryProfile, 'provenance'>;
export type DeliveryTextProfile = Pick<DeliveryProfile, DeliveryTextField>;

export const EMPTY_DELIVERY_PROFILE: DeliveryProfile = {
  creator: '',
  copyright: '',
  credit: '',
  email: '',
  website: '',
  usageTerms: '',
  licenseUrl: '',
  caption: '',
  provenance: false,
};

/** Các khoá CHỮ của hồ sơ, dùng để lọc phản hồi server và dựng form. */
export const DELIVERY_FIELDS: readonly DeliveryTextField[] = [
  'creator',
  'copyright',
  'credit',
  'email',
  'website',
  'usageTerms',
  'licenseUrl',
  'caption',
];

/** Bỏ trường lạ và điền chuỗi rỗng cho trường thiếu (server cũ, JSON lỗi một phần). */
export function normalizeDeliveryProfile(raw: unknown): DeliveryProfile {
  const src = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const out = { ...EMPTY_DELIVERY_PROFILE };
  for (const k of DELIVERY_FIELDS) {
    const v = src[k];
    if (typeof v === 'string') out[k] = v;
  }
  if (typeof src.provenance === 'boolean') out.provenance = src.provenance;
  return out;
}

export function profileIsEmpty(p: DeliveryTextProfile | null | undefined): boolean {
  if (!p) return true;
  return DELIVERY_FIELDS.every(k => !p[k]);
}

/** Giới hạn byte của dataset IPTC-IIM, cùng giá trị với bản Go. */
const IPTC_MAX = { creator: 256, credit: 256, copyright: 512, caption: 2000 } as const;

const XMP_NAMESPACE = 'http://ns.adobe.com/xap/1.0/\u0000';
const MAX_SEGMENT_PAYLOAD = 65533;
const MAX_XMP_PACKET = MAX_SEGMENT_PAYLOAD - 29;

/**
 * Chèn XMP + IPTC vào JPEG base64. Hồ sơ rỗng (hoặc chỉ có ký tự điều khiển) trả
 * lại đúng chuỗi đầu vào. Đoạn XMP/IPTC cũ trong file bị thay thế; APP0, EXIF sẵn
 * có, ICC (APP2) và các đoạn khác được giữ nguyên thứ tự.
 */
export function embedJpegMeta(base64Jpeg: string, profile: DeliveryProfile): string {
  const clean = cleanProfile(profile);
  if (profileIsEmpty(clean)) return base64Jpeg;

  const bytes = decodeBase64(base64Jpeg);
  const parts = splitJpeg(bytes);
  const xmp = buildXmpSegment(clean);
  const iptc = buildIptcSegment(clean);

  const chunks: Uint8Array[] = [new Uint8Array([0xff, 0xd8])];
  for (const s of parts.app0) chunks.push(s);
  for (const s of parts.exif) chunks.push(s);
  chunks.push(xmp);
  if (iptc) chunks.push(iptc);
  for (const s of parts.others) chunks.push(s);
  chunks.push(parts.tail);
  return encodeBase64(concat(chunks));
}

/** Số byte thật của một chuỗi base64 (không kèm dữ liệu URI). */
export function base64ByteSize(base64: string): number {
  const padding = base64.endsWith('==') ? 2 : base64.endsWith('=') ? 1 : 0;
  return (base64.length / 4) * 3 - padding;
}

// --- lọc chuỗi ---

function safeRune(cp: number): boolean {
  if (cp < 0x20 || (cp >= 0x7f && cp <= 0x9f)) return false;
  if (cp === 0xfffe || cp === 0xffff) return false;
  if (cp >= 0xd800 && cp <= 0xdfff) return false;
  return cp <= 0x10ffff;
}

/** Bỏ ký tự điều khiển, ký tự ngoài XML 1.0 và surrogate lẻ — giống cleanText bên Go. */
function cleanText(s: string): string {
  let out = '';
  for (const ch of s) {
    const cp = ch.codePointAt(0)!;
    if (safeRune(cp)) out += ch;
  }
  return out;
}

function cleanProfile(p: DeliveryProfile): DeliveryTextProfile {
  return {
    creator: cleanText(p.creator ?? ''),
    copyright: cleanText(p.copyright ?? ''),
    credit: cleanText(p.credit ?? ''),
    email: cleanText(p.email ?? ''),
    website: cleanText(p.website ?? ''),
    usageTerms: cleanText(p.usageTerms ?? ''),
    licenseUrl: cleanText(p.licenseUrl ?? ''),
    caption: cleanText(p.caption ?? ''),
  };
}

function xmlEscape(s: string): string {
  let out = '';
  for (const ch of s) {
    const cp = ch.codePointAt(0)!;
    if (!safeRune(cp)) continue;
    switch (ch) {
      case '&':
        out += '&amp;';
        break;
      case '<':
        out += '&lt;';
        break;
      case '>':
        out += '&gt;';
        break;
      case '"':
        out += '&quot;';
        break;
      case "'":
        out += '&apos;';
        break;
      default:
        out += ch;
    }
  }
  return out;
}

function runeBytes(cp: number): number {
  return cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
}

/** Cắt theo số byte nhưng không cắt giữa một ký tự. */
function truncateUtf8(s: string, maxBytes: number): string {
  if (utf8Bytes(s).length <= maxBytes) return s;
  let out = '';
  let used = 0;
  for (const ch of s) {
    const n = runeBytes(ch.codePointAt(0)!);
    if (used + n > maxBytes) break;
    out += ch;
    used += n;
  }
  return out;
}

function utf8Bytes(s: string): Uint8Array {
  const out: number[] = [];
  for (const ch of s) {
    let cp = ch.codePointAt(0)!;
    if (cp >= 0xd800 && cp <= 0xdfff) cp = 0xfffd;
    if (cp < 0x80) {
      out.push(cp);
    } else if (cp < 0x800) {
      out.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f));
    } else if (cp < 0x10000) {
      out.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
    } else {
      out.push(
        0xf0 | (cp >> 18),
        0x80 | ((cp >> 12) & 0x3f),
        0x80 | ((cp >> 6) & 0x3f),
        0x80 | (cp & 0x3f),
      );
    }
  }
  return Uint8Array.from(out);
}

// --- XMP ---

function buildXmpPacket(p: DeliveryTextProfile): Uint8Array {
  const lines: string[] = [];
  lines.push('<?xpacket begin="\uFEFF" id="W5M0MpCehiHzreSzNTczkc9d"?>');
  lines.push('<x:xmpmeta xmlns:x="adobe:ns:meta/">');
  lines.push('<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">');
  let desc = '<rdf:Description rdf:about=""';
  desc += ' xmlns:dc="http://purl.org/dc/elements/1.1/"';
  desc += ' xmlns:photoshop="http://ns.adobe.com/photoshop/1.0/"';
  desc += ' xmlns:xmpRights="http://ns.adobe.com/xap/1.0/rights/"';
  if (p.email || p.website) {
    desc += ' xmlns:Iptc4xmpCore="http://iptc.org/std/Iptc4xmpCore/1.0/xmlns/"';
  }
  desc += '>';
  lines.push(desc);
  if (p.creator) {
    lines.push(
      `<dc:creator><rdf:Seq><rdf:li>${xmlEscape(p.creator)}</rdf:li></rdf:Seq></dc:creator>`,
    );
  }
  if (p.copyright) {
    lines.push(
      `<dc:rights><rdf:Alt><rdf:li xml:lang="x-default">${xmlEscape(p.copyright)}</rdf:li></rdf:Alt></dc:rights>`,
    );
  }
  if (p.caption) {
    lines.push(
      `<dc:description><rdf:Alt><rdf:li xml:lang="x-default">${xmlEscape(p.caption)}</rdf:li></rdf:Alt></dc:description>`,
    );
  }
  if (p.credit) {
    lines.push(`<photoshop:Credit>${xmlEscape(p.credit)}</photoshop:Credit>`);
  }
  if (p.usageTerms) {
    lines.push(
      `<xmpRights:UsageTerms><rdf:Alt><rdf:li xml:lang="x-default">${xmlEscape(p.usageTerms)}</rdf:li></rdf:Alt></xmpRights:UsageTerms>`,
    );
  }
  if (p.licenseUrl) {
    lines.push(`<xmpRights:WebStatement>${xmlEscape(p.licenseUrl)}</xmpRights:WebStatement>`);
  }
  if (p.email || p.website) {
    lines.push('<Iptc4xmpCore:CreatorContactInfo rdf:parseType="Resource">');
    if (p.email) {
      lines.push(`<Iptc4xmpCore:CiEmailWork>${xmlEscape(p.email)}</Iptc4xmpCore:CiEmailWork>`);
    }
    if (p.website) {
      lines.push(`<Iptc4xmpCore:CiUrlWork>${xmlEscape(p.website)}</Iptc4xmpCore:CiUrlWork>`);
    }
    lines.push('</Iptc4xmpCore:CreatorContactInfo>');
  }
  lines.push('</rdf:Description>');
  lines.push('</rdf:RDF>');
  lines.push('</x:xmpmeta>');
  lines.push('<?xpacket end="w"?>');
  const packet = utf8Bytes(lines.join('\n'));
  if (packet.length > MAX_XMP_PACKET) {
    throw new Error('hồ sơ giao ảnh quá dài để nhúng vào JPEG');
  }
  return packet;
}

function buildXmpSegment(p: DeliveryTextProfile): Uint8Array {
  const ns = utf8Bytes(XMP_NAMESPACE);
  const packet = buildXmpPacket(p);
  const payload = concat([ns, packet]);
  return buildSegment(0xe1, payload);
}

// --- IPTC-IIM trong APP13 Photoshop 3.0 ---

function buildIptcSegment(p: DeliveryTextProfile): Uint8Array | null {
  const creator = truncateUtf8(p.creator, IPTC_MAX.creator);
  const credit = truncateUtf8(p.credit, IPTC_MAX.credit);
  const copyright = truncateUtf8(p.copyright, IPTC_MAX.copyright);
  const caption = truncateUtf8(p.caption, IPTC_MAX.caption);
  if (!creator && !credit && !copyright && !caption) return null;

  const iptc: number[] = [];
  // 1:90 ESC % G — mọi dataset sau đây là UTF-8.
  iptc.push(0x1c, 1, 90, 0, 3, 0x1b, 0x25, 0x47);
  const add = (dataset: number, v: string) => {
    if (!v) return;
    const b = utf8Bytes(v);
    iptc.push(0x1c, 2, dataset, (b.length >> 8) & 0xff, b.length & 0xff, ...b);
  };
  add(80, creator);
  add(110, credit);
  add(116, copyright);
  add(120, caption);

  const prefix = utf8Bytes('Photoshop 3.0\u00008BIM');
  const payload = new Uint8Array(prefix.length + 2 + 2 + 4 + iptc.length + (iptc.length % 2));
  let o = 0;
  payload.set(prefix, o);
  o += prefix.length;
  payload[o++] = 0x04;
  payload[o++] = 0x04; // resource 0x0404: IPTC-NAA
  payload[o++] = 0x00;
  payload[o++] = 0x00; // Pascal name rỗng, đệm chẵn
  const n = iptc.length;
  payload[o++] = (n >>> 24) & 0xff;
  payload[o++] = (n >>> 16) & 0xff;
  payload[o++] = (n >>> 8) & 0xff;
  payload[o++] = n & 0xff;
  payload.set(iptc, o);
  return buildSegment(0xed, payload);
}

function buildSegment(marker: number, payload: Uint8Array): Uint8Array {
  if (payload.length > MAX_SEGMENT_PAYLOAD) {
    throw new Error('hồ sơ giao ảnh quá dài để nhúng vào JPEG');
  }
  const n = payload.length + 2;
  const out = new Uint8Array(4 + payload.length);
  out[0] = 0xff;
  out[1] = marker;
  out[2] = (n >> 8) & 0xff;
  out[3] = n & 0xff;
  out.set(payload, 4);
  return out;
}

// --- đọc/ghép JPEG ---

interface JpegParts {
  app0: Uint8Array[];
  exif: Uint8Array[];
  others: Uint8Array[];
  tail: Uint8Array;
}

function startsWith(seg: Uint8Array, prefix: string): boolean {
  const p = utf8Bytes(prefix);
  if (seg.length < 4 + p.length) return false;
  for (let i = 0; i < p.length; i++) if (seg[4 + i] !== p[i]) return false;
  return true;
}

function splitJpeg(j: Uint8Array): JpegParts {
  if (j.length < 4 || j[0] !== 0xff || j[1] !== 0xd8) {
    throw new Error('không phải file JPEG hợp lệ');
  }
  const parts: JpegParts = { app0: [], exif: [], others: [], tail: new Uint8Array(0) };
  let i = 2;
  for (;;) {
    if (i >= j.length) throw new Error('file JPEG cụt: thiếu dữ liệu ảnh');
    if (j[i] !== 0xff) throw new Error('file JPEG hỏng: thiếu dấu đoạn');
    while (i < j.length && j[i] === 0xff) i++;
    if (i >= j.length) throw new Error('file JPEG cụt: thiếu marker');
    const start = i - 1;
    const marker = j[i]!;
    if (marker === 0x00) throw new Error('file JPEG hỏng: marker rỗng');
    if (marker === 0xda || marker === 0xd9) {
      parts.tail = j.subarray(start);
      return parts;
    }
    if (marker === 0x01 || (marker >= 0xd0 && marker <= 0xd7)) {
      const seg = j.subarray(start, i + 1);
      classify(parts, marker, seg);
      i++;
      continue;
    }
    if (i + 3 > j.length) throw new Error('file JPEG cụt: thiếu độ dài đoạn');
    const n = (j[i + 1]! << 8) | j[i + 2]!;
    if (n < 2 || i + 1 + n > j.length) throw new Error('file JPEG hỏng: đoạn dài quá file');
    const seg = j.subarray(start, i + 1 + n);
    classify(parts, marker, seg);
    i += 1 + n;
  }
}

function classify(parts: JpegParts, marker: number, seg: Uint8Array): void {
  if (marker === 0xe0) {
    parts.app0.push(seg);
    return;
  }
  if (marker === 0xe1) {
    if (startsWith(seg, 'Exif\u0000\u0000')) {
      parts.exif.push(seg);
      return;
    }
    if (
      startsWith(seg, XMP_NAMESPACE) ||
      startsWith(seg, 'http://ns.adobe.com/xmp/extension/\u0000')
    ) {
      return; // XMP cũ bị thay bằng bản mới
    }
  }
  if (marker === 0xed && startsWith(seg, 'Photoshop 3.0\u0000')) {
    return; // IPTC cũ bị thay bằng bản mới
  }
  parts.others.push(seg);
}

function concat(chunks: readonly Uint8Array[]): Uint8Array {
  let total = 0;
  for (const c of chunks) total += c.length;
  const out = new Uint8Array(total);
  let o = 0;
  for (const c of chunks) {
    out.set(c, o);
    o += c.length;
  }
  return out;
}

// --- base64 (không dùng Buffer/btoa để chạy được trên Hermes lẫn Node) ---

const B64_ALPHABET = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
const B64_LOOKUP = (() => {
  const t = new Int16Array(128).fill(-1);
  for (let i = 0; i < B64_ALPHABET.length; i++) t[B64_ALPHABET.charCodeAt(i)] = i;
  return t;
})();

function decodeBase64(s: string): Uint8Array {
  let end = s.length;
  let padding = 0;
  if (end > 0 && s[end - 1] === '=') {
    padding++;
    end--;
    if (end > 0 && s[end - 1] === '=') {
      padding++;
      end--;
    }
  }
  if (end % 4 === 1 || (padding > 0 && s.length % 4 !== 0)) {
    throw new Error('dữ liệu ảnh không phải base64 hợp lệ');
  }
  const rem = end % 4;
  const outLen = Math.floor(end / 4) * 3 + (rem === 2 ? 1 : rem === 3 ? 2 : 0);
  const out = new Uint8Array(outLen);
  let o = 0;
  let i = 0;
  while (i < end) {
    let n = 0;
    let got = 0;
    for (let k = 0; k < 4 && i < end; k++, i++) {
      const c = s.charCodeAt(i);
      const v = c < 128 ? B64_LOOKUP[c]! : -1;
      if (v < 0) throw new Error('dữ liệu ảnh không phải base64 hợp lệ');
      n = (n << 6) | v;
      got++;
    }
    if (got < 2) throw new Error('dữ liệu ảnh không phải base64 hợp lệ');
    n <<= 6 * (4 - got);
    if (o < outLen) out[o++] = (n >> 16) & 0xff;
    if (o < outLen) out[o++] = (n >> 8) & 0xff;
    if (o < outLen) out[o++] = n & 0xff;
  }
  return out;
}

function encodeBase64(b: Uint8Array): string {
  const parts: string[] = [];
  let chunk = '';
  for (let i = 0; i < b.length; i += 3) {
    const n = (b[i]! << 16) | ((b[i + 1] ?? 0) << 8) | (b[i + 2] ?? 0);
    chunk +=
      B64_ALPHABET[(n >> 18) & 63]! +
      B64_ALPHABET[(n >> 12) & 63]! +
      (i + 1 < b.length ? B64_ALPHABET[(n >> 6) & 63]! : '=') +
      (i + 2 < b.length ? B64_ALPHABET[n & 63]! : '=');
    if (chunk.length > 8192) {
      parts.push(chunk);
      chunk = '';
    }
  }
  parts.push(chunk);
  return parts.join('');
}
