import {
  toApiError,
  type AlbumBranding,
  type AlbumBrandingImageInfo,
  type AlbumBrandingInput,
  type ApiError,
  type BrandingImageKind,
} from '../api/client';
import { Observable } from './observable';

/** Trùng backend/internal/gallery/branding.go để bản xem trước khớp trang khách. */
export const DEFAULT_ACCENT = '#4c8dff';
export const ACCENT_SURFACE = '#232327';
export const MIN_ACCENT_CONTRAST = 4.5;

const HEX_RE = /^#[0-9a-f]{6}$/i;

export function validateAccent(input: string): string | null {
  const s = input.trim();
  if (s === '') return '';
  return HEX_RE.test(s) ? s.toLowerCase() : null;
}

export function accentProblem(input: string): string | null {
  return validateAccent(input) === null ? 'Màu nhấn phải có dạng #rrggbb (ví dụ #4c8dff).' : null;
}

function parseHex(hex: string): [number, number, number] | null {
  if (!HEX_RE.test(hex) || hex.length !== 7) return null;
  return [
    Number.parseInt(hex.slice(1, 3), 16),
    Number.parseInt(hex.slice(3, 5), 16),
    Number.parseInt(hex.slice(5, 7), 16),
  ];
}

function channelLinear(v: number): number {
  const c = v / 255;
  return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
}

export function relativeLuminance(hex: string): number {
  const rgb = parseHex(hex);
  if (!rgb) return 0;
  return 0.2126 * channelLinear(rgb[0]) + 0.7152 * channelLinear(rgb[1]) + 0.0722 * channelLinear(rgb[2]);
}

/** Tỷ lệ tương phản WCAG 2.x giữa hai màu #rrggbb. */
export function contrastRatio(a: string, b: string): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

function mixTowardWhite(hex: string, t: number): string {
  const rgb = parseHex(hex);
  if (!rgb) return '#ffffff';
  const mix = (c: number) => c + Math.round(((255 - c) * t) / 100);
  return '#' + rgb.map(c => mix(c).toString(16).padStart(2, '0')).join('');
}

export interface ResolvedAccent {
  accent: string;
  ink: string;
  contrast: number;
  inkContrast: number;
  adjusted: boolean;
}

/**
 * Cùng thuật toán với gallery.ResolveAccent: màu quá tối được kéo dần về trắng
 * tới khi đạt 4.5:1 với nền tối; màu chữ đen/trắng chọn bên có tương phản cao hơn.
 */
export function resolveAccent(input: string): ResolvedAccent {
  const normalized = validateAccent(input);
  const base = normalized ? normalized : DEFAULT_ACCENT;
  let accent = base;
  if (contrastRatio(accent, ACCENT_SURFACE) < MIN_ACCENT_CONTRAST) {
    for (let t = 1; t <= 100; t++) {
      const cand = mixTowardWhite(base, t);
      if (contrastRatio(cand, ACCENT_SURFACE) >= MIN_ACCENT_CONTRAST) {
        accent = cand;
        break;
      }
      if (t === 100) accent = '#ffffff';
    }
  }
  const ink = contrastRatio(accent, '#000000') >= contrastRatio(accent, '#ffffff') ? '#000000' : '#ffffff';
  return {
    accent,
    ink,
    contrast: contrastRatio(accent, ACCENT_SURFACE),
    inkContrast: contrastRatio(accent, ink),
    adjusted: accent !== base,
  };
}

export const EMPTY_ALBUM_BRANDING: AlbumBranding = {
  studioName: '',
  accent: '',
  resolvedAccent: DEFAULT_ACCENT,
  accentInk: '#000000',
  greeting: '',
  logo: null,
  cover: null,
};

export interface AlbumBrandingState {
  branding: AlbumBranding;
  loading: boolean;
  loaded: boolean;
  /** false khi máy chủ trả 501 (album chưa bật): ẩn phần này trong Cài đặt. */
  enabled: boolean;
  error: ApiError | null;
  saving: boolean;
  uploading: BrandingImageKind | null;
}

export const IDLE_ALBUM_BRANDING: AlbumBrandingState = {
  branding: EMPTY_ALBUM_BRANDING,
  loading: false,
  loaded: false,
  enabled: true,
  error: null,
  saving: false,
  uploading: null,
};

