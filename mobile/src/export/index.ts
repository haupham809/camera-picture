import { Share } from 'react-native';
import type { ApiClient } from '../api/client';
import { isAssetUri, type PreviewUrls } from '../state/previewUrls';
import { DeviceExporter } from './deviceExport';
import { nativeExport } from './nativeExport';
import { renderGraded } from './render';

export type { DeviceExporter, DeviceRender } from './deviceExport';

/** `null` khi bản build này không có module ghi file. */
export function createDeviceExporter(client: ApiClient, urls: PreviewUrls): DeviceExporter | null {
  if (!nativeExport) return null;
  return new DeviceExporter({
    files: nativeExport,
    client,
    resolveUri: async uri => (isAssetUri(uri) ? urls.resolve(uri) : uri || null),
    render: renderGraded,
    share: (url, title) => Share.share({ url, title }),
  });
}
