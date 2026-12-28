import { StrictMode, useEffect, useMemo, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type { EditRecord } from '@app/api/client';
import { GradedImage } from '@app/color/GradedImage';
import { NEUTRAL, sanitize, type Adjustments } from '@app/color/adjust';
import { demoPresets, demoShots } from '@app/demo/fixtures';
import { AdjustPanel } from '@app/features/adjust/AdjustPanel';
import { copyLook, planPaste, type Look } from '@app/features/adjust/clipboard';
import * as history from '@app/features/adjust/history';
import {
  createFeaturesApi, type CullingReport, type CreateShareOptions, type FeatureRequest, type ShareSummary, type Submission,
  type WatermarkLogoInfo,
} from '@app/features/api';
import { CompareView } from '@app/features/compare/CompareView';
import { FilterBar } from '@app/features/cull/FilterBar';
import { applyFilter, countByShow, DEFAULT_FILTER, tagCounts } from '@app/features/cull/filter';
import { afterCull, nextId, position, previousId } from '@app/features/cull/navigation';
import * as sel from '@app/features/cull/selection';
import { SelectionBar } from '@app/features/cull/SelectionBar';
import { SuggestionPanel } from '@app/features/cull/SuggestionPanel';
import { ExportPanel } from '@app/features/export/ExportPanel';
import { pollJobs, type PollOutcome, type TrackedJob } from '@app/features/export/jobs';
import { SharePanel } from '@app/features/share/SharePanel';
import { tracePicker } from '@app/features/share/tracePicker';
import { LeakTraceController } from '@app/state/leakTrace';
import { useObservable } from '@app/state/store';
import { ChipGroup, IconButton } from '@app/features/widgets';
import { colors, spacing, typography } from '@app/ui/theme';

/**
 * Trang xem thử các bảng tính năng, chạy hoàn toàn trên dữ liệu giả.
 *
 * Mọi phần ghép nối ở đây (lịch sử, dán look, lọc) dùng đúng các module logic mà
 * app sẽ dùng, nên nó cũng là ví dụ mẫu cho việc ghép vào màn hình thật.
 */

const SHOTS = demoShots(12);
const shotOf = (id: string) => SHOTS.find(s => s.id === id);
const PRESETS = demoPresets.filter(p => p.id !== 'none');

const wait = (ms: number) => new Promise(r => setTimeout(r, ms));

const REPORT: CullingReport = {
  status: { done: 10, pending: 0, failed: 0, skipped: 2 },
  images: SHOTS.slice(0, 10).map((s, i) => ({
    imageId: s.id,
    sharpness: i === 5 ? 0.21 : 0.8,
    exposure: { mean: 0.45, clippedHighlights: 0, clippedShadows: 0 },
    flags: i === 5 ? ['blurry'] : i === 8 ? ['overexposed', 'blurry'] : [],
  })),
  groups: [
    { id: 'g1', imageIds: ['img-1', 'img-2', 'img-3', 'img-4'], bestImageId: 'img-2', reasons: ['nét nhất trong loạt', 'không cháy sáng'] },
    { id: 'g2', imageIds: ['img-6', 'img-7'], bestImageId: 'img-6', reasons: ['nét nhất trong loạt'] },
  ],
};

/** Logo mẫu (PNG trong suốt, 160×80) chỉ để xem trước giao diện. */
const DEMO_LOGO_PNG =
  'iVBORw0KGgoAAAANSUhEUgAAAKAAAABQCAYAAACeXX40AAACmUlEQVR4nOzdMXLbOhSF4YiTJaTPDlOnSYqkUa0dutce7JE89HAkggQh4J4D8v/KJ1OPGf2+IDQS/f1boR+/f72XHov9uZ4vp5Ljsg4iNpTIiXLxBwgPNSyFOKQeID7UstTSbIDEh9pSTT0FSHxoZa6tYe0HgJoeGxtSDwCtTFtLbkKACPcAmX6INjbHBIQUAUKKACFFgJA6sQGBEhMQUgQIKQKEVLcBvv35pz4FVGC/CSkJ7ef/v03OBfVZBlhzuhGjN6sAWy6rhOjJ5hqw9TUd14yeLAKMioMI/UiXYGUQrZbk3H8TlwSfZBPw1fhefQGZhh6K74wQKRXb3H8nrL5IJuCWZWrrpNtyDLHqhQeY86KXhFf6HESoFRpgbnw1EaE3i7dhRq12huw4fYUFuDZlWkey9vxMQQ2rCYjjsQgwaolkKfYTEmAvy1sv57kn8gkYPZWYgl7kAeLYCBBSBAgpAoRU8wCXdpaqDcHS/5edcKzmATq+2I6/FEfFEgwpAoQUAUKKACElDzB6I8Iu10tIgL3sLHs5zz2x+FbcbSpFvPhO08/lXNS/dPIlGMcWFqD6I/HqrwRgntUEbBWhy3KHZ6EBKr4iqfgqKPKFT8DcCF8NMfc5iE9LsgRvuXXG1hC3HEN8ehZvw6yZC+oWD9d2/ZNtQtS3V2P6eZBOwDGCyElGeF5sblIeESHx+bF5H1B9bxho2EzAKf5OyHFYBjjFX0raN/sAU6I+QYO2ug0Q+2CzCcExESCkhuv5clKfBI7p1h4TEFIECCkChBQBQuoeIBsRRBubYwJC6itApiCiTFsbUg8ALTw29rQEEyFamWtr9hqQCFFbqqnkJoQIUctSS1mR8ZEtlMgZYsVTjigxVbpifgQAAP//vNT9RQaOiC4AAAAASUVORK5CYII=';

/** Máy chủ giả đứng sau đúng lớp API thật, để đường dẫn và kiểu dữ liệu được chạy qua. */
function fakeServer(): FeatureRequest {
  const polls = new Map<string, number>();
  let nextShare = 1;
  let logo: WatermarkLogoInfo | null = {
    width: 160, height: 80, byteSize: Math.floor((DEMO_LOGO_PNG.length * 3) / 4),
    sha256: 'demo-logo', updatedAt: new Date().toISOString(), pngBase64: DEMO_LOGO_PNG,
  };
  const shares: ShareSummary[] = [
    { id: 'old', title: 'Bản nháp tuần trước', expiresAt: new Date(Date.now() - 864e5).toISOString() },
    {
      id: 'live', title: 'Minh & Lan — chọn ảnh album', url: 'https://example.test/g/9mPq2vT7xK4cN8sW1zR5',
      hasPassword: true, photoCount: 48, favouriteCount: 4,
      commentCount: 1, hasLogo: true, selection: { limit: 8 },
      submission: { id: 'sub-2', name: 'Lan', submittedAt: '2026-08-23T10:00:00Z', count: 6 },
      watermarkLogo: { position: 'bottom-left', scale: 0.22, opacity: 0.85, sha256: 'demo-logo' },
      expiresAt: new Date(Date.now() + 5.5 * 864e5).toISOString(),
    },
  ];
  const photo = (i: number) => ({ imageId: `img-${i}`, filename: SHOTS[i]?.filename ?? `DSC_${i}.NEF` });
  const submissions: Submission[] = [
    {
      id: 'sub-2', name: 'Lan', note: 'Em chọn đủ ảnh cho album rồi ạ.\nTấm đầu làm bìa giúp em nhé!',
      submittedAt: '2026-08-23T10:00:00Z', photos: [...[0, 1, 2, 4, 5].map(photo), { imageId: 'da-xoa', filename: 'DSC_4099.NEF' }],
    },
    { id: 'sub-1', name: 'Minh', note: '', submittedAt: '2026-08-22T09:00:00Z', reopenedAt: '2026-08-22T20:00:00Z', photos: [1, 3].map(photo) },
  ];
  const notFound = () => {
    throw Object.assign(new Error('không tìm thấy'), { name: 'ApiError', code: 'not_found', status: 404 });
  };
  const handle = async (method: string, path: string, body?: unknown): Promise<unknown> => {
    await wait(120);
    if (path === '/v1/leak-trace') {
      const imageBase64 = String((body as { imageBase64?: string } | undefined)?.imageBase64 ?? '');
      if (!imageBase64) {
        throw Object.assign(new Error('thiếu imageBase64'), { name: 'ApiError', code: 'invalid_input', status: 400 });
      }
      return {
        found: true,
        share: {
          id: shares[1]!.id, sessionId: 's1', title: 'Minh & Lan — chọn ảnh album', status: 'active',
          expiresAt: shares[1]!.expiresAt ?? new Date().toISOString(),
        },
      };
    }
    if (path === '/v1/me/watermark-logo') {
      if (method === 'GET') {
        if (!logo) notFound();
        return logo;
      }
      if (method === 'PUT') {
        const pngBase64 = String((body as { pngBase64?: string } | undefined)?.pngBase64 ?? '');
        // Đọc IHDR của PNG để số liệu xem trước khớp ảnh thật người dùng chọn.
        let width = 0;
        let height = 0;
        try {
          const raw = atob(pngBase64);
          const dv = new DataView(Uint8Array.from(raw, c => c.charCodeAt(0)).buffer);
          if (raw.length >= 24) {
            width = dv.getUint32(16);
            height = dv.getUint32(20);
          }
        } catch {
          // base64 hỏng: máy chủ giả vẫn trả lỗi rỗng để UI hiện như ảnh không đọc được.
        }
        if (!width || !height) throw Object.assign(new Error('logo phải là ảnh PNG hợp lệ'), { name: 'ApiError', code: 'invalid_input', status: 400 });
        logo = {
          width, height, byteSize: Math.floor((pngBase64.length * 3) / 4),
          sha256: `demo-${pngBase64.length}`, updatedAt: new Date().toISOString(), pngBase64,
        };
        return logo;
      }
      if (method === 'DELETE') {
        logo = null;
        return undefined;
      }
    }
    if (path.endsWith('/export')) return { jobIds: SHOTS.slice(0, 6).map((_, i) => `job-${i}`), count: 6, skipped: 5 };
    if (path.startsWith('/v1/jobs/')) {
      const id = path.slice('/v1/jobs/'.length);
      const n = (polls.get(id) ?? 0) + 1;
      polls.set(id, n);
      const i = Number(id.split('-')[1]);
      const status = n < i ? 'queued' : n < i + 2 ? 'running' : i === 3 ? 'failed' : 'done';
      return { id, kind: 'export', status, imageId: `img-${i}`, error: status === 'failed' ? 'file NEF này không có ảnh JPEG nhúng dùng được' : undefined };
    }
    if (path.endsWith('/feedback')) {
      return {
        favourites: [{ imageId: 'img-2', count: 1 }, { imageId: 'img-0', count: 3 }],
        comments: [{ imageId: 'img-0', author: 'Lan', text: 'Tấm này làm ảnh bìa nhé anh!', createdAt: '2026-08-23T10:00:00Z' }],
      };
    }
    if (path.endsWith('/submissions')) return { submissions: path.includes('/live/') ? submissions : [] };
    if (path.endsWith('/reopen')) {
      submissions[0]!.reopenedAt = new Date().toISOString();
      delete shares.find(x => x.id === 'live')?.submission;
      return undefined;
    }
    if (method === 'DELETE') {
      shares.splice(shares.findIndex(s => path.endsWith(s.id)), 1);
      return undefined;
    }
    if (method === 'POST') {
      const o = (body ?? {}) as CreateShareOptions;
      const share: ShareSummary = {
        id: `s${nextShare++}`, title: o.title || 'Link mới',
        expiresAt: new Date(Date.now() + (o.expiresInDays ?? 7) * 864e5 + 1e3).toISOString(),
        hasPassword: !!o.password, graded: o.graded, watermark: o.watermark, allowDownload: o.allowDownload,
        selection: o.selection,
        photoCount: 12, favouriteCount: 0, commentCount: 0,
        hasLogo: !!o.watermarkLogo,
        watermarkLogo: o.watermarkLogo ? { ...o.watermarkLogo, sha256: logo?.sha256 ?? 'demo' } : undefined,
      };
      shares.unshift(share);
      return { ...share, token: 'x', url: 'https://example.test/g/9mPq2vT7xK4cN8sW1zR5' };
    }
    return { shares: [...shares] };
  };
  return handle as FeatureRequest;
}

function initialEdits(): Map<string, EditRecord> {
  return new Map(
    SHOTS.map(s => [s.id, {
      imageId: s.id, presetId: '', overrides: {}, rating: s.rating, flagged: s.flagged,
      rejected: s.rejected, revision: 1, updatedAt: '',
    }]),
  );
}

type Tab = 'adjust' | 'compare' | 'cull' | 'suggest' | 'share' | 'export';
const TABS: { value: Tab; label: string }[] = [
  { value: 'adjust', label: 'Chỉnh' },
  { value: 'compare', label: 'So sánh' },
  { value: 'cull', label: 'Chọn lọc' },
  { value: 'suggest', label: 'Gợi ý' },
  { value: 'share', label: 'Chia sẻ' },
  { value: 'export', label: 'Xuất' },
];

function Demo() {
  const [tab, setTab] = useState<Tab>(() => (location.hash.slice(1) as Tab) || 'adjust');
  useEffect(() => {
    const on = () => setTab((location.hash.slice(1) as Tab) || 'adjust');
    window.addEventListener('hashchange', on);
    return () => window.removeEventListener('hashchange', on);
  }, []);

  const [edits, setEdits] = useState(initialEdits);
  const [look, setLook] = useState<Look | null>(null);
  const [undoPlan, setUndoPlan] = useState<sel.PlannedEdit[] | null>(null);
  const api = useMemo(() => createFeaturesApi(fakeServer()), []);

  const apply = (plan: sel.PlannedEdit[]) => {
    setEdits(prev => {
      const next = new Map(prev);
      for (const p of plan) next.set(p.imageId, { ...prev.get(p.imageId)!, ...p.after });
      return next;
    });
  };
  const applyBatch = (plan: sel.PlannedEdit[]) => {
    if (plan.length === 0) return;
    apply(plan);
    setUndoPlan(sel.invertPlan(plan));
  };

  const items = SHOTS.map(s => {
    const e = edits.get(s.id)!;
    return { ...s, rating: e.rating, flagged: e.flagged, rejected: e.rejected };
  });

  return (
    <View style={s.fill}>
      <View style={s.tabs}>
        <ChipGroup label="Tính năng" scroll options={TABS} value={tab} onChange={t => { location.hash = t; }} />
      </View>
      {tab === 'adjust' ? (
        <AdjustDemo
          edit={edits.get('img-0')!}
          onSave={a => apply([{ imageId: 'img-0', before: sel.toRequest(edits.get('img-0')), after: { ...sel.toRequest(edits.get('img-0')), overrides: { ...a } } }])}
          look={look}
          onCopy={a => setLook(copyLook({ presetId: 'warm', overrides: { ...a } }))}
        />
      ) : null}
      {tab === 'compare' ? <CompareDemo /> : null}
      {tab === 'cull' ? (
        <CullDemo
          items={items}
          edits={edits}
          look={look}
          onPlan={applyBatch}
          onUndo={undoPlan ? () => { apply(undoPlan); setUndoPlan(null); } : undefined}
        />
      ) : null}
      {tab === 'suggest' ? (
        <SuggestionPanel
          report={REPORT}
          shotOf={id => items.find(i => i.id === id)}
          onAnalyze={() => {}}
          onAction={(ids, action) => applyBatch(sel.planCull(ids, edits, action))}
        />
      ) : null}
      {tab === 'share' ? <ShareDemo api={api} /> : null}
      {tab === 'export' ? <ExportDemo api={api} items={items} /> : null}
    </View>
  );
}

function AdjustDemo({ edit, onSave, look, onCopy }: {
  edit: EditRecord;
  onSave: (a: Adjustments) => void;
  look: Look | null;
  onCopy: (a: Adjustments) => void;
}) {
  const [h, setH] = useState(() => history.createHistory<Adjustments>(sanitize(edit.overrides)));
  const a = h.present;
  const width = window.innerWidth;
  // Xấp xỉ thô bằng CSS để thấy slider có tác dụng; màu thật do shader quyết định.
  const filter = `brightness(${2 ** a.exposure}) contrast(${1 + a.contrast * 0.6}) saturate(${1 + a.saturation})`;
  return (
    <View style={s.fill}>
      <GradedImage uri={shotOf('img-0')!.uri} preset={{ id: 'x', name: 'x', webFilter: filter }} width={width} height={260} />
      <AdjustPanel
        value={a}
        onChange={(next, gesture) => setH(prev => history.change(prev, next, gesture))}
        onCommit={() => { setH(prev => history.endGesture(prev)); onSave(a); }}
        canUndo={history.canUndo(h)}
        canRedo={history.canRedo(h)}
        onUndo={() => setH(history.undo)}
        onRedo={() => setH(history.redo)}
        onCopy={() => onCopy(a)}
        onSavePreset={async () => {}}
        onPaste={look ? () => setH(prev => history.change(prev, look.adjustments)) : undefined}
      />
    </View>
  );
}

function CompareDemo() {
  const [mode, setMode] = useState<'split' | 'hold'>('split');
  const width = window.innerWidth;
  const uri = shotOf('img-1')!.uri;
  const common = { uri, width, height: 520, showApproximationBadge: false };
  return (
    <View style={s.fill}>
      <CompareView
        mode={mode}
        width={width}
        height={520}
        before={<GradedImage {...common} />}
        after={<GradedImage {...common} preset={PRESETS[1]} />}
      />
      <View style={s.pad}>
        <ChipGroup
          label="Cách so sánh"
          value={mode}
          onChange={setMode}
          options={[{ value: 'split', label: 'Vạch kéo' }, { value: 'hold', label: 'Giữ để xem gốc' }]}
        />
      </View>
    </View>
  );
}

function CullDemo({ items, edits, look, onPlan, onUndo }: {
  items: ReturnType<typeof demoShots>;
  edits: Map<string, EditRecord>;
  look: Look | null;
  onPlan: (p: sel.PlannedEdit[]) => void;
  onUndo?: () => void;
}) {
  const [filter, setFilter] = useState(DEFAULT_FILTER);
  const [selection, setSelection] = useState(sel.EMPTY_SELECTION);
  const [current, setCurrent] = useState<string | null>('img-0');
  const visible = applyFilter(items, filter);
  const order = visible.map(i => i.id);
  const picked = sel.prune(selection, order);
  const size = (window.innerWidth - 4) / 3;
  const pos = current ? position(order, current) : { index: 0, total: order.length };

  const cullCurrent = (action: sel.CullAction) => {
    if (!current) return;
    const plan = sel.planCull([current], edits, action);
    const after = items.map(i => {
      const p = plan.find(x => x.imageId === i.id);
      return p ? { ...i, ...p.after } : i;
    });
    onPlan(plan);
    setCurrent(afterCull(order, applyFilter(after, filter).map(i => i.id), current, action, true));
  };

  return (
    <View style={s.fill}>
      <FilterBar
        filter={filter}
        counts={countByShow(items, filter.minRating, filter)}
        tags={tagCounts(items)}
        onChange={setFilter}
      />
      <View style={s.nav}>
        <IconButton icon="‹" label="Ảnh trước" onPress={() => setCurrent(c => (c && previousId(order, c)) || c)} />
        <Text style={s.navText} testID="position">{`${current ?? '—'} · ${pos.index}/${pos.total}`}</Text>
        <IconButton icon="⚑" label="Gắn cờ và sang ảnh kế" onPress={() => cullCurrent({ type: 'flag', value: true })} />
        <IconButton icon="✕" label="Loại và sang ảnh kế" onPress={() => cullCurrent({ type: 'reject', value: true })} />
        <IconButton icon="›" label="Ảnh kế" onPress={() => setCurrent(c => (c && nextId(order, c)) || c)} />
      </View>
      <ScrollView style={s.fill} contentContainerStyle={s.grid}>
        {visible.map(i => (
          <Pressable
            key={i.id}
            role="checkbox"
            aria-checked={picked.ids.has(i.id)}
            aria-label={i.filename}
            onPress={() => setSelection(sel.toggle(picked, i.id))}
            onLongPress={() => setSelection(sel.selectRange(picked, order, i.id))}
            style={i.rejected && s.dim}
          >
            <GradedImage uri={i.uri} width={size} height={size} showApproximationBadge={false} />
            {picked.ids.has(i.id) ? <View style={s.picked} pointerEvents="none" /> : null}
            <Text style={s.mark}>{`${i.flagged ? '⚑ ' : ''}${'★'.repeat(i.rating)}`}</Text>
          </Pressable>
        ))}
      </ScrollView>
      <SelectionBar
        count={picked.ids.size}
        total={order.length}
        {...sel.selectionState(picked.ids, edits)}
        onAction={action => onPlan(sel.planCull(picked.ids, edits, action))}
        onSelectAll={() => setSelection(sel.selectAll(order))}
        onDone={() => setSelection(sel.EMPTY_SELECTION)}
        onPasteLook={look ? () => onPlan(planPaste(look, picked.ids, edits)) : undefined}
        onExport={() => { location.hash = 'export'; }}
        onUndo={onUndo}
      />
    </View>
  );
}

type Api = ReturnType<typeof createFeaturesApi>;

function ShareDemo({ api }: { api: Api }) {
  const [shares, setShares] = useState<Awaited<ReturnType<Api['listShares']>>>([]);
  const [logo, setLogo] = useState<WatermarkLogoInfo | null>(null);
  const [logoLoaded, setLogoLoaded] = useState(false);
  const [logoError, setLogoError] = useState<string | null>(null);
  const leakTrace = useMemo(
    () => new LeakTraceController(api.verifyLeak, tracePicker ?? (async () => null)),
    [api],
  );
  const leakTraceState = useObservable(leakTrace, leakTrace.getSnapshot());
  const reload = async () => setShares(await api.listShares('s1'));
  useEffect(() => {
    void reload();
    api
      .getWatermarkLogo()
      .then(setLogo)
      .catch(() => setLogoError('Không tải được logo.'))
      .finally(() => setLogoLoaded(true));
  }, [api]);
  return (
    <SharePanel
      shares={shares}
      defaultTitle="Minh & Lan — Tiệc cưới"
      onCreate={async o => { const r = await api.createShare('s1', o); await reload(); return r; }}
      onCopy={() => {}}
      onRevoke={async id => { await api.revokeShare(id); await reload(); }}
      onLoadFeedback={api.getFeedback}
      shotOf={shotOf}
      onFlagPicks={() => {}}
      submissions={{
        load: api.listSubmissions,
        reopen: async (shareId, id) => { await api.reopenSubmission(shareId, id); await reload(); },
        onShowInGrid: () => {},
        onExport: () => {},
      }}
      logo={logo}
      logoLoading={!logoLoaded}
      logoError={logoError}
      onUploadLogo={async pngBase64 => {
        const info = await api.putWatermarkLogo(pngBase64);
        setLogo(info);
        return info;
      }}
      onRemoveLogo={async () => {
        await api.deleteWatermarkLogo();
        setLogo(null);
      }}
      leakTrace={{
        state: leakTraceState,
        canPick: !!tracePicker,
        onRun: () => void leakTrace.run(),
      }}
    />
  );
}

function ExportDemo({ api, items }: { api: Api; items: ReturnType<typeof demoShots> }) {
  const [jobs, setJobs] = useState<TrackedJob[] | null>(null);
  const [skipped, setSkipped] = useState(0);
  const [outcome, setOutcome] = useState<PollOutcome | null>(null);
  const abort = useRef<AbortController | null>(null);
  useEffect(() => () => abort.current?.abort(), []);

  const track = async (ids: string[]) => {
    abort.current?.abort();
    const ctl = new AbortController();
    abort.current = ctl;
    setOutcome(null);
    const res = await pollJobs(api.getJob, ids, { signal: ctl.signal, onUpdate: setJobs, initialDelayMs: 300 });
    setOutcome(res.outcome);
  };

  return (
    <ExportPanel
      scope="session"
      countFor={f => items.filter(i => !i.rejected && i.rating >= f.minRating && (!f.flaggedOnly || i.flagged)).length}
      jobs={jobs}
      skipped={skipped}
      outcome={outcome}
      onStart={async o => {
        const { jobIds, skipped: n } = await api.exportSession('s1', o);
        setSkipped(n);
        setJobs(jobIds.map(id => ({ id, status: 'queued' })));
        void track(jobIds);
      }}
      onStopTracking={() => abort.current?.abort()}
      onResume={() => void track(jobs?.map(j => j.id) ?? [])}
      onOpenResult={() => {}}
      onSaveResult={async () => {}}
      device={{ save: async () => {}, upload: async () => {} }}
      sidecars={{ count: 8, save: async () => {} }}
      contactSheet={{ total: items.length, save: async () => {} }}
      nameOf={id => shotOf(id)?.filename}
    />
  );
}

const s = StyleSheet.create({
  fill: { flex: 1, backgroundColor: colors.background },
  tabs: { padding: spacing.sm, borderBottomWidth: 1, borderBottomColor: colors.border },
  pad: { padding: spacing.lg },
  nav: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm, paddingHorizontal: spacing.lg, paddingBottom: spacing.sm },
  navText: { ...typography.mono, flex: 1, textAlign: 'center' },
  grid: { flexDirection: 'row', flexWrap: 'wrap', gap: 2 },
  dim: { opacity: 0.35 },
  picked: { ...StyleSheet.absoluteFillObject, borderWidth: 3, borderColor: colors.accent },
  mark: { position: 'absolute', left: 6, bottom: 4, fontSize: 11, color: colors.warning },
});

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Demo />
  </StrictMode>,
);
