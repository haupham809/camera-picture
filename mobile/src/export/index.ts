import { t } from '../i18n';
import { Share } from 'react-native';
import type { ApiClient } from '../api/client';
import { UserError } from '../state/messages';
import { isAssetUri, type PreviewUrls } from '../state/previewUrls';
import { DeviceExporter } from './deviceExport';
import type { DeliveryProfile } from './jpegMeta';
import { nativeExport } from './nativeExport';
import { renderGraded } from './render';

export type { DeviceExporter, DeviceRender } from './deviceExport';
export type { DeliveryProfile } from './jpegMeta';

/** Dọn mọi file app đã để lại trên máy. Trình duyệt không có file nào để dọn. */
export async function wipeLocalFiles(): Promise<void> {
  await nativeExport?.removeAll?.();
}

/** `null` khi bản build này không có module ghi file. */
export function createDeviceExporter(
  client: ApiClient,
  urls: PreviewUrls,
  deliveryProfile?: () => DeliveryProfile | null,
): DeviceExporter | null {
  if (!nativeExport) return null;
  return new DeviceExporter({
    files: nativeExport,
    client,
    resolveUri: async uri => {
      if (!isAssetUri(uri)) return uri || null;
      const url = await urls.resolve(uri);
      if (!url && urls.needsRelink(uri)) {
        throw new UserError(t('the_photo_still_exists_but_you_need_to_reconnect'));
      }
      return url;
    },
    render: renderGraded,
    share: (url, title) => Share.share({ url, title }),
    deliveryProfile,
  });
}
