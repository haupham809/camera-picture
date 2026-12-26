import { useState } from 'react';
import { Text } from 'react-native';
import { LEGAL_LABEL, LEGAL_OPEN_ERROR, type LegalPage } from '../state/legalLinks';
import type { DemoSwitch } from '../state/useDemoMode';
import { Button, Card, Notice, SectionLabel } from '../ui/components';
import { spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface AboutActions {
  version?: string;
  open: (page: LegalPage) => Promise<unknown>;
}

/** Bật máy ảnh giả. Nói rõ nó là giả TRƯỚC khi bật, không phải sau khi ảnh lạ hiện ra. */
export function DemoSection({ demo }: { demo: DemoSwitch }) {
  const { busy, error, run } = useAction();
  return (
    <Card style={{ gap: spacing.md }}>
      <SectionLabel>CHẾ ĐỘ DÙNG THỬ</SectionLabel>
      <Text style={typography.caption}>
        Xem thử luồng chụp khi chưa có máy ảnh. App dùng một máy ảnh mô phỏng và tự vẽ ảnh có chữ
        "DÙNG THỬ". Các ảnh này được lưu vào buổi chụp bạn mở như ảnh thường.
      </Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {demo.on ? <Notice>Đang bật. Máy ảnh thật sẽ không được tìm cho tới khi bạn tắt.</Notice> : null}
      <Button
        label={demo.on ? 'Tắt chế độ dùng thử' : 'Bật chế độ dùng thử'}
        variant="secondary"
        loading={busy}
        onPress={() => void run(() => demo.set(!demo.on))}
      />
    </Card>
  );
}

export function AboutSection({ about }: { about: AboutActions }) {
  const [failed, setFailed] = useState(false);
  const open = (page: LegalPage) => {
    setFailed(false);
    about.open(page).catch(() => setFailed(true));
  };
  return (
    <Card style={{ gap: spacing.md }}>
      <SectionLabel>VỀ HFOTO</SectionLabel>
      {failed ? <Notice tone="danger">{LEGAL_OPEN_ERROR}</Notice> : null}
      {(['terms', 'privacy', 'support'] as const).map(page => (
        <Button key={page} label={LEGAL_LABEL[page]} variant="secondary" onPress={() => open(page)} />
      ))}
      {about.version ? <Text style={typography.caption}>Phiên bản {about.version}</Text> : null}
    </Card>
  );
}
