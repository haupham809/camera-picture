import { useMemo, useState, type ReactNode } from 'react';
import { FlatList, Pressable, StyleSheet, Text, View, useWindowDimensions } from 'react-native';
import { can } from '../capture/types';
import { GradedImage } from '../color/GradedImage';
import { BatchNotice } from '../features/cull/BatchNotice';
import { NewShotsBar, type SetNewShotsLook } from '../features/adjust/NewShotsLook';
import { FilterBar } from '../features/cull/FilterBar';
import {
  applyFilter,
  countByShow,
  DEFAULT_FILTER,
  isFiltering,
  tagCounts,
  type CullFilter,
} from '../features/cull/filter';
import {
  EMPTY_SELECTION,
  prune,
  selectAll,
  selectionState,
  selectRange,
  toggle,
  type CullAction,
  type Selection,
} from '../features/cull/selection';
import { SelectionBar } from '../features/cull/SelectionBar';
import { ManualAddress } from '../features/tether/ManualAddress';
import { IconButton } from '../features/widgets';
import type { BatchState } from '../state/batchEditor';
import type { FeedStatus } from '../state/eventFeed';
import type { FeaturesOff } from '../state/features';
import type { PhotoLook } from '../state/look';
import type { Tether } from '../state/useTether';
import { Button, EmptyState, Notice, Pill } from '../ui/components';
import { HIT_SIZE, colors, radius, spacing, typography } from '../ui/theme';
import type { CameraView, PresetView, ShotView } from './types';

const GAP = 2;

/** Thao tác trên nhiều ảnh. Màn hình chỉ báo ý định; lập kế hoạch và gửi là việc của App. */
export interface GridTools {
  filter: CullFilter;
  onFilterChange: (f: CullFilter) => void;
  /** null khi không ở chế độ chọn. */
  selection: Selection | null;
  onSelectionChange: (s: Selection | null) => void;
  batch: BatchState;
  onAction: (ids: string[], action: CullAction) => void;
  /** Bỏ trống khi chưa chép look nào. */
  onPasteLook?: (ids: string[]) => void;
  onUndo: () => void;
  onRetry: () => void;
  onDismiss: () => void;
  /** null là cả buổi chụp. */
  onExport: (ids: string[] | null) => void;
  onSuggest: () => void;
  onShare: () => void;
  onStats: () => void;
  onRename: () => void;
  /** Số link khách đã chốt, để thấy được cả khi bản chốt tới lúc app đang tắt. */
  submitted?: number;
  onImport: () => void;
  off: FeaturesOff;
  /** Lấy được gói XMP: bảng xuất vẫn có ích dù máy chủ chưa bật xuất ảnh. */
  sidecars?: boolean;
}

/**
 * Màn hình tether trực tiếp.
 *
 * Đây là màn hình người dùng nhìn nhiều nhất trong lúc chụp, nên nó được thiết
 * kế cho việc LƯỚT NHANH chứ không phải xem kỹ: ảnh mới nhất luôn ở trên cùng,
 * lưới dày, tối thiểu chữ. Lọc, chọn nhiều và các công cụ khác vì thế đều ĐÓNG cho
 * tới khi được gọi: lúc đang chụp, chúng chỉ là ba nút nhỏ trên đầu.
 *
 * Ảnh hiển thị là JPEG preview nhúng trong file RAW, không phải bản decode RAW —
 * xem docs/adr/0001-capture-strategy.md. Preview có sẵn trong file nên hiện được
 * dưới một giây sau khi bấm máy, còn RAW ở lại trên thẻ.
 */
