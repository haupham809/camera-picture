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
      <SectionLabel>DỮ LIỆU VÀ XOÁ TÀI KHOẢN</SectionLabel>
      {error ? <Notice tone="danger">{error}</Notice> : null}
      {save ? (
        <>
          <Text style={s.body}>
            Tải về một file JSON gồm thông tin tài khoản, buổi chụp, chỉnh sửa, link chia sẻ và góp ý
            của khách. File ảnh không nằm trong đó.
          </Text>
          <Button
            label="Tải dữ liệu của tôi"
            variant="secondary"
            loading={saving.busy}
            disabled={busy}
            onPress={() => void saving.run(save)}
          />
          {saving.error ? <Notice tone="danger">{saving.error}</Notice> : null}
        </>
      ) : null}

      {off ? <Notice tone="info">Máy chủ này chưa bật xoá tài khoản trong ứng dụng.</Notice> : null}
      {!info && !off ? (
        <Button
          label="Xoá tài khoản"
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
            Xoá là vĩnh viễn, không khôi phục được. Mọi buổi chụp, chỉnh sửa, preset, ảnh lưu ở hfoto
            và link đã gửi cho khách sẽ mất. Mọi thiết bị bị đăng xuất ngay.
          </Notice>
          <Notice tone="info">
            Ảnh trong Google Drive, trên thẻ nhớ và trong thư viện ảnh của bạn vẫn còn nguyên. Ứng dụng
            chỉ gỡ quyền truy cập Drive.
          </Notice>
          <Notice tone={info.activePurchase ? 'warning' : 'info'}>
            {info.activePurchase ? 'Bạn đang có gói trả phí. ' : ''}
            Gói đăng ký App Store KHÔNG tự huỷ khi xoá tài khoản: Apple vẫn trừ tiền tới khi bạn tự huỷ.
            Gói đã mua cũng không chuyển sang tài khoản hfoto khác được.
          </Notice>
          <Button
            label="Mở trang quản lý gói đăng ký"
            variant="secondary"
            disabled={busy}
            onPress={() => void run(actions.manageSubscriptions)}
          />

          {info.password ? (
            <Field label="Mật khẩu hiện tại">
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
              Để chắc chắn đây là bạn, ứng dụng sẽ yêu cầu đăng nhập lại bằng{' '}
              {info.provider === 'apple' ? 'Apple' : 'Google'}.
            </Text>
          )}
          {info.password && info.totp ? (
            <>
              <Field label={input.useBackup ? 'Mã dự phòng' : 'Mã xác thực 6 chữ số'}>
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
                label={input.useBackup ? 'Dùng mã xác thực' : 'Dùng mã dự phòng'}
                variant="ghost"
                disabled={busy}
                onPress={() => setInput(v => ({ ...v, code: '', useBackup: !v.useBackup }))}
              />
            </>
          ) : null}
          <Button
            label="Xoá vĩnh viễn tài khoản"
            variant="danger"
            loading={busy}
            onPress={() => void run(() => actions.remove(info, input))}
          />
          <Button label="Giữ lại tài khoản" variant="ghost" disabled={busy} onPress={close} />
        </>
      ) : null}
    </Card>
  );
}

const s = StyleSheet.create({
  card: { gap: spacing.md },
  body: { ...typography.caption, lineHeight: 18 },
});
