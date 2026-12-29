import { t } from '../i18n';
/**
 * Công thức xuất nhiều bản: quy tắc kiểm giống backend/internal/recipe, kho công
 * thức và bộ theo dõi một lượt xuất theo công thức.
 *
 * Tách khỏi React để kiểm thử trong Node. Server vẫn là bên phán quyết; các hàm
 * `recipeProblem` và `safeRecipeFolder` chỉ để bắt lỗi sớm và hiện trước thư mục
 * trong ZIP. Sửa luật ở backend thì sửa cả đây và chạy preview/export-recipes-test.ts.
 */

import {
  toApiError,
  type ApiClient,
  type ApiError,
  type ExportRecipeInput,
  type ExportRecipeLogo,
  type ExportRecipeRecord,
  type RecipeLogoPosition,
} from '../api/client';
import type { FeaturesApi, RecipeRunOptions } from '../features/api';
import { pollJobs, type PollOptions, type PollOutcome, type TrackedJob } from '../features/export/jobs';
import { evaluatePattern } from './renamePattern';
import { Observable } from './observable';

export const EXPORT_RECIPE = {
  maxPerUser: 20,
  maxNameRunes: 80,
  defaultQuality: 90,
  minLongEdge: 64,
  maxLongEdge: 20000,
  defaultPattern: '{goc}',
  maxWatermarkRunes: 60,
  maxRecipesPerRun: 10,
  maxImagesPerRun: 100,
  maxJobsPerRun: 300,
  minLogoScale: 0.08,
  maxLogoScale: 0.5,
  minLogoOpacity: 0.1,
  maxLogoOpacity: 1,
  defaultLogoPosition: 'bottom-left' as RecipeLogoPosition,
  defaultLogoScale: 0.22,
  defaultLogoOpacity: 0.85,
  get logoPositions(): readonly { value: RecipeLogoPosition; label: string }[] {
    return [
      { value: 'top-left', label: t('top_left') },
      { value: 'top-right', label: t('top_right') },
      { value: 'bottom-left', label: t('bottom_left') },
      { value: 'bottom-right', label: t('bottom_right') },
      { value: 'center', label: t('center') },
    ];
  },
} as const;

export interface ExportRecipeDraft {
  name: string;
  /** 0 = giữ nguyên kích thước nguồn. */
  longEdge: number;
  quality: number;
  watermark: string;
  useLogo: boolean;
  logoPosition: RecipeLogoPosition;
  logoScale: number;
  logoOpacity: number;
  filenamePattern: string;
}

export const EMPTY_RECIPE_DRAFT: ExportRecipeDraft = {
  name: '',
  longEdge: 0,
  quality: EXPORT_RECIPE.defaultQuality,
  watermark: '',
  useLogo: false,
  logoPosition: EXPORT_RECIPE.defaultLogoPosition,
  logoScale: EXPORT_RECIPE.defaultLogoScale,
  logoOpacity: EXPORT_RECIPE.defaultLogoOpacity,
  filenamePattern: EXPORT_RECIPE.defaultPattern,
};

export function draftFromRecipe(r: ExportRecipeRecord): ExportRecipeDraft {
  return {
    name: r.name,
    longEdge: r.longEdge,
    quality: r.quality,
    watermark: r.watermark ?? '',
    useLogo: !!r.watermarkLogo,
    logoPosition: r.watermarkLogo?.position ?? EXPORT_RECIPE.defaultLogoPosition,
    logoScale: r.watermarkLogo?.scale ?? EXPORT_RECIPE.defaultLogoScale,
    logoOpacity: r.watermarkLogo?.opacity ?? EXPORT_RECIPE.defaultLogoOpacity,
    filenamePattern: r.filenamePattern,
  };
}

/** Đổi draft thành body gửi server. `longEdge` 0 bị bỏ: gửi 0 tường minh là lỗi. */
export function draftToInput(d: ExportRecipeDraft): ExportRecipeInput {
  const watermark = d.watermark.trim();
  const logo: ExportRecipeLogo | undefined = d.useLogo
    ? { position: d.logoPosition, scale: d.logoScale, opacity: d.logoOpacity }
    : undefined;
  return {
    name: d.name.trim(),
    ...(d.longEdge ? { longEdge: d.longEdge } : {}),
    quality: d.quality,
    ...(watermark ? { watermark } : {}),
    ...(logo ? { watermarkLogo: logo } : {}),
    filenamePattern: d.filenamePattern.trim() || EXPORT_RECIPE.defaultPattern,
  };
}

