import { t } from '../i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { StyleSheet, Text } from 'react-native';
import type { AccountStatus } from '../account/types';
import { toApiError } from '../api/client';
import {
  credentialsView,
  emailCodeProblem,
  newPasswordProblem,
  normalizeEmailCode,
} from '../state/recovery';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import { useResendWait } from '../ui/useResendWait';

export interface CredentialsActions {
  me: () => Promise<AccountStatus>;
  /** Máy chủ có gửi được email không; `false` thì ẩn phần xác minh. */
  mailEnabled: boolean;
  sendVerifyCode: () => Promise<void>;
  verifyEmail: (code: string) => Promise<void>;
  changePassword: (current: string, next: string) => Promise<void>;
}

/** Phần "Email và mật khẩu" trong Cài đặt: nhắc xác minh email, đổi mật khẩu. */
export function CredentialsSection({ actions }: { actions: CredentialsActions }) {
  const { me: loadMe, mailEnabled } = actions;
  const [me, setMe] = useState<AccountStatus | null>(null);
  const [failed, setFailed] = useState(false);
  const [changing, setChanging] = useState(false);
  const [done, setDone] = useState<string | null>(null);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    setFailed(false);
    try {
      const next = await loadMe();
      if (mounted.current) setMe(next);
    } catch {
      if (mounted.current) setFailed(true);
    }
  }, [loadMe]);
  useEffect(() => {
    void load();
  }, [load]);

  if (failed) {
    return (
      <Card style={s.card}>
        <SectionLabel>{t('email_password_section')}</SectionLabel>
        <Notice tone="danger">{t('could_not_load_account_information')}</Notice>
        <Button label={t('try_again')} variant="secondary" onPress={() => void load()} />
      </Card>
    );
  }
  if (!me) return null;
  const view = credentialsView(me, mailEnabled);
  if (!view.verify && !view.change) return null;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('email_password_section')}</SectionLabel>
      {done ? <Notice tone="info">{done}</Notice> : null}
      {view.verify ? (
        <VerifyEmail
          email={me.email!}
          actions={actions}
          onVerified={() => {
            setMe({ ...me, emailVerified: true });
            setDone(t('email_verified'));
          }}
        />
      ) : null}
      {view.change ? (
        changing ? (
          <ChangePassword
            email={me.email}
            actions={actions}
            onCancel={() => setChanging(false)}
            onDone={() => {
              setChanging(false);
              setDone(t('password_changed_other_devices_have_been_signed'));
            }}
          />
        ) : (
          <Button
            label={t('change_password')}
            variant="secondary"
            onPress={() => {
              setDone(null);
              setChanging(true);
            }}
          />
        )
      ) : null}
    </Card>
  );
}

function VerifyEmail({
  email,
  actions,
  onVerified,
}: {
  email: string;
  actions: CredentialsActions;
  onVerified: () => void;
}) {
  const [sent, setSent] = useState(false);
  const [code, setCode] = useState('');
  const { busy, error, setError, run } = useAction();
  const { wait, restart } = useResendWait();

  const send = () =>
    void run(async () => {
      try {
        await actions.sendVerifyCode();
      } catch (e) {
        // Đã xác minh từ máy khác trong lúc màn hình này đang mở.
        if (toApiError(e).code === 'conflict') return onVerified();
        throw e;
      }
      restart();
      setCode('');
      setSent(true);
    });

  const submit = () => {
    const problem = emailCodeProblem(code);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await actions.verifyEmail(normalizeEmailCode(code));
      onVerified();
    }, 'code');
  };

  return (
    <>
      <Notice tone="warning">
        {t('email_p0_unverified_if_this_address_is_mistyped_yo', { p0: email })}
      </Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {sent ? (
        <>
          <Field label={t('code_from_email')} hint={t('the_code_is_valid_for_15_minutes_if_you_don_t_se')}>
            <Input
              value={code}
              onChangeText={setCode}
              placeholder="00000000"
              keyboardType="number-pad"
              autoComplete="one-time-code"
              textContentType="oneTimeCode"
              maxLength={16}
              onSubmitEditing={submit}
            />
          </Field>
          <Button label={t('verify')} loading={busy} onPress={submit} />
          <Button
            label={wait > 0 ? t('resend_code_in_p0_seconds', { p0: wait }) : t('resend_code')}
            variant="ghost"
            disabled={busy || wait > 0}
            onPress={send}
          />
        </>
      ) : (
        <Button label={t('send_verification_code')} variant="secondary" loading={busy} onPress={send} />
      )}
    </>
  );
}

function ChangePassword({
  email,
  actions,
  onCancel,
  onDone,
}: {
  email?: string;
  actions: CredentialsActions;
  onCancel: () => void;
  onDone: () => void;
}) {
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    const problem = current ? newPasswordProblem(next) : t('please_enter_your_current_password');
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await actions.changePassword(current, next);
      onDone();
    }, 'password');
  };

  return (
    <>
      <Text style={s.body}>{t('after_changing_other_devices_will_be_signed_out')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {email ? (
        <Field label="Email">
          <Input value={email} editable={false} textContentType="username" autoComplete="username" />
        </Field>
      ) : null}
      <Field label={t('current_password')}>
        <Input
          value={current}
          onChangeText={setCurrent}
          secureTextEntry
          autoCapitalize="none"
          autoComplete="current-password"
          textContentType="password"
          placeholder="••••••••••••"
        />
      </Field>
      <Field label={t('new_password')} hint={t('at_least_12_characters')}>
        <Input
          value={next}
          onChangeText={setNext}
          secureTextEntry
          autoCapitalize="none"
          autoComplete="new-password"
          textContentType="newPassword"
          passwordRules="minlength: 12; maxlength: 64;"
          placeholder="••••••••••••"
          onSubmitEditing={submit}
        />
      </Field>
      <Button label={t('save_new_password')} loading={busy} onPress={submit} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
    </>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
});
