import { t } from '../i18n';
import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import {
  LayoutChangeEvent,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
  useWindowDimensions,
} from 'react-native';
import { GradedImage } from '../color/GradedImage';
import { NEUTRAL_CROP, type Crop } from '../color/crop';
import { AdjustPanel } from '../features/adjust/AdjustPanel';
import { CropOverlay } from '../features/crop/CropOverlay';
import { CropPanel } from '../features/crop/CropPanel';
import { copyLook, type Look as CopiedLook } from '../features/adjust/clipboard';
import { UseForNewShots, type SetNewShotsLook } from '../features/adjust/NewShotsLook';
import { canRedo, canUndo } from '../features/adjust/history';
import { CompareView } from '../features/compare/CompareView';
import type { CullAction } from '../features/cull/selection';
import { EditHistorySheet, type PhotoHistory } from '../features/history/EditHistorySheet';
import { TagEditor } from '../features/tags/TagEditor';
import { ChipGroup, IconButton } from '../features/widgets';
import { NEUTRAL, type Adjustments } from '../color/adjust';
import type { PhotoLook } from '../state/look';
import { LookEditor } from '../state/lookEditor';
import { basicAdjustments, matchesBasic } from '../state/presets';
import { Slider } from '../ui/Slider';
import { Notice, Pill } from '../ui/components';
import { colors, radius, spacing, typography, HIT_SIZE } from '../ui/theme';
import { exifLine, type PresetView, type ShotView } from './types';

type Tab = 'preset' | 'adjust' | 'compare';

const TABS: readonly { value: Tab; label: string }[] = [
  { value: 'preset', label: 'Preset' },
  { value: 'adjust', get label() { return t('adjust_color'); } },
  { value: 'compare', get label() { return t('compare'); } },
];

/**
 * Màn hình xem và chỉnh một ảnh. Đây là nơi giá trị của sản phẩm nằm.
 *
 * Ba quyết định bố cục, đều có lý do:
 *
 * 1. Ảnh chiếm phần lớn màn hình và nằm trên nền trung tính tối. Mọi thứ khác là
 *    chrome, và chrome cạnh tranh với việc đánh giá màu.
 *
 * 2. Dải preset nằm NGANG ngay dưới ảnh, không giấu trong menu. So sánh các look
 *    cạnh nhau là thao tác chính ở màn hình này, không phải thao tác phụ.
 *
 * 3. Nút cull (sao, cờ, loại) ở cạnh dưới, trong tầm ngón cái. Người dùng lướt
 *    hàng trăm ảnh bằng một tay trong lúc tay kia cầm máy.
 *
 * Chỉ MỘT bảng công cụ mở mỗi lúc, và chạm lại tab đang mở thì gập nó đi: xếp chồng
 * preset, chín thanh trượt và so sánh lên nhau thì ảnh chỉ còn là một dải hẹp.
 */
