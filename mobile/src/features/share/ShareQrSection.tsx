import { t } from '../../i18n';
import { useLocale } from '../../i18n/useLocale';
import { useMemo } from 'react';
import { StyleSheet, Text, View } from 'react-native';
import { IDLE_SHARE_QR, ShareQrController, type ShareQrTarget } from '../../state/shareQr';
import { useObservable } from '../../state/store';
import { Button } from '../../ui/components';
import { radius, spacing, typography } from '../../ui/theme';
import { ErrorText } from '../widgets';
import { printSheet } from './printSheet';
import { buildPrintSheet, A6_HEIGHT_MM, A6_WIDTH_MM, type BuiltPrintSheet } from './qrSheet';
import { QrView } from './QrView';

type Built = { sheet: BuiltPrintSheet } | { error: string };

function buildFor(target: ShareQrTarget): Built {
  try {
    return { sheet: buildPrintSheet(target) };
  } catch (e) {
    return { error: e instanceof Error && e.message ? e.message : t('could_not_create_a_qr_code_for_this_link') };
  }
}

/**
 * Mã QR của một link album kèm phiếu in A6.
 *
 * Đặt cạnh link trong SharePanel; thành phần nhận đúng dữ liệu link, còn việc mở/tải
 * phiếu do `printSheet` quyết định (trình duyệt có, máy thật chưa có). Trên máy thật
 * vẫn xem trước được đúng nội dung phiếu A6 ngay trong app.
 */
export function QrBlock({
  shareId,
  sessionName,
  shareTitle,
  url,
}: {
  shareId: string;
  sessionName: string;
  shareTitle?: string;
  url: string;
}) {
  const target = useMemo<ShareQrTarget>(
    () => ({ id: shareId, sessionName, shareTitle, url }),
    [shareId, sessionName, shareTitle, url],
  );
  const locale = useLocale();
  const built = useMemo(() => buildFor(target), [target, locale]);
  const controller = useMemo(() => new ShareQrController(printSheet), []);
  const state = useObservable(controller, IDLE_SHARE_QR);
  const ready = 'sheet' in built;
  const preview = 'sheet' in built && state.previewId === shareId ? built.sheet : null;
  const error =
    'error' in built
      ? built.error
      : state.error?.id === shareId
        ? state.error.message
        : null;
  const busy = state.busyId === shareId;

  return (
    <View style={s.wrap}>
      <View style={s.row}>
        {'sheet' in built ? <QrView code={built.sheet.code} size={104} /> : null}
        <View style={s.info}>
          <Text style={s.caption}>
            {t('clients_scan_the_code_to_open_the_album_the_a6_p')}</Text>
          <View style={s.buttons}>
            <Button
              label={preview ? t('close_print_sheet') : t('view_print_sheet')}
              variant="secondary"
              disabled={!ready}
              onPress={() => controller.togglePreview(target)}
            />
            {printSheet ? (
              <>
                <Button
                  label={t('open_print_sheet')}
                  variant="secondary"
                  loading={busy}
                  disabled={!ready}
                  onPress={() => void controller.openSheet(target)}
                />
                <Button
                  label={t('download_print_sheet')}
                  variant="secondary"
                  loading={busy}
                  disabled={!ready}
                  onPress={() => void controller.downloadSheet(target)}
                />
              </>
            ) : null}
          </View>
          {!printSheet ? (
            <Text style={s.caption}>
              {t('on_a_phone_preview_the_sheet_here_open_in_a_brow')}</Text>
          ) : null}
          {error ? <ErrorText>{error}</ErrorText> : null}
        </View>
      </View>
      {preview ? <SheetPreview sheet={preview} /> : null}
    </View>
  );
}

/** Bản xem trước tỉ lệ A6 ngay trong thẻ link; chỉ để đối chiếu, bản in thật là HTML. */
function SheetPreview({ sheet }: { sheet: BuiltPrintSheet }) {
  const sub = sheet.shareTitle && sheet.shareTitle !== sheet.sessionName ? sheet.shareTitle : '';
  return (
    <View style={s.sheet} accessible aria-label={t('preview_a6_print_sheet')}>
      <Text style={s.sheetTitle} numberOfLines={3}>
        {sheet.sessionName}
      </Text>
      {sub ? (
        <Text style={s.sheetSub} numberOfLines={2}>
          {sub}
        </Text>
      ) : null}
      <View style={s.sheetQr}>
        <QrView code={sheet.code} size={176} />
        <Text style={s.sheetHint}>{t('scan_the_code_to_open_the_album')}</Text>
      </View>
      <Text style={s.sheetLink} numberOfLines={3}>
        {sheet.shortLink}
      </Text>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.md },
  row: { flexDirection: 'row', alignItems: 'flex-start', gap: spacing.md },
  info: { flex: 1, gap: spacing.sm },
  buttons: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
  caption: { ...typography.caption, lineHeight: 17 },
  sheet: {
    width: '100%',
    maxWidth: 280,
    aspectRatio: A6_WIDTH_MM / A6_HEIGHT_MM,
    alignSelf: 'center',
    backgroundColor: '#ffffff',
    borderRadius: radius.sm,
    padding: spacing.lg,
    alignItems: 'center',
    justifyContent: 'space-between',
  },
  sheetTitle: {
    fontSize: 15,
    fontWeight: '700',
    color: '#000000',
    textAlign: 'center',
    lineHeight: 19,
  },
  sheetSub: { fontSize: 10, color: '#333333', textAlign: 'center' },
  sheetQr: { alignItems: 'center', gap: spacing.xs },
  sheetHint: { fontSize: 10, color: '#333333' },
  sheetLink: {
    fontSize: 9,
    color: '#000000',
    textAlign: 'center',
    fontFamily: typography.mono.fontFamily,
  },
});
