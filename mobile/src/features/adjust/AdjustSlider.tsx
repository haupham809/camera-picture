import { t } from '../../i18n';
import { useRef, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { arrowKeys, useHorizontalDrag } from '../useHorizontalDrag';

/**
 * Slider cho chỉnh màu.
 *
 * Không dùng ui/Slider vì chỉnh màu cần ba thứ slider đó không có: gốc nằm GIỮA
 * thanh (−3..+3 EV), báo lúc bắt đầu/kết thúc kéo để gộp hoàn tác, và bước nhảy.
 */
export function AdjustSlider({
  label,
  value,
  min,
  max,
  step,
  neutral,
  text,
  onChange,
  onEnd,
  onReset,
}: {
  label: string;
  value: number;
  min: number;
  max: number;
  step: number;
  /** Giá trị "không tác động"; phần tô màu chạy từ đây tới giá trị hiện tại. */
  neutral: number;
  /** Giá trị đã định dạng, dùng cho cả mắt nhìn lẫn trình đọc màn hình. */
  text: string;
  onChange: (v: number) => void;
  onEnd: () => void;
  onReset: () => void;
}) {
  const [width, setWidth] = useState(0);
  const startValue = useRef(value);
  const sent = useRef(value);

  const emit = (raw: number) => {
    const v = snap(raw, min, max, step);
    // Ngón tay nhích dưới một bước thì không có gì để vẽ lại.
    if (v === sent.current) return;
    sent.current = v;
    onChange(v);
  };

  const pan = useHorizontalDrag({
    onStart: () => {
      startValue.current = value;
      sent.current = value;
    },
    onMove: dx => {
      if (width > 0) emit(startValue.current + (dx / width) * (max - min));
    },
    onEnd,
  });

  const nudge = (dir: 1 | -1) => {
    sent.current = value;
    emit(value + dir * step);
    onEnd();
  };

  const at = (v: number) => ((v - min) / (max - min)) * 100;
  const [pos, zero] = [at(value), at(neutral)];
  const changed = value !== neutral;

  return (
    <View style={s.wrap}>
      <View style={s.head}>
        <Text style={s.label}>{label}</Text>
        <Text style={[s.value, changed && s.valueOn]}>{text}</Text>
      </View>
      <View style={s.body}>
        <View
          style={s.hit}
          onLayout={e => setWidth(e.nativeEvent.layout.width)}
          accessible
          role="slider"
          tabIndex={0}
          aria-label={label}
          // Android chỉ nhận số nguyên ở đây, nên quy về phần trăm và để
          // `valuetext` mang con số thật.
          aria-valuemin={Math.round(min * 100)}
          aria-valuemax={Math.round(max * 100)}
          aria-valuenow={Math.round(value * 100)}
          aria-valuetext={text}
          accessibilityActions={[{ name: 'increment' }, { name: 'decrement' }]}
          onAccessibilityAction={e => nudge(e.nativeEvent.actionName === 'increment' ? 1 : -1)}
          {...arrowKeys(nudge)}
          {...pan}
        >
          <View style={s.track} pointerEvents="none">
            <View
              style={[s.fill, { left: `${Math.min(pos, zero)}%`, width: `${Math.abs(pos - zero)}%` }]}
            />
          </View>
          {/* Vạch gốc: thiếu nó, người dùng không biết kéo về đâu là "không chỉnh". */}
          {zero > 0 && zero < 100 ? (
            <View style={[s.zero, { left: `${zero}%` }]} pointerEvents="none" />
          ) : null}
          <View style={[s.knob, { left: `${pos}%` }]} pointerEvents="none" />
        </View>
        <Pressable
          role="button"
          aria-label={t('reset_p0', { p0: label })}
          aria-disabled={!changed}
          disabled={!changed}
          onPress={onReset}
          style={[s.reset, !changed && s.resetOff]}
        >
          <Text style={s.resetText}>↺</Text>
        </Pressable>
      </View>
    </View>
  );
}

/** Bám bước rồi làm tròn, để 0.1 + 0.2 không thành 0.30000000000000004 và "về 0"
 *  thật sự là 0 chứ không phải 1e-17 (khi đó isNeutral sai mãi mãi). */
export function snap(v: number, min: number, max: number, step: number): number {
  const stepped = Math.round((v - min) / step) * step + min;
  const rounded = Math.round(Math.min(max, Math.max(min, stepped)) * 1e4) / 1e4;
  return rounded === 0 ? 0 : rounded;
}

const s = StyleSheet.create({
  wrap: {},
  head: { flexDirection: 'row', justifyContent: 'space-between', paddingRight: HIT_SIZE },
  label: { ...typography.label },
  value: { ...typography.mono },
  valueOn: { color: colors.text },
  body: { flexDirection: 'row', alignItems: 'center' },
  // Lề trái bằng nửa núm để núm không bị cắt khi ở giá trị nhỏ nhất.
  hit: { flex: 1, marginLeft: 11, height: HIT_SIZE - 4, justifyContent: 'center' },
  track: { height: 4, borderRadius: radius.pill, backgroundColor: colors.surfaceRaised },
  fill: { position: 'absolute', height: 4, borderRadius: radius.pill, backgroundColor: colors.accent },
  zero: {
    position: 'absolute',
    width: 2,
    height: 12,
    marginLeft: -1,
    backgroundColor: colors.textFaint,
  },
  knob: {
    position: 'absolute',
    width: 22,
    height: 22,
    marginLeft: -11,
    borderRadius: 11,
    backgroundColor: colors.text,
    borderWidth: 3,
    borderColor: colors.background,
  },
  reset: {
    width: HIT_SIZE,
    height: HIT_SIZE - 4,
    alignItems: 'flex-end',
    justifyContent: 'center',
    paddingRight: spacing.xs,
  },
  resetOff: { opacity: 0.2 },
  resetText: { fontSize: 18, color: colors.textMuted },
});
