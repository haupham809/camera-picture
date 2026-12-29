/**
 * Kiểm thử metadata giao ảnh phía ứng dụng: bộ chèn XMP/IPTC trên JPEG base64,
 * store hồ sơ, và hai đường xuất trên máy (lưu / tải lên).
 *
 * Gói XMP và đoạn APP13 sinh ở đây được so TỪNG BYTE với bản Go qua cùng file
 * golden backend/internal/imaging/jpegmeta/testdata/delivery_golden.json.
 *
 * Chạy:
 *   cd preview && npx tsx export-meta-test.ts
 */

import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { ApiError, toApiError } from '@app/api/client';
import { NEUTRAL } from '@app/color/adjust';
import { DeviceExporter, type DeviceExportDeps, type DeviceRender } from '@app/export/deviceExport';
import {
  DELIVERY_FIELDS,
  EMPTY_DELIVERY_PROFILE,
  base64ByteSize,
  embedJpegMeta,
  normalizeDeliveryProfile,
  profileIsEmpty,
  type DeliveryProfile,
} from '@app/export/jpegMeta';
import { DeliveryProfileStore } from '@app/state/deliveryProfile';
import { errorText } from '@app/state/messages';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail: unknown = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail === '' ? '' : ' — ' + JSON.stringify(detail)}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

async function rejects(p: Promise<unknown>): Promise<{ ok: boolean; text: string }> {
  try {
    await p;
    return { ok: false, text: 'không lỗi' };
  } catch (e) {
    return { ok: true, text: e instanceof Error ? e.message : String(e) };
  }
}

// Ảnh 16×16 JPEG hợp lệ (chỉ dữ liệu tổng hợp), sinh bằng image/jpeg của Go.
const TINY_B64 =
  '/9j/2wCEAAYEBQYFBAYGBQYHBwYIChAKCgkJChQODwwQFxQYGBcUFhYaHSUfGhsjHBYWICwgIyYnKSopGR8tMC0oMCUoKSgBBwcHCggKEwoKEygaFhooKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKCgoKP/AABEIABAAEAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/APKtJ8O/d+T9K7PSfDvT5P0rsdJ8O/d+T9K7PSfDv3fk/Stcdnm+ocK8R/Dqf//Z';

const XMP_NS = 'http://ns.adobe.com/xap/1.0/\0';
const utf8Encode = (s: string) => new TextEncoder().encode(s);
const utf8Decode = (b: Uint8Array) => new TextDecoder('utf-8', { fatal: true }).decode(b);
const hex = (b: Uint8Array) => Buffer.from(b).toString('hex');
const b64ToBytes = (s: string) => new Uint8Array(Buffer.from(s, 'base64'));
const bytesToB64 = (b: Uint8Array) => Buffer.from(b).toString('base64');

function concat(parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let o = 0;
  for (const p of parts) {
    out.set(p, o);
    o += p.length;
  }
  return out;
}

function seg(marker: number, payload: Uint8Array | string): Uint8Array {
  const p = typeof payload === 'string' ? utf8Encode(payload) : payload;
  return concat([new Uint8Array([0xff, marker, (p.length + 2) >> 8, (p.length + 2) & 0xff]), p]);
}

function insertAfterSOI(base: Uint8Array, segs: Uint8Array[]): Uint8Array {
  return concat([base.subarray(0, 2), ...segs, base.subarray(2)]);
}

interface ParsedSeg {
  marker: number;
  payload: Uint8Array;
  raw: Uint8Array;
}

/** Đọc lại đầu JPEG độc lập với bộ chèn; lệch length là đổ ngay. */
function parseHeader(j: Uint8Array): { segs: ParsedSeg[]; tail: Uint8Array } {
  if (j.length < 4 || j[0] !== 0xff || j[1] !== 0xd8) throw new Error('thiếu SOI');
  const segs: ParsedSeg[] = [];
  let i = 2;
  for (;;) {
    if (i + 2 > j.length || j[i] !== 0xff) throw new Error(`mất đồng bộ tại ${i}`);
    const marker = j[i + 1]!;
    if (marker === 0xda || marker === 0xd9) return { segs, tail: j.subarray(i) };
    if (i + 4 > j.length) throw new Error('đoạn cụt');
    const n = (j[i + 2]! << 8) | j[i + 3]!;
    if (n < 2 || i + 2 + n > j.length) throw new Error(`length ${n} quá file`);
    const raw = j.subarray(i, i + 2 + n);
    if (n - 2 > 65533) throw new Error('payload vượt 65533');
    segs.push({ marker, payload: raw.subarray(4), raw });
    i += 2 + n;
  }
}

