import { t } from '../i18n';
import { useState } from 'react';
import { StyleSheet, Text } from 'react-native';
import {
  EMAIL_CODE_LENGTH,
  emailCodeProblem,
  emailProblem,
  newPasswordProblem,
  normalizeEmailCode,
} from '../state/recovery';
import { Button, Divider, Field, Input, Notice } from '../ui/components';
import { typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import { useResendWait } from '../ui/useResendWait';

export interface RecoveryActions {
  /** Xin mã. Thành công KHÔNG có nghĩa là email có tài khoản. */
  request: (email: string) => Promise<void>;
  reset: (email: string, code: string, newPassword: string) => Promise<void>;
}

/** Hai bước quên mật khẩu trong màn hình đăng nhập: xin mã, rồi nhập mã và mật khẩu mới. */
export function ForgotPassword({
  initialEmail,
  actions,
  onDone,
  onBack,
}: {
  initialEmail: string;
  actions: RecoveryActions;
  /** Mật khẩu đã đổi xong; màn hình đăng nhập dùng nó để đăng nhập tiếp. */
  onDone: (email: string, newPassword: string) => void;
  onBack: () => void;
}) {
  const [step, setStep] = useState<'email' | 'code'>('email');
  const [email, setEmail] = useState(initialEmail.trim());
  const [code, setCode] = useState('');
  const [password, setPassword] = useState('');
  const { busy, error, setError, run } = useAction();
  const { wait, restart } = useResendWait();

  const send = () => {
    const problem = emailProblem(email);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await actions.request(email.trim());
      restart();
      setCode('');
      setStep('code');
    });
  };

  const submit = () => {
    const problem = emailCodeProblem(code) ?? newPasswordProblem(password);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      await actions.reset(email.trim(), normalizeEmailCode(code), password);
      onDone(email.trim(), password);
    }, 'code');
  };

  return (
    <>
      <Text style={s.title}>{t('reset_password')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {step === 'email' ? (
        <>
          <Field label="Email" hint={t('we_send_an_8_digit_code_to_this_email')}>
            <Input
              value={email}
              onChangeText={setEmail}
              placeholder="ban@example.com"
              autoCapitalize="none"
              autoCorrect={false}
              autoComplete="email"
              textContentType="username"
              keyboardType="email-address"
              autoFocus
              onSubmitEditing={send}
            />
          </Field>
          <Button label={t('send_code')} loading={busy} onPress={send} />
        </>
      ) : (
        <>
          <Notice tone="info">
            {t('if_p0_has_an_account_a_code_is_being_sent_to_it_and_is_valid_for_15_minutes_if_you_do_not_see_the_email_check_spam_too_each_resend_invalidates_the_old_code', { p0: email.trim() })}
          </Notice>
          {/* Khoá sửa nhưng vẫn là ô nhập: iOS đọc ô "username" cạnh ô mật khẩu mới để
              lưu đúng cặp vào Mật khẩu. */}
          <Field label="Email">
            <Input value={email.trim()} editable={false} textContentType="username" autoComplete="username" />
          </Field>
          <Field label={t('code_from_email')}>
            <Input
              value={code}
              onChangeText={setCode}
              placeholder={'0'.repeat(EMAIL_CODE_LENGTH)}
              keyboardType="number-pad"
              autoComplete="one-time-code"
              textContentType="oneTimeCode"
              // Rộng hơn 8 để dán được mã kèm khoảng trắng.
              maxLength={16}
              autoFocus
            />
          </Field>
          <Field
            label={t('new_password')}
            hint={t('at_least_12_characters_after_changing_all_signed')}
          >
            <Input
              value={password}
              onChangeText={setPassword}
              secureTextEntry
              autoCapitalize="none"
              autoComplete="new-password"
              textContentType="newPassword"
              passwordRules="minlength: 12; maxlength: 64;"
              placeholder="••••••••••••"
              onSubmitEditing={submit}
            />
          </Field>
          <Button label={t('change_password')} loading={busy} onPress={submit} />
          <Button
            label={wait > 0 ? t('resend_code_in_p0_seconds', { p0: wait }) : t('resend_code')}
            variant="ghost"
            disabled={busy || wait > 0}
            onPress={send}
          />
        </>
      )}
      <Divider />
      <Button label={t('back_to_sign_in')} variant="ghost" disabled={busy} onPress={onBack} />
    </>
  );
}

const s = StyleSheet.create({
  title: { ...typography.title, fontSize: 18, textAlign: 'center' },
});
