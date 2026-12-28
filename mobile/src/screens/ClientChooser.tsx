import { useMemo, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import type { ClientInput } from '../api/client';
import { cleanClientInput, clientProblem } from '../state/clientBook';
import { Button, Field, Input, Notice, Pill } from '../ui/components';
import { colors, radius, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import type { ClientView } from './types';

/**
 * Chọn khách cho một buổi chụp: chọn trong sổ, nhập tên tự do (tương thích cũ),
 * hoặc tạo khách mới ngay tại đây. Màn hình thuần trình bày, không gọi mạng trực
 * tiếp ngoài callback onCreateClient.
 */
export function ClientChooser({
  clients,
  selectedId,
  onSelect,
  freeText,
  onFreeTextChange,
  onCreateClient,
  disabled,
}: {
  clients: readonly ClientView[];
  selectedId: string | null;
  onSelect: (id: string | null) => void;
  freeText: string;
  onFreeTextChange: (text: string) => void;
  onCreateClient?: (input: ClientInput) => Promise<ClientView>;
  disabled?: boolean;
}) {
  const [filter, setFilter] = useState('');
  const [newOpen, setNewOpen] = useState(false);
  const shown = useMemo(() => {
    const q = filter.trim().toLocaleLowerCase();
    if (!q) return clients;
    return clients.filter(c =>
      [c.name, c.phone, c.email].some(v => v.toLocaleLowerCase().includes(q)),
    );
  }, [clients, filter]);

  return (
    <View style={s.wrap}>
      <Text style={s.label}>Khách hàng (không bắt buộc)</Text>
      {clients.length > 0 ? (
        <>
          <Input
            value={filter}
            onChangeText={setFilter}
            placeholder="Tìm trong sổ khách"
            aria-label="Tìm trong sổ khách"
            autoCorrect={false}
            autoCapitalize="none"
            editable={!disabled}
          />
          <View style={s.list}>
            {shown.slice(0, 8).map(c => {
              const active = selectedId === c.id;
              return (
                <Pressable
                  key={c.id}
                  accessibilityRole="button"
                  accessibilityLabel={`Chọn khách ${c.name}`}
                  disabled={disabled}
                  onPress={() => onSelect(c.id)}
                  style={({ pressed }) => [s.option, active && s.optionActive, pressed && { opacity: 0.75 }]}
                >
                  <View style={{ flex: 1 }}>
                    <Text style={s.name} numberOfLines={1}>{c.name}</Text>
                    {c.phone || c.email ? (
                      <Text style={s.sub} numberOfLines={1}>{[c.phone, c.email].filter(Boolean).join(' · ')}</Text>
                    ) : null}
                  </View>
                  {active ? <Pill label="ĐÃ CHỌN" tone="accent" /> : null}
                </Pressable>
              );
            })}
          </View>
        </>
      ) : null}
      <Pressable
        accessibilityRole="button"
        accessibilityLabel="Dùng tên khách tự do"
        disabled={disabled}
        onPress={() => onSelect(null)}
        style={({ pressed }) => [s.option, selectedId === null && s.optionActive, pressed && { opacity: 0.75 }]}
      >
        <Text style={s.sub}>Tên tự do (không gắn sổ khách)</Text>
        {selectedId === null ? <Pill label="ĐÃ CHỌN" tone="accent" /> : null}
      </Pressable>
      {selectedId === null ? (
        <Input
          value={freeText}
          onChangeText={onFreeTextChange}
          placeholder="Tên khách, ví dụ Chị Lan"
          aria-label="Tên khách tự do"
          editable={!disabled}
          maxLength={120}
        />
      ) : null}
      {onCreateClient ? (
        newOpen ? (
          <NewClientInline
            disabled={disabled}
            onCancel={() => setNewOpen(false)}
            onCreate={async input => {
              const made = await onCreateClient(input);
              onSelect(made.id);
              setNewOpen(false);
            }}
          />
        ) : (
          <Button label="Khách mới" variant="secondary" disabled={disabled} onPress={() => setNewOpen(true)} />
        )
      ) : null}
    </View>
  );
}

function NewClientInline({
  onCreate,
  onCancel,
  disabled,
}: {
  onCreate: (input: ClientInput) => Promise<void>;
  onCancel: () => void;
  disabled?: boolean;
}) {
  const [input, setInput] = useState<ClientInput>({ name: '', phone: '', email: '', note: '' });
  const { busy, error, setError, run } = useAction();
  const set = (patch: Partial<ClientInput>) => setInput(v => ({ ...v, ...patch }));
  const locked = busy || disabled;

  const submit = () => {
    const problem = clientProblem(input);
    if (problem) {
      setError(problem);
      return;
    }
    void run(() => onCreate(cleanClientInput(input)));
  };

  return (
    <View style={s.newBox}>
      <Text style={s.name}>Khách mới</Text>
      <Field label="Tên">
        <Input value={input.name} onChangeText={name => set({ name })} editable={!locked} maxLength={120} />
      </Field>
      <Field label="Điện thoại">
        <Input
          value={input.phone}
          onChangeText={phone => set({ phone })}
          editable={!locked}
          keyboardType="phone-pad"
          maxLength={40}
        />
      </Field>
      <Field label="Email">
        <Input
          value={input.email}
          onChangeText={email => set({ email })}
          editable={!locked}
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="email-address"
          maxLength={254}
        />
      </Field>
      <Field label="Ghi chú">
        <Input value={input.note} onChangeText={note => set({ note })} editable={!locked} multiline maxLength={2000} />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label="Tạo và chọn" loading={busy} disabled={disabled} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm },
  label: { ...typography.label },
  list: { gap: spacing.xs },
  option: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: spacing.sm,
    minHeight: 44,
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surfaceRaised,
  },
  optionActive: { borderColor: colors.accent },
  name: { ...typography.body, fontWeight: '600' },
  sub: { ...typography.caption },
  newBox: {
    gap: spacing.sm,
    padding: spacing.md,
    borderRadius: radius.md,
    borderWidth: 1,
    borderColor: colors.border,
    backgroundColor: colors.surface,
  },
});