function hasPrefix(b: Uint8Array, prefix: string): boolean {
  const p = utf8Encode(prefix);
  if (b.length < p.length) return false;
  for (let i = 0; i < p.length; i++) if (b[i] !== p[i]) return false;
  return true;
}

function findSegs(segs: ParsedSeg[], marker: number, prefix: string): ParsedSeg[] {
  return segs.filter(s => s.marker === marker && hasPrefix(s.payload, prefix));
}

/** Bóc các dataset IPTC trong APP13 Photoshop 3.0. */
function parseIPTC(payload: Uint8Array): Array<{ rec: number; ds: number; data: Uint8Array }> {
  if (!hasPrefix(payload, 'Photoshop 3.0\0')) throw new Error('thiếu header Photoshop');
  const r = payload.subarray(14);
  if (utf8Decode(r.subarray(0, 4)) !== '8BIM') throw new Error('thiếu 8BIM');
  if (((r[4]! << 8) | r[5]!) !== 0x0404) throw new Error('sai resource id');
  if (r[6] !== 0 || r[7] !== 0) throw new Error('Pascal name rỗng phải là 00 00');
  const size = ((r[8]! << 24) | (r[9]! << 16) | (r[10]! << 8) | r[11]!) >>> 0;
  const body = r.subarray(12);
  if (size > body.length) throw new Error('resource vượt payload');
  if (size % 2 === 1 && body[size] !== 0) throw new Error('thiếu byte đệm chẵn');
  const iptc = body.subarray(0, size);
  const out: Array<{ rec: number; ds: number; data: Uint8Array }> = [];
  for (let i = 0; i < iptc.length; ) {
    if (iptc[i] !== 0x1c) throw new Error(`dataset hỏng tại ${i}`);
    const n = (iptc[i + 3]! << 8) | iptc[i + 4]!;
    if (i + 5 + n > iptc.length) throw new Error('dataset cụt');
    out.push({ rec: iptc[i + 1]!, ds: iptc[i + 2]!, data: iptc.subarray(i + 5, i + 5 + n) });
    i += 5 + n;
  }
  return out;
}

const here = dirname(fileURLToPath(import.meta.url));
const golden = JSON.parse(
  readFileSync(resolve(here, '../backend/internal/imaging/jpegmeta/testdata/delivery_golden.json'), 'utf8'),
) as {
  full: { profile: Record<string, string>; xmpPacket: string; iptcSegmentHex: string };
  truncated: { profile: Record<string, string>; xmpPacket: string; iptcSegmentHex: string };
};

/** Golden ghi bằng tên trường Go (viết hoa); đổi sang kiểu của app. */
function fromGolden(p: Record<string, string>): DeliveryProfile {
  return {
    creator: p.Creator ?? '',
    copyright: p.Copyright ?? '',
    credit: p.Credit ?? '',
    email: p.Email ?? '',
    website: p.Website ?? '',
    usageTerms: p.UsageTerms ?? '',
    licenseUrl: p.LicenseURL ?? '',
    caption: p.Caption ?? '',
    provenance: false,
  };
}

const fullProfile = fromGolden(golden.full.profile);
const truncatedProfile = fromGolden(golden.truncated.profile);

