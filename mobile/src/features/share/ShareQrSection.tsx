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
    return { error: e instanceof Error && e.message ? e.message : 'Không dựng được mã QR cho link này.' };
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
  const built = useMemo(() => buildFor(target), [target]);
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
            Khách quét mã để mở album. Phiếu in A6 có tên buổi, mã và link để đặt trên bàn.
          </Text>
          <View style={s.buttons}>
            <Button
              label={preview ? 'Đóng phiếu in' : 'Xem phiếu in'}
              variant="secondary"
              disabled={!ready}
              onPress={() => controller.togglePreview(target)}
            />
            {printSheet ? (
              <>
                <Button
                  label="Mở phiếu in"
                  variant="secondary"
                  loading={busy}
                  disabled={!ready}
                  onPress={() => void controller.openSheet(target)}
                />
                <Button
                  label="Tải phiếu in"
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
              Trên điện thoại xem trước phiếu tại đây; mở trên trình duyệt để in hoặc lưu PDF khổ A6.
            </Text>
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
    <View style={s.sheet} accessible aria-label="Xem trước phiếu in A6">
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
        <Text style={s.sheetHint}>Quét mã để mở album</Text>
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
