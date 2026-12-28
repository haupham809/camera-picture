import { t } from '../i18n';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Pressable, StyleSheet, Text, View } from 'react-native';
import type { TotpDisableRequest, TotpSetup, TotpStatus } from '../account/types';
import {
  backupCodeProblem,
  formatBackupCodes,
  normalizeBackupCode,
  normalizeTotpCode,
  totpCodeProblem,
} from '../state/totp';
import { Button, Card, Field, Input, Notice, Pill, SectionLabel } from '../ui/components';
import { colors, spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

/** Các thao tác mạng của phần xác thực hai lớp. App nối vào ApiClient. */
export interface TotpActions {
  /** `null` khi máy chủ chưa bật (not_configured) — phần này ẩn hẳn. */
  status: () => Promise<TotpStatus | null>;
  setup: (password?: string) => Promise<TotpSetup>;
  confirm: (code: string) => Promise<readonly string[]>;
  disable: (req: TotpDisableRequest) => Promise<void>;
  regenerate: (code: string) => Promise<readonly string[]>;
}

/**
 * Phần "Xác thực hai lớp" trong Cài đặt.
 *
 * Không hiện gì nếu máy chủ chưa cấu hình khoá mã hoá (endpoint trả 501): bí mật
 * TOTP không được phép nằm dạng thô trong cơ sở dữ liệu.
 */
export function TotpSection({
  actions,
  copyText,
}: {
  actions: TotpActions;
  copyText?: (text: string) => Promise<void>;
}) {
  const [state, setState] = useState<'loading' | 'hidden' | 'ready' | 'error'>('loading');
  const [status, setStatus] = useState<TotpStatus>({ enabled: false, backupCodesRemaining: 0 });
  const [setup, setSetup] = useState<TotpSetup | null>(null);
  const [backupCodes, setBackupCodes] = useState<readonly string[] | null>(null);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const load = useCallback(async () => {
    try {
      const next = await actions.status();
      if (!mounted.current) return;
      if (next === null) {
        setState('hidden');
        return;
      }
      setStatus(next);
      setState('ready');
    } catch {
      if (mounted.current) setState('error');
    }
  }, [actions]);

  useEffect(() => {
    void load();
  }, [load]);

  const refreshStatus = useCallback(async () => {
    const next = await actions.status().catch(() => null);
    if (mounted.current && next) setStatus(next);
  }, [actions]);

  if (state === 'loading' || state === 'hidden') return null;
  if (state === 'error') {
    return (
      <Card style={s.card}>
        <SectionLabel>{t('two_factor_authentication_section')}</SectionLabel>
        <Notice tone="danger">{t('could_not_load_two_factor_authentication_status')}</Notice>
        <Button
          label={t('try_again')}
          variant="secondary"
          onPress={() => {
            setState('loading');
            void load();
          }}
        />
      </Card>
    );
  }

  if (backupCodes) {
    return (
      <BackupCodesCard
        codes={backupCodes}
        copyText={copyText}
        onSaved={() => {
          setBackupCodes(null);
          void refreshStatus();
        }}
      />
    );
  }

  if (setup) {
    return (
      <SetupCard
        actions={actions}
        setup={setup}
        copyText={copyText}
        onConfirmed={async codes => {
          setSetup(null);
          setBackupCodes(codes);
          await refreshStatus();
        }}
        onCancel={() => {
          setSetup(null);
          void refreshStatus();
        }}
      />
    );
  }

  if (status.enabled) {
    return (
      <EnabledCard
        actions={actions}
        status={status}
        onRegenerated={codes => setBackupCodes(codes)}
        onDisabled={async () => {
          setStatus({ enabled: false, backupCodesRemaining: 0 });
          await refreshStatus();
        }}
      />
    );
  }

  return (
    <EnableCard
      actions={actions}
      pending={!!status.pending}
      onSetup={next => setSetup(next)}
    />
  );
}

function EnableCard({
  actions,
  pending,
  onSetup,
}: {
  actions: TotpActions;
  pending: boolean;
  onSetup: (s: TotpSetup) => void;
}) {
  const [password, setPassword] = useState('');
  const { busy, error, run } = useAction();

  return (
    <Card style={s.card}>
      <SectionLabel>{t('two_factor_authentication_section')}</SectionLabel>
      <Text style={s.body}>
        {t('add_a_6_digit_code_from_your_authenticator_app_w')}</Text>
      {pending ? (
        <Notice tone="info">
          {t('you_created_a_key_but_have_not_confirmed_it_tap')}</Notice>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field
        label={t('current_password')}
        hint={t('required_for_email_password_accounts_so_a_hijack')}
      >
        <Input
          value={password}
          onChangeText={setPassword}
          secureTextEntry
          autoCapitalize="none"
          autoComplete="current-password"
          placeholder="••••••••••••"
        />
      </Field>
      <Button
        label={pending ? t('create_new_key') : t('enable_two_factor_authentication')}
        loading={busy}
        onPress={() => void run(async () => onSetup(await actions.setup(password || undefined)), 'totp')}
      />
    </Card>
  );
}

function SetupCard({
  actions,
  setup,
  copyText,
  onConfirmed,
  onCancel,
}: {
  actions: TotpActions;
  setup: TotpSetup;
  copyText?: (text: string) => Promise<void>;
  onConfirmed: (codes: readonly string[]) => Promise<void>;
  onCancel: () => void;
}) {
  const [code, setCode] = useState('');
  const [copied, setCopied] = useState<string | null>(null);
  const { busy, error, setError, run } = useAction();

  const copy = (label: string, text: string) => {
    if (!copyText) return;
    void run(async () => {
      await copyText(text);
      setCopied(label);
    }, 'general');
  };

  const confirm = () => {
    const problem = totpCodeProblem(code);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => {
      const codes = await actions.confirm(normalizeTotpCode(code));
      await onConfirmed(codes);
    }, 'totp');
  };

  return (
    <Card style={s.card}>
      <SectionLabel>{t('enable_two_factor_section')}</SectionLabel>
      <Text style={s.body}>
        {t('n_1_in_your_authenticator_app_add_an_account_using')}</Text>
      <View style={s.secretBox}>
        <Text selectable style={s.secret}>
          {setup.secret}
        </Text>
        {copyText ? (
          <Button
            label={copied === 'secret' ? t('key_copied') : t('copy_key')}
            variant="secondary"
            onPress={() => copy('secret', setup.secret)}
          />
        ) : null}
      </View>
      <Text selectable style={s.uri}>
        {setup.otpauthUri}
      </Text>
      {copyText ? (
        <Button
          label={copied === 'uri' ? t('link_copied_2') : t('copy_otpauth_link')}
          variant="ghost"
          onPress={() => copy('uri', setup.otpauthUri)}
        />
      ) : null}

      <Text style={s.body}>{t('n_2_enter_the_6_digit_code_shown_by_the_app_to_con')}</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field label={t('authentication_code')}>
        <Input
          value={code}
          onChangeText={setCode}
          placeholder="000000"
          keyboardType="number-pad"
          autoComplete="one-time-code"
          textContentType="oneTimeCode"
          maxLength={6}
          onSubmitEditing={confirm}
        />
      </Field>
      <Button label={t('confirm_and_enable')} loading={busy} onPress={confirm} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
    </Card>
  );
}

function BackupCodesCard({
  codes,
  copyText,
  onSaved,
}: {
  codes: readonly string[];
  copyText?: (text: string) => Promise<void>;
  onSaved: () => void;
}) {
  const [copied, setCopied] = useState(false);
  const { error, run } = useAction();

  return (
    <Card style={s.card}>
      <SectionLabel>{t('backup_codes_section')}</SectionLabel>
      <Notice tone="warning">
        {t('this_is_the_only_time_you_will_see_these_codes_c')}</Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <View style={s.codesBox}>
        {codes.map(c => (
          <Text key={c} selectable style={s.code}>
            {c}
          </Text>
        ))}
      </View>
      {copyText ? (
        <Button
          label={copied ? t('all_codes_copied') : t('copy_all_codes')}
          variant="secondary"
          onPress={() =>
            void run(async () => {
              await copyText(formatBackupCodes(codes));
              setCopied(true);
            })
          }
        />
      ) : null}
      <Button label={t('i_have_saved_the_codes')} onPress={onSaved} />
    </Card>
  );
}

function EnabledCard({
  actions,
  status,
  onRegenerated,
  onDisabled,
}: {
  actions: TotpActions;
  status: TotpStatus;
  onRegenerated: (codes: readonly string[]) => void;
  onDisabled: () => Promise<void>;
}) {
  const [flow, setFlow] = useState<'none' | 'regenerate' | 'disable'>('none');

  return (
    <Card style={s.card}>
      <View style={s.head}>
        <SectionLabel>{t('two_factor_authentication_section')}</SectionLabel>
        <Pill label={t('on')} tone="success" dot />
      </View>
      <Text style={s.body}>
        {t('each_email_password_sign_in_needs_a_6_digit_code_p0_backup_codes_remaining', { p0: status.backupCodesRemaining })}
      </Text>

      {flow === 'none' ? (
        <>
          <Button
            label={t('regenerate_backup_codes')}
            variant="secondary"
            onPress={() => setFlow('regenerate')}
          />
          <Button
            label={t('turn_off_two_factor_authentication')}
            variant="danger"
            onPress={() => setFlow('disable')}
          />
        </>
      ) : flow === 'regenerate' ? (
        <RegenerateForm
          actions={actions}
          onCancel={() => setFlow('none')}
          onDone={codes => {
            setFlow('none');
            onRegenerated(codes);
          }}
        />
      ) : (
        <DisableForm
          actions={actions}
          onCancel={() => setFlow('none')}
          onDone={async () => {
            setFlow('none');
            await onDisabled();
          }}
        />
      )}
    </Card>
  );
}

function RegenerateForm({
  actions,
  onCancel,
  onDone,
}: {
  actions: TotpActions;
  onCancel: () => void;
  onDone: (codes: readonly string[]) => void;
}) {
  const [code, setCode] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    const problem = totpCodeProblem(code);
    if (problem) {
      setError(problem);
      return;
    }
    void run(async () => onDone(await actions.regenerate(normalizeTotpCode(code))), 'totp');
  };

  return (
    <View style={s.form}>
      <Notice tone="warning">{t('generating_new_codes_immediately_invalidates_all')}</Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field label={t('current_authentication_code')}>
        <Input
          value={code}
          onChangeText={setCode}
          placeholder="000000"
          keyboardType="number-pad"
          autoComplete="one-time-code"
          textContentType="oneTimeCode"
          maxLength={6}
          onSubmitEditing={submit}
        />
      </Field>
      <Button label={t('regenerate_backup_codes')} loading={busy} onPress={submit} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
    </View>
  );
}

type DisableMethod = 'code' | 'backup_code' | 'password';

const DISABLE_METHODS: readonly { id: DisableMethod; label: string }[] = [
  { id: 'code', get label() { return t('authentication_code'); } },
  { id: 'backup_code', get label() { return t('backup_code'); } },
  { id: 'password', get label() { return t('password'); } },
];

function DisableForm({
  actions,
  onCancel,
  onDone,
}: {
  actions: TotpActions;
  onCancel: () => void;
  onDone: () => Promise<void>;
}) {
  const [method, setMethod] = useState<DisableMethod>('code');
  const [value, setValue] = useState('');
  const { busy, error, setError, run } = useAction();

  const submit = () => {
    let req: TotpDisableRequest;
    if (method === 'code') {
      const problem = totpCodeProblem(value);
      if (problem) return setError(problem);
      req = { code: normalizeTotpCode(value) };
    } else if (method === 'backup_code') {
      const problem = backupCodeProblem(value);
      if (problem) return setError(problem);
      req = { backupCode: normalizeBackupCode(value) };
    } else {
      if (!value) return setError(t('please_enter_your_current_password'));
      req = { password: value };
    }
    void run(async () => {
      await actions.disable(req);
      await onDone();
    }, 'totp');
  };

  return (
    <View style={s.form}>
      <Notice tone="warning">
        {t('after_turning_it_off_all_backup_codes_are_delete')}</Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <View style={s.choices}>
        {DISABLE_METHODS.map(m => (
          <Pressable
            key={m.id}
            role="radio"
            aria-checked={method === m.id}
            onPress={() => {
              setMethod(m.id);
              setValue('');
              setError(null);
            }}
            style={[s.choice, method === m.id && s.choiceOn]}
          >
            <Text style={[s.choiceText, method === m.id && s.choiceTextOn]}>{m.label}</Text>
          </Pressable>
        ))}
      </View>
      <Field
        label={method === 'code' ? t('n_6_digit_authentication_code') : method === 'backup_code' ? t('backup_code') : t('current_password')}
      >
        {method === 'code' ? (
          <Input
            value={value}
            onChangeText={setValue}
            placeholder="000000"
            keyboardType="number-pad"
            autoComplete="one-time-code"
            textContentType="oneTimeCode"
            maxLength={6}
          />
        ) : method === 'backup_code' ? (
          <Input
            value={value}
            onChangeText={setValue}
            placeholder="XXXX-XXXX-XXXX-XXXX"
            autoCapitalize="characters"
            autoCorrect={false}
            maxLength={23}
          />
        ) : (
          <Input
            value={value}
            onChangeText={setValue}
            secureTextEntry
            autoCapitalize="none"
            autoComplete="current-password"
            placeholder="••••••••••••"
          />
        )}
      </Field>
      <Button label={t('turn_off_two_factor_authentication')} variant="danger" loading={busy} onPress={submit} />
      <Button label={t('cancel')} variant="ghost" disabled={busy} onPress={onCancel} />
    </View>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  head: { flexDirection: 'row', justifyContent: 'space-between', alignItems: 'center' },
  body: { ...typography.caption, lineHeight: 18 },
  form: { gap: spacing.md },

  secretBox: {
    backgroundColor: colors.surfaceRaised,
    borderRadius: 10,
    padding: spacing.md,
    gap: spacing.sm,
  },
  secret: { ...typography.mono, fontSize: 16, color: colors.text, letterSpacing: 1 },
  uri: {
    ...typography.mono,
    fontSize: 11,
    lineHeight: 16,
    backgroundColor: colors.surfaceRaised,
    borderRadius: 10,
    padding: spacing.md,
  },
  codesBox: {
    backgroundColor: colors.surfaceRaised,
    borderRadius: 10,
    padding: spacing.md,
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: spacing.sm,
  },
  code: { ...typography.mono, fontSize: 14, color: colors.text, width: '46%' },

  choices: { flexDirection: 'row', gap: spacing.sm },
  choice: {
    paddingHorizontal: spacing.md,
    paddingVertical: spacing.sm,
    borderRadius: 999,
    borderWidth: 1,
    borderColor: colors.border,
  },
  choiceOn: { borderColor: colors.accent },
  choiceText: { ...typography.caption, color: colors.textMuted },
  choiceTextOn: { color: colors.text },
});