// --- 1. chuẩn hoá hồ sơ ---
console.log('\nChuẩn hoá hồ sơ');
{
  check('hồ sơ rỗng', profileIsEmpty(EMPTY_DELIVERY_PROFILE) && profileIsEmpty(null));
  check('một trường là không rỗng', !profileIsEmpty({ ...EMPTY_DELIVERY_PROFILE, credit: 'x' }));
  eq('bỏ trường lạ, điền rỗng cho trường thiếu', normalizeDeliveryProfile({ creator: 'A', email: 5, la: 'x' }), {
    ...EMPTY_DELIVERY_PROFILE,
    creator: 'A',
  });
  eq('null thành hồ sơ rỗng', normalizeDeliveryProfile(null), EMPTY_DELIVERY_PROFILE);
  eq('đủ 8 trường', DELIVERY_FIELDS.length, 8);
}

// --- 2. hồ sơ rỗng: giữ nguyên từng byte ---
console.log('\nHồ sơ rỗng giữ nguyên file');
{
  eq('không đặt gì', embedJpegMeta(TINY_B64, EMPTY_DELIVERY_PROFILE), TINY_B64);
  eq('chỉ ký tự điều khiển', embedJpegMeta(TINY_B64, { ...EMPTY_DELIVERY_PROFILE, creator: '\u0000\u0001\n' }), TINY_B64);
  const bytes = b64ToBytes(TINY_B64);
  eq('kích thước base64 khớp số byte giải mã', base64ByteSize(TINY_B64), bytes.length);
}

