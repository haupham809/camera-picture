import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { cubeProblem } from '../state/presets';
import { ORIGINAL_PRESET_ID } from '../state/look';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import type { PresetView } from './types';

export interface CubeFile {
  /** Tên gợi ý, thường là tên file bỏ đuôi. */
  name: string;
  text: string;
}

/**
 * Nhập, đổi tên và xoá preset.
 *
 * Nhập từ .cube vì đó là định dạng trao đổi mà mọi phần mềm chỉnh màu đều xuất
 * được. `.NP3` của Nikon là nhị phân không có tài liệu nên không đọc được.
 */
export function PresetsScreen({
  presets,
  loading,
  error,
  onRetry,
  onCreate,
  onRename,
  onDelete,
  pickCubeFile,
  onBack,
}: {
  presets: readonly PresetView[];
  loading?: boolean;
  error?: string | null;
  onRetry: () => void;
  /** Ba hàm dưới ném lỗi khi hỏng. */
  onCreate: (name: string, cube: string) => Promise<unknown>;
  onRename: (id: string, name: string) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
  /** Hộp chọn file. Cần thư viện native, nên thiếu nó thì chỉ còn ô dán chữ. */
  pickCubeFile?: () => Promise<CubeFile | null>;
  onBack: () => void;
}) {
  const own = presets.filter(p => p.id !== ORIGINAL_PRESET_ID);

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel="Quay lại">
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title}>Preset màu</Text>
      </View>

      <ScrollView contentContainerStyle={s.body} keyboardShouldPersistTaps="handled">
        <ImportForm onCreate={onCreate} pickCubeFile={pickCubeFile} />

        <SectionLabel>PRESET CỦA BẠN</SectionLabel>
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            <Button label="Thử lại" variant="secondary" onPress={onRetry} />
          </>
        ) : null}
        {own.length === 0 && !error ? (
          <Text style={s.hint}>{loading ? 'đang tải…' : 'Chưa có preset nào. Nhập file .cube ở trên, hoặc mở một ảnh, chỉnh màu rồi bấm "Lưu thành preset".'}</Text>
        ) : null}
        {own.map(p => (
          <PresetRow key={p.id} preset={p} onRename={onRename} onDelete={onDelete} />
        ))}
      </ScrollView>
    </View>
  );
}

function ImportForm({
  onCreate,
  pickCubeFile,
}: {
  onCreate: (name: string, cube: string) => Promise<unknown>;
  pickCubeFile?: () => Promise<CubeFile | null>;
}) {
  const [name, setName] = useState('');
  const [cube, setCube] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    const problem = name.trim() ? cubeProblem(cube) : 'Hãy đặt tên cho preset.';
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await onCreate(name.trim(), cube);
      setName('');
      setCube('');
    });
  };

  return (
    <Card style={{ gap: spacing.md }}>
      <SectionLabel>NHẬP FILE .CUBE</SectionLabel>
      {pickCubeFile ? (
        <Button
          label="Chọn file .cube"
          variant="secondary"
          disabled={busy}
          onPress={() =>
            void run(async () => {
              const f = await pickCubeFile();
              if (!f) return;
              setCube(f.text);
              setName(n => n || f.name);
            })
          }
        />
      ) : null}
      <Field label="Tên preset">
        <Input value={name} onChangeText={setName} placeholder="Wedding Warm" />
      </Field>
      <Field label="Nội dung .cube" hint="Mở file .cube bằng trình soạn thảo rồi dán toàn bộ vào đây.">
        <Input
          value={cube}
          onChangeText={setCube}
          multiline
          numberOfLines={5}
          autoCapitalize="none"
          autoCorrect={false}
          style={s.cube}
          placeholder={'LUT_3D_SIZE 33\n0.000 0.000 0.000\n…'}
        />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label="Nhập preset" loading={busy} onPress={submit} />
    </Card>
  );
}

function PresetRow({
  preset,
  onRename,
  onDelete,
}: {
  preset: PresetView;
  onRename: (id: string, name: string) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
}) {
  const [mode, setMode] = useState<'view' | 'rename' | 'delete'>('view');
  const [name, setName] = useState(preset.name);
  const { busy, error, run } = useAction();

  return (
    <Card style={{ gap: spacing.md }}>
      {mode === 'rename' ? (
        <Input value={name} onChangeText={setName} autoFocus accessibilityLabel="Tên mới" />
      ) : (
        <View>
          <Text style={s.name}>{preset.name}</Text>
          {preset.basic ? <Text style={s.hint}>Bộ chỉnh màu bạn đã lưu</Text> : null}
        </View>
      )}
      {mode === 'delete' ? (
        <Notice tone="warning">
          {preset.basic
            ? 'Ảnh đã chỉnh theo preset này vẫn giữ nguyên màu.'
            : 'Ảnh đang dùng preset này sẽ hiện lại màu gốc.'}
        </Notice>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}

      <View style={s.actions}>
        {mode === 'view' ? (
          <>
            <Button
              label="Đổi tên"
              variant="secondary"
              onPress={() => {
                setName(preset.name);
                setMode('rename');
              }}
            />
            <Button label="Xoá" variant="danger" onPress={() => setMode('delete')} />
          </>
        ) : (
          <>
            {mode === 'rename' ? (
              <Button
                label="Lưu tên"
                loading={busy}
                disabled={!name.trim()}
                onPress={() =>
                  void run(() => onRename(preset.id, name)).then(ok => ok && setMode('view'))
                }
              />
            ) : (
              <Button
                label="Xác nhận xoá"
                variant="danger"
                loading={busy}
                onPress={() => void run(() => onDelete(preset.id))}
              />
            )}
            <Button label="Huỷ" variant="ghost" disabled={busy} onPress={() => setMode('view')} />
          </>
        )}
      </View>
    </Card>
  );
}

const s = StyleSheet.create({
  wrap: { flex: 1, backgroundColor: colors.background },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingTop: spacing.lg,
    paddingBottom: spacing.md,
  },
  backBtn: { paddingHorizontal: spacing.md, paddingVertical: spacing.xs },
  back: { fontSize: 30, color: colors.textMuted, lineHeight: 32 },
  title: { ...typography.title, fontSize: 20 },
  body: { padding: spacing.lg, gap: spacing.lg, paddingBottom: spacing.xxl },
  hint: { ...typography.caption },
  cube: { minHeight: 110, textAlignVertical: 'top', fontSize: 12 },
  name: { ...typography.heading, fontSize: 15 },
  actions: { flexDirection: 'row', gap: spacing.sm },
});
