import {
  ApiError,
  pullAllChanges,
  toApiError,
  type ApiClient,
  type EditRecord,
  type ImageRecord,
  type LookRecord,
  type RenameImagesRequest,
  type RenameImagesResponse,
} from '../api/client';
import { Observable } from './observable';

/** Phần chỉnh sửa mà người dùng vừa đổi. Trường vắng mặt nghĩa là GIỮ NGUYÊN. */
export type EditPatch = Partial<
  Pick<EditRecord, 'rating' | 'flagged' | 'rejected' | 'presetId' | 'overrides' | 'tags'>
>;

export interface SessionSyncState {
  /** Mới nhất lên đầu: trong lúc chụp, tấm vừa vào là tấm người dùng muốn thấy. */
  images: readonly ImageRecord[];
  /** Đã phủ các thay đổi còn đang gửi. */
  edits: ReadonlyMap<string, EditRecord>;
  revision: number;
  loading: boolean;
  /** Đã kéo xong ít nhất một lần. Trước đó, "không có ảnh" chưa có nghĩa gì. */
  loaded: boolean;
  /** Lỗi của lượt đồng bộ gần nhất. */
  error: ApiError | null;
  /** Lỗi lưu chỉnh sửa. Tách riêng để lượt đồng bộ định kỳ thành công không xoá
   *  mất thông báo trước khi người dùng kịp đọc. */
  editError: ApiError | null;
  /** Ảnh có `editError`. Người dùng thường đã lướt sang ảnh khác khi lỗi về tới,
   *  nên giao diện phải nói được tấm nào chưa lưu. */
  editErrorImageId: string | null;
  /** Màu cho ảnh chụp tiếp, ĐÚNG như máy chủ đang giữ: máy chủ mới là bên gắn màu lên
   *  ảnh mới, nên hiện trước khi nó nhận là hứa điều chưa chắc xảy ra. */
  sessionLook: LookRecord | null;
}

/**
 * Một lệnh ghi đang chờ gửi cho ảnh: sửa từng phần, hoặc khôi phục một phiên bản cũ.
 *
 * Khôi phục đi CHUNG hàng đợi với putEdit: một lệnh PUT đang bay không được về đích
 * sau lệnh khôi phục rồi đè lên bản vừa khôi phục.
 */
type EditOp =
  | { kind: 'patch'; patch: EditPatch; waiters: Array<(error: ApiError | null) => void> }
  | { kind: 'restore'; entryId: string; waiters: Array<(error: ApiError | null) => void> };

interface PendingEdit {
  inflight: EditOp | null;
  /** Chưa gửi, đúng thứ tự thao tác; các patch liền nhau được gộp lại. */
  queue: EditOp[];
  /** Kết thúc khi không còn gì để gửi; mang lỗi cuối cùng, nếu có. */
  running: Promise<ApiError | null>;
}

/**
 * Đồng bộ delta và chỉnh sửa cho MỘT buổi chụp.
 *
 * Đây là chỗ DUY NHẤT trong app biết về con trỏ revision. Rải logic này ra nhiều
 * màn hình là cách chắc chắn để hai màn hình lệch con trỏ và một trong hai bỏ sót
 * ảnh.
 */
export class SessionSync extends Observable<SessionSyncState> {
  private cursor = 0;
  private running: Promise<void> | null = null;
  private again = false;
  /** Tăng quanh mỗi lần đổi màu cho ảnh chụp tiếp. Lượt kéo bắt đầu trước đó mang màu cũ. */
  private lookEpoch = 0;
  private lookTail: Promise<unknown> = Promise.resolve();

  private readonly images = new Map<string, ImageRecord>();
  /** Bản server đã xác nhận, tách khỏi phần lạc quan để hoàn tác luôn đúng. */
  private readonly confirmed = new Map<string, EditRecord>();
  private readonly pending = new Map<string, PendingEdit>();

  constructor(
    private readonly client: ApiClient,
    readonly sessionId: string,
  ) {
    super({
      images: [],
      edits: new Map(),
      revision: 0,
      loading: false,
      loaded: false,
      error: null,
      editError: null,
      editErrorImageId: null,
      sessionLook: null,
    });
  }

