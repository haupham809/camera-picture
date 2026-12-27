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
        <SectionLabel>EMAIL VÀ MẬT KHẨU</SectionLabel>
        <Notice tone="danger">Không tải được thông tin tài khoản.</Notice>
        <Button label="Thử lại" variant="secondary" onPress={() => void load()} />
      </Card>
    );
  }
  if (!me) return null;
  const view = credentialsView(me, mailEnabled);
  if (!view.verify && !view.change) return null;

  return (
    <Card style={s.card}>
      <SectionLabel>EMAIL VÀ MẬT KHẨU</SectionLabel>
      {done ? <Notice tone="info">{done}</Notice> : null}
      {view.verify ? (
        <VerifyEmail
          email={me.email!}
          actions={actions}
          onVerified={() => {
            setMe({ ...me, emailVerified: true });
            setDone('Đã xác minh email.');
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
              setDone('Đã đổi mật khẩu. Các thiết bị khác đã bị đăng xuất.');
            }}
          />
        ) : (
          <Button
            label="Đổi mật khẩu"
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
        Email {email} chưa được xác minh. Nếu địa chỉ này gõ sai, bạn sẽ không lấy lại được tài khoản khi
        quên mật khẩu.
      </Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {sent ? (
        <>
          <Field label="Mã trong thư" hint="Mã dùng được trong 15 phút. Không thấy thư thì xem cả mục thư rác.">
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
          <Button label="Xác minh" loading={busy} onPress={submit} />
          <Button
            label={wait > 0 ? `Gửi lại mã sau ${wait} giây` : 'Gửi lại mã'}
            variant="ghost"
            disabled={busy || wait > 0}
            onPress={send}
          />
        </>
      ) : (
        <Button label="Gửi mã xác minh" variant="secondary" loading={busy} onPress={send} />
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
    const problem = current ? newPasswordProblem(next) : 'Hãy nhập mật khẩu hiện tại.';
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
      <Text style={s.body}>Đổi xong, các thiết bị khác sẽ bị đăng xuất. Máy này vẫn giữ đăng nhập.</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {email ? (
        <Field label="Email">
          <Input value={email} editable={false} textContentType="username" autoComplete="username" />
        </Field>
      ) : null}
      <Field label="Mật khẩu hiện tại">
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
      <Field label="Mật khẩu mới" hint="Tối thiểu 12 ký tự.">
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
      <Button label="Lưu mật khẩu mới" loading={busy} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
    </>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
});