export function TetherScreen({
  title,
  shots,
  camera,
  demo = false,
  presets,
  newShotsLook = null,
  newShotsPresetMissing = false,
  onSetNewShotsLook,
  onOpenShot,
  onBack,
  tether,
  tools,
  updates,
}: {
  title: string;
  shots: ShotView[];
  /** null khi chưa kết nối máy ảnh nào. */
  camera: CameraView | null;
  /** Đang dùng máy ảnh giả. */
  demo?: boolean;
  presets: PresetView[];
  /** Màu máy chủ sẽ gắn cho ảnh chụp tiếp; null là không đặt. */
  newShotsLook?: PhotoLook | null;
  newShotsPresetMissing?: boolean;
  onSetNewShotsLook?: SetNewShotsLook;
  onOpenShot: (shot: ShotView) => void;
  onBack: () => void;
  /**
   * Trạng thái tether thật. Có nó thì `camera` bị bỏ qua — hai nguồn cùng nói về
   * một máy ảnh thì sớm muộn sẽ nói khác nhau.
   */
  tether?: Tether;
  /** Thiếu thì chỉ là lưới xem ảnh. */
  tools?: GridTools;
  /** Trạng thái luồng cập nhật trực tiếp của buổi chụp; thiếu thì không hiện. */
  updates?: FeedStatus;
}) {
  const [panel, setPanel] = useState<'filter' | 'menu' | null>(null);
  const { width } = useWindowDimensions();
  const cols = width > 700 ? 4 : 3;
  const cell = Math.floor((width - GAP * (cols - 1)) / cols);

  const cam: CameraView | null = tether
    ? tether.camera && {
        model: tether.camera.model,
        transport: tether.camera.transport,
        battery: tether.battery,
      }
    : camera;

  const tiles = useMemo(
    () => mergeTiles(shots, tether?.captured ?? [], tether?.localPreviews ?? NO_PREVIEWS),
    [shots, tether?.captured, tether?.localPreviews],
  );

  const filter = tools?.filter ?? DEFAULT_FILTER;
  const waiting = useMemo(() => new Set(tiles.filter(t => t.waiting).map(t => t.shot.id)), [tiles]);
  const all = useMemo(() => tiles.map(t => t.shot), [tiles]);
  const visible = useMemo(() => applyFilter(all, filter), [all, filter]);
  // "MỚI" là tấm chụp sau cùng của cả buổi, không phải ô đầu tiên của lưới: xếp theo
  // sao thì ô đầu tiên có thể là ảnh từ hai tiếng trước.
  const newestId = useMemo(() => applyFilter(all, DEFAULT_FILTER)[0]?.id, [all]);

  // Ảnh máy chủ chưa nhận thì chưa có id để sửa, nên không chọn được.
  const order = useMemo(() => visible.map(x => x.id).filter(id => !waiting.has(id)), [visible, waiting]);
  const selecting = tools?.selection != null;
  // Cắt theo cái đang hiển thị ở MỖI lần vẽ: ảnh vừa bị loại có thể đã rời bộ lọc.
  const picked = useMemo(
    () => prune(tools?.selection ?? EMPTY_SELECTION, order),
    [tools?.selection, order],
  );
  const states = useMemo(() => new Map(visible.map(x => [x.id, x])), [visible]);
  const ids = [...picked.ids];

  const openMenuItem = (run: () => void) => () => {
    setPanel(null);
    run();
  };

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel="Quay lại">
          <Text style={s.back}>‹</Text>
        </Pressable>
        <View style={s.headerMain}>
          <Text style={s.title} numberOfLines={1}>
            {title}
          </Text>
          <Text style={s.sub}>
            {tiles.length} ảnh
          </Text>
        </View>
        {tools && !selecting ? (
          <View style={s.tools}>
            <IconButton
              icon="⧩"
              label="Lọc và sắp xếp"
              active={panel === 'filter' || isFiltering(filter)}
              onPress={() => setPanel(p => (p === 'filter' ? null : 'filter'))}
            />
            <IconButton
              icon="☑"
              label="Chọn nhiều ảnh"
              disabled={order.length === 0}
              onPress={() => {
                setPanel(null);
                tools.onSelectionChange(EMPTY_SELECTION);
              }}
            />
            <IconButton
              icon="⋯"
              label="Công cụ khác"
              active={panel === 'menu'}
              onPress={() => setPanel(p => (p === 'menu' ? null : 'menu'))}
            />
          </View>
        ) : null}
      </View>

      {tools && panel === 'menu' ? (
        <View style={s.menu}>
          {tether?.available ? (
            <MenuItem
              label="Nhập ảnh có sẵn trên thẻ"
              off={!tether.camera || !can(tether.camera, 'storageBrowse')}
              why={tether.camera ? 'Máy ảnh này không cho duyệt thẻ.' : 'Kết nối máy ảnh trước.'}
              onPress={openMenuItem(tools.onImport)}
            />
          ) : null}
          <MenuItem
            label="Gợi ý chọn ảnh"
            off={tools.off.culling}
            onPress={openMenuItem(tools.onSuggest)}
          />
          <MenuItem
            label={tools.submitted ? `Chia sẻ cho khách (${tools.submitted} link đã chốt ảnh)` : 'Chia sẻ cho khách'}
            off={tools.off.shares}
            onPress={openMenuItem(tools.onShare)}
          />
          <MenuItem
            label="Thống kê buổi chụp"
            onPress={openMenuItem(tools.onStats)}
          />
          <MenuItem
            label="Đổi tên hàng loạt"
            onPress={openMenuItem(tools.onRename)}
          />
          <MenuItem
            label="Xuất ảnh của buổi chụp"
            off={tools.sidecars ? undefined : tools.off.export}
            onPress={openMenuItem(() => tools.onExport(null))}
          />
        </View>
      ) : null}
      {tools && panel === 'filter' ? (
        <FilterBar
          filter={filter}
          counts={countByShow(all, filter.minRating, filter)}
          tags={tagCounts(all)}
          onChange={tools.onFilterChange}
        />
      ) : null}
      {/* Bộ lọc đang bật mà không nói thì ảnh vừa chụp "biến mất" không lý do. */}
      {tools && isFiltering(filter) ? (
        <View style={s.filtering}>
          <Text style={s.filteringText}>{`${filter.only?.label ?? 'Đang lọc'}: ${visible.length}/${tiles.length} ảnh`}</Text>
          <Pressable
            onPress={() => tools.onFilterChange({ ...DEFAULT_FILTER, sort: filter.sort })}
            accessibilityRole="button"
            style={s.textBtn}
          >
            <Text style={s.link}>Bỏ lọc</Text>
          </Pressable>
        </View>
      ) : null}

      {/* Trạng thái kết nối luôn hiện. Khi tether rớt giữa buổi chụp, người dùng
          phải biết NGAY — mỗi giây không biết là một tấm ảnh có thể đã mất. */}
      {/* Cho xuống dòng thay vì đẩy bằng spacer: trên màn hình hẹp, spacer sẽ
          đẩy nhãn cuối ra ngoài khung và người dùng không bao giờ thấy nó. */}
      <View style={s.status}>
        {cam ? (
          <>
            <Pill label={cam.model} tone="success" dot />
            <Pill label={cam.transport === 'wifi' ? 'Wi-Fi' : 'USB-C'} />
            {cam.battery !== undefined ? (
              <Pill label={`Pin ${cam.battery}%`} tone={cam.battery < 20 ? 'warning' : 'neutral'} />
            ) : null}
            <Pill label="RAW trên thẻ" tone="warning" />
          </>
        ) : (
          <Pill label={disconnectedLabel(tether)} tone="warning" dot />
        )}
        {tether ? <SyncPills tether={tether} /> : null}
        {updates ? <UpdatesPill status={updates} /> : null}
      </View>

      {demo ? (
        <View style={s.panel}>
          <Notice>
            Chế độ dùng thử: máy ảnh và ảnh "DÙNG THỬ" là mô phỏng, không phải máy ảnh của bạn. Tắt
            trong Cài đặt.
          </Notice>
        </View>
      ) : null}

      {newShotsLook && !selecting ? (
        <NewShotsBar
          look={newShotsLook}
          presetMissing={newShotsPresetMissing}
          presets={presets}
          onSet={onSetNewShotsLook}
        />
      ) : null}

      {tether && !selecting ? <TetherPanel tether={tether} /> : null}

      <FlatList
        data={visible}
        keyExtractor={item => item.id}
        numColumns={cols}
        key={cols}
        columnWrapperStyle={{ gap: GAP }}
        // rowGap chứ không phải gap: `gap` áp cho cả hai trục, cộng dồn với
        // columnWrapperStyle thành khoảng cách ngang gấp đôi và làm tràn cột cuối.
        contentContainerStyle={{ rowGap: GAP, paddingBottom: spacing.xxl }}
        ListEmptyComponent={
          tiles.length > 0 ? (
            <EmptyState
              icon="⧩"
              title="Không có ảnh nào khớp bộ lọc"
              body={`Buổi chụp có ${tiles.length} ảnh. Bỏ lọc để xem lại tất cả.`}
            />
          ) : (
            <EmptyState
              icon="◌"
              title="Chưa có ảnh nào"
              body="Bấm máy để ảnh chảy về đây. Ảnh hiện ra dưới một giây; file RAW vẫn ở lại trên thẻ."
            />
          )
        }
        renderItem={({ item }) => {
          const isWaiting = waiting.has(item.id);
          const isPicked = picked.ids.has(item.id);
          // Ảnh chưa gửi được sẽ nhận màu đang đặt khi tới máy chủ, nên hiện luôn màu đó.
          const color = isWaiting && newShotsLook ? { ...newShotsLook, adjustments: newShotsLook } : item;
          const press = isWaiting
            ? undefined
            : selecting
              ? () => tools?.onSelectionChange(toggle(picked, item.id))
              : () => onOpenShot(item);
          return (
            <Pressable
              // Ảnh chưa lên máy chủ chưa có id, nên chưa có gì để chấm sao hay sửa.
              onPress={press}
              // Nhấn giữ: lần đầu là vào chế độ chọn, sau đó là chọn cả dải.
              onLongPress={
                tools && !isWaiting
                  ? () => tools.onSelectionChange(selectRange(picked, order, item.id))
                  : undefined
              }
              role={selecting ? 'checkbox' : 'button'}
              aria-checked={selecting ? isPicked : undefined}
              accessibilityLabel={isWaiting ? `${item.filename}, đang chờ gửi` : item.filename}
              style={({ pressed }) => pressed && !isWaiting && { opacity: 0.7 }}
            >
              <GradedImage
                uri={item.uri}
                imageId={item.id}
                preset={presets.find(p => p.id === color.presetId) ?? null}
                amount={color.amount}
                adjustments={color.adjustments}
                crop={color.crop}
                width={cell}
                height={cell}
                showApproximationBadge={false}
              />
              {/* Ảnh mới nhất được đánh dấu: trong lúc chụp liên tục, người dùng
                  cần biết tấm nào vừa vào để không nhầm với tấm cũ. */}
              {item.id === newestId ? (
                <View style={s.newest}>
                  <Text style={s.newestText}>MỚI</Text>
                </View>
              ) : null}
              {item.rejected ? <View style={[s.mark, { backgroundColor: colors.rejected }]} /> : null}
              {item.flagged && !item.rejected ? (
                <View style={[s.mark, { backgroundColor: colors.flagged }]} />
              ) : null}
              {/* Chưa có ảnh thì tên file là thứ duy nhất cho biết đây là tấm nào. */}
              {!item.uri || isWaiting ? (
                <View style={s.caption}>
                  <Text style={s.captionText} numberOfLines={1}>
                    {isWaiting ? `↑ ${item.filename}` : item.filename}
                  </Text>
                </View>
              ) : null}
              {item.rating > 0 && item.uri && !isWaiting ? (
                <Text style={s.rating}>{'★'.repeat(item.rating)}</Text>
              ) : null}
              {selecting && !isWaiting ? (
                <View style={[s.pick, isPicked && s.picked]} pointerEvents="none">
                  {isPicked ? <Text style={s.pickText}>✓</Text> : null}
                </View>
              ) : null}
            </Pressable>
          );
        }}
      />

      {/* Thanh chọn đã tự hiện tiến độ. */}
      {tools && !(selecting && tools.batch.progress) ? (
        <BatchNotice
          batch={tools.batch}
          onUndo={tools.onUndo}
          onRetry={tools.onRetry}
          onDismiss={tools.onDismiss}
        />
      ) : null}
      {tools && selecting ? (
        <SelectionBar
          count={ids.length}
          total={order.length}
          {...selectionState(ids, states)}
          progress={tools.batch.progress}
          onAction={action => tools.onAction(ids, action)}
          onSelectAll={() => tools.onSelectionChange(selectAll(order))}
          onDone={() => tools.onSelectionChange(null)}
          onPasteLook={tools.onPasteLook ? () => tools.onPasteLook?.(ids) : undefined}
          onExport={tools.off.export ? undefined : () => tools.onExport(ids)}
        />
      ) : null}

      {/* Chỉ hiện khi máy THẬT SỰ bấm được từ xa — theo khả năng, không theo hãng. */}
      {!selecting && tether?.camera && can(tether.camera, 'remoteShutter') ? (
        <View style={s.shutterBar}>
          <Pressable
            onPress={() => void tether.triggerShutter()}
            accessibilityRole="button"
            accessibilityLabel="Chụp"
            style={({ pressed }) => [s.shutter, pressed && { opacity: 0.6 }]}
          >
            <View style={s.shutterCore} />
          </Pressable>
        </View>
      ) : null}
    </View>
  );
}

