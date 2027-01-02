import { t } from '../i18n';
import type { ApiClient } from '../api/client';
import { contactSheetFileName, type ContactSheetOptions } from '../api/contactSheet';
import { recipeZipFileName } from '../state/exportRecipes';
import { albumLayoutFileName } from '../state/albumLayout';
import { labZipFileName, orderSheetFileName } from '../state/photoOrders';
import type { Adjustments } from '../color/adjust';
import type { Crop } from '../color/crop';
import type { PresetVisual } from '../color/GradedImageProps';
import { UserError } from '../state/messages';
import { driveFileId } from '../state/uploadQueue';
import {
  base64ByteSize,
  embedJpegMeta,
  profileIsEmpty,
  type DeliveryProfile,
} from './jpegMeta';
import type { ExportFiles } from './nativeExport';

export interface RenderedImage {
  base64: string;
  width: number;
  height: number;
  byteSize: number;
}

/** Một tấm ảnh với đúng màu đang hiện trên màn hình. */
export interface DeviceRender {
  imageId: string;
  filename: string;
  /** Như `ShotView.uri`: có thể rỗng hoặc là `asset://`. */
  uri: string;
  presetId: string;
  preset: PresetVisual | undefined;
  amount: number;
  adjustments: Adjustments;
  /** Vùng cắt và góc xoay đã lưu trong overrides; vắng là không cắt. */
  crop?: Crop | null;
}

export interface DeviceExportDeps {
  files: ExportFiles;
  client: Pick<
    ApiClient,
    | 'downloadUrl'
    | 'requestUpload'
    | 'confirmAsset'
    | 'storageOptions'
    | 'sessionXmpSource'
    | 'contactSheetSource'
    | 'exportRunZipSource'
    | 'albumLayoutPdfSource'
    | 'accountExportSource'
    | 'receiptPdfSource'
    | 'photoOrderLabZipSource'
    | 'photoOrderSheetSource'
  > & Partial<Pick<ApiClient, 'studioReportCsvSource'>>;
  /** Đổi `asset://` thành URL tải được. */
  resolveUri(uri: string): Promise<string | null>;
  render(
    uri: string,
    lutUri: string | null,
    amount: number,
    a: Adjustments,
    crop: Crop | null,
    imageId?: string,
  ): Promise<RenderedImage>;
  /** Kết thúc khi người dùng đóng bảng chia sẻ. */
  share(fileUri: string, title: string): Promise<unknown>;
  /** Hồ sơ giao ảnh hiện tại; vắng hoặc rỗng thì file xuất giữ nguyên như trước. */
  deliveryProfile?: () => DeliveryProfile | null;
}

/**
 * Đưa ảnh ra khỏi app, từ chính điện thoại.
 *
 * Lượt xuất trên máy chủ cần ảnh đã nằm ở kho của máy chủ. Người chọn "chỉ trên máy"
 * hay Google Drive thì không có bản đó, nhưng vẫn cần gửi khách một tấm đã chỉnh.
 *
 * Dùng bảng chia sẻ thay vì tự ghi vào thư viện: nó có sẵn "Lưu hình ảnh", và người
 * dùng thường muốn gửi thẳng cho khách.
 */
export class DeviceExporter {
  constructor(private readonly deps: DeviceExportDeps) {}

  /** Dựng ảnh trên máy rồi mở bảng chia sẻ. */
  async save(shot: DeviceRender): Promise<void> {
    const image = await this.render(shot);
    const name = exportName(shot.filename);
    await this.withFile(
      () => this.deps.files.writeJPEG(image.base64, name),
      uri => this.deps.share(uri, name),
    );
  }

