import { useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type { ProviderState } from '../state/authOptions';
import { credentialProblem } from '../state/messages';
import { Button, Divider, Field, Input, Notice } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

/**
 * Màn hình đăng nhập.
 *
 * THỨ TỰ CÁC NÚT KHÔNG PHẢI LỰA CHỌN THẨM MỸ. App Store guideline 4.8 buộc
 * Sign in with Apple phải là lựa chọn TƯƠNG ĐƯƠNG khi đã có đăng nhập bên thứ ba
 * khác. Đặt Apple sau Google, hoặc làm nó nhỏ hơn, mờ hơn, là rủi ro bị từ chối
 * duyệt — và lý do từ chối sẽ đến sau khi đã nộp bản build, tốn cả tuần.
 *
 * Xem docs/adr/0002-auth-and-storage.md.
 */
export function SignInScreen({
  apple,
  google,
  onEmail,
  onOidc,
  notice,
}: {
  apple: ProviderState;
  google: ProviderState;
  /** Ném lỗi khi hỏng — màn hình này tự hiển thị. */
  onEmail: (email: string, password: string, isSignUp: boolean) => Promise<void>;
  onOidc: (provider: 'apple' | 'google') => Promise<void>;
  /** Ví dụ: vì sao người dùng bị đưa về đây giữa chừng. */
  notice?: string | null;
}) {
  const [mode, setMode] = useState<'choose' | 'email'>('choose');
  const [isSignUp, setIsSignUp] = useState(false);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    const problem = credentialProblem(email, password, isSignUp);
    if (problem) {
      setError(problem);
      return;
    }
    void run(() => onEmail(email.trim(), password, isSignUp), isSignUp ? 'signup' : 'signin');
  };

  const goto = (next: 'choose' | 'email') => {
    setError(null);
    setMode(next);
  };

  return (
    <ScrollView contentContainerStyle={s.wrap} keyboardShouldPersistTaps="handled">
      <View style={s.brand}>
        <Text style={s.logo}>◐</Text>
        <Text style={s.title}>Camera Picture</Text>
        <Text style={s.tagline}>Màu của bạn, ngay tại buổi chụp</Text>
      </View>

      <View style={s.stack}>
        {notice ? <Notice tone="info">{notice}</Notice> : null}
        {error ? <Notice tone="danger">{error}</Notice> : null}

        {mode === 'choose' ? (
          <>
            <Button
              label="Đăng nhập với Apple"
              icon=""
              disabled={!apple.enabled || busy}
              onPress={() => void run(() => onOidc('apple'), 'oidc')}
            />
            <Button
              label="Đăng nhập với Google"
              icon="G"
              variant="secondary"
              disabled={!google.enabled || busy}
              onPress={() => void run(() => onOidc('google'), 'oidc')}
            />
            {apple.reason || google.reason ? (
              <Text style={s.reason}>
                {apple.reason === google.reason
                  ? `Apple và Google chưa dùng được: ${lowerFirst(apple.reason)}`
                  : [
                      apple.reason && `Apple: ${lowerFirst(apple.reason)}`,
                      google.reason && `Google: ${lowerFirst(google.reason)}`,
                    ]
                      .filter(Boolean)
                      .join('\n')}
              </Text>
            ) : null}

            <View style={s.orRow}>
              <View style={s.orLine} />
              <Text style={s.orText}>hoặc</Text>
              <View style={s.orLine} />
            </View>

            <Button label="Dùng email" variant="ghost" onPress={() => goto('email')} />
          </>
        ) : (
          <>
            <Field label="Email">
              <Input
                value={email}
                onChangeText={setEmail}
                placeholder="ban@example.com"
                autoCapitalize="none"
                autoCorrect={false}
                autoComplete="email"
                keyboardType="email-address"
              />
            </Field>

            <Field
              label="Mật khẩu"
              hint={
                isSignUp
                  ? 'Tối thiểu 12 ký tự. Độ dài quan trọng hơn ký tự đặc biệt.'
                  : undefined
              }
            >
              <Input
                value={password}
                onChangeText={setPassword}
                secureTextEntry
                autoCapitalize="none"
                placeholder="••••••••••••"
                autoComplete={isSignUp ? 'new-password' : 'current-password'}
                onSubmitEditing={submit}
              />
            </Field>

            <Button
              label={isSignUp ? 'Tạo tài khoản' : 'Đăng nhập'}
              loading={busy}
              onPress={submit}
            />

            <Pressable
              onPress={() => {
                setError(null);
                setIsSignUp(v => !v);
              }}
              style={s.switchRow}
            >
              <Text style={s.switchText}>
                {isSignUp ? 'Đã có tài khoản? Đăng nhập' : 'Chưa có tài khoản? Đăng ký'}
              </Text>
            </Pressable>

            <Divider />
            <Button label="Quay lại" variant="ghost" onPress={() => goto('choose')} />
          </>
        )}
      </View>

      <Text style={s.legal}>
        Tiếp tục nghĩa là bạn đồng ý với Điều khoản sử dụng và Chính sách quyền riêng tư.
      </Text>
    </ScrollView>
  );
}

function lowerFirst(text: string): string {
  return text.charAt(0).toLowerCase() + text.slice(1);
}

const s = StyleSheet.create({
  wrap: {
    flexGrow: 1,
    justifyContent: 'center',
    padding: spacing.xl,
    backgroundColor: colors.background,
  },
  brand: { alignItems: 'center', marginBottom: spacing.xxl },
  logo: { fontSize: 48, color: colors.accent, marginBottom: spacing.md },
  title: { ...typography.title, fontSize: 26 },
  tagline: { ...typography.caption, marginTop: spacing.xs },

  stack: { gap: spacing.md },

  orRow: { flexDirection: 'row', alignItems: 'center', gap: spacing.md, marginVertical: spacing.xs },
  orLine: { flex: 1, height: 1, backgroundColor: colors.border },
  orText: { ...typography.caption, color: colors.textFaint },

  reason: { ...typography.caption, color: colors.textMuted, textAlign: 'center', lineHeight: 18 },

  switchRow: { alignItems: 'center', paddingVertical: spacing.sm },
  switchText: { ...typography.caption, color: colors.accent },

  legal: {
    ...typography.caption,
    color: colors.textFaint,
    textAlign: 'center',
    marginTop: spacing.xxl,
    lineHeight: 17,
  },
});
