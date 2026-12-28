import { StyleSheet, Text, View } from 'react-native';
import {
  formatProvenanceTime,
  provenanceReasonLabel,
  type ProvenanceManifest,
  type ProvenanceVerifyResult,
} from '../../export/provenance';
import type { ProvenanceState } from '../../state/provenance';
import { Button, Card, Notice, SectionLabel } from '../../ui/components';
import { colors, spacing, typography } from '../../ui/theme';

/** Dữ liệu và thao tác phần "Kiểm tra nguồn gốc ảnh" trong Cài đặt. */
export interface ProvenanceActions {
  state: ProvenanceState;
  canPick: boolean;
  onRun: () => void;
}

function ManifestView({ manifest }: { manifest: ProvenanceManifest }) {
  return (
    <View style={s.result}>
      <Text style={s.resultTitle}>Ảnh có chữ ký hợp lệ</Text>
      {manifest.studio ? (
        <Text style={s.row}>
          <Text style={s.key}>Studio: </Text>
          {manifest.studio}
        </Text>
      ) : null}
      <Text style={s.row}>
        <Text style={s.key}>Thời điểm xuất: </Text>
        {formatProvenanceTime(manifest.exportedAt)}
      </Text>
      {manifest.session ? (
        <Text style={s.row} selectable>
          <Text style={s.key}>Mã buổi: </Text>
          {manifest.session}
        </Text>
      ) : null}
      {manifest.image ? (
        <Text style={s.row} selectable>
          <Text style={s.key}>Mã ảnh: </Text>
          {manifest.image}
        </Text>
      ) : null}
      <Text style={s.row} selectable>
        <Text style={s.key}>Khoá ký: </Text>
        {manifest.keyId}
      </Text>
      <Text style={s.row} selectable>
        <Text style={s.key}>Digest SHA-256: </Text>
        {manifest.digest}
      </Text>
    </View>
  );
}

function ResultView({ result }: { result: ProvenanceVerifyResult }) {
  if (result.valid && result.manifest) return <ManifestView manifest={result.manifest} />;
  return (
    <View style={s.result}>
      <Text style={[s.resultTitle, s.invalid]}>
        {`Không hợp lệ: ${provenanceReasonLabel(result.reason)}`}
      </Text>
      {result.message ? <Text style={s.row}>{result.message}</Text> : null}
    </View>
  );
}

/**
 * Phần "Kiểm tra nguồn gốc ảnh" trong Cài đặt: chọn ảnh JPEG đã xuất để máy chủ
 * kiểm chữ ký và digest. Ảnh chỉ gửi đi kiểm tra, máy chủ không lưu lại.
 */
export function ProvenanceSection({ provenance }: { provenance?: ProvenanceActions }) {
  if (!provenance || !provenance.state.available) return null;
  const { busy, result, error } = provenance.state;
  return (
    <Card style={s.card}>
      <SectionLabel>KIỂM TRA NGUỒN GỐC ẢNH</SectionLabel>
      <Text style={s.body}>
        Chọn một ảnh JPEG đã xuất để kiểm tra chữ ký nguồn gốc và xem ảnh có bị sửa pixel sau khi xuất
        không. Ảnh chỉ được gửi đi kiểm tra, không được máy chủ lưu lại.
      </Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {result ? <ResultView result={result} /> : null}
      {provenance.canPick ? (
        <Button
          label={busy ? 'Đang kiểm tra…' : result ? 'Kiểm tra ảnh khác' : 'Chọn ảnh để kiểm tra'}
          variant="secondary"
          loading={busy}
          onPress={provenance.onRun}
        />
      ) : (
        <Text style={s.caption}>
          Bản này chưa chọn được ảnh từ thư viện. Trên iOS, ảnh chọn qua module ảnh của ứng dụng.
        </Text>
      )}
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
  invalid: { color: colors.danger },
  row: { ...typography.caption, color: colors.text, lineHeight: 18 },
  key: { color: colors.textMuted },
});