  /** Dựng ảnh trên máy rồi đẩy lên nơi lưu trữ người dùng đã chọn. */
  async upload(shot: DeviceRender): Promise<void> {
    const { client, files } = this.deps;
    if ((await client.storageOptions()).selected === 'device') {
      throw new UserError(t('you_have_chosen_device_only_storage_change_the_s'));
    }
    const image = await this.render(shot);
    const { byteSize, width, height } = image;
    await this.withFile(
      () => files.writeJPEG(image.base64, exportName(shot.filename)),
      async uri => {
        const target = await client.requestUpload(shot.imageId, { tier: 'export', byteSize });
        const res = await files.uploadFile(uri, target.url, target.method || 'PUT', {
          'Content-Type': 'image/jpeg',
          ...target.headers,
        });
        if (res.status < 200 || res.status >= 300) {
          throw new UserError(t('storage_rejected_the_file_http_p0', { p0: res.status }));
        }
        await client.confirmAsset(shot.imageId, {
          tier: 'export',
          storageKey: target.provider === 'google_drive' ? driveFileId(res.body) : target.storageKey,
          byteSize,
          width,
          height,
        });
      },
    );
  }

  /** Lấy file máy chủ vừa xuất xong về máy rồi mở bảng chia sẻ. */
  async saveExported(imageId: string, filename: string): Promise<void> {
    const ticket = await this.deps.client.downloadUrl(imageId, 'export');
    const name = exportName(filename);
    await this.withFile(
      () => this.deps.files.download(ticket.url, ticket.headers ?? {}, name),
      uri => this.deps.share(uri, name),
    );
  }

