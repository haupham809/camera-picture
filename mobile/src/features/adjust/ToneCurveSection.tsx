import { t } from '../../i18n';
import { useMemo, useRef, useState } from 'react';
import { PanResponder, Pressable, StyleSheet, Text, View } from 'react-native';
import type { Adjustments } from '../../color/adjust';
import { buildCurveSpec, evalCurveSpec, isIdentityCurve, type CurvePoint, type ToneCurveChannel } from '../../color/toneCurve';
import { Button } from '../../ui/components';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import {
  CURVE_CHANNELS,
  addCurvePoint,
  addCurvePointAtMidpoint,
  displayCurve,
  formatCurvePoint,
  moveCurvePoint,
  removeCurvePoint,
  resetCurve,
} from './toneCurveEditor';

const GRAPH_HEIGHT = 168;
const HANDLE = 30;
const SAMPLES = 40;

/**
 * Bảng đường cong tông màu: chọn kênh (tổng hoặc R/G/B), chạm vào đồ thị để
 * thêm điểm, kéo điểm để sửa, xoá điểm đang chọn hoặc đặt lại kênh.
 *
 * Không giữ giá trị: mọi điểm nằm trong `value` để đi chung đường hoàn tác,
 * chép/dán look và preset như các thanh chỉnh khác. Chỉ kênh đang chọn và điểm
 * đang chọn là trạng thái giao diện.
 */
export function ToneCurveSection({
  value,
  onChange,
  onCommit,
}: {
  value: Adjustments;
  onChange: (next: Adjustments, gesture: string | null) => void;
  onCommit: () => void;
}) {
  const [channel, setChannel] = useState<ToneCurveChannel>('master');
  const [selected, setSelected] = useState<number | null>(null);
  const [width, setWidth] = useState(0);
  const info = CURVE_CHANNELS.find(c => c.channel === channel) ?? CURVE_CHANNELS[0]!;
  const rawCurve = value[info.key];
  const points = useMemo(() => displayCurve(rawCurve), [rawCurve]);
  const changed = !isIdentityCurve(rawCurve);

  const setPoints = (next: CurvePoint[], gesture: string | null) => {
    onChange({ ...value, [info.key]: next }, gesture);
  };

  const samples = useMemo(() => {
    const spec = buildCurveSpec(points);
    const out: CurvePoint[] = [];
    for (let i = 0; i <= SAMPLES; i++) {
      const x = i / SAMPLES;
      out.push([x, Math.min(1, Math.max(0, evalCurveSpec(spec, x)))]);
    }
    return out;
  }, [points]);

  const pickChannel = (next: ToneCurveChannel) => {
    setChannel(next);
    setSelected(null);
  };

  const addAt = (x: number, y: number) => {
    const next = addCurvePoint(value[info.key], x, y);
    if (next.length === points.length) return;
    setPoints(next, null);
    onCommit();
  };

  const move = (index: number, x: number, y: number) => {
    setPoints(moveCurvePoint(value[info.key], index, x, y), `curve-${channel}-${index}`);
  };

  const commitMove = () => onCommit();

  return (
    <View style={s.wrap}>
      <View style={s.head}>
        <Text role="heading" style={s.title}>
          {t('tone_curve')}</Text>
        <Pressable
          role="button"
          aria-label={t('reset_p0_curve', { p0: info.label })}
          aria-disabled={!changed}
          disabled={!changed}
          onPress={() => {
            setPoints(resetCurve(), null);
            setSelected(null);
            onCommit();
          }}
          style={[s.reset, !changed && s.resetOff]}
        >
          <Text style={s.resetText}>{t('reset_p0', { p0: info.label })}</Text>
        </Pressable>
      </View>

      <View style={s.chipClip} role="radiogroup" aria-label={t('curve_channel')}>
        {CURVE_CHANNELS.map(c => {
          const active = c.channel === channel;
          const on = !isIdentityCurve(value[c.key]);
          return (
            <Pressable
              key={c.channel}
              role="radio"
              aria-checked={active}
              aria-label={t('p0_channel', { p0: c.label })}
              onPress={() => pickChannel(c.channel)}
              style={({ pressed }) => [
                s.chip,
                on && s.chipChanged,
                active && s.chipOn,
                pressed && s.pressed,
              ]}
            >
              <View style={[s.swatch, { backgroundColor: c.colour }]} />
              <Text style={[s.chipText, active && s.chipTextOn]}>{c.label}</Text>
            </Pressable>
          );
        })}
      </View>

      <View
        style={[s.graph, { height: GRAPH_HEIGHT }]}
        onLayout={e => setWidth(e.nativeEvent.layout.width)}
      >
        <Pressable
          style={StyleSheet.absoluteFill}
          role="button"
          aria-label={t('add_point_on_p0_curve', { p0: info.label })}
          onPress={e => {
            const { locationX, locationY } = e.nativeEvent;
            if (width > 0) addAt(locationX / width, 1 - locationY / GRAPH_HEIGHT);
          }}
        >
          {Array.from({ length: 11 }, (_, i) => (
            <View key={`g${i}`} pointerEvents="none" style={[s.gridV, { left: `${(i / 10) * 100}%` }]} />
          ))}
          {Array.from({ length: 11 }, (_, i) => (
            <View key={`h${i}`} pointerEvents="none" style={[s.gridH, { top: `${(i / 10) * 100}%` }]} />
          ))}
          {samples.map(([x, y], i) => (
            <View
              key={i}
              pointerEvents="none"
              style={[
                s.dot,
                { left: `${x * 100}%`, top: `${y * 100}%`, backgroundColor: info.colour },
              ]}
            />
          ))}
        </Pressable>
        {points.map((p, i) => (
          <CurveHandle
            key={`${channel}-${i}`}
            index={i}
            point={p}
            width={width}
            height={GRAPH_HEIGHT}
            colour={info.colour}
            selected={selected === i}
            onSelect={() => setSelected(i)}
            onMove={move}
            onEnd={commitMove}
          />
        ))}
      </View>

      <Text style={s.info}>
        {selected !== null && points[selected]
          ? t('point_p0_p1', { p0: selected + 1, p1: formatCurvePoint(points[selected]!) })
          : t('tap_the_graph_to_add_a_point_drag_to_adjust_p0_u', { p0: info.label })}
      </Text>

      <View style={s.actions}>
        <Button
          label={t('add_point')}
          variant="secondary"
          disabled={points.length >= 8}
          onPress={() => {
            const next = addCurvePointAtMidpoint(value[info.key]);
            if (next.length === points.length) return;
            setPoints(next, null);
            onCommit();
          }}
          style={s.action}
        />
        <Button
          label={t('delete_point')}
          variant="secondary"
          disabled={selected === null}
          onPress={() => {
            if (selected === null) return;
            setPoints(removeCurvePoint(value[info.key], selected), null);
            setSelected(null);
            onCommit();
          }}
          style={s.action}
        />
      </View>
    </View>
  );
}