  /**
   * Đặt màu cho ảnh chụp tiếp; null là tắt. NÉM lỗi, và khi đó màu đang hiện giữ nguyên.
   *
   * Gửi lần lượt: đặt rồi tắt ngay mà hai lệnh về đích ngược nhau thì cả buổi sau đó
   * mang màu người dùng vừa tắt.
   */
  setSessionLook(look: LookRecord | null): Promise<void> {
    const mine = this.lookTail.then(async () => {
      this.lookEpoch++;
      try {
        if (look) this.set({ sessionLook: await this.client.setSessionLook(this.sessionId, look) });
        else {
          await this.client.clearSessionLook(this.sessionId);
          this.set({ sessionLook: null });
        }
      } finally {
        this.lookEpoch++;
      }
    });
    this.lookTail = mine.catch(() => {});
    return mine;
  }

  /**
   * Đổi tên hàng loạt ảnh theo mẫu. NÉM lỗi (validation/conflict/mạng); khi đó
   * không tên nào đổi.
   *
   * Cập nhật lạc quan tên mới trong danh sách ngay để giao diện không chờ mạng,
   * rồi kéo /changes để nhận bản ghi đầy đủ kèm revision mới. Server cấp
   * revision riêng cho từng ảnh nên các thiết bị khác cũng nhận được tên mới qua
   * đúng đường đồng bộ bình thường.
   */
  async renameImages(req: RenameImagesRequest): Promise<RenameImagesResponse> {
    const res = await this.client.renameImages(this.sessionId, req);
    let changed = false;
    for (const r of res.renamed) {
      const cur = this.images.get(r.id);
      if (cur && cur.filename !== r.newFilename) {
        this.images.set(r.id, { ...cur, filename: r.newFilename });
        changed = true;
      }
    }
    if (changed) this.publish({ images: sortNewestFirst(this.images) });
    await this.sync();
    return res;
  }

  /**
   * Kéo mọi thay đổi mới. Gọi chồng nhau là an toàn.
   *
   * Hai lượt kéo song song từ cùng một con trỏ vừa phí vừa có thể kéo con trỏ lùi
   * lại. Lượt gọi giữa chừng được gộp thành MỘT lượt chạy thêm, chứ không bị bỏ:
   * nó có thể đến từ lô ảnh vừa được server nhận, sau khi lượt đang chạy đã đọc.
   */
  sync(): Promise<void> {
    if (this.running) {
      this.again = true;
      return this.running;
    }
    this.running = this.run();
    return this.running;
  }

  private async run(): Promise<void> {
    this.set({ loading: true });
    try {
      do {
        this.again = false;
        const lookEpoch = this.lookEpoch;
        const page = await pullAllChanges(this.client, this.sessionId, this.cursor);
        this.cursor = page.revision;
        for (const img of page.images) {
          // Ảnh đã xoá vẫn phải xử lý, không bỏ qua: đó là cách client biết gỡ nó
          // khỏi danh sách.
          if (img.deleted) this.images.delete(img.id);
          else this.images.set(img.id, img);
        }
        for (const e of page.edits) this.accept(e);
        this.publish({
          loaded: true,
          error: null,
          revision: this.cursor,
          ...(lookEpoch === this.lookEpoch ? { sessionLook: page.sessionLook } : {}),
          ...(page.images.length > 0 ? { images: sortNewestFirst(this.images) } : {}),
        });
      } while (this.again);
      // Hạ cờ NGAY sau lần kiểm tra `again`, không qua `.finally()`: trong kẽ hở
      // vài microtask đó, một lượt gọi mới sẽ đặt `again` mà không ai đọc nữa.
      this.running = null;
      this.set({ loading: false });
    } catch (e) {
      this.running = null;
      this.set({ loading: false, error: toApiError(e) });
    }
  }