// --- 3. đủ trường, thứ tự đoạn, khớp golden Go ---
console.log('\nĐủ trường, thứ tự đoạn và khớp bản Go');
{
  const base = b64ToBytes(TINY_B64);
  const app0 = seg(0xe0, 'JFIF\u0000\u0001\u0002\u0000\u0000\u0001\u0000\u0001\u0000\u0000');
  const iccBody = new Uint8Array(128);
  iccBody.set(utf8Encode('RGB '), 16);
  const icc = seg(0xe2, concat([utf8Encode('ICC_PROFILE\u0000\u0001\u0001'), iccBody]));
  const oldExif = seg(0xe1, 'Exif\u0000\u0000II*\u0000\u0008\u0000\u0000\u0000\u0000\u0000');
  const oldXmp = seg(0xe1, XMP_NS + '<old-xmp/>');
  const oldIptc = seg(0xed, 'Photoshop 3.0\u0000old-iptc');
  // Cố ý để APP0 và ICC trước, sau SOI, để kiểm bộ chèn tự xếp lại thứ tự.
  const input = insertAfterSOI(base, [icc, app0, oldExif, oldXmp, oldIptc]);
  const inputB64 = bytesToB64(input);

  const outB64 = embedJpegMeta(inputB64, fullProfile);
  const out = b64ToBytes(outB64);
  eq('kích thước base64 = byte thật', base64ByteSize(outB64), out.length);
  const { segs, tail } = parseHeader(out);

  check('SOI → APP0 JFIF', segs[0]!.marker === 0xe0 && hasPrefix(segs[0]!.payload, 'JFIF\0'));
  check('APP0 → EXIF sẵn có được giữ', segs[1]!.marker === 0xe1 && hex(segs[1]!.raw) === hex(oldExif));
  check('EXIF → APP1 XMP mới', segs[2]!.marker === 0xe1 && hasPrefix(segs[2]!.payload, XMP_NS));
  check('XMP → APP13 IPTC mới', segs[3]!.marker === 0xed && hasPrefix(segs[3]!.payload, 'Photoshop 3.0\0'));
  check('IPTC → APP2 ICC được giữ', segs[4]!.marker === 0xe2 && hex(segs[4]!.raw) === hex(icc));
  check('phần còn lại bắt đầu bằng DQT, rồi SOS', segs[5]!.marker === 0xdb && tail[0] === 0xff && tail[1] === 0xda);
  check('đúng một XMP, một IPTC', findSegs(segs, 0xe1, XMP_NS).length === 1 && findSegs(segs, 0xed, 'Photoshop 3.0\0').length === 1);
  check('XMP/IPTC cũ bị thay, không còn sót', !Buffer.from(out).includes('old-xmp') && !Buffer.from(out).includes('old-iptc'));

  const xmpSeg = findSegs(segs, 0xe1, XMP_NS)[0]!;
  const xmpPacket = utf8Decode(xmpSeg.payload.subarray(utf8Encode(XMP_NS).length));
  check('gói XMP trùng từng byte với bản Go', xmpPacket === golden.full.xmpPacket, `dài ${xmpPacket.length} vs ${golden.full.xmpPacket.length}`);
  check('xpacket BOM + kết thúc chuẩn', xmpPacket.startsWith('<?xpacket begin="\uFEFF" id="W5M0MpCehiHzreSzNTczkc9d"?>\n') && xmpPacket.endsWith('<?xpacket end="w"?>'));
  for (const frag of [
    '<dc:creator><rdf:Seq><rdf:li>Nguyễn Văn Ảnh &amp; &lt;Studio&gt;</rdf:li></rdf:Seq></dc:creator>',
    '<dc:rights><rdf:Alt><rdf:li xml:lang="x-default">© 2026 &quot;Studio&quot; &apos;Ảnh&apos; &lt;A&amp;B&gt;</rdf:li></rdf:Alt></dc:rights>',
    '<dc:description><rdf:Alt><rdf:li xml:lang="x-default">Ảnh cưới tại Đà Lạt — mô tả &amp; &lt;ghi chú&gt;</rdf:li></rdf:Alt></dc:description>',
    '<photoshop:Credit>Ảnh: Studio Việt</photoshop:Credit>',
    '<xmpRights:UsageTerms><rdf:Alt><rdf:li xml:lang="x-default">Chỉ dùng cho mục đích cá nhân, không chỉnh sửa</rdf:li></rdf:Alt></xmpRights:UsageTerms>',
    '<xmpRights:WebStatement>https://creativecommons.org/licenses/by-nc/4.0/</xmpRights:WebStatement>',
    '<Iptc4xmpCore:CreatorContactInfo rdf:parseType="Resource">',
    '<Iptc4xmpCore:CiEmailWork>anh@studio.vn</Iptc4xmpCore:CiEmailWork>',
    '<Iptc4xmpCore:CiUrlWork>https://studio.vn/portfolio?x=1&amp;y=2</Iptc4xmpCore:CiUrlWork>',
  ]) {
    check(`XMP có ${frag.slice(0, 42)}…`, xmpPacket.includes(frag));
  }
  check('không còn & thô ngoài entity', !/&(?!(amp|lt|gt|quot|apos);)/.test(xmpPacket));

  const iptcSeg = findSegs(segs, 0xed, 'Photoshop 3.0\0')[0]!;
  check('đoạn APP13 trùng từng byte với bản Go', hex(iptcSeg.raw) === golden.full.iptcSegmentHex);
  const ds = parseIPTC(iptcSeg.payload);
  eq('IPTC 5 dataset đúng thứ tự', ds.map(d => `${d.rec}:${d.ds}`), ['1:90', '2:80', '2:110', '2:116', '2:120']);
  eq('1:90 = ESC % G', Array.from(ds[0]!.data), [0x1b, 0x25, 0x47]);
  const byDs = new Map(ds.map(d => [d.ds, utf8Decode(d.data)]));
  eq('By-line', byDs.get(80), fullProfile.creator);
  eq('Credit', byDs.get(110), fullProfile.credit);
  eq('Copyright Notice', byDs.get(116), fullProfile.copyright);
  eq('Caption/Abstract', byDs.get(120), fullProfile.caption);
  for (const d of ds) check(`length byte của 2:${d.ds} khớp`, d.data.length <= 0xffff);

  eq('chèn lại lần nữa cho ra đúng chuỗi cũ', embedJpegMeta(outB64, fullProfile), outB64);
  eq('đổi hồ sơ thì thay chứ không cộng dồn', findSegs(parseHeader(b64ToBytes(embedJpegMeta(outB64, { ...EMPTY_DELIVERY_PROFILE, creator: 'Khác' }))).segs, 0xe1, XMP_NS).length, 1);
}

