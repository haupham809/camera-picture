import { t } from '../i18n';
import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { cubeProblem } from '../state/presets';
import { presetUsage, type StudioPresetView } from '../state/studioPresets';
import { ORIGINAL_PRESET_ID } from '../state/look';
import { Button, Card, Field, Input, Notice, Pill, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import { ReferenceLookSection, type ReferenceLookActions } from '../features/adjust/ReferenceLookSection';
import type { PresetView } from './types';

export interface CubeFile {
  /** Tên gợi ý, thường là tên file bỏ đuôi. */
  name: string;
  text: string;
}

/** Dữ liệu và thao tác khu "Preset studio" trong màn hình preset. */
export interface StudioPresetsActions {
  presets: readonly StudioPresetView[];
  loading: boolean;
  loaded: boolean;
  error: string | null;
  /** Chủ/editor được tạo, sửa, xoá, đăng, ngừng chia sẻ; viewer chỉ đọc. */
  canManage: boolean;
  /** Có ảnh đang mở và người dùng được sửa ảnh. */
  canApply: boolean;
  /** Có buổi chụp đang mở và được đặt màu cho ảnh chụp tiếp. */
  canSetNewShots: boolean;
  /** Preset đang dùng của ảnh mở / ảnh chụp tiếp, để hiện trạng thái "đang dùng". */
  imagePresetId?: string;
  newShotsPresetId?: string;
  onRetry: () => void;
  onCreate: (name: string, cube: string) => Promise<unknown>;
  /** Tạo preset từ bộ chỉnh màu đang xem; vắng thì không hiện nút. */
  onCreateFromCurrent?: (name: string) => Promise<unknown>;
  onRename: (id: string, name: string) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
  onUnpublish: (id: string) => Promise<void>;
  onPublishPersonal: (id: string) => Promise<void>;
  onDownloadLut: (id: string) => Promise<unknown>;
  onApplyToImage?: (preset: StudioPresetView) => Promise<void> | void;
  onUseForNewShots?: (preset: StudioPresetView) => Promise<void> | void;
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
  studio,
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
  /** Thư viện preset/LUT dùng chung của studio. Vắng thì không hiện khu này. */
  studio?: StudioPresetsActions;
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
        {studio ? <StudioSection studio={studio} pickCubeFile={pickCubeFile} /> : null}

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
          <PresetRow
            key={p.id}
            preset={p}
            onRename={onRename}
            onDelete={onDelete}
            onPublish={studio?.canManage ? studio.onPublishPersonal : undefined}
          />
        ))}
      </ScrollView>
    </View>
  );
}

function StudioSection({
  studio,
  pickCubeFile,
}: {
  studio: StudioPresetsActions;
  pickCubeFile?: () => Promise<CubeFile | null>;
}) {
  return (
    <Card style={{ gap: spacing.md }}>
      <SectionLabel>{t('studio_presets_section')}</SectionLabel>
      <Text style={s.hint}>{t('studio_presets_help')}</Text>
      {studio.error ? (
        <>
          <Notice tone="danger">{studio.error}</Notice>
          <Button label={t('try_again')} variant="secondary" onPress={studio.onRetry} />
        </>
      ) : null}
      {!studio.canManage ? <Text style={s.hint}>{t('studio_presets_readonly_hint')}</Text> : null}
      {studio.canManage ? <StudioCreateForm studio={studio} pickCubeFile={pickCubeFile} /> : null}
      {studio.presets.length === 0 && !studio.error ? (
        <Text style={s.hint}>{studio.loading ? t('loading') : t('no_studio_presets_yet')}</Text>
      ) : null}
      {studio.presets.map(p => (
        <StudioPresetRow key={p.id} preset={p} studio={studio} />
      ))}
    </Card>
  );
}

function StudioCreateForm({
  studio,
  pickCubeFile,
}: {
  studio: StudioPresetsActions;
  pickCubeFile?: () => Promise<CubeFile | null>;
}) {
  const [name, setName] = useState('');
  const [cube, setCube] = useState('');
  const { busy, error, setError, run } = useAction();

  const submitCurrent = () => {
    if (!name.trim()) {
      setError(t('please_name_the_preset'));
      return;
    }
    void run(async () => {
      await studio.onCreateFromCurrent!(name.trim());
      setName('');
    });
  };

  const submitLut = () => {
    if (!name.trim()) {
      setError(t('please_name_the_preset'));
      return;
    }
    const problem = cubeProblem(cube);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await studio.onCreate(name.trim(), cube);
      setName('');
      setCube('');
    });
  };

  return (
    <View style={s.studioForm}>
      <Field label={t('preset_name')}>
        <Input value={name} onChangeText={setName} placeholder="Studio Warm" />
      </Field>
      {studio.onCreateFromCurrent ? (
        <Button
          label={t('create_studio_preset_from_current')}
          variant="secondary"
          loading={busy}
          disabled={busy}
          onPress={submitCurrent}
        />
      ) : null}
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
      <Field label={t('cube_contents')} hint={t('open_the_cube_file_in_a_text_editor_and_paste_ev')}>
        <Input
          value={cube}
          onChangeText={setCube}
          multiline
          numberOfLines={4}
          autoCapitalize="none"
          autoCorrect={false}
          style={s.cube}
          placeholder={'LUT_3D_SIZE 33\n0.000 0.000 0.000\n…'}
        />
      </Field>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Button label={t('publish_studio_lut')} loading={busy} disabled={busy} onPress={submitLut} />
    </View>
  );
}