  /**
   * Ghi chỉnh sửa, cập nhật lạc quan.
   *
   * Người dùng chấm sao khi đang lướt hàng trăm ảnh; chờ mạng rồi mới đổi giao
   * diện là chậm rõ rệt. Nhưng PUT ghi đè CẢ bản ghi, nên hai lệnh song song cho
   * cùng một ảnh có thể về đích ngược thứ tự và lệnh cũ thắng. Vì vậy mỗi ảnh chỉ
   * có một lệnh trên đường; thay đổi tới sau gộp lại và gửi kế tiếp, dựng trên
   * bản mà server vừa trả.
   *
   * Lời hứa không bao giờ bị từ chối. Nó trả về LỖI của chính thay đổi này, hoặc
   * null: thao tác hàng loạt cần biết đúng ảnh nào hỏng, còn `state.editError` chỉ
   * giữ được một lỗi. Phần hỏng đã được hoàn tác.
   */
  putEdit(imageId: string, patch: EditPatch): Promise<ApiError | null> {
    const have = this.pending.get(imageId);
    const p: PendingEdit = have ?? { inflight: null, queue: [], running: Promise.resolve(null) };
    const last = p.queue[p.queue.length - 1];
    let target: EditOp;
    if (last && last.kind === 'patch') {
      last.patch = mergePatch(last.patch, patch);
      target = last;
    } else {
      target = { kind: 'patch', patch, waiters: [] };
      p.queue.push(target);
    }
    return this.enqueue(imageId, p, have, target);
  }

  /**
   * Khôi phục một phiên bản cũ. Máy chủ ghi nó thành lần edit mới (revision mới), và
   * bản ghi trả về đi qua `accept` như mọi bản ghi khác — nhờ vậy màn hình cập nhật
   * theo đúng đường đồng bộ bình thường.
   *
   * Cũng trả về lỗi của riêng thao tác này (hoặc null) như `putEdit`, không ném.
   */
  restoreEdit(imageId: string, entryId: string): Promise<ApiError | null> {
    const have = this.pending.get(imageId);
    const p: PendingEdit = have ?? { inflight: null, queue: [], running: Promise.resolve(null) };
    const op: EditOp = { kind: 'restore', entryId, waiters: [] };
    p.queue.push(op);
    return this.enqueue(imageId, p, have, op);
  }

  private enqueue(
    imageId: string,
    p: PendingEdit,
    have: PendingEdit | undefined,
    op: EditOp,
  ): Promise<ApiError | null> {
    this.pending.set(imageId, p);
    this.publish({});
    const done = new Promise<ApiError | null>(resolve => op.waiters.push(resolve));
    if (!have) p.running = this.pump(imageId, p);
    return done;
  }

  /**
   * Chờ mọi thay đổi đang gửi tới nơi, trả lỗi nếu có thay đổi không lưu được.
   *
   * Xuất ảnh dùng bản chỉnh sửa trên máy chủ; bấm xuất ngay sau khi thả thanh trượt
   * mà không chờ thì file ra mang màu cũ.
   */
  async flush(): Promise<ApiError | null> {
    const results = await Promise.all([...this.pending.values()].map(p => p.running));
    return results.find(e => e !== null) ?? null;
  }

  dismissEditError(): void {
    this.set({ editError: null, editErrorImageId: null });
  }

  private async pump(imageId: string, p: PendingEdit): Promise<ApiError | null> {
    let last: ApiError | null = null;
    while (p.queue.length > 0) {
      const op = p.queue.shift()!;
      const waiters = op.waiters;
      p.inflight = op;

      let error: ApiError | null = null;
      try {
        // Chưa đồng bộ lần nào thì chưa biết server đang giữ gì. Gửi lúc này là
        // ghi rating 0 đè lên điểm đã chấm.
        if (!this.getSnapshot().loaded) {
          await this.sync();
          if (!this.getSnapshot().loaded) {
            throw this.getSnapshot().error ?? new ApiError('network', 'chưa đồng bộ được');
          }
        }
        if (op.kind === 'restore') {
          this.accept(await this.client.restoreEdit(imageId, op.entryId));
        } else {
          this.accept(await this.send(imageId, op.patch));
        }
        // KHÔNG đẩy con trỏ theo saved.revision: giữa con trỏ và số đó có thể có
        // thay đổi của máy khác mà ta chưa kéo, và nhảy qua là mất vĩnh viễn. Để
        // bản ghi này về lại ở lượt sync sau; `accept` khiến nó vô hại.
      } catch (e) {
        error = toApiError(e);
      }

      p.inflight = null;
      // Chỉ bỏ phần vừa hỏng; phần gõ sau đó (p.queue) vẫn còn và gửi tiếp.
      // Ảnh KHÁC lưu thành công thì giữ nguyên lỗi: đang lướt chấm sao liên tục,
      // xoá ở đây là thông báo biến mất trước khi kịp đọc.
      if (error) this.publish({ editError: error, editErrorImageId: imageId });
      else if (this.getSnapshot().editErrorImageId === imageId) {
        this.publish({ editError: null, editErrorImageId: null });
      } else this.publish({});
      last = error;
      for (const w of waiters) w(error);
    }
    if (this.pending.get(imageId) === p) this.pending.delete(imageId);
    return last;
  }

