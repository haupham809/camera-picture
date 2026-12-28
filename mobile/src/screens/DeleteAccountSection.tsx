import { t } from '../i18n';
import { useState } from 'react';
import { StyleSheet, Text } from 'react-native';
import type { DeletionInfo } from '../account/types';
import type { DeletionInput } from '../state/accountDeletion';
import { Button, Card, Field, Input, Notice, SectionLabel } from '../ui/components';
import { spacing, typography } from '../ui/theme';
import { useAction } from '../ui/useAction';

export interface DeletionActions {
  /** `null` khi máy chủ chưa bật. */
  info: () => Promise<DeletionInfo | null>;
  /** `false` khi người dùng tự đóng hộp thoại Apple/Google. Xong thì App dựng lại từ đầu. */
  remove: (info: DeletionInfo, input: DeletionInput) => Promise<boolean>;
  manageSubscriptions: () => Promise<unknown>;
  /** Vắng khi bản dựng không ghi được file. */
  saveData?: () => Promise<void>;
}

const EMPTY: DeletionInput = { password: '', code: '', useBackup: false };

/** Tải dữ liệu về và xoá tài khoản. App Store guideline 5.1.1(v) buộc xoá được ngay trong app. */
export function DeleteAccountSection({ actions }: { actions: DeletionActions }) {
  const [info, setInfo] = useState<DeletionInfo | null>(null);
  const [off, setOff] = useState(false);
  const [input, setInput] = useState(EMPTY);
  const { busy, error, setError, run } = useAction();
  const saving = useAction();

  const close = () => {
    setInfo(null);
    setInput(EMPTY);
    setError(null);
  };
  const save = actions.saveData;

  return (
    <Card style={s.card}>
      <SectionLabel>{t('data_and_delete_account_section')}</SectionLabel>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {save ? (
        <>
          <Text style={s.body}>
            {t('download_a_json_file_with_account_info_sessions')}</Text>
          <Button
            label={t('download_my_data')}
            variant="secondary"
            loading={saving.busy}
            disabled={busy}
            onPress={() => void saving.run(save)}
          />
          {saving.error ? <Notice tone="danger">{saving.error}</Notice> : null}
        </>
      ) : null}

      {off ? <Notice tone="info">{t('this_server_has_not_enabled_in_app_account_delet')}</Notice> : null}
      {!info && !off ? (
        <Button
          label={t('delete_account')}
          variant="danger"
          disabled={busy}
          onPress={() =>
            void run(async () => {
              const next = await actions.info();
              if (next) setInfo(next);
              else setOff(true);
            })
          }
        />
      ) : null}

      {info ? (
        <>
          <Notice tone="danger">
            {t('deletion_is_permanent_and_cannot_be_undone_all_s')}</Notice>
          <Notice tone="info">
            {t('photos_on_google_drive_on_the_memory_card_and_in')}</Notice>
          <Notice tone={info.activePurchase ? 'warning' : 'info'}>
            {info.activePurchase ? t('you_have_a_paid_plan') : ''}
            {t('app_store_subscription_is_not_cancelled_when_deleting_the_account_apple_keeps_charging_until_you_cancel_yourself_a_purchased_plan_cannot_move_to_another_hfoto_account')}
          </Notice>
          <Button
            label={t('open_subscription_management')}
            variant="secondary"
            disabled={busy}
            onPress={() => void run(actions.manageSubscriptions)}
          />

          {info.password ? (
            <Field label={t('current_password')}>
              <Input
                value={input.password}
                onChangeText={password => setInput(v => ({ ...v, password }))}
                secureTextEntry
                autoCapitalize="none"
                autoComplete="current-password"
                placeholder="••••••••••••"
              />
            </Field>
          ) : (
            <Text style={s.body}>
              {t('confirm_identity_reenter_p0', { p0: info.provider === 'apple' ? 'Apple' : 'Google' })}
            </Text>
          )}
          {info.password && info.totp ? (
            <>
              <Field label={input.useBackup ? t('backup_code') : t('n_6_digit_authentication_code')}>
                {input.useBackup ? (
                  <Input
                    value={input.code}
                    onChangeText={code => setInput(v => ({ ...v, code }))}
                    placeholder="XXXX-XXXX-XXXX-XXXX"
                    autoCapitalize="characters"
                    autoCorrect={false}
                    maxLength={23}
                  />
                ) : (
                  <Input
                    value={input.code}
                    onChangeText={code => setInput(v => ({ ...v, code }))}
                    placeholder="000000"
                    keyboardType="number-pad"
                    autoComplete="one-time-code"
                    textContentType="oneTimeCode"
                    maxLength={6}
                  />
                )}
              </Field>
              <Button
                label={input.useBackup ? t('use_authentication_code') : t('use_backup_code')}
                variant="ghost"
                disabled={busy}
                onPress={() => setInput(v => ({ ...v, code: '', useBackup: !v.useBackup }))}
              />
            </>
          ) : null}
          <Button
            label={t('permanently_delete_account')}
            variant="danger"
            loading={busy}
            onPress={() => void run(() => actions.remove(info, input))}
          />
          <Button label={t('keep_account')} variant="ghost" disabled={busy} onPress={close} />
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
});