// --- 4. cắt IPTC theo ranh giới ký tự, khớp golden ---
console.log('\nCắt IPTC theo ranh giới ký tự');
{
  const out = b64ToBytes(embedJpegMeta(TINY_B64, truncatedProfile));
  const segs = parseHeader(out).segs;
  const iptcSeg = findSegs(segs, 0xed, 'Photoshop 3.0\0')[0]!;
  check('đoạn APP13 cắt dài trùng từng byte với bản Go', hex(iptcSeg.raw) === golden.truncated.iptcSegmentHex);
  const xmp = findSegs(segs, 0xe1, XMP_NS)[0]!;
  check(
    'XMP vẫn giữ nguyên chữ đầy đủ',
    utf8Decode(xmp.payload.subarray(utf8Encode(XMP_NS).length)) === golden.truncated.xmpPacket,
  );
  const ds = new Map(parseIPTC(iptcSeg.payload).map(d => [d.ds, d.data]));
  const limits: Record<number, [number, string]> = {
    80: [256, 'ệ'],
    110: [256, '😀'],
    116: [512, 'ệ'],
    120: [2000, 'ệ'],
  };
  for (const [k, [limit, unit]] of Object.entries(limits)) {
    const got = ds.get(Number(k))!;
    const unitBytes = utf8Encode(unit).length;
    const wantLen = Math.floor(limit / unitBytes) * unitBytes;
    check(`2:${k} ≤ ${limit} byte và cắt tròn ký tự`, got.length === wantLen && got.length <= limit, `${got.length} vs ${wantLen}`);
    let text: string;
    try {
      text = utf8Decode(got); // fatal: byte UTF-8 hỏng là ném
    } catch {
      text = '';
    }
    check(`2:${k} là tiền tố nguyên ký tự: ${[...text].length} ký tự`, text === unit.repeat([...text].length) && text.length > 0);
  }
}

// --- 5. ký tự cấm và escape XML ---
console.log('\nKý tự cấm và escape');
{
  const p: DeliveryProfile = {
    ...EMPTY_DELIVERY_PROFILE,
    creator: 'A\u0000B\u0001C\u000bD\uFFFE\uFFFFE & <F> "G" \'H\' 😀',
    credit: '\u0085\u007f',
    caption: 'dòng\tmột',
  };
  const out = b64ToBytes(embedJpegMeta(TINY_B64, p));
  const segs = parseHeader(out).segs;
  const xmpSeg = findSegs(segs, 0xe1, XMP_NS)[0]!;
  const raw = utf8Decode(xmpSeg.payload.subarray(utf8Encode(XMP_NS).length));
  check('ký tự điều khiển bị bỏ, entity được escape', raw.includes('<dc:creator><rdf:Seq><rdf:li>ABCDE &amp; &lt;F&gt; &quot;G&quot; &apos;H&apos; 😀</rdf:li></rdf:Seq></dc:creator>'));
  for (const bad of ['\u0000', '\u0001', '\u000b', '\uFFFE', '\uFFFF', '\u0085', '\u007f', '\t']) {
    check(`không còn ký tự cấm ${JSON.stringify(bad)}`, !raw.includes(bad));
  }
  check('Credit toàn ký tự cấm không thành thẻ', !raw.includes('photoshop:Credit'));
  const iptc = findSegs(segs, 0xed, 'Photoshop 3.0\0');
  check('Caption còn chữ hợp lệ → có APP13', iptc.length === 1);
  const ds = new Map(parseIPTC(iptc[0]!.payload).map(d => [d.ds, utf8Decode(d.data)]));
  eq('IPTC Creator đã lọc ký tự cấm', ds.get(80), 'ABCDE & <F> "G" \'H\' 😀');
  eq('IPTC Caption bỏ tab', ds.get(120), 'dòngmột');
  check('IPTC không có Credit rỗng', !ds.has(110));
}