  /** Lấy gói sidecar XMP của cả buổi rồi mở bảng chia sẻ, để đưa sang máy tính. */
  async saveSidecars(sessionId: string, title: string, adjustments: boolean): Promise<void> {
    const { url, headers } = this.deps.client.sessionXmpSource(sessionId, adjustments);
    // Cắt theo điểm mã, không theo đơn vị UTF-16: cắt giữa cặp surrogate sẽ thành tên file hỏng.
    const name = `${Array.from(title.trim()).slice(0, 60).join('').trim() || 'hfoto'} XMP.zip`;
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_the_xmp_package'),
    );
  }

  /** Lấy bảng ghép ảnh JPEG của cả buổi rồi mở bảng chia sẻ để lưu hoặc gửi khách. */
  async saveContactSheet(
    sessionId: string,
    title: string,
    opts: ContactSheetOptions = {},
  ): Promise<void> {
    const { url, headers } = this.deps.client.contactSheetSource(sessionId, opts);
    const name = contactSheetFileName(title, opts.page);
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_the_contact_sheet'),
    );
  }

  /** Lấy ZIP của một lượt xuất theo công thức rồi mở bảng chia sẻ. */
  async saveRecipeZip(runId: string, title: string): Promise<void> {
    const { url, headers } = this.deps.client.exportRunZipSource(runId);
    const name = recipeZipFileName(title);
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_the_export_recipe_zip'),
    );
  }

  /** Lấy PDF album đã dàn trang rồi mở bảng chia sẻ để lưu hoặc gửi nhà in. */
  async saveAlbumPdf(jobId: string, title: string): Promise<void> {
    const { url, headers } = this.deps.client.albumLayoutPdfSource(jobId);
    const name = albumLayoutFileName(title);
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_the_album_pdf'),
    );
  }

  /** Lấy PDF biên nhận giao ảnh của một link rồi mở bảng chia sẻ. */
  async saveReceiptPdf(shareId: string, filename: string): Promise<void> {
    const { url, headers } = this.deps.client.receiptPdfSource(shareId);
    await this.withFile(
      () => this.deps.files.download(url, headers, filename),
      uri => this.deps.share(uri, filename),
      t('could_not_download_receipt_pdf'),
    );
  }

  /** Lấy gói ZIP ảnh in cho lab của một đơn rồi mở bảng chia sẻ. */
  async savePhotoOrderLabZip(shareId: string, orderId: string, code: string): Promise<void> {
    const { url, headers } = this.deps.client.photoOrderLabZipSource(shareId, orderId);
    const name = labZipFileName({ code });
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_lab_zip'),
    );
  }

  /** Lấy phiếu đơn CSV/PDF rồi mở bảng chia sẻ. */
  async savePhotoOrderSheet(
    shareId: string,
    orderId: string,
    code: string,
    kind: 'csv' | 'pdf',
  ): Promise<void> {
    const { url, headers } = this.deps.client.photoOrderSheetSource(shareId, orderId, kind);
    const name = orderSheetFileName({ code }, kind);
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_order_sheet'),
    );
  }

  /** Lấy CSV báo cáo doanh thu của studio rồi mở bảng chia sẻ. */
  async saveStudioReportCsv(
    studioId: string,
    from: string,
    to: string,
    groupBy: 'day' | 'month',
  ): Promise<void> {
    const source = this.deps.client.studioReportCsvSource;
    if (!source) throw new UserError(t('could_not_download_studio_report'));
    const { url, headers } = source(studioId, { from, to, groupBy });
    const name = `bao-cao-doanh-thu-${from}-${to}.csv`;
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_studio_report'),
    );
  }

  /** Lấy file dữ liệu cá nhân rồi mở bảng chia sẻ. */
  async saveAccountData(): Promise<void> {
    const { url, headers } = this.deps.client.accountExportSource();
    const name = 'hfoto-du-lieu.json';
    await this.withFile(
      () => this.deps.files.download(url, headers, name),
      uri => this.deps.share(uri, name),
      t('could_not_download_data'),
    );
  }

  private async render(shot: DeviceRender): Promise<RenderedImage> {
    const lutUri = shot.preset?.lutUri ?? null;
    // Thiếu LUT mà vẫn dựng thì ra file màu gốc, và không gì trên file nói điều đó.
    if (shot.presetId && !lutUri && !shot.preset?.basic) {
      throw new UserError(t('this_preset_s_color_is_not_on_the_device_yet_wai'));
    }
    const uri = await this.deps.resolveUri(shot.uri);
    if (!uri) throw new UserError(t('there_is_no_preview_of_this_photo_on_the_device'));
    const rendered = await asUserError(t('could_not_render_the_photo'), () =>
      this.deps.render(uri, lutUri, shot.amount, shot.adjustments, shot.crop ?? null, shot.imageId),
    );
    const profile = this.deps.deliveryProfile?.() ?? null;
    if (!profile || profileIsEmpty(profile)) return rendered;
    // Hai đường save và upload đều đi qua đây nên cả hai nhận cùng metadata.
    let base64: string;
    try {
      base64 = embedJpegMeta(rendered.base64, profile);
    } catch (e) {
      throw new UserError(
        t('could_not_embed_delivery_info_in_the_exported_ph', { p0: e instanceof Error ? e.message : String(e) }),
      );
    }
    // Kích thước khai cho server phải là của file SAU khi chèn metadata.
    return { ...rendered, base64, byteSize: base64ByteSize(base64) };
  }

  /** File chỉ là bản tạm: giữ lại thì bộ nhớ app phình ra mà người dùng không dọn được. */
  private async withFile(
    make: () => Promise<string>,
    use: (uri: string) => Promise<unknown>,
    failed = t('could_not_create_the_photo_file'),
  ): Promise<void> {
    const uri = await asUserError(failed, make);
    try {
      await asUserError(t('failed'), () => use(uri));
    } finally {
      await this.deps.files.remove(uri).catch(() => {});
    }
  }
}

/** Lỗi API đã có câu riêng theo mã; phần còn lại là lỗi của máy, phải giữ lời giải thích. */
async function asUserError<T>(what: string, fn: () => Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (e) {
    const name = (e as { name?: unknown } | null)?.name;
    if (name === 'ApiError' || name === 'UserError') throw e;
    throw new UserError(`${what}: ${e instanceof Error ? e.message : String(e)}`);
  }
}

/** Bản xuất luôn là JPEG, kể cả khi bản gốc là NEF. */
export function exportName(filename: string): string {
  const dot = filename.lastIndexOf('.');
  return `${dot > 0 ? filename.slice(0, dot) : filename}.jpg`;
}
