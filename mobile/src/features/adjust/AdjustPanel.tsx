import { useState } from 'react';
import { ScrollView, StyleSheet, View } from 'react-native';
import { ADJUST_KEYS, isNeutral, NEUTRAL, type Adjustments } from '../../color/adjust';
import { Button, Divider, Input } from '../../ui/components';
import { colors, spacing } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import { ErrorText, IconButton, PanelHeader } from '../widgets';
import { AdjustSlider } from './AdjustSlider';
import { shallowEqual } from './history';

/** Cường độ thuộc về preset nên không có trong ADJUST_KEYS, nhưng người dùng chỉnh
 *  nó cùng lúc với phần còn lại. */
const AMOUNT = { key: 'amount', label: 'Cường độ preset', min: 0, max: 1, step: 0.01 } as const;

/**
 * Bảng chỉnh màu.
 *
 * Không giữ trạng thái: giá trị và lịch sử nằm ở bên gọi (xem ./history), vì cùng
 * một giá trị còn phải đi vào shader và vào hàng đợi lưu.
 *
 * `onChange` bắn liên tục trong lúc kéo. Bên gọi vẽ lại ngay ở mỗi lần, nhưng CHỈ
 * lưu lên máy chủ ở `onCommit` — không thì một lần kéo là 60 request mỗi giây.
 */
export function AdjustPanel({
  value,
  onChange,
  onCommit,
  canUndo,
  canRedo,
  onUndo,
  onRedo,
  onCopy,
  onPaste,
  onSavePreset,
  hasPreset = true,
}: {
  value: Adjustments;
  /** `gesture` là khoá gộp cho lịch sử; null nghĩa là một bước riêng. */
  onChange: (next: Adjustments, gesture: string | null) => void;
  /** Kết thúc một cử chỉ kéo. */
  onCommit: () => void;
  canUndo?: boolean;
  canRedo?: boolean;
  /** Bỏ trống khi bên gọi đặt nút hoàn tác ở chỗ khác: hàng tiêu đề được bỏ hẳn
   *  để nhường chiều cao cho ảnh. */
  onUndo?: () => void;
  onRedo?: () => void;
  onCopy?: () => void;
  /** Bỏ trống khi chưa có gì để dán: nút sẽ mờ đi. */
  onPaste?: () => void;
  /** Lưu các giá trị này thành preset. Ném lỗi khi hỏng. */
  onSavePreset?: (name: string) => Promise<unknown>;
  /** Không có preset thì cường độ LUT không tác động gì, nên ẩn đi. */
  hasPreset?: boolean;
}) {
  const keys = hasPreset ? [AMOUNT, ...ADJUST_KEYS] : ADJUST_KEYS;

  return (
    <View style={s.wrap}>
      {onUndo && onRedo ? (
        <PanelHeader title="Chỉnh màu">
          <IconButton icon="↶" label="Hoàn tác" onPress={onUndo} disabled={!canUndo} />
          <IconButton icon="↷" label="Làm lại" onPress={onRedo} disabled={!canRedo} />
        </PanelHeader>
      ) : null}

      <ScrollView style={s.scroll} contentContainerStyle={s.list}>
        {keys.map(k => (
          <AdjustSlider
            key={k.key}
            label={k.label}
            value={value[k.key]}
            min={k.min}
            max={k.max}
            step={k.step}
            neutral={NEUTRAL[k.key]}
            text={formatAdjust(k.key, value[k.key])}
            onChange={v => onChange({ ...value, [k.key]: v }, k.key)}
            onEnd={onCommit}
            onReset={() => {
              onChange({ ...value, [k.key]: NEUTRAL[k.key] }, null);
              onCommit();
            }}
          />
        ))}
        {onSavePreset ? <SavePreset disabled={isNeutral(value)} onSave={onSavePreset} /> : null}
      </ScrollView>

      <Divider />
      <View style={s.actions}>
        {onCopy ? (
          <Button label="Chép look" variant="secondary" onPress={onCopy} style={s.action} />
        ) : null}
        {onCopy || onPaste ? (
          <Button
            label="Dán look"
            variant="secondary"
            onPress={onPaste}
            disabled={!onPaste}
            style={s.action}
          />
        ) : null}
        <Button
          label="Đặt lại hết"
          variant="ghost"
          // Không dùng isNeutral: hàm đó bỏ qua cường độ, và nút sẽ mờ dù còn thứ để đặt lại.
          disabled={shallowEqual<Adjustments>(value, NEUTRAL)}
          onPress={() => {
            onChange({ ...NEUTRAL }, null);
            onCommit();
          }}
          style={s.action}
        />
      </View>
    </View>
  );
}

function SavePreset({ disabled, onSave }: { disabled: boolean; onSave: (name: string) => Promise<unknown> }) {
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState('');
  const { busy, error, setError, run } = useAction();
  const close = () => {
    setNaming(false);
    setName('');
    setError(null);
  };

  if (!naming) {
    return (
      <Button label="Lưu thành preset" variant="secondary" disabled={disabled} onPress={() => setNaming(true)} />
    );
  }
  return (
    <View style={s.save}>
      <Input
        value={name}
        onChangeText={setName}
        autoFocus
        placeholder="Tên preset"
        accessibilityLabel="Tên preset"
      />
      {error ? <ErrorText>{error}</ErrorText> : null}
      <View style={s.actions}>
        <Button
          label="Lưu"
          loading={busy}
          disabled={disabled || !name.trim()}
          onPress={() => void run(() => onSave(name.trim())).then(ok => ok && close())}
          style={s.action}
        />
        <Button label="Huỷ" variant="ghost" disabled={busy} onPress={close} style={s.action} />
      </View>
    </View>
  );
}

/** Phơi sáng hiện theo EV vì đó là đơn vị nhiếp ảnh gia nghĩ bằng; phần còn lại
 *  theo thang −100..100 quen thuộc. Dấu cộng luôn hiện để phân biệt hai chiều. */
export function formatAdjust(key: keyof Adjustments, v: number): string {
  if (key === 'amount') return `${Math.round(v * 100)}%`;
  const sign = v > 0 ? '+' : v < 0 ? '−' : '';
  const abs = Math.abs(v);
  return key === 'exposure' ? `${sign}${abs.toFixed(2)} EV` : `${sign}${Math.round(abs * 100)}`;
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background, padding: spacing.lg, gap: spacing.sm },
  scroll: { flex: 1 },
  list: { gap: spacing.xs, paddingBottom: spacing.md },
  save: { gap: spacing.sm },
  actions: { flexDirection: 'row', gap: spacing.sm },
  action: { flex: 1, paddingHorizontal: spacing.sm },
});
