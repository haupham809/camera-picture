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
      <Text style={s.title}>Đặt lại mật khẩu</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {step === 'email' ? (
        <>
          <Field label="Email" hint="Chúng tôi gửi một mã 8 chữ số tới email này.">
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
          <Button label="Gửi mã" loading={busy} onPress={send} />
        </>
      ) : (
        <>
          <Notice tone="info">
            Nếu {email.trim()} có tài khoản, mã đang được gửi tới đó và dùng được trong 15 phút. Không
            thấy thư thì xem cả mục thư rác. Mỗi lần gửi lại, mã cũ hết tác dụng.
          </Notice>
          {/* Khoá sửa nhưng vẫn là ô nhập: iOS đọc ô "username" cạnh ô mật khẩu mới để
              lưu đúng cặp vào Mật khẩu. */}
          <Field label="Email">
            <Input value={email.trim()} editable={false} textContentType="username" autoComplete="username" />
          </Field>
          <Field label="Mã trong thư">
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
            label="Mật khẩu mới"
            hint="Tối thiểu 12 ký tự. Đổi xong, mọi thiết bị đang đăng nhập sẽ phải đăng nhập lại."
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
          <Button label="Đổi mật khẩu" loading={busy} onPress={submit} />
          <Button
            label={wait > 0 ? `Gửi lại mã sau ${wait} giây` : 'Gửi lại mã'}
            variant="ghost"
            disabled={busy || wait > 0}
            onPress={send}
          />
        </>
      )}
      <Divider />
      <Button label="Quay lại đăng nhập" variant="ghost" disabled={busy} onPress={onBack} />
    </>
  );
}

const s = StyleSheet.create({
  title: { ...typography.title, fontSize: 18, textAlign: 'center' },
});
