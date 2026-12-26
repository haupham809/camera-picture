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
        label={tether.manualAddress ? 'Nhập địa chỉ máy ảnh' : 'Máy ảnh không hiện ra?'}
        variant="ghost"
        onPress={() => setOpen(true)}
      />
    );
  }

  return (
    <View style={s.wrap}>
      {tether.manualAddress ? (
        <>
          <Field label="Địa chỉ IP của máy ảnh" hint="Máy ảnh hiện địa chỉ này khi tạo hồ sơ Wi-Fi.">
            <Input
              value={address}
              onChangeText={setAddress}
              placeholder="192.168.1.1"
              accessibilityLabel="Địa chỉ IP của máy ảnh"
              autoCapitalize="none"
              autoCorrect={false}
              keyboardType="numbers-and-punctuation"
              returnKeyType="go"
              onSubmitEditing={connect}
            />
          </Field>
          <Button
            label="Kết nối địa chỉ này"
            onPress={connect}
            disabled={!address.trim() || tether.connectingId !== null}
            loading={tether.connectingId !== null}
          />
          <Notice>
            Kết nối Wi-Fi chưa được thử với máy ảnh thật nào. Các bước dưới đây theo tài liệu của hãng; tên
            menu có thể khác tuỳ đời máy.
          </Notice>
          <Text style={typography.caption}>
            {[
              'Nikon Z:',
              '1. Menu mạng (Network) > Connect to computer. Đặt Connection type là Camera control. Z6 và Z7 đời đầu, đời II: menu cài đặt (Setup) > Connect to PC.',
              '2. Network settings > Create profile. Chọn Search for Wi-Fi network để vào cùng mạng với điện thoại; hoặc chọn Direct connection to computer rồi nối điện thoại vào Wi-Fi có tên hiện trên máy ảnh.',
              '3. Ghi lại địa chỉ IP máy ảnh hiện ra. Khi máy báo đang chờ ghép đôi, nhập địa chỉ đó ở trên.',
              '4. Nếu máy ảnh hiện mã xác nhận, xác nhận trên máy ảnh.',
            ].join('\n')}
          </Text>
        </>
      ) : null}
      <View style={s.actions}>
        {tether.debugLog ? (
          <Button label="Chia sẻ nhật ký kết nối" variant="secondary" onPress={() => void shareLog()} />
        ) : null}
        <Button label="Đóng" variant="ghost" onPress={() => setOpen(false)} />
      </View>
    </View>
  );
}

const s = StyleSheet.create({
  wrap: { gap: spacing.sm },
  actions: { flexDirection: 'row', flexWrap: 'wrap', gap: spacing.sm },
});