function CurveHandle({
  index,
  point,
  width,
  height,
  colour,
  selected,
  onSelect,
  onMove,
  onEnd,
}: {
  index: number;
  point: CurvePoint;
  width: number;
  height: number;
  colour: string;
  selected: boolean;
  onSelect: () => void;
  onMove: (index: number, x: number, y: number) => void;
  onEnd: () => void;
}) {
  // PanResponder dựng một lần cho mỗi kích thước; đọc giá trị mới qua ref để
  // không bám vào toạ độ của lần render đầu.
  const latest = useRef({ index, point, width, height, onSelect, onMove, onEnd });
  latest.current = { index, point, width, height, onSelect, onMove, onEnd };
  const start = useRef<CurvePoint>([point[0], point[1]]);

  const pan = useMemo(
    () =>
      PanResponder.create({
        onStartShouldSetPanResponder: () => true,
        onMoveShouldSetPanResponder: () => true,
        onPanResponderGrant: () => {
          const l = latest.current;
          start.current = [l.point[0], l.point[1]];
          l.onSelect();
        },
        onPanResponderMove: (_e, g) => {
          const l = latest.current;
          if (l.width <= 0) return;
          l.onMove(l.index, start.current[0] + g.dx / l.width, start.current[1] - g.dy / l.height);
        },
        onPanResponderRelease: () => latest.current.onEnd(),
        onPanResponderTerminate: () => latest.current.onEnd(),
        onPanResponderTerminationRequest: () => false,
      }),
    [],
  );

  return (
    <View
      {...pan.panHandlers}
      accessible
      role="button"
      aria-label={t('point_p0_p1_2', { p0: index + 1, p1: formatCurvePoint(point) })}
      style={[
        s.handle,
        { left: `${point[0] * 100}%`, top: `${(1 - point[1]) * 100}%` },
        selected && s.handleSelected,
      ]}
    >
      <View style={[s.handleDot, { backgroundColor: colour }]} />
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.xs, paddingTop: spacing.sm },
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: HIT_SIZE },
  title: { ...typography.label, color: colors.text },
  reset: { paddingHorizontal: spacing.sm, minHeight: HIT_SIZE, justifyContent: 'center' },
  resetOff: { opacity: 0.35 },
  resetText: { ...typography.caption, color: colors.accent },
  chipClip: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm, paddingVertical: 2 },
  chip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.xs,
    minHeight: HIT_SIZE - 8,
    paddingHorizontal: spacing.sm,
    borderRadius: radius.pill,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  chipChanged: { borderColor: colors.textMuted },
  chipOn: { borderColor: colors.accent, backgroundColor: colors.accent + '22' },
  chipText: { ...typography.caption, color: colors.textMuted },
  chipTextOn: { color: colors.text },
  swatch: { width: 10, height: 10, borderRadius: 5 },
  pressed: { opacity: 0.7 },
  graph: {
    position: 'relative',
    marginTop: spacing.xs,
    marginLeft: 8,
    marginRight: 8,
    backgroundColor: colors.canvas,
    borderRadius: radius.sm,
    borderWidth: 1,
    borderColor: colors.border,
    overflow: 'hidden',
  },
  gridV: { position: 'absolute', top: 0, bottom: 0, width: 1, backgroundColor: colors.surfaceRaised },
  gridH: { position: 'absolute', left: 0, right: 0, height: 1, backgroundColor: colors.surfaceRaised },
  dot: { position: 'absolute', width: 3, height: 3, marginLeft: -1.5, marginTop: -1.5, borderRadius: 2 },
  handle: {
    position: 'absolute',
    width: HANDLE,
    height: HANDLE,
    marginLeft: -HANDLE / 2,
    marginTop: -HANDLE / 2,
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: HANDLE / 2,
    borderWidth: 2,
    borderColor: colors.background,
    backgroundColor: colors.surfaceRaised,
  },
  handleSelected: { borderColor: colors.accent },
  handleDot: { width: 8, height: 8, borderRadius: 4 },
  info: { ...typography.caption, paddingTop: 2 },
  actions: { flexDirection: 'row', gap: spacing.sm },
  action: { flex: 1, paddingHorizontal: spacing.sm },
});