const NO_PREVIEWS: ReadonlyMap<string, string> = new Map();

interface Tile {
  shot: ShotView;
  /** Mới có trên điện thoại này, máy chủ chưa nhận. */
  waiting: boolean;
}

/**
 * Ghép ảnh từ máy chủ với ảnh vừa chụp mà máy chủ chưa biết.
 *
 * Ảnh phải hiện NGAY khi bấm máy, kể cả lúc mất mạng. File cục bộ được ưu tiên
 * hơn bản trên máy chủ: nó đã nằm sẵn trong máy, và nhờ vậy ô ảnh không nháy khi
 * bản ghi từ máy chủ về thay chỗ.
 */
function mergeTiles(
  shots: ShotView[],
  captured: Tether['captured'],
  previews: ReadonlyMap<string, string>,
): Tile[] {
  const synced = new Set(shots.map(x => x.clientId));
  const waiting = captured
    .filter(item => !synced.has(item.id))
    .map(item => ({
      waiting: true,
      shot: {
        id: `local:${item.id}`,
        clientId: item.id,
        filename: item.filename,
        uri: previews.get(item.id) ?? '',
        time: '',
        rating: 0,
        flagged: false,
        rejected: false,
        originalUploaded: false,
      },
    }));
  const known = shots.map(shot => {
    const local = shot.clientId ? previews.get(shot.clientId) : undefined;
    return { waiting: false, shot: local ? { ...shot, uri: local } : shot };
  });
  return [...waiting, ...known];
}

