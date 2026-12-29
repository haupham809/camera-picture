import { t } from '../i18n';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { cubeProblem } from '../state/presets';
import { ORIGINAL_PRESET_ID } from '../state/look';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import { ReferenceLookSection, type ReferenceLookActions } from '../features/adjust/ReferenceLookSection';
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
  referenceLook,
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
  /** Khớp màu theo ảnh mẫu. Vắng thì không hiện mục này (ví dụ bản xem trước tĩnh). */
  referenceLook?: ReferenceLookActions;
  onBack: () => void;
}) {
  const own = presets.filter(p => p.id !== ORIGINAL_PRESET_ID);

  return (
    <View style={s.wrap}>
      <View style={s.header}>
        <Pressable onPress={onBack} style={s.backBtn} accessibilityLabel={t('back')}>
          <Text style={s.back}>‹</Text>
        </Pressable>
        <Text style={s.title}>{t('color_presets')}</Text>
      </View>

      <ScrollView contentContainerStyle={s.body} keyboardShouldPersistTaps="handled">
        <ImportForm onCreate={onCreate} pickCubeFile={pickCubeFile} />

        <ReferenceLookSection look={referenceLook} />

        <SectionLabel>{t('presets_yours_section')}</SectionLabel>
        {error ? (
          <>
            <Notice tone="danger">{error}</Notice>
            <Button label={t('try_again')} variant="secondary" onPress={onRetry} />
          </>
        ) : null}
        {own.length === 0 && !error ? (
          <Text style={s.hint}>{loading ? t('loading') : t('no_presets_yet_import_a_cube_file_above_or_open')}</Text>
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
    const problem = name.trim() ? cubeProblem(cube) : t('please_name_the_preset');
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
      <SectionLabel>{t('import_cube_section')}</SectionLabel>
      {pickCubeFile ? (
        <Button
          label={t('choose_cube_file')}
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
      <Field label={t('preset_name')}>
        <Input value={name} onChangeText={setName} placeholder="Wedding Warm" />
      </Field>
      <Field label={t('cube_contents')} hint={t('open_the_cube_file_in_a_text_editor_and_paste_ev')}>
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
      <Button label={t('import_preset')} loading={busy} onPress={submit} />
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
        <Input value={name} onChangeText={setName} autoFocus accessibilityLabel={t('new_name')} />
      ) : (
        <View>
          <Text style={s.name}>{preset.name}</Text>
          {preset.basic ? <Text style={s.hint}>{t('color_looks_you_saved')}</Text> : null}
        </View>
      )}
      {mode === 'delete' ? (
        <Notice tone="warning">
          {preset.basic
            ? t('photos_edited_with_this_preset_keep_their_color')
            : t('photos_using_this_preset_will_show_the_original')}
        </Notice>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}

      <View style={s.actions}>
        {mode === 'view' ? (
          <>
            <Button
              label={t('rename')}
              variant="secondary"
              onPress={() => {
                setName(preset.name);
                setMode('rename');
              }}
            />
            <Button label={t('delete')} variant="danger" onPress={() => setMode('delete')} />
          </>
        ) : (
          <>
            {mode === 'rename' ? (
              <Button
                label={t('save_name')}
                loading={busy}
                disabled={!name.trim()}
                onPress={() =>
                  void run(() => onRename(preset.id, name)).then(ok => ok && setMode('view'))
                }
              />
            ) : (
              <Button
                label={t('confirm_delete')}
                variant="danger"
                loading={busy}
                onPress={() => void run(() => onDelete(preset.id))}
              />
            )}
            <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={() => setMode('view')} />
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
