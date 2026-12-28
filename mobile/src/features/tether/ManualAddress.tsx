import { t } from '../../i18n';
import { useState } from 'react';
import { Share, StyleSheet, Text, View } from 'react-native';
import type { Tether } from '../../state/useTether';
import { Button, Field, Input, Notice } from '../../ui/components';
import { spacing, typography } from '../../ui/theme';

/**
 * Nối tới địa chỉ tự nhập, cho mạng chặn việc tìm máy tự động (Wi-Fi khách sạn, router tách
 * thiết bị). Đóng cho tới khi được gọi: bình thường máy ảnh tự hiện ra trong danh sách.
 */
export function ManualAddress({ tether }: { tether: Tether }) {
  const [open, setOpen] = useState(false);
  const [address, setAddress] = useState('');
  if (!tether.manualAddress && !tether.debugLog) return null;

  const connect = () => {
    if (address.trim()) void tether.connectAddress(address.trim());
  };
  const shareLog = async () => {
    const url = await tether.exportDebugLog();
    // Người dùng đóng hộp chia sẻ không phải là lỗi.
    if (url) await Share.share({ url }).catch(() => {});
  };

  if (!open) {
    return (
      <Button
        label={tether.manualAddress ? t('enter_camera_address') : t('camera_not_showing_up')}
        variant="ghost"
        onPress={() => setOpen(true)}
      />
    );
  }

  return (
    <View style={s.wrap}>
      {tether.manualAddress ? (
        <>
          <Field label={t('camera_ip_address')} hint={t('the_camera_shows_this_address_when_creating_a_wi')}>
            <Input
              value={address}
              onChangeText={setAddress}
              placeholder="192.168.1.1"
              accessibilityLabel={t('camera_ip_address')}
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="numbers-and-punctuation"
              returnKeyType="go"
              onSubmitEditing={connect}
            />
          </Field>
          <Button
            label={t('connect_to_this_address')}
            onPress={connect}
            disabled={!address.trim() || tether.connectingId !== null}
            loading={tether.connectingId !== null}
          />
          <Notice>
            {t('wi_fi_connection_has_not_been_tested_with_any_re')}</Notice>
          <Text style={typography.caption}>
            {[
              'Nikon Z:',
              t('n_1_network_menu_connect_to_computer_set_connectio'),
              t('n_2_network_settings_create_profile_choose_search'),
              t('n_3_note_the_camera_ip_address_shown_when_the_came'),
              t('n_4_if_the_camera_shows_a_confirmation_code_confir'),
            ].join('\n')}
          </Text>
        </>
      ) : null}
      <View style={s.actions}>
        {tether.debugLog ? (
          <Button label={t('share_connection_log')} variant="secondary" onPress={() => void shareLog()} />
        ) : null}
        <Button label={t('close')} variant="ghost" onPress={() => setOpen(false)} />
      </View>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
});
