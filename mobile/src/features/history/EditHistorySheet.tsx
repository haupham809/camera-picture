import { useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
  useWindowDimensions,
} from 'react-native';
import type { EditHistoryEntry } from '../../api/client';
import { Button, Notice, Pill } from '../../ui/components';
import { colors, radius, spacing, typography, HIT_SIZE } from '../../ui/theme';
import { relativeTime, summarizeVersion, type PresetName } from './summary';

/** Dữ liệu và hành động màn hình ảnh cần để mở bảng lịch sử. */
export interface PhotoHistory {
  available: boolean;
  entries: readonly EditHistoryEntry[];
  loading: boolean;
  error?: string | null;
  restoringId?: string | null;
  restoreError?: string | null;
  /** Gọi khi mở bảng: tải lại để thấy phiên bản máy khác vừa ghi. */
  onOpen: () => void;
  onRetry: () => void;
  onRestore: (entryId: string) => void;
}

export interface EditHistorySheetProps {
  entries: readonly EditHistoryEntry[];
  presets: readonly PresetName[];
  loading: boolean;
  error?: string | null;
  restoringId?: string | null;
  restoreError?: string | null;
  onRestore: (entryId: string) => void;
  onRetry: () => void;
  onClose: () => void;
}

/**
 * Bảng lịch sử chỉnh sửa của một ảnh, mới nhất trước.
 *
 * Sheet đè lên màn hình ảnh thay vì thêm một tab: người dùng mở nó để lấy lại một
 * trạng thái cũ rồi đóng, không ở lại chỉnh màu trong đó.
 */
export function EditHistorySheet({
  entries,
  presets,
  loading,
  error,
  restoringId,
  restoreError,
  onRestore,
  onRetry,
  onClose,
}: EditHistorySheetProps) {
  const { height } = useWindowDimensions();
  // Xác nhận ngay trong bảng thay vì hộp thoại hệ điều hành: khôi phục ghi đè trạng
  // thái hiện tại, và trên trình duyệt `Alert` không đáng tin.
  const [confirmingId, setConfirmingId] = useState<string | null>(null);
  const now = Date.now();

  return (
    <View style={s.backdrop}>
      <Pressable style={s.scrim} onPress={onClose} accessibilityLabel="Đóng lịch sử chỉnh sửa" />
      <View style={[s.sheet, { maxHeight: Math.round(height * 0.75) }]}>
        <View style={s.head}>
          <Text style={s.title}>Lịch sử chỉnh sửa</Text>
          <Pressable onPress={onClose} style={s.close} accessibilityRole="button" accessibilityLabel="Đóng">
            <Text style={s.closeText}>✕</Text>
          </Pressable>
        </View>

        {restoreError ? <Notice tone="danger">{restoreError}</Notice> : null}

        {loading && entries.length === 0 ? (
          <View style={s.state}>
            <ActivityIndicator color={colors.textMuted} />
            <Text style={s.muted}>Đang tải lịch sử…</Text>
          </View>
        ) : error && entries.length === 0 ? (
          <View style={s.state}>
            <Notice tone="danger">{error}</Notice>
            <Button label="Thử lại" variant="secondary" onPress={onRetry} />
          </View>
        ) : entries.length === 0 ? (
          <View style={s.state}>
            <Text style={s.emptyTitle}>Chưa có phiên bản nào</Text>
            <Text style={s.muted}>
              Mỗi lần đổi sao, cờ hoặc màu, phiên bản sẽ được lưu ở đây để khôi phục lại sau.
            </Text>
          </View>
        ) : (
          <ScrollView style={s.list} contentContainerStyle={s.listContent}>
            {loading ? <Text style={s.muted}>Đang cập nhật…</Text> : null}
            {entries.map((entry, i) => {
              const older = entries[i + 1];
              const sum = summarizeVersion(entry, older, presets);
              const restoring = restoringId === entry.id;
              const confirming = confirmingId === entry.id;
              return (
                <View key={entry.id} style={s.row}>
                  <View style={s.rowHead}>
                    <Text style={s.when}>{relativeTime(entry.recordedAt, now)}</Text>
                    {i === 0 ? <Pill label="Mới nhất" tone="accent" /> : null}
                  </View>
                  <View style={s.tags}>
                    <Text style={[s.stars, !sum.stars && s.muted]} numberOfLines={1}>
                      {sum.stars || 'Chưa chấm sao'}
                    </Text>
                    <Text style={s.preset} numberOfLines={1}>
                      {sum.preset}
                    </Text>
                    {sum.flags.map(f => (
                      <Pill key={f} label={f} tone={f === 'Loại' ? 'danger' : 'warning'} />
                    ))}
                  </View>
                  <Text style={s.changes}>
                    {sum.changes.length > 0
                      ? sum.changes.join(' · ')
                      : older
                        ? 'Không đổi chỉnh màu'
                        : 'Chưa chỉnh màu'}
                  </Text>

                  {confirming ? (
                    <View style={s.confirm}>
                      <Text style={s.confirmText}>
                        Khôi phục phiên bản này? Trạng thái hiện tại sẽ được thay, và bản khôi phục cũng
                        nằm trong lịch sử để hoàn tác được.
                      </Text>
                      <View style={s.confirmBtns}>
                        <Button label="Huỷ" variant="ghost" onPress={() => setConfirmingId(null)} />
                        <Button
                          label="Khôi phục"
                          loading={restoring}
                          onPress={() => {
                            setConfirmingId(null);
                            onRestore(entry.id);
                          }}
                        />
                      </View>
                    </View>
                  ) : (
                    <Button
                      label={restoring ? 'Đang khôi phục…' : 'Khôi phục bản này'}
                      variant="secondary"
                      loading={restoring}
                      disabled={!!restoringId && !restoring}
                      onPress={() => setConfirmingId(entry.id)}
                      style={s.restoreBtn}
                    />
                  )}
                </View>
              );
            })}
          </ScrollView>
        )}
      </View>
    </View>
  );
}