function MenuItem({
  label,
  off,
  why = 'Máy chủ chưa bật tính năng này.',
  onPress,
}: {
  label: string;
  off?: boolean;
  why?: string;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      disabled={off}
      role="button"
      aria-disabled={off}
      aria-label={label}
      style={({ pressed }) => [s.menuItem, pressed && { opacity: 0.6 }]}
    >
      <Text style={[typography.body, off && { color: colors.textFaint }]}>{label}</Text>
      {off ? <Text style={typography.caption}>{why}</Text> : null}
    </Pressable>
  );
}

function disconnectedLabel(tether: Tether | undefined): string {
  if (!tether) return 'Chưa kết nối máy ảnh';
  if (!tether.available) return 'Thiết bị này chưa hỗ trợ tether';
  if (tether.connectingId) return 'Đang kết nối…';
  if (tether.reconnecting) return 'Mất kết nối — đang tìm lại máy ảnh';
  return 'Chưa kết nối máy ảnh';
}

/** Báo nhẹ rằng app đang nhận thay đổi ngay hay phải chờ lượt hỏi định kỳ. */
function UpdatesPill({ status }: { status: FeedStatus }) {
  if (status === 'live') return <Pill label="Trực tiếp" tone="success" dot />;
  if (status === 'retrying') return <Pill label="Đang nối lại cập nhật" tone="warning" dot />;
  if (status === 'off') return <Pill label="Cập nhật mỗi 20 giây" />;
  return null;
}

