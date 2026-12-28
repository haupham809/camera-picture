import { localeTag, t } from '../../i18n';
import { useEffect, useState } from 'react';
import { ScrollView, StyleSheet, Text, View } from 'react-native';
import { Button, Notice } from '../../ui/components';
import { colors, radius, spacing, typography } from '../../ui/theme';
import { useAction } from '../../ui/useAction';
import type { ShareSummary, Submission } from '../api';
import { ErrorText, Thumb } from '../widgets';
import { submissionGap, submissionHeadline, submissionPhotos } from './status';

export interface SubmissionActions {
  load: (shareId: string) => Promise<Submission[]>;
  reopen: (shareId: string, submissionId: string) => Promise<void>;
  /** Lọc lưới còn đúng các ảnh này. */
  onShowInGrid: (imageIds: string[], label: string) => void;
  /** Bỏ trống khi máy chủ chưa bật xuất ảnh. */
  onExport?: (imageIds: string[]) => void;
}

type ShotOf = (id: string) => { uri: string; filename: string; rejected?: boolean } | undefined;

/** Hàng ảnh không ảo hoá, nên cắt bớt thay vì dựng hàng nghìn ô. */
const MAX_THUMBS = 60;

const at = (iso: string) => new Date(iso).toLocaleString(localeTag(), { dateStyle: 'short', timeStyle: 'short' });

