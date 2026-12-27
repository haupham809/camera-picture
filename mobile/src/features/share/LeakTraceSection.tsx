import { StyleSheet, Text, View } from 'react-native';
import type { LeakTraceShare } from '../api';
import { leakTraceStatusLabel, type LeakTraceState } from '../../state/leakTrace';
import { Button, Card, Notice, SectionLabel } from '../../ui/components';
import { colors, spacing, typography } from '../../ui/theme';

/** Dữ liệu và thao tác phần "Truy vết ảnh rò rỉ". ShareScreen nối vào state/leakTrace.ts. */
export interface LeakTraceActions {
  state: LeakTraceState;
  canPick: boolean;
  onRun: () => void;
}

function FoundShare({ share }: { share: LeakTraceShare }) {
  return (
    <View style={s.result}>
      <Text style={s.resultTitle}>Tìm thấy link khớp</Text>
      <Text style={s.row}>
        <Text style={s.key}>Tiêu đề: </Text>
        {share.title.trim() || '(không có tiêu đề)'}
      </Text>
      <Text style={s.row}>
        <Text style={s.key}>Trạng thái: </Text>
        {leakTraceStatusLabel(share.status)}
      </Text>
      <Text style={s.row} selectable>
        <Text style={s.key}>Link: </Text>
        {share.id}
      </Text>
      <Text style={s.row} selectable>
        <Text style={s.key}>Buổi: </Text>
        {share.sessionId}
      </Text>
    </View>
  );
}

/**
 * Phần "Truy vết ảnh rò rỉ" trong màn hình chia sẻ.
 *
 * Chỉ gửi ảnh lên để máy chủ đọc dấu chìm vô hình; không hiện mã chìm, không lưu
 * ảnh. Kết quả nói rõ tìm thấy link nào (kể cả link đã thu hồi/hết hạn) hoặc
 * không tìm thấy dấu.
 */
export function LeakTraceSection({ trace }: { trace?: LeakTraceActions }) {
  if (!trace || !trace.state.available) return null;
  const { busy, found, notFound, error } = trace.state;
  return (
    <Card style={s.card}>
      <SectionLabel>TRUY VẾT ẢNH RÒ RỈ</SectionLabel>
      <Text style={s.body}>
        Chọn ảnh khách gửi hoặc ảnh bị phát tán để biết nó thuộc link nào bạn đã chia sẻ. Ảnh chỉ được đọc
        để tìm dấu chìm vô hình, không được lưu lại.
      </Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {found ? <FoundShare share={found} /> : null}
      {notFound ? <Notice tone="info">Không tìm thấy dấu truy vết trong ảnh này.</Notice> : null}
      {!found && !notFound ? (
        trace.canPick ? (
          <Button
            label={busy ? 'Đang kiểm tra…' : 'Chọn ảnh nghi rò rỉ'}
            variant="secondary"
            loading={busy}
            onPress={trace.onRun}
          />
        ) : (
          <Text style={s.caption}>
            Bản này chưa chọn được ảnh từ thư viện. Trên iOS, ảnh chọn qua module ảnh của ứng dụng.
          </Text>
        )
      ) : trace.canPick ? (
        <Button
          label="Kiểm tra ảnh khác"
          variant="secondary"
          loading={busy}
          onPress={trace.onRun}
        />
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
  caption: { ...typography.caption, lineHeight: 17 },
  result: {
    gap: spacing.xs,
    backgroundColor: colors.surfaceRaised,
    borderWidth: 1,
    borderColor: colors.border,
    borderRadius: 10,
    padding: spacing.md,
  },
  resultTitle: { ...typography.body, fontWeight: '600', color: colors.text },
  row: { ...typography.caption, color: colors.text, lineHeight: 18 },
  key: { color: colors.textMuted },
});