export function PhotoScreen({
  shot,
  presets,
  look,
  presetMissing,
  onLookChange,
  newShotsLook = null,
  onSetNewShotsLook,
  copied,
  onCopyLook,
  onManagePresets,
  onSavePreset,
  error,
  onDismissError,
  onCull,
  onTagsChange,
  position,
  onPrevious,
  onNext,
  autoAdvance,
  onAutoAdvanceChange,
  onExport,
  onBack,
  onClientMode,
  history = null,
  readOnly = false,
}: {
  shot: ShotView;
  presets: PresetView[];
  /** Màu đang hiệu lực, đã tính cả màu của buổi chụp lúc ảnh tới. */
  look: PhotoLook;
  /** Preset của ảnh đã bị xoá. Id vẫn được giữ, chỉ là không còn gì để áp. */
  presetMissing?: boolean;
  /** Bắn khi người dùng CHỐT màu, không phải ở mỗi khung hình lúc kéo. Mang theo id
   *  vì màn hình có thể đã sang ảnh khác. */
  onLookChange: (shotId: string, look: PhotoLook) => void;
  /** Màu đang đặt cho ảnh chụp tiếp; null là không đặt. */
  newShotsLook?: PhotoLook | null;
  onSetNewShotsLook?: SetNewShotsLook;
  /** Look đã chép, dùng chung với lưới ảnh. */
  copied?: CopiedLook | null;
  onCopyLook?: (look: CopiedLook) => void;
  onManagePresets?: () => void;
  /** Lưu chỉnh màu của ảnh này thành preset. Ném lỗi khi hỏng. */
  onSavePreset?: (name: string, a: Adjustments) => Promise<unknown>;
  /** Lỗi lưu gần nhất. Điểm trên màn hình đã được hoàn tác khi dòng này hiện. */
  error?: string | null;
  onDismissError?: () => void;
  onCull?: (action: CullAction) => void;
  /** Đổi thẻ của ảnh đang mở. Vắng thì ẩn hàng thẻ. */
  onTagsChange?: (tags: string[]) => void;
  position?: { index: number; total: number };
  /** Bỏ trống ở đầu / cuối danh sách. */
  onPrevious?: () => void;
  onNext?: () => void;
  autoAdvance?: boolean;
  onAutoAdvanceChange?: (on: boolean) => void;
  onExport?: () => void;
  onBack: () => void;
  onClientMode: () => void;
  /** Lịch sử chỉnh sửa trên máy chủ. Vắng hoặc `available: false` thì không hiện nút. */
  history?: PhotoHistory | null;
  /** Thành viên chỉ xem: chỉ xem ảnh và lật ảnh, không có công cụ sửa. */
  readOnly?: boolean;
}) {
  const { height: windowHeight } = useWindowDimensions();
  const [tab, setTab] = useState<Tab | null>('preset');
  const [compareMode, setCompareMode] = useState<'split' | 'hold'>('split');
  const [historyOpen, setHistoryOpen] = useState(false);
  const [cropMode, setCropMode] = useState(false);
  // Kích thước ảnh đã xoay đúng chiều, do GradedImage báo khi nạp xong; khung
  // cắt chuẩn hoá theo ảnh nên tay nắm cần nó để nằm đúng chỗ.
  const [nat, setNat] = useState<{ w: number; h: number } | null>(null);
  const cropEntry = useRef<Crop | null>(null);
  const onImageSize = useCallback((w: number, h: number) => {
    setNat(prev => (prev && prev.w === w && prev.h === h ? prev : { w, h }));
  }, []);
  // Sang ảnh khác thì đóng bảng lịch sử và thoát chế độ cắt: trạng thái đang mở
  // là của ảnh trước.
  useEffect(() => {
    setHistoryOpen(false);
    setNat(null);
    setCropMode(false);
    cropEntry.current = null;
  }, [shot.id]);

  // Giữ một bộ chỉnh cho mỗi ảnh: sang ảnh kế rồi quay lại vẫn hoàn tác được.
  const editors = useRef(new Map<string, LookEditor>());
  const save = useRef(onLookChange);
  save.current = onLookChange;
  let editor = editors.current.get(shot.id);
  if (!editor) {
    const id = shot.id;
    editor = new LookEditor(look, next => save.current(id, next));
    editors.current.set(id, editor);
  }
  const edit = useSyncExternalStore(editor.subscribe, editor.getSnapshot, editor.getSnapshot);
  const current = edit.present;
  const { presetId: _preset, crop, ...adjustments } = current;

  const enterCrop = () => {
    editor.commit();
    cropEntry.current = crop;
    setCropMode(true);
  };
  const applyCrop = () => {
    editor.commit();
    cropEntry.current = null;
    setCropMode(false);
  };
  // Huỷ là trả khung về đúng lúc bắt đầu sửa; nó cũng là một bước hoàn tác được.
  const cancelCrop = () => {
    const entry = cropEntry.current;
    if (entry) {
      editor.change({ crop: entry }, null);
      editor.commit();
    }
    cropEntry.current = null;
    setCropMode(false);
  };
  const resetCrop = () => {
    editor.change({ crop: { ...NEUTRAL_CROP } }, null);
    editor.commit();
  };
  const changeCrop = (next: Crop, gesture: string | null) => editor.change({ crop: next }, gesture);
  const commitCrop = () => editor.commit();

  // Layout effect chứ không phải effect thường: phải nhận bản mới trước khi người
  // dùng kịp thao tác tiếp, nếu không bản cũ về muộn sẽ kéo lùi thay đổi của họ.
  const lookKey = JSON.stringify(look);
  useLayoutEffect(() => editor.receive(look), [editor, lookKey]);

  // Đo vùng ảnh thay vì tính từ chiều rộng cửa sổ.
  //
  // Cách cũ (chiều cao = 0.68 × chiều rộng) cho ra một tấm ảnh nhỏ giữa màn hình
  // với khoảng trống chết bên dưới trên máy màn hình dài. Ảnh LÀ nội dung của màn
  // hình này, nên nó phải lấy hết phần còn lại — và phần còn lại chỉ biết được
  // sau khi đo, vì chiều cao khối điều khiển thay đổi theo cỡ chữ của hệ thống.
  const [imgBox, setImgBox] = useState({ width: 0, height: 0 });
  const onImgLayout = (e: LayoutChangeEvent) => {
    const { width, height } = e.nativeEvent.layout;
    setImgBox({ width: Math.round(width), height: Math.round(height) });
  };

  // Sao và cờ đọc thẳng từ `shot`, không giữ bản sao: tầng đồng bộ đã cập nhật
  // lạc quan, và một bản sao ở đây sẽ không thấy lượt hoàn tác khi lưu hỏng.
  const { rating, flagged, rejected } = shot;

  const exif = exifLine(shot);

  const preset = presets.find(p => p.id === current.presetId) ?? presets[0];
  const hasPreset = preset !== undefined && preset !== presets[0] && !preset.basic;
  // Chỉ đúng khi ảnh vẫn đang mang preset đã xoá, chưa vừa đổi sang cái khác.
  const orphaned = !!presetMissing && current.presetId === look.presetId;
  const panelHeight = Math.min(250, Math.round(windowHeight * 0.3));

  const frame = { uri: shot.uri, width: imgBox.width, height: imgBox.height };
  const graded = (
    <GradedImage
      {...frame}
      imageId={shot.id}
      preset={preset}
      amount={current.amount}
      adjustments={adjustments}
      crop={crop}
      cropFrame={cropMode}
      onImageSize={onImageSize}
    />
  );

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.iconBtn} accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <View style={s.headerMain}>
          <Text style={s.filename} numberOfLines={1}>
            {shot.filename}
            {position && position.index > 0 ? (
              <Text style={s.position}>{`  ${position.index}/${position.total}`}</Text>
            ) : null}
          </Text>
          {exif ? <Text style={s.exif} numberOfLines={1}>{exif}</Text> : null}
        </View>
        {!readOnly && history?.available ? (
          <Pressable
            onPress={() => {
              const next = !historyOpen;
              setHistoryOpen(next);
              if (next) history.onOpen();
            }}
            style={s.historyBtn}
            role="button"
            aria-expanded={historyOpen}
            aria-label={t('edit_history')}
          >
            <Text style={[s.historyText, historyOpen && s.historyTextOn]}>{t('history')}</Text>
          </Pressable>
        ) : null}
        {!readOnly ? (
          <Pressable
            onPress={() => (cropMode ? applyCrop() : enterCrop())}
            style={[s.iconBtn, cropMode && s.iconBtnOn]}
            accessibilityRole="button"
            accessibilityLabel={cropMode ? t('done_cropping_and_rotating') : t('crop_and_rotate')}
            aria-pressed={cropMode}
          >
            <Text style={[s.icon, cropMode && s.iconOn]}>✂</Text>
          </Pressable>
        ) : null}
        {onExport && !readOnly ? (
          <Pressable onPress={onExport} style={s.iconBtn} accessibilityRole="button" accessibilityLabel={t('export_this_photo')}>
            <Text style={s.icon}>⤓</Text>
          </Pressable>
        ) : null}
        <Pressable onPress={onClientMode} style={s.iconBtn} accessibilityLabel={t('guest_view_mode')}>
          <Text style={s.icon}>⛶</Text>
        </Pressable>
      </View>

      <View style={s.imgBox} onLayout={onImgLayout}>
        {imgBox.width === 0 ? null : !cropMode && tab === 'compare' ? (
          <CompareView
            // Đổi ảnh thì vạch về giữa: vạch để lệch hẳn một bên của ảnh trước trông
            // như ảnh này chưa hề được chỉnh.
            key={shot.id}
            mode={compareMode}
            width={imgBox.width}
            height={imgBox.height}
            before={<GradedImage {...frame} imageId={shot.id} crop={crop} showApproximationBadge={false} />}
            after={graded}
          />
        ) : (
          graded
        )}

        {cropMode && nat && imgBox.width > 0 ? (
          <CropOverlay
            crop={crop}
            nat={nat}
            box={{ width: imgBox.width, height: imgBox.height }}
            onChange={changeCrop}
            onCommit={commitCrop}
          />
        ) : null}

        {!cropMode && tab !== 'compare' && onPrevious ? (
          <Pressable
            onPress={onPrevious}
            style={[s.step, { left: 0 }]}
            accessibilityRole="button"
            accessibilityLabel={t('previous_photo')}
          >
            <Text style={s.stepText}>‹</Text>
          </Pressable>
        ) : null}
        {!cropMode && tab !== 'compare' && onNext ? (
          <Pressable
            onPress={onNext}
            style={[s.step, { right: 0 }]}
            accessibilityRole="button"
            accessibilityLabel={t('next_photo')}
          >
            <Text style={s.stepText}>›</Text>
          </Pressable>
        ) : null}

        {/* Nhãn trạng thái nằm ĐÈ lên ảnh thay vì chiếm một hàng riêng: mỗi hàng
            chrome là một phần chiều cao lấy đi của ảnh. Trong chế độ cắt thì ẩn
            để khung cắt không bị che. */}
        <View style={[s.badges, cropMode && s.hidden]} pointerEvents="none">
        {/* Trạng thái lưu trữ hiện ngay trên ảnh. "RAW trên thẻ" là trạng thái
            BÌNH THƯỜNG với phần lớn ảnh — nói rõ để người dùng không tưởng là
            đồng bộ hỏng. Xem docs/adr/0001-capture-strategy.md. */}
          <Pill
            label={shot.originalUploaded ? t('raw_uploaded_to_server') : t('raw_on_card')}
            tone={shot.originalUploaded ? 'success' : 'warning'}
            dot
          />
          {shot.time ? <Pill label={shot.time} /> : null}
        </View>
      </View>

      <View style={s.controls}>
        {error ? (
          <View style={s.errorRow}>
            <View style={s.grow}>
              <Notice tone="danger">{error}</Notice>
            </View>
            {onDismissError ? <IconButton icon="✕" label={t('dismiss_error_notice')} onPress={onDismissError} /> : null}
          </View>
        ) : null}

        {readOnly ? null : cropMode ? (
          <View style={s.cropPanel}>
            <CropPanel
              value={crop}
              nat={nat}
              onChange={changeCrop}
              onCommit={commitCrop}
              onReset={resetCrop}
              onCancel={cancelCrop}
              onApply={applyCrop}
            />
          </View>
        ) : (
        <>
        <View style={s.tabs}>
          {TABS.map(x => {
            const open = x.value === tab;
            return (
              <Pressable
                key={x.value}
                onPress={() => setTab(open ? null : x.value)}
                role="button"
                aria-expanded={open}
                aria-label={x.label}
                style={[s.tab, open && s.tabOn]}
              >
                <Text style={[s.tabText, open && s.tabTextOn]}>{x.label}</Text>
              </Pressable>
            );
          })}
          <View style={s.grow} />
          <IconButton icon="↶" label={t('undo')} onPress={() => editor.undo()} disabled={!canUndo(edit)} />
          <IconButton icon="↷" label={t('redo')} onPress={() => editor.redo()} disabled={!canRedo(edit)} />
        </View>

        {tab === 'preset' ? (
          <>
            {orphaned ? (
              <Notice>
                {t('this_photo_s_preset_was_deleted_so_it_is_showing')}</Notice>
            ) : null}
            {/* Bọc trong View có overflow hidden: ScrollView ngang mà không bị kẹp
                sẽ kéo giãn chiều rộng của cha, và mọi thứ căn theo mép phải (nút
                chế độ khách, nút cull) bị đẩy ra ngoài khung. */}
            <View style={s.stripClip}>
              <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.strip}>
                {presets.map(p => {
                  // So với id đã lưu, không với preset đang vẽ: trong lúc danh sách chưa
                  // về, đừng tô sáng "Gốc" như thể người dùng đã chọn nó.
                  // Preset tự lưu chỉ sáng khi thanh trượt còn đúng giá trị của nó.
                  const { basic } = p;
                  const active = basic ? matchesBasic(adjustments, basic, p) : p.id === current.presetId;
                  return (
                    <Pressable
                      key={p.id}
                      onPress={() => editor.apply(basic ? basicAdjustments(basic, p) : { presetId: p.id })}
                      accessibilityRole="button"
                      accessibilityLabel={`Preset ${p.name}`}
                      style={s.chipWrap}
                    >
                      <View style={[s.chipImg, active && s.chipImgActive]}>
                        <GradedImage
                          uri={shot.uri}
                          imageId={shot.id}
                          preset={basic ? preset : p}
                          amount={basic ? current.amount : 1}
                          adjustments={basic ? { ...NEUTRAL, ...basicAdjustments(basic, p) } : adjustments}
                          crop={crop}
                          width={62}
                          height={62}
                          showApproximationBadge={false}
                        />
                      </View>
                      <Text style={[s.chipLabel, active && s.chipLabelActive]} numberOfLines={1}>
                        {p.name}
                      </Text>
                    </Pressable>
                  );
                })}
              </ScrollView>
            </View>

            <View style={s.presetFoot}>
              {hasPreset ? (
                <View style={s.grow}>
                  <Slider
                    label={t('strength')}
                    value={current.amount}
                    onChange={v => editor.change({ amount: v }, 'amount')}
                    onCommit={v => {
                      editor.change({ amount: v }, 'amount');
                      editor.commit();
                    }}
                  />
                </View>
              ) : (
                <View style={s.grow} />
              )}
              {onManagePresets ? (
                <Pressable onPress={onManagePresets} style={s.manage} accessibilityRole="button">
                  <Text style={s.link}>{t('import_manage')}</Text>
                </Pressable>
              ) : null}
            </View>
          </>
        ) : null}

        {tab === 'adjust' ? (
          <View style={[s.adjust, { height: panelHeight }]}>
            <AdjustPanel
              value={adjustments}
              hasPreset={hasPreset}
              onChange={(next, gesture) => editor.change(next, gesture)}
              onCommit={() => editor.commit()}
              onSavePreset={onSavePreset ? name => onSavePreset(name, adjustments) : undefined}
              onCopy={
                onCopyLook
                  ? () => onCopyLook(copyLook({ presetId: orphaned ? '' : current.presetId, overrides: adjustments }))
                  : undefined
              }
              onPaste={
                copied
                  ? () => editor.apply({ ...copied.adjustments, presetId: copied.presetId })
                  : undefined
              }
            />
          </View>
        ) : null}

        {onSetNewShotsLook && (tab === 'preset' || tab === 'adjust') ? (
          <UseForNewShots
            // Lỗi của ảnh trước không được đứng lại dưới ảnh này. Key phải khác
            // TagEditor vì hai component là anh em cùng cấp trong màn hình.
            key={`new-shots-${shot.id}`}
            look={current}
            active={newShotsLook}
            presets={presets}
            onSet={onSetNewShotsLook}
          />
        ) : null}

        {tab === 'compare' ? (
          <ChipGroup
            label={t('compare_mode')}
            value={compareMode}
            onChange={setCompareMode}
            options={[
              { value: 'split', label: t('slider') },
              { value: 'hold', label: t('hold_to_view_original_2') },
            ]}
          />
        ) : null}

        {onTagsChange ? (
          <TagEditor key={`tag-editor-${shot.id}`} tags={shot.tags ?? []} onChange={onTagsChange} />
        ) : null}

        <View style={s.cullRow}>
          <View style={s.stars}>
            {[1, 2, 3, 4, 5].map(n => (
              <Pressable
                key={n}
                onPress={() => {
                  onCull?.({ type: 'rate', rating: rating === n ? 0 : n });
                }}
                style={s.star}
                accessibilityLabel={t('p0_stars', { p0: n })}
              >
                <Text style={[s.starText, n <= rating && s.starOn]}>★</Text>
              </Pressable>
            ))}
          </View>

          <View style={s.cullBtns}>
            {onAutoAdvanceChange ? (
              <IconButton
                icon="⇥"
                label={autoAdvance ? t('auto_advancing_tap_to_turn_off') : t('auto_advance_after_rating')}
                active={!!autoAdvance}
                onPress={() => onAutoAdvanceChange(!autoAdvance)}
              />
            ) : null}
            <Pressable
              onPress={() => {
                onCull?.({ type: 'flag', value: !flagged });
              }}
              accessibilityLabel={t('flag')}
              style={[s.cullBtn, flagged && { borderColor: colors.flagged, backgroundColor: colors.flagged + '1a' }]}
            >
              <Text style={[s.cullIcon, flagged && { color: colors.flagged }]}>⚑</Text>
            </Pressable>
            <Pressable
              onPress={() => {
                onCull?.({ type: 'reject', value: !rejected });
              }}
              accessibilityLabel={t('reject')}
              style={[s.cullBtn, rejected && { borderColor: colors.rejected, backgroundColor: colors.rejected + '1a' }]}
            >
              <Text style={[s.cullIcon, rejected && { color: colors.rejected }]}>✕</Text>
            </Pressable>
          </View>
        </View>
        </>
        )}
      </View>

      {!readOnly && historyOpen && history?.available ? (
        <EditHistorySheet
          entries={history.entries}
          presets={presets}
          loading={history.loading}
          error={history.error ?? null}
          restoringId={history.restoringId ?? null}
          restoreError={history.restoreError ?? null}
          onRestore={history.onRestore}
          onRetry={history.onRetry}
          onClose={() => setHistoryOpen(false)}
        />
      ) : null}
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.canvas, overflow: 'hidden' },
  header: { flexDirection: 'row', alignItems: 'center', paddingTop: spacing.lg, paddingBottom: spacing.md },
  iconBtn: { width: HIT_SIZE, height: HIT_SIZE, alignItems: 'center', justifyContent: 'center' },
  historyBtn: {
    minHeight: HIT_SIZE,
    paddingHorizontal: spacing.sm,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: radius.md,
  },
  historyText: { ...typography.label },
  historyTextOn: { color: colors.text },
  iconBtnOn: { backgroundColor: colors.accent + '22' },
  iconOn: { color: colors.accent },
  hidden: { display: 'none' },
  cropPanel: { paddingBottom: spacing.sm },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  icon: { fontSize: 18, color: colors.textMuted },
  headerMain: { flex: 1 },
  filename: { ...typography.heading, fontSize: 15 },
  exif: { ...typography.mono, marginTop: 2 },

  position: { ...typography.mono, color: colors.textMuted },

  imgBox: { flex: 1, backgroundColor: colors.canvas, overflow: 'hidden' },
  step: {
    position: 'absolute',
    top: '50%',
    marginTop: -32,
    width: HIT_SIZE,
    height: 64,
    alignItems: 'center',
    justifyContent: 'center',
  },
  // Viền tối quanh chữ: mũi tên trắng biến mất trên váy cưới nếu không có nó.
  stepText: {
    fontSize: 34,
    lineHeight: 38,
    color: colors.text,
    textShadowColor: 'rgba(0,0,0,0.9)',
    textShadowOffset: { width: 0, height: 0 },
    textShadowRadius: 6,
  },
  badges: {
    position: 'absolute',
    left: spacing.lg,
    bottom: spacing.md,
    flexDirection: 'row',
    gap: spacing.sm,
  },

  controls: {
    backgroundColor: colors.background,
    borderTopLeftRadius: radius.lg,
    borderTopRightRadius: radius.lg,
    paddingHorizontal: spacing.lg,
    paddingTop: spacing.sm,
    paddingBottom: spacing.sm,
    gap: spacing.sm,
  },
  grow: { flex: 1 },
  errorRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  tabs: { flexDirection: 'row', alignItems: 'center', gap: spacing.xs },
  tab: { minHeight: HIT_SIZE, paddingHorizontal: spacing.md, justifyContent: 'center', borderRadius: radius.md },
  tabOn: { backgroundColor: colors.surfaceRaised },
  tabText: { ...typography.label },
  tabTextOn: { color: colors.text },
  presetFoot: { flexDirection: 'row', alignItems: 'center', gap: spacing.lg },
  manage: { minHeight: HIT_SIZE, justifyContent: 'center' },
  // Bảng tự có lề; kéo ra sát mép để thanh trượt dài nhất có thể.
  adjust: { marginHorizontal: -spacing.lg },
  link: { ...typography.caption, color: colors.accent },

  stripClip: { overflow: 'hidden' },
  strip: { gap: spacing.md, paddingRight: spacing.lg },
  chipWrap: { alignItems: 'center', gap: spacing.xs, width: 66 },
  chipImg: {
    borderRadius: radius.sm,
    overflow: 'hidden',
    borderWidth: 2,
    borderColor: 'transparent',
  },
  chipImgActive: { borderColor: colors.accent },
  chipLabel: { ...typography.caption, fontSize: 11, color: colors.textFaint },
  chipLabelActive: { color: colors.text },

  cullRow: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  stars: { flexDirection: 'row' },
  star: { width: 38, height: HIT_SIZE, alignItems: 'center', justifyContent: 'center' },
  starText: { fontSize: 22, color: colors.textFaint },
  starOn: { color: colors.warning },

  cullBtns: { flexDirection: 'row', gap: spacing.sm },
  cullBtn: {
    width: HIT_SIZE,
    height: HIT_SIZE,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    alignItems: 'center',
    justifyContent: 'center',
  },
  cullIcon: { fontSize: 18, color: colors.textMuted },
});