/** Phần chốt ảnh của một link: bản đang có hiệu lực, việc làm được với nó, và các lần trước. */
export function SubmissionBlock({
  share,
  actions,
  shotOf,
  onFlagPicks,
}: {
  share: ShareSummary;
  actions: SubmissionActions;
  shotOf: ShotOf;
  onFlagPicks?: (ids: string[]) => void;
}) {
  const [list, setList] = useState<Submission[] | null>(null);
  const [showPast, setShowPast] = useState(false);
  const load = useAction();
  const openId = share.submission?.id;

  const reload = () => load.run(async () => setList(await actions.load(share.id)));
  useEffect(() => {
    // Có bản chốt mới, hoặc bản đang xem vừa được mở lại từ máy khác.
    if (openId || list) void reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [openId, share.id]);

  const current = openId ? list?.find(x => x.id === openId) : undefined;
  const past = (list ?? []).filter(x => x.reopenedAt);

  return (
    <View style={s.wrap}>
      {share.submission ? (
        <>
          <Text style={s.headline}>{submissionHeadline(share.submission, share.selection?.limit)}</Text>
          <Text style={s.caption}>{at(share.submission.submittedAt)}</Text>
        </>
      ) : (
        <Text style={s.caption}>{t('the_client_has_not_finalized_a_list')}</Text>
      )}
      {current ? (
        <Current
          key={current.id}
          submission={current}
          shotOf={shotOf}
          actions={actions}
          onFlagPicks={onFlagPicks}
          onReopen={() => actions.reopen(share.id, current.id)}
        />
      ) : null}
      {load.error ? (
        <>
          <ErrorText>{load.error}</ErrorText>
          <Button label={t('try_again')} variant="secondary" onPress={() => void reload()} />
        </>
      ) : null}

      {!list && !openId && !load.error ? (
        <Button
          label={t('view_previous_finalizations')}
          variant="ghost"
          loading={load.busy}
          onPress={() => {
            setShowPast(true);
            void reload();
          }}
        />
      ) : null}
      {list && past.length > 0 && !showPast ? (
        <Button label={t('view_p0_previous_finalizations', { p0: past.length })} variant="ghost" onPress={() => setShowPast(true)} />
      ) : null}
      {list && showPast && past.length === 0 ? <Text style={s.caption}>{t('no_previous_finalizations_yet')}</Text> : null}
      {showPast
        ? past.map(x => {
            const { present } = submissionPhotos(x.photos, shotOf);
            return (
              <View key={x.id} style={s.past}>
                <Text style={s.caption}>
                  {t('p0_at_p1_reopened_p2', { p0: submissionHeadline({ name: x.name, count: x.photos.length }), p1: at(x.submittedAt), p2: at(x.reopenedAt!) })}
                </Text>
                {x.note ? <Text style={s.note}>{x.note}</Text> : null}
                {present.length > 0 ? (
                  <Button
                    label={t('view_p0_photos_in_grid', { p0: present.length })}
                    variant="ghost"
                    onPress={() => actions.onShowInGrid(present, t('photos_the_client_finalized_before'))}
                  />
                ) : null}
              </View>
            );
          })
        : null}
    </View>
  );
}

function Current({
  submission,
  shotOf,
  actions,
  onFlagPicks,
  onReopen,
}: {
  submission: Submission;
  shotOf: ShotOf;
  actions: SubmissionActions;
  onFlagPicks?: (ids: string[]) => void;
  onReopen: () => Promise<void>;
}) {
  const [confirming, setConfirming] = useState(false);
  const reopen = useAction();
  const photos = submissionPhotos(submission.photos, shotOf);
  const gap = submissionGap(photos);
  const n = photos.usable.length;
  const extra = submission.photos.length - MAX_THUMBS;

  return (
    <>
      {submission.note ? <Text style={s.note}>{submission.note}</Text> : null}
      <View style={s.clip}>
        <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={s.thumbs}>
          {submission.photos.slice(0, MAX_THUMBS).map(p => {
            const shot = shotOf(p.imageId);
            return (
              <View
                key={p.imageId}
                style={[s.thumb, (!shot || shot.rejected) && s.dim]}
                accessible
                aria-label={`${p.filename}${shot ? (shot.rejected ? t('you_rejected') : '') : t('no_longer_in_the_session')}`}
              >
                <Thumb uri={shot?.uri ?? ''} size={64} />
              </View>
            );
          })}
        </ScrollView>
      </View>
      {extra > 0 ? <Text style={s.caption}>{t('and_p0_more_photos', { p0: extra })}</Text> : null}
      {gap ? <Notice>{gap}</Notice> : null}

      {photos.present.length > 0 ? (
        <Button
          label={t('view_these_photos_in_grid')}
          variant="secondary"
          onPress={() => actions.onShowInGrid(photos.present, t('photos_the_client_finalized'))}
        />
      ) : null}
      {n > 0 ? (
        <View style={s.actions}>
          {onFlagPicks ? (
            <Button label={t('flag_p0_photos', { p0: n })} variant="secondary" onPress={() => onFlagPicks(photos.usable)} style={s.grow} />
          ) : null}
          {actions.onExport ? (
            <Button label={t('export_p0_photos', { p0: n })} onPress={() => actions.onExport?.(photos.usable)} style={s.grow} />
          ) : null}
        </View>
      ) : null}

      {confirming ? (
        <View style={s.wrap}>
          <Text style={s.caption}>{t('the_client_will_be_able_to_choose_and_finalize_a')}</Text>
          <View style={s.actions}>
            <Button label={t('original_size')} variant="secondary" onPress={() => setConfirming(false)} style={s.grow} />
            <Button label={t('reopen')} loading={reopen.busy} onPress={() => void reopen.run(onReopen)} style={s.grow} />
          </View>
        </View>
      ) : (
        <Button label={t('reopen_for_client_selection')} variant="ghost" onPress={() => setConfirming(true)} />
      )}
      {reopen.error ? <ErrorText>{reopen.error}</ErrorText> : null}
    </>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm },
  headline: { ...typography.body, fontWeight: '600', color: colors.flagged },
  caption: { ...typography.caption, lineHeight: 17 },
  note: {
    ...typography.body, fontSize: 14, lineHeight: 20,
    borderLeftWidth: 2, borderLeftColor: colors.border, paddingLeft: spacing.md,
  },
  clip: { overflow: 'hidden' },
  thumbs: { gap: spacing.sm },
  thumb: { width: 64, height: 64, borderRadius: radius.sm, overflow: 'hidden' },
  dim: { opacity: 0.35 },
  actions: { flexDirection: 'row', gap: spacing.sm },
  grow: { flex: 1 },
  past: { gap: spacing.xs, borderTopWidth: 1, borderTopColor: colors.border, paddingTop: spacing.sm },
});
