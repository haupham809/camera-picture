import { t } from '../../i18n';
import { useRef, useState, type ReactNode } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { arrowKeys, useHorizontalDrag } from '../useHorizontalDrag';

const STEP = 0.05;

/**
 * So sánh trước / sau.
 *
 * Nhận hai lớp ảnh đã dựng sẵn thay vì nhận URI và preset: cách dựng màu là việc
 * của GradedImage, và nó khác nhau giữa máy thật với bản xem trước. Hai lớp PHẢI
 * cùng kích thước `width` x `height`, nếu không hai nửa ảnh sẽ lệch nhau ở vạch.
 *
 * Có cả hai cách xem vì chúng trả lời hai câu hỏi khác nhau: vạch kéo để soi một
 * vùng (màu da), giữ để cảm nhận tổng thể — mắt nhận ra khác biệt nhỏ tốt nhất khi
 * hai ảnh thay nhau ở cùng một chỗ.
 */
export function CompareView({
  before,
  after,
  width,
  height,
  mode = 'split',
  initialSplit = 0.5,
}: {
  before: ReactNode;
  after: ReactNode;
  width: number;
  height: number;
  mode?: 'split' | 'hold';
  /** 0..1, phần bên trái hiển thị ảnh gốc. */
  initialSplit?: number;
}) {
  const [split, setSplit] = useState(clamp(initialSplit));
  const [held, setHeld] = useState(false);
  const start = useRef(split);

  const pan = useHorizontalDrag(
    {
      onStart: () => {
        start.current = split;
      },
      onMove: dx => {
        if (width > 0) setSplit(clamp(start.current + dx / width));
      },
    },
    // Vạch chia không nằm trong danh sách cuộn, nên nhận ngay khi chạm.
    { claimOnTouch: true },
  );
  const nudge = (dir: 1 | -1) => setSplit(v => clamp(Math.round((v + dir * STEP) * 100) / 100));

  const shown = mode === 'split' ? split : held ? 1 : 0;
  const x = shown * width;
  const percent = Math.round(split * 100);

  return (
    <View style={{ width, height, overflow: 'hidden', backgroundColor: colors.canvas }}>
      <View style={StyleSheet.absoluteFill}>{after}</View>
      {/* Cắt bằng khung ngoài, ảnh bên trong giữ nguyên bề rộng — co ảnh theo vạch
          sẽ làm hai nửa lệch tỷ lệ. */}
      <View style={[s.before, { width: x, height }]}>
        <View style={{ width, height }}>{before}</View>
      </View>

      {shown > 0.15 ? <Tag side="left" label={t('original')} /> : null}
      {shown < 0.85 ? <Tag side="right" label={t('edited')} /> : null}

      {mode === 'split' ? (
        <View
          style={[s.handle, { left: x - HIT_SIZE / 2 }]}
          accessible
          role="slider"
          tabIndex={0}
          aria-label={t('before_and_after_compare_divider')}
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
          aria-valuetext={t('original_photo_shows_p0', { p0: percent })}
          accessibilityActions={[{ name: 'increment' }, { name: 'decrement' }]}
          onAccessibilityAction={e => nudge(e.nativeEvent.actionName === 'increment' ? 1 : -1)}
          {...arrowKeys(nudge)}
          {...pan}
        >
          <View style={s.line} pointerEvents="none" />
          <View style={s.grip} pointerEvents="none">
            <Text style={s.gripText}>‹ ›</Text>
          </View>
        </View>
      ) : (
        <Pressable
          style={[s.hold, held && s.holdOn]}
          role="button"
          aria-pressed={held}
          aria-label={held ? t('viewing_the_original') : t('view_original')}
          accessibilityHint={t('hold_to_view_the_original_release_to_return_to_t')}
          onPressIn={() => setHeld(true)}
          onPressOut={() => setHeld(false)}
          // Trình đọc màn hình chỉ gửi được "kích hoạt", không giữ được: khi đó
          // chuyển thành bật/tắt để tính năng vẫn dùng được.
          accessibilityActions={[{ name: 'activate' }]}
          onAccessibilityAction={() => setHeld(h => !h)}
        >
          <Text style={s.holdText}>{held ? t('viewing_the_original') : t('hold_to_view_original')}</Text>
        </Pressable>
      )}
    </View>
  );
}

function Tag({ side, label }: { side: 'left' | 'right'; label: string }) {
  return (
    <View style={[s.tag, side === 'left' ? { left: spacing.md } : { right: spacing.md }]} pointerEvents="none">
      <Text style={s.tagText}>{label}</Text>
    </View>
  );
}

const clamp = (v: number) => Math.min(1, Math.max(0, v));

const s = StyleSheet.create({
  before: { position: 'absolute', left: 0, top: 0, overflow: 'hidden' },
  handle: {
    position: 'absolute',
    top: 0,
    bottom: 0,
    width: HIT_SIZE,
    alignItems: 'center',
    justifyContent: 'center',
  },
  line: { position: 'absolute', top: 0, bottom: 0, width: 2, backgroundColor: colors.text },
  grip: {
    width: 36,
    height: 36,
    borderRadius: 18,
    backgroundColor: colors.text,
    alignItems: 'center',
    justifyContent: 'center',
  },
  gripText: { fontSize: 16, fontWeight: '700', color: colors.background, userSelect: 'none' },
  tag: {
    position: 'absolute',
    top: spacing.md,
    backgroundColor: 'rgba(0,0,0,0.6)',
    paddingHorizontal: spacing.sm,
    paddingVertical: 3,
    borderRadius: radius.pill,
  },
  tagText: { ...typography.caption, color: colors.text },
  hold: {
    position: 'absolute',
    bottom: spacing.lg,
    alignSelf: 'center',
    minHeight: HIT_SIZE,
    paddingHorizontal: spacing.lg,
    borderRadius: radius.pill,
    backgroundColor: 'rgba(0,0,0,0.65)',
    borderWidth: 1,
    borderColor: colors.border,
    justifyContent: 'center',
  },
  holdOn: { borderColor: colors.text },
  holdText: { ...typography.label, color: colors.text },
});