// --- 6. từng nhóm trường một ---
console.log('\nTừng nhóm trường một');
{
  const only = (patch: Partial<DeliveryProfile>) => {
    const out = b64ToBytes(embedJpegMeta(TINY_B64, { ...EMPTY_DELIVERY_PROFILE, ...patch }));
    const segs = parseHeader(out).segs;
    const xmp = findSegs(segs, 0xe1, XMP_NS)[0];
    const text = xmp ? utf8Decode(xmp.payload.subarray(utf8Encode(XMP_NS).length)) : '';
    return { segs, text };
  };
  const email = only({ email: 'a@b.vn' });
  check('chỉ email: XMP thôi, không IPTC, không thêm EXIF', email.text.includes('<Iptc4xmpCore:CiEmailWork>a@b.vn</Iptc4xmpCore:CiEmailWork>') && !email.text.includes('CiUrlWork') && findSegs(email.segs, 0xed, 'Photoshop 3.0\0').length === 0 && email.segs.every(s => !(s.marker === 0xe1 && hasPrefix(s.payload, 'Exif\0\0'))));
  const web = only({ website: 'https://a.vn' });
  check('chỉ website: CiUrlWork, không CiEmailWork', web.text.includes('<Iptc4xmpCore:CiUrlWork>https://a.vn</Iptc4xmpCore:CiUrlWork>') && !web.text.includes('CiEmailWork') && web.text.includes('CreatorContactInfo'));
  const credit = only({ credit: 'Studio' });
  const creditIptc = findSegs(credit.segs, 0xed, 'Photoshop 3.0\0');
  check(
    'chỉ credit: photoshop:Credit + IPTC 2:110, không EXIF',
    credit.text.includes('<photoshop:Credit>Studio</photoshop:Credit>') &&
      creditIptc.length === 1 &&
      parseIPTC(creditIptc[0]!.payload).some(d => d.ds === 110 && utf8Decode(d.data) === 'Studio') &&
      credit.segs.every(s => !(s.marker === 0xe1 && hasPrefix(s.payload, 'Exif\0\0'))),
  );
  const caption = only({ caption: 'Mô tả' });
  check('chỉ caption: dc:description + IPTC 2:120', caption.text.includes('<dc:description>') && parseIPTC(findSegs(caption.segs, 0xed, 'Photoshop 3.0\0')[0]!.payload).some(d => d.ds === 120));
}

// --- 7. giới hạn kích thước và đầu vào hỏng ---
console.log('\nGiới hạn kích thước và đầu vào hỏng');
{
  let msg = '';
  try {
    embedJpegMeta(TINY_B64, { ...EMPTY_DELIVERY_PROFILE, creator: 'a'.repeat(70000) });
  } catch (e) {
    msg = e instanceof Error ? e.message : '';
  }
  check('hồ sơ khổng lồ báo lỗi rõ ràng', msg.includes('quá dài'), msg);

  const big = embedJpegMeta(TINY_B64, { ...EMPTY_DELIVERY_PROFILE, creator: 'a'.repeat(10000), caption: 'b'.repeat(20000) });
  const bigSegs = parseHeader(b64ToBytes(big)).segs;
  check('hồ sơ 30KB vẫn nhúng được trong một đoạn hợp lệ', bigSegs.filter(s => s.marker >= 0xe0 && s.marker <= 0xef).every(s => s.payload.length <= 65533) && findSegs(bigSegs, 0xe1, XMP_NS).length === 1);

  check('base64 hỏng bị từ chối', (await rejects(Promise.resolve().then(() => embedJpegMeta('không phải base64', fullProfile)))).ok);
  check('không phải JPEG bị từ chối', (await rejects(Promise.resolve().then(() => embedJpegMeta(bytesToB64(utf8Encode('hello')), fullProfile)))).ok);
  const truncated = bytesToB64(b64ToBytes(TINY_B64).subarray(0, 24));
  check('JPEG cụt bị từ chối', (await rejects(Promise.resolve().then(() => embedJpegMeta(truncated, fullProfile)))).ok);
}