  private send(imageId: string, patch: EditPatch): Promise<EditRecord> {
    const next = applyPatch(imageId, this.confirmed.get(imageId), patch);
    // Gửi lại presetId kể cả khi preset đó đã bị xoá: server nhận id cũ của chính
    // chủ. Gỡ nó ở đây là chấm sao làm mất màu người dùng đã chọn.
    return this.client.putEdit(imageId, {
      rating: next.rating,
      flagged: next.flagged,
      rejected: next.rejected,
      presetId: next.presetId ?? '',
      overrides: next.overrides,
      // PUT ghi đè nguyên bản ghi: thiếu tags ở đây là chấm sao/gắn cờ xoá sạch thẻ.
      tags: next.tags ?? [],
    });
  }

  /** Nhận một bản ghi từ server, bỏ qua nếu ta đã có bản mới hơn. */
  private accept(e: EditRecord): void {
    const have = this.confirmed.get(e.imageId);
    if (!have || e.revision >= have.revision) this.confirmed.set(e.imageId, e);
  }

  private publish(patch: Partial<SessionSyncState>): void {
    const edits = new Map(this.confirmed);
    for (const [id, p] of this.pending) {
      // Khôi phục không có bản xem trước lạc quan: nội dung trạng thái cũ chỉ máy
      // chủ giữ, và bản trả về được nhận ngay khi xong. Patch xếp sau khôi phục
      // vẫn hiện trên bản đang xác nhận cho tới lúc đó.
      let cur = edits.get(id);
      let touched = false;
      for (const op of p.inflight ? [p.inflight, ...p.queue] : p.queue) {
        if (op.kind !== 'patch') continue;
        cur = applyPatch(id, cur, op.patch);
        touched = true;
      }
      if (touched && cur) edits.set(id, cur);
    }
    this.set({ ...patch, edits });
  }
}

function applyPatch(
  imageId: string,
  base: EditRecord | undefined,
  patch: EditPatch,
): EditRecord {
  const merged = mergePatch(base ?? null, patch);
  return {
    ...base,
    imageId,
    rating: merged.rating ?? 0,
    flagged: merged.flagged ?? false,
    rejected: merged.rejected ?? false,
    presetId: merged.presetId,
    overrides: merged.overrides,
    tags: merged.tags ?? [],
    revision: base?.revision ?? 0,
    updatedAt: base?.updatedAt ?? '',
  };
}

/** `overrides` gộp theo khoá: đổi `amount` không được xoá `exposure` do máy khác ghi. */
function mergePatch(a: EditPatch | null, b: EditPatch | null): EditPatch {
  const out: EditPatch = { ...a, ...b };
  if (a?.overrides && b?.overrides) out.overrides = { ...a.overrides, ...b.overrides };
  else if (a?.overrides && !b?.overrides) out.overrides = a.overrides;
  return out;
}

function sortNewestFirst(images: Map<string, ImageRecord>): ImageRecord[] {
  // So theo thời điểm chứ không so chuỗi: "09:00:00Z" và "09:00:00.5Z" xếp sai
  // thứ tự khi so chữ. Trùng giờ (chụp liên tiếp) thì phân định bằng id để lưới
  // không đảo chỗ giữa hai lần vẽ.
  const at = new Map<string, number>();
  for (const i of images.values()) at.set(i.id, Date.parse(i.capturedAt) || 0);
  return [...images.values()].sort(
    (a, b) => at.get(b.id)! - at.get(a.id)! || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0),
  );
}
