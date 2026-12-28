import { t } from '../../i18n';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import {
  BASIC_ADJUST_KEYS,
  HSL_BANDS,
  HSL_CHANNELS,
  isNeutral,
  NEUTRAL,
  sameAdjustments,
  type Adjustments,
  type HslBand,
} from '../../color/adjust';
import { VIGNETTE_GRAIN_KEYS, type VignetteGrainKeyInfo } from '../../color/vignetteGrain';
import { Button, Divider, Input } from '../../ui/components';
import { colors, HIT_SIZE, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import { ErrorText, IconButton, PanelHeader } from '../widgets';
import { AdjustSlider } from './AdjustSlider';
import { ToneCurveSection } from './ToneCurveSection';

/** Cường độ thuộc về preset nên không có trong ADJUST_KEYS, nhưng người dùng chỉnh
 *  nó cùng lúc với phần còn lại. */
const AMOUNT = { key: 'amount', get label() { return t('preset_strength'); }, min: 0, max: 1, step: 0.01 } as const;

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
  const keys = hasPreset ? [AMOUNT, ...BASIC_ADJUST_KEYS] : BASIC_ADJUST_KEYS;

  return (
    <View style={s.wrap}>
      {onUndo && onRedo ? (
        <PanelHeader title={t('adjust_color')}>
          <IconButton icon="↶" label={t('undo')} onPress={onUndo} disabled={!canUndo} />
          <IconButton icon="↷" label={t('redo')} onPress={onRedo} disabled={!canRedo} />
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
        <HSLSection value={value} onChange={onChange} onCommit={onCommit} />
        <ToneCurveSection value={value} onChange={onChange} onCommit={onCommit} />
        <VignetteGrainSection value={value} onChange={onChange} onCommit={onCommit} />
        {onSavePreset ? <SavePreset disabled={isNeutral(value)} onSave={onSavePreset} /> : null}
      </ScrollView>

      <Divider />
      <View style={s.actions}>
        {onCopy ? (
          <Button label={t('copy_look')} variant="secondary" onPress={onCopy} style={s.action} />
        ) : null}
        {onCopy || onPaste ? (
          <Button
            label={t('paste_look')}
            variant="secondary"
            onPress={onPaste}
            disabled={!onPaste}
            style={s.action}
          />
        ) : null}
        <Button
          label={t('reset_all')}
          variant="ghost"
          // Không dùng isNeutral: hàm đó bỏ qua cường độ, và nút sẽ mờ dù còn thứ để đặt lại.
          disabled={value.amount === NEUTRAL.amount && sameAdjustments(value, NEUTRAL)}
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

/**
 * Bộ pha màu HSL: chọn một trong 8 dải màu, rồi kéo ba thanh của riêng dải đó.
 * Chỉ chọn dải đang xem là trạng thái giao diện — mọi giá trị vẫn nằm phẳng trong
 * `value` để hoàn tác, chép/dán và preset chạy như bảy thanh kia.
 */
function HSLSection({
  value,
  onChange,
  onCommit,
}: {
  value: Adjustments;
  onChange: (next: Adjustments, gesture: string | null) => void;
  onCommit: () => void;
}) {
  const [bandId, setBandId] = useState<HslBand>('Red');
  const band = HSL_BANDS.find(b => b.id === bandId) ?? HSL_BANDS[0]!;
  const bandNeutral = HSL_CHANNELS.every(c => value[band.keys[c.channel]] === 0);

  return (
    <View style={s.hsl}>
      <View style={s.hslHead}>
        <Text role="heading" style={s.hslTitle}>
          HSL
        </Text>
        <Pressable
          role="button"
          aria-label={t('reset_p0_band', { p0: band.name })}
          aria-disabled={bandNeutral}
          disabled={bandNeutral}
          onPress={() => {
            const reset = { ...value };
            for (const c of HSL_CHANNELS) reset[band.keys[c.channel]] = 0;
            onChange(reset, null);
            onCommit();
          }}
          style={[s.hslReset, bandNeutral && s.hslResetOff]}
        >
          <Text style={s.hslResetText}>{t('reset_p0', { p0: band.name })}</Text>
        </Pressable>
      </View>

      {/* Cuộn ngang trong khung cắt: nếu không, dải nút kéo giãn chiều rộng cha. */}
      <View style={s.chipClip} role="radiogroup" aria-label={t('hsl_color_band')}>
        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.chips}>
          {HSL_BANDS.map(b => {
            const active = b.id === band.id;
            const changed = HSL_CHANNELS.some(c => value[b.keys[c.channel]] !== 0);
            return (
              <Pressable
                key={b.id}
                role="radio"
                aria-checked={active}
                aria-label={t('p0_band', { p0: b.name })}
                onPress={() => setBandId(b.id)}
                style={({ pressed }) => [
                  s.chip,
                  changed && s.chipChanged,
                  active && s.chipOn,
                  pressed && s.pressed,
                ]}
              >
                <View style={[s.swatch, { backgroundColor: b.colour }]} />
                <Text style={[s.chipText, active && s.chipTextOn]}>{b.name}</Text>
              </Pressable>
            );
          })}
        </ScrollView>
      </View>

      {HSL_CHANNELS.map(c => {
        const key = band.keys[c.channel];
        return (
          <AdjustSlider
            key={key}
            label={c.label}
            value={value[key]}
            min={-1}
            max={1}
            step={0.01}
            neutral={0}
            text={formatAdjust(key, value[key])}
            onChange={v => onChange({ ...value, [key]: v }, key)}
            onEnd={onCommit}
            onReset={() => {
              onChange({ ...value, [key]: 0 }, null);
              onCommit();
            }}
          />
        );
      })}
    </View>
  );
}

/**
 * Tối góc và hạt phim: hai nhóm thanh riêng, cùng đi vào `value` phẳng như bảy
 * thanh cơ bản và bộ HSL nên hoàn tác, chép/dán, preset và lịch sử chạy như nhau.
 * Mỗi thanh có nút ↺ riêng (về 0); "Đặt lại hết" ở đáy bảng đưa cả hai nhóm về 0.
 */
function VignetteGrainSection({
  value,
  onChange,
  onCommit,
}: {
  value: Adjustments;
  onChange: (next: Adjustments, gesture: string | null) => void;
  onCommit: () => void;
}) {
  const groups: { title: string; keys: readonly VignetteGrainKeyInfo[] }[] = [
    { title: t('vignette'), keys: VIGNETTE_GRAIN_KEYS.filter(k => k.key.startsWith('vignette')) },
    { title: t('film_grain'), keys: VIGNETTE_GRAIN_KEYS.filter(k => k.key.startsWith('grain')) },
  ];
  return (
    <View style={s.hsl}>
      {groups.map(g => (
        <View key={g.title} style={s.vgGroup}>
          <Text role="heading" style={s.hslTitle}>
            {g.title}
          </Text>
          {g.keys.map(k => (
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
        </View>
      ))}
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
      <Button label={t('save_as_preset')} variant="secondary" disabled={disabled} onPress={() => setNaming(true)} />
    );
  }
  return (
    <View style={s.save}>
      <Input
        value={name}
        onChangeText={setName}
        autoFocus
        placeholder={t('preset_name')}
        accessibilityLabel={t('preset_name')}
      />
      {error ? <ErrorText>{error}</ErrorText> : null}
      <View style={s.actions}>
        <Button
          label={t('save')}
          loading={busy}
          disabled={disabled || !name.trim()}
          onPress={() => void run(() => onSave(name.trim())).then(ok => ok && close())}
          style={s.action}
        />
        <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={close} style={s.action} />
      </View>
    </View>
  );
}

/** Phơi sáng hiện theo EV vì đó là đơn vị nhiếp ảnh gia nghĩ bằng; phần còn lại
 *  theo thang −100..100 quen thuộc. Dấu cộng luôn hiện để phân biệt hai chiều. */
export function formatAdjust(key: keyof Adjustments, v: number): string {
  if (key === 'amount') return `${Math.round(v * 100)}%`;
  if (key === 'grainAmount') return `${Math.round(v * 100)}`;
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

  hsl: { gap: spacing.xs, paddingTop: spacing.sm },
  vgGroup: { gap: spacing.xs, paddingTop: spacing.sm },
  hslHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between', minHeight: HIT_SIZE },
  hslTitle: { ...typography.label, color: colors.text },
  hslReset: { paddingHorizontal: spacing.sm, minHeight: HIT_SIZE, justifyContent: 'center' },
  hslResetOff: { opacity: 0.35 },
  hslResetText: { ...typography.caption, color: colors.accent },
  chipClip: { overflow: 'hidden' },
  chips: { flexDirection: 'row', gap: spacing.sm, paddingVertical: 2 },
  chip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.xs,
    minHeight: HIT_SIZE,
    paddingHorizontal: spacing.md,
    borderRadius: radius.pill,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
  chipChanged: { borderColor: colors.textMuted },
  chipOn: { borderColor: colors.accent, backgroundColor: colors.accent + '22' },
  chipText: { ...typography.caption, color: colors.textMuted },
  chipTextOn: { color: colors.text },
  swatch: { width: 12, height: 12, borderRadius: 6 },
  pressed: { opacity: 0.7 },
});
