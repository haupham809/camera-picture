import { t } from '../i18n';
import { useState } from 'react';
import { Text } from 'react-native';
import { LEGAL_LABEL, legalOpenError, type LegalPage } from '../state/legalLinks';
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
      <SectionLabel>{t('trial_mode')}</SectionLabel>
      <Text style={typography.caption}>
        {t('try_the_shooting_flow_without_a_camera_the_app_u')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {demo.on ? <Notice>{t('on_real_cameras_will_not_be_searched_for_until_y')}</Notice> : null}
      <Button
        label={demo.on ? t('turn_off_trial_mode') : t('turn_on_trial_mode')}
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
      <SectionLabel>{t('about_hfoto')}</SectionLabel>
      {failed ? <Notice tone="danger">{legalOpenError()}</Notice> : null}
      {(['terms', 'privacy', 'support'] as const).map(page => (
        <Button key={page} label={LEGAL_LABEL[page]} variant="secondary" onPress={() => open(page)} />
      ))}
      {about.version ? <Text style={typography.caption}>{t('version_label', { p0: about.version })}</Text> : null}
    </Card>
  );
}