const s = StyleSheet.create({
  backdrop: { ...StyleSheet.absoluteFillObject, justifyContent: 'flex-end', zIndex: 10 },
  scrim: { ...StyleSheet.absoluteFillObject, backgroundColor: 'rgba(0,0,0,0.6)' },
  sheet: {
    backgroundColor: colors.background,
    borderTopLeftRadius: radius.lg,
    borderTopRightRadius: radius.lg,
    borderTopWidth: 1,
    borderColor: colors.border,
    paddingHorizontal: spacing.lg,
    paddingTop: spacing.md,
    paddingBottom: spacing.lg,
    gap: spacing.sm,
  },
  head: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  title: { ...typography.heading },
  close: { width: HIT_SIZE, height: HIT_SIZE, alignItems: 'center', justifyContent: 'center' },
  closeText: { fontSize: 18, color: colors.textMuted },

  state: { alignItems: 'center', gap: spacing.sm, paddingVertical: spacing.xl },
  emptyTitle: { ...typography.body, fontWeight: '600' },
  muted: { ...typography.caption, textAlign: 'center' },

  list: { flexGrow: 0 },
  listContent: { gap: spacing.md, paddingBottom: spacing.sm },
  row: {
    backgroundColor: colors.surface,
    borderRadius: radius.md,
    padding: spacing.md,
    gap: spacing.xs,
  },
  rowHead: { flexDirection: 'row', alignItems: 'center', gap: spacing.sm },
  when: { ...typography.label, flex: 1 },
  tags: { flexDirection: 'row', alignItems: 'center', flexWrap: 'wrap', gap: spacing.sm },
  stars: { ...typography.body, color: colors.warning, letterSpacing: 1 },
  preset: { ...typography.body, fontWeight: '600', flexShrink: 1 },
  changes: { ...typography.caption },
  restoreBtn: { alignSelf: 'flex-start', marginTop: spacing.xs },
  confirm: { gap: spacing.sm, marginTop: spacing.xs },
  confirmText: { ...typography.caption, color: colors.text },
  confirmBtns: { flexDirection: 'row', gap: spacing.sm, flexWrap: 'wrap' },
});