// --- 8. store hồ sơ ---
console.log('\nStore hồ sơ giao ảnh');
{
  let getResp: () => Promise<DeliveryProfile> = async () => EMPTY_DELIVERY_PROFILE;
  let putResp: (p: DeliveryProfile) => Promise<DeliveryProfile> = async p => p;
  const sent: DeliveryProfile[] = [];
  const client = {
    deliveryProfile: () => getResp(),
    putDeliveryProfile: async (p: DeliveryProfile) => {
      sent.push(p);
      return putResp(p);
    },
  };
  const store = new DeliveryProfileStore(client);
  eq('trạng thái đầu', { loading: store.getSnapshot().loading, loaded: store.getSnapshot().loaded, enabled: store.getSnapshot().enabled }, { loading: false, loaded: false, enabled: true });

  getResp = async () => ({ ...fullProfile, extra: 'bỏ' } as DeliveryProfile);
  await store.reload();
  eq('reload đưa hồ sơ vào state', store.getSnapshot().profile, fullProfile);
  check('đánh dấu đã tải', store.getSnapshot().loaded && !store.getSnapshot().loading && store.getSnapshot().enabled);

  getResp = async () => {
    throw new ApiError('not_configured', 'chưa bật', 501);
  };
  await store.reload();
  check('501 thì tắt phần này, không phải lỗi', !store.getSnapshot().enabled && store.getSnapshot().error === null);

  const netStore = new DeliveryProfileStore({
    deliveryProfile: async () => {
      throw new ApiError('network', 'mất mạng');
    },
    putDeliveryProfile: async p => p,
  });
  await netStore.reload();
  check(
    'mất mạng: vẫn bật và báo lỗi để thử lại',
    netStore.getSnapshot().enabled && !netStore.getSnapshot().loaded && toApiError(netStore.getSnapshot().error).code === 'network',
  );
  getResp = async () => fullProfile;
  await store.reload();

  // Lưu thành công: server trả bản đã cắt khoảng trắng, store theo bản đó.
  getResp = async () => fullProfile;
  const edited = { ...fullProfile, creator: '  Nguyễn Văn Ảnh  ' };
  putResp = async p => ({ ...p, creator: p.creator.trim() });
  const saved = await store.save(edited);
  eq('gửi đúng thứ người dùng nhập', sent[0], edited);
  eq('state theo bản server trả', store.getSnapshot().profile.creator, 'Nguyễn Văn Ảnh');
  eq('trả về bản đã lưu', saved.creator, 'Nguyễn Văn Ảnh');

  // Lưu hỏng: ném lỗi (form giữ chữ), state giữ hồ sơ cũ, cờ saving tắt.
  putResp = async () => {
    throw new ApiError('invalid_input', 'Email liên hệ không đúng định dạng — ví dụ ten@studio.vn.', 400);
  };
  const bad = { ...fullProfile, email: 'sai' };
  const res = await rejects(store.save(bad));
  check('lưu hỏng ném lỗi có câu sửa được', res.ok && res.text.includes('Email liên hệ'));
  check('state giữ hồ sơ cũ và hết saving', store.getSnapshot().profile.creator === 'Nguyễn Văn Ảnh' && !store.getSnapshot().saving && toApiError(store.getSnapshot().error).code === 'invalid_input');

  // Reload cũ về muộn không được đè hồ sơ vừa lưu.
  let releaseReload: (p: DeliveryProfile) => void = () => {};
  getResp = () => new Promise<DeliveryProfile>(r => (releaseReload = r));
  const slow = store.reload();
  putResp = async p => ({ ...p, creator: 'Mới nhất' });
  await store.save({ ...fullProfile, creator: 'Mới nhất' });
  releaseReload({ ...fullProfile, creator: 'Cũ' });
  await slow;
  eq('reload về muộn không đè bản vừa lưu', store.getSnapshot().profile.creator, 'Mới nhất');
}

