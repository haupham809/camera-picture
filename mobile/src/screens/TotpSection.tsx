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
        <SectionLabel>XÁC THỰC HAI LỚP</SectionLabel>
        <Notice tone="danger">Không tải được trạng thái xác thực hai lớp.</Notice>
        <Button
          label="Thử lại"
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
      <SectionLabel>XÁC THỰC HAI LỚP</SectionLabel>
      <Text style={s.body}>
        Thêm một mã 6 chữ số từ ứng dụng xác thực mỗi khi đăng nhập bằng email và mật khẩu.
        Đăng nhập bằng Apple/Google không bị ảnh hưởng.
      </Text>
      {pending ? (
        <Notice tone="info">
          Bạn đã tạo khoá nhưng chưa xác nhận. Bấm nút dưới để lấy khoá mới (khoá cũ bị thay).
        </Notice>
      ) : null}
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field
        label="Mật khẩu hiện tại"
        hint="Bắt buộc với tài khoản dùng email + mật khẩu, để một phiên bị chiếm không tự gắn được xác thực hai lớp."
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
        label={pending ? 'Tạo khoá mới' : 'Bật xác thực hai lớp'}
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
      <SectionLabel>BẬT XÁC THỰC HAI LỚP</SectionLabel>
      <Text style={s.body}>
        1. Trong ứng dụng xác thực, chọn thêm tài khoản bằng khoá bí mật (hoặc mở liên kết
        otpauth bên dưới).
      </Text>
      <View style={s.secretBox}>
        <Text selectable style={s.secret}>
          {setup.secret}
        </Text>
        {copyText ? (
          <Button
            label={copied === 'secret' ? 'Đã chép khoá' : 'Chép khoá'}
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
          label={copied === 'uri' ? 'Đã chép liên kết' : 'Chép liên kết otpauth'}
          variant="ghost"
          onPress={() => copy('uri', setup.otpauthUri)}
        />
      ) : null}

      <Text style={s.body}>2. Nhập mã 6 chữ số ứng dụng đang hiển thị để xác nhận.</Text>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field label="Mã xác thực">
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
      <Button label="Xác nhận và bật" loading={busy} onPress={confirm} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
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
      <SectionLabel>MÃ DỰ PHÒNG</SectionLabel>
      <Notice tone="warning">
        Đây là lần duy nhất bạn thấy các mã này. Hãy chép và cất ở nơi an toàn. Mỗi mã dùng
        được một lần khi bạn không có ứng dụng xác thực.
      </Notice>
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
          label={copied ? 'Đã chép tất cả mã' : 'Chép tất cả mã'}
          variant="secondary"
          onPress={() =>
            void run(async () => {
              await copyText(formatBackupCodes(codes));
              setCopied(true);
            })
          }
        />
      ) : null}
      <Button label="Tôi đã lưu mã" onPress={onSaved} />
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
        <SectionLabel>XÁC THỰC HAI LỚP</SectionLabel>
        <Pill label="ĐANG BẬT" tone="success" dot />
      </View>
      <Text style={s.body}>
        Mỗi lần đăng nhập bằng email và mật khẩu sẽ cần thêm mã 6 chữ số. Còn{' '}
        {status.backupCodesRemaining} mã dự phòng.
      </Text>

      {flow === 'none' ? (
        <>
          <Button
            label="Tạo lại mã dự phòng"
            variant="secondary"
            onPress={() => setFlow('regenerate')}
          />
          <Button
            label="Tắt xác thực hai lớp"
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
      <Notice tone="warning">Tạo mã mới sẽ vô hiệu hoá toàn bộ mã dự phòng cũ ngay lập tức.</Notice>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      <Field label="Mã xác thực hiện tại">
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
      <Button label="Tạo lại mã dự phòng" loading={busy} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
    </View>
  );
}

type DisableMethod = 'code' | 'backup_code' | 'password';

const DISABLE_METHODS: readonly { id: DisableMethod; label: string }[] = [
  { id: 'code', label: 'Mã xác thực' },
  { id: 'backup_code', label: 'Mã dự phòng' },
  { id: 'password', label: 'Mật khẩu' },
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
      if (!value) return setError('Hãy nhập mật khẩu hiện tại.');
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
        Tắt xong, mọi mã dự phòng bị xoá và lần đăng nhập sau chỉ cần mật khẩu.
      </Notice>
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
        label={method === 'code' ? 'Mã xác thực 6 chữ số' : method === 'backup_code' ? 'Mã dự phòng' : 'Mật khẩu hiện tại'}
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
      <Button label="Tắt xác thực hai lớp" variant="danger" loading={busy} onPress={submit} />
      <Button label="Huỷ" variant="ghost" disabled={busy} onPress={onCancel} />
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