/** Phần API mà store cần; tách ra để test trong Node không cần fetch. */
export interface AlbumBrandingClient {
  albumBranding(): Promise<AlbumBranding>;
  putAlbumBranding(input: AlbumBrandingInput): Promise<AlbumBranding>;
  deleteAlbumBranding(): Promise<void>;
  putAlbumBrandingImage(kind: BrandingImageKind, pngBase64: string): Promise<AlbumBrandingImageInfo>;
  deleteAlbumBrandingImage(kind: BrandingImageKind): Promise<void>;
}

function normalizeBranding(b: Partial<AlbumBranding> | null | undefined): AlbumBranding {
  const accent = typeof b?.accent === 'string' ? b.accent : '';
  const resolved = resolveAccent(accent);
  return {
    studioName: typeof b?.studioName === 'string' ? b.studioName : '',
    accent,
    resolvedAccent: typeof b?.resolvedAccent === 'string' && HEX_RE.test(b.resolvedAccent) ? b.resolvedAccent.toLowerCase() : resolved.accent,
    accentInk: typeof b?.accentInk === 'string' && HEX_RE.test(b.accentInk) ? b.accentInk.toLowerCase() : resolved.ink,
    greeting: typeof b?.greeting === 'string' ? b.greeting : '',
    logo: b?.logo ?? null,
    cover: b?.cover ?? null,
  };
}

/** Thương hiệu album của studio đang thao tác; không import React. */
export class AlbumBrandingStore extends Observable<AlbumBrandingState> {
  private generation = 0;

  constructor(private readonly client: AlbumBrandingClient) {
    super(IDLE_ALBUM_BRANDING);
  }

  reset(): void {
    this.generation++;
    this.set(IDLE_ALBUM_BRANDING);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const b = normalizeBranding(await this.client.albumBranding());
      if (mine !== this.generation) return;
      this.set({ branding: b, loading: false, loaded: true, enabled: true, error: null });
    } catch (e) {
      if (mine !== this.generation) return;
      const err = toApiError(e);
      if (err.isNotConfigured) {
        this.set({ loading: false, loaded: true, enabled: false, error: null });
      } else {
        this.set({ loading: false, error: err });
      }
    }
  }

  /** Lưu tên/màu/lời chào; NÉM lỗi để form giữ nội dung người dùng vừa nhập. */
  async save(input: AlbumBrandingInput): Promise<AlbumBranding> {
    const accent = validateAccent(input.accent);
    if (accent === null) throw new Error('Màu nhấn phải có dạng #rrggbb (ví dụ #4c8dff).');
    const mine = ++this.generation;
    this.set({ saving: true, error: null });
    try {
      const saved = normalizeBranding(
        await this.client.putAlbumBranding({
          studioName: input.studioName.trim(),
          accent,
          greeting: input.greeting.trim(),
        }),
      );
      if (mine === this.generation) {
        this.set({ branding: saved, loaded: true, enabled: true, error: null });
      }
      return saved;
    } catch (e) {
      if (mine === this.generation) this.set({ error: toApiError(e) });
      throw e;
    } finally {
      this.set({ saving: false });
    }
  }

  /** Gửi logo/ảnh bìa base64; máy chủ chuẩn hoá lại PNG. */
  async uploadImage(kind: BrandingImageKind, pngBase64: string): Promise<void> {
    this.set({ uploading: kind, error: null });
    try {
      const info = await this.client.putAlbumBrandingImage(kind, pngBase64);
      const cur = this.getSnapshot().branding;
      this.set({ branding: { ...cur, [kind]: info }, loaded: true, enabled: true, error: null });
    } catch (e) {
      this.set({ error: toApiError(e) });
      throw e;
    } finally {
      this.set({ uploading: null });
    }
  }

  async removeImage(kind: BrandingImageKind): Promise<void> {
    await this.client.deleteAlbumBrandingImage(kind);
    const cur = this.getSnapshot().branding;
    this.set({ branding: { ...cur, [kind]: null }, error: null });
  }

  async clear(): Promise<void> {
    await this.client.deleteAlbumBranding();
    this.set({ branding: EMPTY_ALBUM_BRANDING, error: null });
  }
}