// --- 9. xuất trên máy: lưu và tải lên đều nhúng hồ sơ ---
console.log('\nXuất trên máy có hồ sơ');
{
  const shot: DeviceRender = {
    imageId: 'a', filename: 'DSC_1.NEF', uri: 'asset://a/preview', presetId: 'p1',
    preset: { id: 'p1', name: 'Ấm', lutUri: 'data:lut' }, amount: 0.6,
    adjustments: { ...NEUTRAL, exposure: 1 },
  };
  const setup = (profile: DeliveryProfile | null) => {
    const log: string[] = [];
    const written: string[] = [];
    const confirmed: Array<{ storageKey: string; byteSize: number }> = [];
    let uploadSize = 0;
    const deps: DeviceExportDeps = {
      files: {
        writeJPEG: async (b, name) => {
          written.push(b);
          log.push(`ghi ${name} ${base64ByteSize(b)}`);
          return `file:///x/${name}`;
        },
        download: async () => 'file:///x/dl',
        uploadFile: async (_u, _url, _m, _h) => ({ status: 200, body: '{"id":"drive-1"}' }),
        remove: async uri => void log.push(`xoá ${uri}`),
      },
      client: {
        downloadUrl: async () => ({ provider: 'managed', url: 'https://kho/a.jpg', method: 'GET', storageKey: 'k', expiresAt: '' }),
        requestUpload: async (_id, req) => {
          uploadSize = req.byteSize;
          log.push(`xin ${req.tier} ${req.byteSize}`);
          return { provider: 'managed', url: 'https://kho/put', method: 'PUT', headers: {}, storageKey: 'da-chinh/DSC_1.jpg', expiresAt: '' };
        },
        confirmAsset: async (_id, x) => void confirmed.push(x),
        storageOptions: async () => ({ options: [], selected: 'managed' as const }),
        sessionXmpSource: () => ({ url: '', headers: {} }),
      },
      resolveUri: async () => 'https://kho/preview.jpg',
      render: async () => {
        log.push('dựng');
        return { base64: TINY_B64, width: 16, height: 16, byteSize: base64ByteSize(TINY_B64) };
      },
      share: async (uri, title) => void log.push(`chia sẻ ${uri} ${title}`),
      ...(profile ? { deliveryProfile: () => profile } : {}),
    };
    return { it: new DeviceExporter(deps), log, written, confirmed, upload: () => uploadSize };
  };
  const embeds = (b64: string, p: DeliveryProfile) =>
    Buffer.from(b64, 'base64').includes(utf8Encode(XMP_NS)) &&
    Buffer.from(b64, 'base64').includes(utf8Encode('Photoshop 3.0\0')) &&
    Buffer.from(b64, 'base64').includes(utf8Encode(p.email));

  {
    const s = setup(fullProfile);
    await s.it.save(shot);
    check('save: file ghi ra có XMP + IPTC + hồ sơ', embeds(s.written[0]!, fullProfile));
    check('save: byteSize khai đúng file sau khi chèn', base64ByteSize(s.written[0]!) > base64ByteSize(TINY_B64));
    check('save: vẫn ghi rồi chia sẻ rồi dọn như cũ', s.log.join('|').startsWith(`dựng|ghi DSC_1.jpg ${base64ByteSize(s.written[0]!)}|chia sẻ`));
  }
  {
    const s = setup(fullProfile);
    await s.it.upload(shot);
    const size = base64ByteSize(s.written[0]!);
    check('upload: xin chỗ bằng kích thước SAU khi chèn', s.upload() === size && size > base64ByteSize(TINY_B64), `${s.upload()} vs ${size}`);
    check('upload: xác nhận đúng byteSize và file có hồ sơ', s.confirmed[0]?.byteSize === size && embeds(s.written[0]!, fullProfile), s.confirmed[0]);
  }
  {
    const plain = setup(null);
    await plain.it.save(shot);
    eq('không có hồ sơ: file y hệt đầu ra của bộ dựng', plain.written[0], TINY_B64);
    const empty = setup(EMPTY_DELIVERY_PROFILE);
    await empty.it.upload(shot);
    check('hồ sơ rỗng: kích thước khai y như cũ', empty.upload() === base64ByteSize(TINY_B64));
  }
  {
    const broken = setup({ ...EMPTY_DELIVERY_PROFILE, creator: 'a'.repeat(70000) });
    const res = await rejects(broken.it.save(shot));
    check(
      'hồ sơ quá lớn: báo rõ, không ghi file',
      res.ok && res.text.includes('Không nhúng được thông tin giao ảnh') && broken.written.length === 0 && !broken.log.some(l => l.startsWith('ghi')),
      res.text,
    );
  }
}

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