function isControl(ch: string): boolean {
  return /^[\u0000-\u001f\u007f-\u009f]$/.test(ch);
}

function isForbiddenNameChar(ch: string): boolean {
  return /^[/\\<>:"|?*]$/.test(ch);
}

/** Kiểm form trước khi gửi. Trả `null` khi hợp lệ, hoặc câu giải thích. */
export function recipeProblem(d: ExportRecipeDraft): string | null {
  const name = d.name.trim();
  if (!name) return t('please_name_the_recipe');
  if (Array.from(name).length > EXPORT_RECIPE.maxNameRunes) {
    return t('name_is_longer_than_p0_characters', { p0: EXPORT_RECIPE.maxNameRunes });
  }
  if (Array.from(name).some(isControl)) return t('name_must_not_contain_control_characters_or_line');

  if (!Number.isInteger(d.longEdge) || (d.longEdge !== 0 && (d.longEdge < EXPORT_RECIPE.minLongEdge || d.longEdge > EXPORT_RECIPE.maxLongEdge))) {
    return t('long_edge_must_be_from_p0_to_p1_pixels_or_empty', { p0: EXPORT_RECIPE.minLongEdge, p1: EXPORT_RECIPE.maxLongEdge });
  }
  if (!Number.isInteger(d.quality) || d.quality < 1 || d.quality > 100) {
    return t('jpeg_quality_must_be_from_1_to_100');
  }
  const mark = d.watermark.trim();
  if (Array.from(mark).length > EXPORT_RECIPE.maxWatermarkRunes) {
    return t('watermark_text_is_at_most_p0_characters', { p0: EXPORT_RECIPE.maxWatermarkRunes });
  }
  if (Array.from(mark).some(c => isControl(c) || c === '\n' || c === '\r')) {
    return t('watermark_text_must_not_contain_control_characte');
  }
  if (d.useLogo) {
    if (!Number.isFinite(d.logoScale) || d.logoScale < EXPORT_RECIPE.minLogoScale || d.logoScale > EXPORT_RECIPE.maxLogoScale) {
      return t('logo_scale_must_be_within_p0_p1', { p0: EXPORT_RECIPE.minLogoScale, p1: EXPORT_RECIPE.maxLogoScale });
    }
    if (!Number.isFinite(d.logoOpacity) || d.logoOpacity < EXPORT_RECIPE.minLogoOpacity || d.logoOpacity > EXPORT_RECIPE.maxLogoOpacity) {
      return t('logo_opacity_must_be_within_p0_p1', { p0: EXPORT_RECIPE.minLogoOpacity, p1: EXPORT_RECIPE.maxLogoOpacity });
    }
    if (!EXPORT_RECIPE.logoPositions.some(p => p.value === d.logoPosition)) {
      return t('invalid_logo_position');
    }
  }
  const pattern = d.filenamePattern.trim() || EXPORT_RECIPE.defaultPattern;
  for (const ch of pattern) {
    if (isControl(ch) || isForbiddenNameChar(ch)) {
      return t('file_name_pattern_contains_disallowed_characters', { p0: JSON.stringify(ch) });
    }
  }
  const evaled = evaluatePattern(pattern, 'buoi', [
    { id: 'x', filename: 'anh.jpg', capturedAt: '1970-01-01T00:00:00Z' },
  ]);
  if (!evaled.ok) return t('file_name_pattern_p0', { p0: evaled.error });
  return null;
}

const enc = new TextEncoder();

function truncateBytes(s: string, max: number): string {
  if (enc.encode(s).length <= max) return s;
  let out = '';
  for (const ch of s) {
    if (enc.encode(out + ch).length > max) break;
    out += ch;
  }
  return out;
}

/** Cùng quy tắc với recipe.SafeFolder: bỏ ký tự cấm, rút gọn, tránh tên thiết bị Windows. */
export function safeRecipeFolder(name: string): string {
  let v = Array.from(name.normalize('NFC'))
    .filter(ch => !isControl(ch) && !/^\p{Cf}$/u.test(ch))
    .map(ch => (isForbiddenNameChar(ch) ? '_' : ch))
    .join('');
  v = v.replace(/^[ .]+|[ .]+$/g, '');
  v = truncateBytes(v, 100).replace(/[ .]+$/g, '');
  if (!v) return 'cong-thuc';
  const device = (v.split('.')[0] ?? '').toUpperCase().trim();
  if (['CON', 'PRN', 'AUX', 'NUL'].includes(device) || /^(COM|LPT)[0-9]$/.test(device)) {
    return '_' + v;
  }
  return v;
}

/** Cùng quy tắc với recipe.UniqueFolders: trùng tên (không phân biệt hoa thường) → " (2)". */
export function uniqueRecipeFolders(names: readonly string[]): string[] {
  const seen = new Set<string>();
  return names.map(n => {
    const base = safeRecipeFolder(n);
    let name = base;
    if (seen.has(name.toLowerCase())) {
      for (let k = 2; ; k++) {
        name = `${base} (${k})`;
        if (!seen.has(name.toLowerCase())) break;
      }
    }
    seen.add(name.toLowerCase());
    return name;
  });
}

export function recipeFolderName(name: string): string {
  return safeRecipeFolder(name);
}

/** Mô tả ngắn một công thức cho danh sách. */
export function describeRecipe(r: ExportRecipeRecord): string {
  const parts = [
    r.longEdge ? t('long_edge_p0_px', { p0: r.longEdge }) : t('keep_size'),
    t('quality_p0', { p0: r.quality }),
    r.filenamePattern || EXPORT_RECIPE.defaultPattern,
  ];
  if (r.watermark) parts.push(t('watermark_text'));
  if (r.watermarkLogo) parts.push('logo studio');
  return parts.join(' · ');
}

// ---------------------------------------------------------------------------
// Kho công thức
// ---------------------------------------------------------------------------

export interface ExportRecipesState {
  recipes: readonly ExportRecipeRecord[];
  loading: boolean;
  loaded: boolean;
  enabled: boolean;
  error: ApiError | null;
}

export const IDLE_EXPORT_RECIPES: ExportRecipesState = {
  recipes: [],
  loading: false,
  loaded: false,
  enabled: true,
  error: null,
};

type RecipeApi = Pick<
  ApiClient,
  'listExportRecipes' | 'createExportRecipe' | 'updateExportRecipe' | 'deleteExportRecipe'
>;

export class ExportRecipeStore extends Observable<ExportRecipesState> {
  private generation = 0;

  constructor(private readonly client: RecipeApi) {
    super(IDLE_EXPORT_RECIPES);
  }

  async reload(): Promise<void> {
    const mine = ++this.generation;
    this.set({ loading: true, error: null });
    try {
      const recipes = await this.client.listExportRecipes();
      if (mine !== this.generation) return;
      this.set({ recipes, loading: false, loaded: true, enabled: true, error: null });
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

  /** Thao tác ghi NÉM lỗi để form giữ lại thứ người dùng đã nhập. */
  async create(draft: ExportRecipeDraft): Promise<ExportRecipeRecord> {
    const created = await this.client.createExportRecipe(draftToInput(draft));
    this.recipes(prev => [...prev, created]);
    return created;
  }

  async update(id: string, draft: ExportRecipeDraft): Promise<ExportRecipeRecord> {
    const saved = await this.client.updateExportRecipe(id, draftToInput(draft));
    this.recipes(prev => prev.map(r => (r.id === id ? saved : r)));
    return saved;
  }

  async remove(id: string): Promise<void> {
    await this.client.deleteExportRecipe(id);
    this.recipes(prev => prev.filter(r => r.id !== id));
  }

  private recipes(fn: (prev: readonly ExportRecipeRecord[]) => readonly ExportRecipeRecord[]): void {
    // Tăng thế hệ: lượt reload đang bay đã đọc danh sách TRƯỚC thao tác này.
    this.generation++;
    this.set({ recipes: fn(this.getSnapshot().recipes), loaded: true, error: null });
  }
}

// ---------------------------------------------------------------------------
// Một lượt xuất theo công thức
// ---------------------------------------------------------------------------

export interface RecipeRunState {
  runId: string | null;
  jobs: TrackedJob[] | null;
  skipped: number;
  outcome: PollOutcome | null;
}

export const IDLE_RECIPE_RUN: RecipeRunState = {
  runId: null,
  jobs: null,
  skipped: 0,
  outcome: null,
};

type RunApi = Pick<FeaturesApi, 'exportImageRecipes' | 'exportSessionRecipes' | 'getJob'>;

/**
 * Xếp việc cho các công thức rồi theo dõi tới khi xong. ZIP chỉ có khi mọi việc
 * đã kết thúc (kể cả hỏng — server ghi danh sách thiếu vào THIEU.txt).
 */
export class RecipeRunTracker extends Observable<RecipeRunState> {
  private abort: AbortController | null = null;

  constructor(
    private readonly api: RunApi,
    /** Chỉ để test khỏi phải chờ thật. */
    private readonly poll: Pick<PollOptions, 'sleep' | 'initialDelayMs'> = {},
  ) {
    super(IDLE_RECIPE_RUN);
  }

  /** NÉM lỗi khi không xếp được việc nào. */
  async startSession(
    sessionId: string,
    recipeIds: readonly string[],
    opts: RecipeRunOptions = {},
  ): Promise<void> {
    const res = await this.api.exportSessionRecipes(sessionId, recipeIds, opts);
    this.begin(res.runId, res.jobIds, res.skipped);
  }

  /** Xuất một ảnh theo các công thức đã chọn. */
  async startImage(imageId: string, recipeIds: readonly string[]): Promise<void> {
    const res = await this.api.exportImageRecipes(imageId, recipeIds);
    this.begin(res.runId, res.jobIds, res.skipped);
  }

  /** Chỉ dừng THEO DÕI; máy chủ vẫn kết xuất tiếp. */
  stop(): void {
    this.abort?.abort();
  }

  resume(): void {
    void this.track();
  }

  private begin(runId: string, jobIds: readonly string[], skipped: number): void {
    this.abort?.abort();
    const jobs = jobIds.map(id => ({ id, status: 'queued' as const }));
    if (!runId || jobs.length === 0) {
      this.set({ runId: runId || null, jobs, skipped, outcome: 'finished' });
      return;
    }
    this.set({ runId, jobs, skipped, outcome: null });
    void this.track();
  }

  private async track(): Promise<void> {
    this.abort?.abort();
    const abort = (this.abort = new AbortController());
    const runId = this.getSnapshot().runId;
    const all = this.getSnapshot().jobs ?? [];
    const open = all.filter(j => j.status !== 'done' && j.status !== 'failed');
    const merge = (fresh: TrackedJob[]) => {
      const by = new Map(fresh.map(j => [j.id, j]));
      return all.map(j => {
        const f = by.get(j.id);
        return f ? { ...f, imageId: f.imageId ?? j.imageId } : j;
      });
    };
    this.set({ outcome: null });
    const res = await pollJobs(this.api.getJob, open.map(j => j.id), {
      ...this.poll,
      signal: abort.signal,
      onUpdate: fresh => this.set({ jobs: merge(fresh) }),
    });
    // Một lượt mới đã bắt đầu thì kết cục của lượt cũ không còn nghĩa gì.
    if (this.abort === abort && this.getSnapshot().runId === runId) {
      this.set({ jobs: merge(res.jobs), outcome: res.outcome });
    }
  }
}

/** Có thể tải ZIP chưa: đã có runId và mọi việc đã kết thúc. */
export function recipeRunZipReady(state: RecipeRunState): boolean {
  if (!state.runId || !state.jobs || state.jobs.length === 0) return false;
  if (state.outcome === 'cancelled' || state.outcome === 'timeout') return false;
  return state.jobs.every(j => j.status === 'done' || j.status === 'failed');
}

/** Tên file ZIP khi lưu: theo tên buổi chụp, bỏ ký tự cấm như tên bảng ghép. */
export function recipeZipFileName(sessionName: string): string {
  const clean = sessionName.replace(/[\\/:*?"<>|\u0000-\u001f]/g, ' ').trim();
  const base = Array.from(clean).slice(0, 60).join('').trim() || 'hfoto';
  return t('p0_export_recipes_zip', { p0: base });
}
