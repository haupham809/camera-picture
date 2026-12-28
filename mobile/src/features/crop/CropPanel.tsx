import { t } from '../../i18n';
import { StyleSheet, View } from 'react-native';
import { cropWithAspect, isNeutralCrop, MAX_ANGLE, type Crop } from '../../color/crop';
import { Button } from '../../ui/components';
import { spacing } from '../../ui/theme';
import { AdjustSlider } from '../adjust/AdjustSlider';
import { ChipGroup, PanelHeader } from '../widgets';

interface AspectOption {
  value: string;
  label: string;
  ratio: number | null;
}

const ASPECTS: readonly AspectOption[] = [
  { value: 'free', get label() { return t('free'); }, ratio: null },
  { value: '1:1', label: '1:1', ratio: 1 },
  { value: '4:5', label: '4:5', ratio: 4 / 5 },
  { value: '3:2', label: '3:2', ratio: 3 / 2 },
];

/** Góc hiện có gần tỉ lệ nào nhất (sai lệch dưới 0,2%), không thì "tự do". */
export function activeAspect(value: Crop, nat: { w: number; h: number } | null): string {
  if (!nat || nat.w <= 0 || nat.h <= 0) return 'free';
  const aspect = (value.w * nat.w) / (value.h * nat.h);
  for (const a of ASPECTS) {
    if (a.ratio !== null && Math.abs(aspect - a.ratio) / a.ratio < 0.002) return a.value;
  }
  return 'free';
}

/** Dấu cộng luôn hiện để phân biệt hai chiều; dùng dấu trừ thật khỏi lẫn gạch nối. */
export function formatAngle(v: number): string {
  const sign = v > 0 ? '+' : v < 0 ? '−' : '';
  return `${sign}${Math.abs(v).toFixed(1)}°`;
}

/**
 * Bảng cắt & xoay thẳng.
 *
 * Cùng nguyên tắc với AdjustPanel: không giữ trạng thái, `onChange` bắn liên tục
 * trong lúc kéo (vẽ ngay ở mỗi khung hình), chỉ `onCommit` khi thả tay mới lưu.
 * Nhờ vậy hoàn tác/làm lại và đồng bộ server đi chung đúng một đường với màu.
 */
export function CropPanel({
  value,
  nat,
  onChange,
  onCommit,
  onReset,
  onCancel,
  onApply,
}: {
  value: Crop;
  /** Kích thước ảnh đã xoay đúng chiều (pixel); null khi ảnh chưa nạp xong. */
  nat: { w: number; h: number } | null;
  onChange: (next: Crop, gesture: string | null) => void;
  onCommit: () => void;
  onReset: () => void;
  onCancel: () => void;
  onApply: () => void;
}) {
  const aspect = activeAspect(value, nat);
  const pickAspect = (v: string) => {
    const opt = ASPECTS.find(a => a.value === v);
    if (!opt?.ratio || !nat) return;
    onChange(cropWithAspect(value, nat.w, nat.h, opt.ratio), null);
    onCommit();
  };

  return (
    <View style={s.wrap}>
      <PanelHeader title={t('crop_rotate')} subtitle={t('drag_the_frame_to_crop_drag_the_bar_to_straighte')} />

      <ChipGroup label={t('frame_ratio')} options={ASPECTS} value={aspect} onChange={pickAspect} scroll />

      <AdjustSlider
        label={t('rotation_angle')}
        value={value.angle}
        min={-MAX_ANGLE}
        max={MAX_ANGLE}
        step={0.05}
        neutral={0}
        text={formatAngle(value.angle)}
        onChange={v => onChange({ ...value, angle: v }, 'crop-angle')}
        onEnd={onCommit}
        onReset={() => {
          onChange({ ...value, angle: 0 }, null);
          onCommit();
        }}
      />

      <View style={s.actions}>
        <Button
          label={t('reset')}
          variant="ghost"
          disabled={isNeutralCrop(value)}
          onPress={onReset}
          style={s.action}
        />
        <Button label={t('cancel')} variant="secondary" onPress={onCancel} style={s.action} />
        <Button label={t('apply')} onPress={onApply} style={s.action} />
      </View>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm },
  actions: { flexDirection: 'row', gap: spacing.sm },
  action: { flex: 1, paddingHorizontal: spacing.sm },
});
