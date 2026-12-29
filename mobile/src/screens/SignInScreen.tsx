import { t } from '../i18n';
import { useRef, useState } from 'react';
import { Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type { MfaFactor } from '../account/types';
import type { ProviderState } from '../state/authOptions';
import { LEGAL_LABEL, legalOpenError, type LegalPage } from '../state/legalLinks';
import { credentialProblem, errorText } from '../state/messages';
import { mfaFactorBody, mfaFactorProblem, shouldAutoSubmitTotp } from '../state/totp';
import { Button, Divider, Field, Input, Notice } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';
import { ForgotPassword, type RecoveryActions } from './ForgotPassword';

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
/** Bước còn lại sau khi mật khẩu đúng nhưng tài khoản bật xác thực hai lớp. */
export interface MfaPrompt {
  readonly ticket: string;
  readonly methods: readonly MfaFactor[];
}

/** Yếu tố gửi kèm ticket — đúng một trong hai. */
export type MfaFactorBody = { readonly code: string } | { readonly backupCode: string };

export function SignInScreen({
  apple,
  google,
  onEmail,
  onOidc,
  onMfa,
  recovery,
  onRetryProviders,
  notice,
  onOpenLegal,
}: {
  apple: ProviderState;
  google: ProviderState;
  /**
   * Ném lỗi khi hỏng — màn hình này tự hiển thị. Trả `MfaPrompt` khi mật khẩu
   * đúng nhưng tài khoản cần thêm mã xác thực; trả `null` khi đã vào được.
   */
  onEmail: (email: string, password: string, isSignUp: boolean) => Promise<MfaPrompt | null>;
  onOidc: (provider: 'apple' | 'google') => Promise<void>;
  /** Hoàn tất đăng nhập hai lớp. Ném lỗi thì màn hình hiện lỗi và ở lại bước mã. */
  onMfa: (ticket: string, factor: MfaFactorBody) => Promise<void>;
  /** null khi máy chủ không gửi được email: ẩn "Quên mật khẩu?". */
  recovery?: RecoveryActions | null;
  /** Hỏi lại máy chủ có những cách đăng nhập nào, khi lần trước mất mạng. */
  onRetryProviders?: () => void;
  /** Ví dụ: vì sao người dùng bị đưa về đây giữa chừng. */
  notice?: string | null;
  /** Mở trang pháp lý trên máy chủ. */
  onOpenLegal: (page: LegalPage) => Promise<unknown>;
}) {
  const [mode, setMode] = useState<'choose' | 'email' | 'mfa' | 'forgot'>('choose');
  const [isSignUp, setIsSignUp] = useState(false);
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [mfa, setMfa] = useState<MfaPrompt | null>(null);
  const [factor, setFactor] = useState<MfaFactor>('totp');
  const [code, setCode] = useState('');
  const [mfaError, setMfaError] = useState<string | null>(null);
  const [mfaBusy, setMfaBusy] = useState(false);
  const mfaRunning = useRef(false);
  const { busy, error, setError, run } = useAction();

  const hasProvider = apple.visible || google.visible;
  // Nút còn hiện mà bị khoá chỉ có một nguyên nhân chung: chưa hỏi được máy chủ.
  const unreachable = (apple.visible && apple.reason) || (google.visible && google.reason) || '';

  const submit = () => {
    const problem = credentialProblem(email, password, isSignUp);
    if (problem) {
      setError(problem);
      return;
    }
    signIn(email.trim(), password, isSignUp);
  };

  const signIn = (address: string, secret: string, signUp: boolean) => {
    void run(async () => {
      const next = await onEmail(address, secret, signUp);
      if (!next) return;
      // Mật khẩu đã đúng nhưng chưa có phiên: xoá mật khẩu khỏi bộ nhớ màn hình.
      setPassword('');
      setMfa(next);
      setFactor(next.methods[0] ?? 'totp');
      setCode('');
      setMfaError(null);
      setMode('mfa');
    }, signUp ? 'signup' : 'signin');
  };

  const sendMfa = (input: string) => {
    if (!mfa || mfaRunning.current) return;
    const problem = mfaFactorProblem(factor, input);
    if (problem) {
      setMfaError(problem);
      return;
    }
    const body = mfaFactorBody(factor, input);
    mfaRunning.current = true;
    setMfaBusy(true);
    setMfaError(null);
    void onMfa(mfa.ticket, body)
      .catch(e => setMfaError(errorText(e, 'mfa')))
      .finally(() => {
        mfaRunning.current = false;
        setMfaBusy(false);
      });
  };

  const changeCode = (text: string) => {
    setCode(text);
    // Mã TOTP tự gửi khi đủ 6 chữ số; mã dự phòng thì chờ bấm nút.
    if (factor === 'totp' && shouldAutoSubmitTotp(text, mfaBusy)) sendMfa(text);
  };

  const switchFactor = (next: MfaFactor) => {
    setFactor(next);
    setCode('');
    setMfaError(null);
  };

  const goto = (next: 'choose' | 'email' | 'forgot') => {
    setError(null);
    setMfaError(null);
    setMfa(null);
    setCode('');
    setMode(next);
  };

  const legalLink = (page: LegalPage) => (
    <Text
      style={s.legalLink}
      accessibilityRole="link"
      onPress={() => void onOpenLegal(page).catch(() => setError(legalOpenError()))}
    >
      {LEGAL_LABEL[page]}
    </Text>
  );

  return (
    <ScrollView contentContainerStyle={s.wrap} keyboardShouldPersistTaps="handled">
      <View style={s.brand}>
        <Text style={s.logo}>◐</Text>
        <Text style={s.title}>hfoto</Text>
        <Text style={s.tagline}>{t('your_color_right_at_the_shoot')}</Text>
      </View>

      <View style={s.stack}>
        {notice ? <Notice tone="info">{notice}</Notice> : null}
        {error ? <Notice tone="danger">{error}</Notice> : null}

        {mode === 'mfa' && mfa ? (
          <>
            <Text style={s.mfaTitle}>{t('two_factor_authentication')}</Text>
            {factor === 'totp' ? (
              <>
                <Field
                  label={t('n_6_digit_authentication_code')}
                  hint={t('open_your_authenticator_app_google_authenticator')}
                >
                  <Input
                    value={code}
                    onChangeText={changeCode}
                    placeholder="000000"
                    keyboardType="number-pad"
                    autoComplete="one-time-code"
                    textContentType="oneTimeCode"
                    maxLength={6}
                    autoFocus
                    onSubmitEditing={() => sendMfa(code)}
                  />
                </Field>
                <Button label={t('confirm')} loading={mfaBusy} onPress={() => sendMfa(code)} />
                <Pressable onPress={() => switchFactor('backup_code')} style={s.switchRow}>
                  <Text style={s.switchText}>{t('use_backup_code')}</Text>
                </Pressable>
              </>
            ) : (
              <>
                <Field
                  label={t('backup_code')}
                  hint={t('each_code_works_once_dashes_are_optional')}
                >
                  <Input
                    value={code}
                    onChangeText={setCode}
                    placeholder="XXXX-XXXX-XXXX-XXXX"
                    autoCapitalize="characters"
                    autoCorrect={false}
                    maxLength={23}
                    autoFocus
                    onSubmitEditing={() => sendMfa(code)}
                  />
                </Field>
                <Button label={t('confirm')} loading={mfaBusy} onPress={() => sendMfa(code)} />
                <Pressable onPress={() => switchFactor('totp')} style={s.switchRow}>
                  <Text style={s.switchText}>{t('use_authentication_code')}</Text>
                </Pressable>
              </>
            )}
            {mfaError ? <Notice tone="danger">{mfaError}</Notice> : null}
            <Divider />
            <Button
              label={t('back_to_sign_in')}
              variant="ghost"
              disabled={mfaBusy}
              onPress={() => goto('email')}
            />
          </>
        ) : mode === 'forgot' && recovery ? (
          <ForgotPassword
            initialEmail={email}
            actions={recovery}
            onDone={(address, secret) => {
              // Về mẫu đăng nhập trước: lượt đăng nhập tiếp theo hỏng (mất mạng) thì người
              // dùng thấy lỗi ngay cạnh mẫu đã điền sẵn, không phải xin mã lại.
              setEmail(address);
              setPassword(secret);
              setIsSignUp(false);
              goto('email');
              signIn(address, secret, false);
            }}
            onBack={() => goto('email')}
          />
        ) : mode === 'choose' ? (
          <>
            {apple.visible ? (
              <Button
                label={t('sign_in_with_apple')}
                // Logo Apple, chỉ có trong phông hệ thống của Apple.
                icon={'\uF8FF'}
                variant="provider"
                disabled={!apple.enabled || busy}
                onPress={() => void run(() => onOidc('apple'), 'oidc')}
              />
            ) : null}
            {google.visible ? (
              <Button
                label={t('sign_in_with_google')}
                icon="G"
                variant="provider"
                disabled={!google.enabled || busy}
                onPress={() => void run(() => onOidc('google'), 'oidc')}
              />
            ) : null}
            {unreachable ? (
              <Pressable accessibilityRole="button" onPress={onRetryProviders} style={s.switchRow}>
                <Text style={s.reason}>{unreachable}</Text>
                <Text style={s.switchText}>{t('try_again')}</Text>
              </Pressable>
            ) : null}

            {hasProvider ? (
              <View style={s.orRow}>
                <View style={s.orLine} />
                <Text style={s.orText}>{t('or')}</Text>
                <View style={s.orLine} />
              </View>
            ) : null}

            <Button
              label={t('use_email')}
              variant={hasProvider ? 'ghost' : 'primary'}
              disabled={busy}
              onPress={() => goto('email')}
            />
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
              label={t('password')}
              hint={
                isSignUp
                  ? t('at_least_12_characters_length_matters_more_than')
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
              label={isSignUp ? t('create_account') : t('sign_in')}
              loading={busy}
              onPress={submit}
            />

            {recovery && !isSignUp ? (
              <Pressable onPress={() => goto('forgot')} style={s.switchRow}>
                <Text style={s.switchText}>{t('forgot_password')}</Text>
              </Pressable>
            ) : null}

            <Pressable
              onPress={() => {
                setError(null);
                setIsSignUp(v => !v);
              }}
              style={s.switchRow}
            >
              <Text style={s.switchText}>
                {isSignUp ? t('already_have_an_account_sign_in') : t('no_account_yet_sign_up')}
              </Text>
            </Pressable>

            <Divider />
            <Button label={t('back')} variant="ghost" onPress={() => goto('choose')} />
          </>
        )}
      </View>

      <Text style={s.legal}>
        {t('by_continuing_you_agree_to')} {legalLink('terms')} {t('and_word')} {legalLink('privacy')}.
      </Text>
    </ScrollView>
  );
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

  mfaTitle: { ...typography.title, fontSize: 18, textAlign: 'center' },

  switchRow: { alignItems: 'center', paddingVertical: spacing.sm },
  switchText: { ...typography.caption, color: colors.accent },

  legal: {
    ...typography.caption,
    color: colors.textFaint,
    textAlign: 'center',
    marginTop: spacing.xxl,
    lineHeight: 17,
  },
  legalLink: { color: colors.accent, textDecorationLine: 'underline' },
});