function SyncPills({ tether }: { tether: Tether }) {
  const waiting = tether.pendingCount - tether.rejectedCount;
  const pills: ReactNode[] = [];
  if (tether.recovering) pills.push(<Pill key="card" label="Đang kiểm tra thẻ nhớ" />);
  if (waiting > 0) {
    pills.push(
      <Pill
        key="wait"
        label={tether.offline ? `Mất mạng · ${waiting} ảnh chờ gửi` : `${waiting} ảnh chờ gửi`}
        tone={tether.offline ? 'warning' : 'neutral'}
      />,
    );
  } else if (tether.offline) {
    pills.push(<Pill key="net" label="Mất mạng" tone="warning" />);
  }
  if (tether.rejectedCount > 0) {
    pills.push(<Pill key="bad" label={`${tether.rejectedCount} ảnh bị từ chối`} tone="danger" />);
  }
  if (tether.uploadingCount > 0) {
    pills.push(<Pill key="up" label={`Đang tải ${tether.uploadingCount} preview`} />);
  }
  return <>{pills}</>;
}

/** Danh sách máy tìm thấy, lỗi, và những gì người dùng cần biết để xử lý. */
function TetherPanel({ tether }: { tether: Tether }) {
  if (!tether.available) {
    return (
      <View style={s.panel}>
        <Notice tone="info">
          Thiết bị này chưa nhận ảnh trực tiếp từ máy ảnh được. Bạn vẫn xem và chỉnh được mọi ảnh đã
          đồng bộ từ thiết bị khác.
        </Notice>
      </View>
    );
  }

  const picking = !tether.camera && !tether.reconnecting;
  const canRetry = tether.error !== null || tether.offline || tether.rejectedCount > 0;

  return (
    <View style={s.panel}>
      {tether.error ? <Notice tone="danger">{tether.error}</Notice> : null}
      {tether.previewNeedsFullDownload ? (
        <Notice>
          Máy ảnh này phải tải cả file RAW mới xem trước được, nên ô ảnh để trống. App không tự tải
          để tránh đầy bộ nhớ.
        </Notice>
      ) : null}

      {/* Đang tự nối lại vẫn cho chọn máy khác: thân máy chính có thể đã hết pin. */}
      {!tether.camera
        ? tether.cameras.map(c => (
            <View key={c.id} style={s.camera}>
              <View style={s.headerMain}>
                <Text style={typography.body} numberOfLines={1}>
                  {c.manufacturer} {c.model}
                </Text>
                <Text style={typography.caption}>{c.transport === 'wifi' ? 'Wi-Fi' : 'USB-C'}</Text>
              </View>
              <Button
                label="Kết nối"
                loading={tether.connectingId === c.id}
                disabled={tether.connectingId !== null}
                onPress={() => void tether.connect(c.id)}
              />
            </View>
          ))
        : null}
      {picking && tether.discovering && tether.cameras.length === 0 ? (
        <Text style={typography.caption}>
          Đang tìm máy ảnh… Bật máy và cắm cáp USB-C, hoặc nối vào Wi-Fi của máy ảnh.
        </Text>
      ) : null}
      {/* Cả khi đang tự nối lại: máy ảnh có thể đã nhận địa chỉ IP khác. */}
      {!tether.camera ? <ManualAddress tether={tether} /> : null}

      {canRetry || tether.camera ? (
        <View style={s.actions}>
          {canRetry ? <Button label="Thử lại" variant="secondary" onPress={tether.retry} /> : null}
          {tether.camera ? (
            <Button
              label="Ngắt kết nối"
              variant="ghost"
              onPress={() => void tether.disconnect()}
            />
          ) : null}
        </View>
      ) : null}
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.canvas },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingTop: spacing.lg,
    paddingBottom: spacing.md,
    paddingRight: spacing.lg,
  },
  backBtn: { paddingHorizontal: spacing.md, paddingVertical: spacing.xs },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  headerMain: { flex: 1 },
  title: { ...typography.heading },
  sub: { ...typography.caption, marginTop: 1 },

  tools: { flexDirection: 'row', gap: spacing.xs },
  menu: {
    marginHorizontal: spacing.lg,
    marginBottom: spacing.md,
    borderRadius: radius.md,
    backgroundColor: colors.surface,
    paddingHorizontal: spacing.lg,
  },
  menuItem: { minHeight: HIT_SIZE, justifyContent: 'center', paddingVertical: spacing.xs },
  filtering: { flexDirection: 'row', alignItems: 'center', paddingHorizontal: spacing.lg },
  filteringText: { ...typography.caption, flex: 1, color: colors.warning },
  textBtn: { minHeight: HIT_SIZE, minWidth: 32, paddingHorizontal: spacing.sm, alignItems: 'center', justifyContent: 'center' },
  link: { ...typography.label, color: colors.accent },

  rating: {
    position: 'absolute',
    left: 6,
    bottom: 4,
    fontSize: 10,
    color: colors.warning,
    textShadowColor: 'rgba(0,0,0,0.9)',
    textShadowOffset: { width: 0, height: 0 },
    textShadowRadius: 4,
  },
  pick: {
    ...StyleSheet.absoluteFillObject,
    alignItems: 'flex-end',
    justifyContent: 'flex-end',
    padding: 6,
  },
  picked: { borderWidth: 3, borderColor: colors.accent, padding: 3 },
  pickText: {
    width: 22,
    height: 22,
    lineHeight: 22,
    borderRadius: 11,
    overflow: 'hidden',
    textAlign: 'center',
    fontSize: 13,
    fontWeight: '700',
    color: colors.accentText,
    backgroundColor: colors.accent,
  },

  status: {
    flexDirection: 'row',
    alignItems: 'center',
    flexWrap: 'wrap',
    gap: spacing.sm,
    paddingHorizontal: spacing.lg,
    paddingBottom: spacing.md,
  },

  panel: { gap: spacing.sm, paddingHorizontal: spacing.lg, paddingBottom: spacing.md },
  camera: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.md,
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    padding: spacing.md,
  },
  actions: { flexDirection: 'row', gap: spacing.sm },

  shutterBar: { alignItems: 'center', paddingVertical: spacing.md, backgroundColor: colors.surface },
  shutter: {
    width: HIT_SIZE + 20,
    height: HIT_SIZE + 20,
    borderRadius: radius.pill,
    borderWidth: 3,
    borderColor: colors.text,
    alignItems: 'center',
    justifyContent: 'center',
  },
  shutterCore: { width: 48, height: 48, borderRadius: 24, backgroundColor: colors.text },

  caption: {
    position: 'absolute',
    left: 0,
    right: 0,
    bottom: 0,
    paddingHorizontal: 6,
    paddingVertical: 3,
    backgroundColor: 'rgba(0,0,0,0.55)',
  },
  captionText: { fontSize: 10, color: colors.textMuted },

  newest: {
    position: 'absolute',
    top: 6,
    left: 6,
    backgroundColor: colors.accent,
    paddingHorizontal: 6,
    paddingVertical: 2,
    borderRadius: radius.sm,
  },
  newestText: { fontSize: 9, fontWeight: '700', color: colors.accentText, letterSpacing: 0.5 },

  mark: { position: 'absolute', top: 6, right: 6, width: 8, height: 8, borderRadius: 4 },
});