function StudioPresetRow({
  preset,
  studio,
}: {
  preset: StudioPresetView;
  studio: StudioPresetsActions;
}) {
  const [mode, setMode] = useState<'view' | 'rename' | 'delete' | 'unpublish'>('view');
  const [name, setName] = useState(preset.name);
  const [done, setDone] = useState<'photo' | 'new' | 'lut' | null>(null);
  const { busy, error, run } = useAction();
  const usage = presetUsage(preset.id, studio.imagePresetId, studio.newShotsPresetId);
  const isLook = preset.basic !== undefined;

  return (
    <Card style={{ gap: spacing.sm }}>
      {mode === 'rename' ? (
        <Input value={name} onChangeText={setName} autoFocus accessibilityLabel={t('new_name')} />
      ) : (
        <View>
          <Text style={s.name}>{preset.name}</Text>
          <Text style={s.hint}>{isLook ? t('color_looks_you_saved') : t('lut_preset_label')}</Text>
        </View>
      )}
      {usage.onImage || usage.forNewShots ? (
        <View style={s.pills}>
          {usage.onImage ? <Pill label={t('in_use_on_this_photo')} tone="accent" dot /> : null}
          {usage.forNewShots ? <Pill label={t('in_use_for_new_shots')} tone="accent" dot /> : null}
        </View>
      ) : null}
      {mode === 'delete' ? <Notice tone="warning">{t('delete_studio_preset_warning')}</Notice> : null}
      {mode === 'unpublish' ? <Notice tone="warning">{t('unpublish_studio_preset_warning')}</Notice> : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {done ? (
        <Notice tone="info">
          {done === 'photo'
            ? t('studio_preset_applied')
            : done === 'new'
              ? t('studio_preset_new_shots_set')
              : t('lut_downloaded')}
        </Notice>
      ) : null}

      {mode === 'view' ? (
        <>
          <View style={s.actions}>
            {!isLook ? (
              <Button
                label={t('download_lut')}
                variant="secondary"
                loading={busy}
                disabled={busy}
                onPress={() =>
                  void run(async () => {
                    await studio.onDownloadLut(preset.id);
                    setDone('lut');
                  })
                }
              />
            ) : null}
            {studio.canApply && studio.onApplyToImage ? (
              <Button
                label={t('apply_to_open_photo')}
                disabled={busy}
                onPress={() =>
                  void run(async () => {
                    await studio.onApplyToImage!(preset);
                    setDone('photo');
                  })
                }
              />
            ) : null}
            {studio.canSetNewShots && studio.onUseForNewShots ? (
              <Button
                label={t('use_for_new_shots')}
                variant="secondary"
                disabled={busy}
                onPress={() =>
                  void run(async () => {
                    await studio.onUseForNewShots!(preset);
                    setDone('new');
                  })
                }
              />
            ) : null}
          </View>
          {studio.canManage ? (
            <View style={s.actions}>
              <Button
                label={t('rename')}
                variant="secondary"
                onPress={() => {
                  setName(preset.name);
                  setDone(null);
                  setMode('rename');
                }}
              />
              <Button
                label={t('unpublish_studio_preset')}
                variant="secondary"
                onPress={() => {
                  setDone(null);
                  setMode('unpublish');
                }}
              />
              <Button
                label={t('delete')}
                variant="danger"
                onPress={() => {
                  setDone(null);
                  setMode('delete');
                }}
              />
            </View>
          ) : null}
        </>
      ) : (
        <View style={s.actions}>
          {mode === 'rename' ? (
            <Button
              label={t('save_name')}
              loading={busy}
              disabled={!name.trim()}
              onPress={() => void run(() => studio.onRename(preset.id, name)).then(ok => ok && setMode('view'))}
            />
          ) : mode === 'unpublish' ? (
            <Button
              label={t('unpublish_studio_preset')}
              variant="secondary"
              loading={busy}
              onPress={() =>
                void run(async () => {
                  await studio.onUnpublish(preset.id);
                }).then(ok => ok && setMode('view'))
              }
            />
          ) : (
            <Button
              label={t('confirm_delete')}
              variant="danger"
              loading={busy}
              onPress={() =>
                void run(async () => {
                  await studio.onDelete(preset.id);
                }).then(ok => ok && setMode('view'))
              }
            />
          )}
          <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={() => setMode('view')} />
        </View>
      )}
    </Card>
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
  onPublish,
}: {
  preset: PresetView;
  onRename: (id: string, name: string) => Promise<void>;
  onDelete: (id: string) => Promise<void>;
  onPublish?: (id: string) => Promise<void>;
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
            {onPublish ? (
              <Button
                label={t('publish_to_studio')}
                variant="secondary"
                disabled={busy}
                onPress={() => void run(() => onPublish(preset.id))}
              />
            ) : null}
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
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  pills: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  studioForm: { gap: spacing.sm },
});
