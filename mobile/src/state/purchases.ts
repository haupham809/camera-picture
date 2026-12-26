import { toApiError, type ApiClient } from '../api/client';
import type {
  CurrentPlan,
  Entitlement,
  PeriodUnit,
  PurchaseAdapter,
  PurchaseOffer,
  PurchaseReceipt,
} from '../account/types';
import { errorText, UserError } from './messages';
import { Observable } from './observable';

export interface PurchasesState {
  /** `false` khi máy chủ chưa xác minh được hoá đơn: không được bán. */
  enabled: boolean;
  current: readonly CurrentPlan[];
  freeBytes: number;
  /** Giao dịch đã trả tiền mà chưa xong, kèm lý do. */
  problem: string | null;
  /** Tăng mỗi khi quyền lợi có thể đã đổi, để nơi khác đọc lại hạn mức. */
  changes: number;
}

export const IDLE_PURCHASES: PurchasesState = {
  enabled: true,
  current: [],
  freeBytes: 0,
  problem: null,
  changes: 0,
};

/**
 * - `scheduled`: hạ gói, chỉ có hiệu lực khi hết kỳ đang trả tiền.
 * - `inactive`: hoá đơn thật nhưng kỳ đó đã hết hoặc đã hoàn tiền.
 */
export type BuyOutcome = 'active' | 'scheduled' | 'inactive' | 'pending' | 'cancelled';

export interface RestoreOutcome {
  /** Người dùng đóng hộp đăng nhập của cửa hàng. */
  cancelled: boolean;
  active: number;
}

const OTHER_ACCOUNT =
  'Gói trên Apple ID này thuộc về một tài khoản hfoto khác. Hãy đăng nhập đúng tài khoản đã mua.';
const OTHER_STORE_ACCOUNT =
  'Tài khoản hfoto này đang có gói mua bằng một Apple ID khác. Hãy đổi gói trên thiết bị dùng ' +
  'Apple ID đó, nếu không bạn sẽ trả tiền hai lần. Nếu đúng là Apple ID này, bấm Khôi phục trước.';
const REJECTED =
  'Máy chủ không xác minh được một giao dịch. Bạn không cần mua lại; hãy liên hệ hỗ trợ nếu ' +
  'thông báo này còn hiện vào ngày mai.';

const RETRY_MS = 30_000;

/**
 * Mua gói và đối chiếu giao dịch với máy chủ, cho MỘT tài khoản đang đăng nhập.
 *
 * Giao dịch chỉ được đóng (`finish`) sau khi máy chủ nhận. Mọi giao dịch chưa đóng được
 * gửi lại khi mở app, khi quay lại app, khi cửa hàng báo có thay đổi, và sau mỗi 30 giây
 * nếu lần trước hỏng vì mạng.
 */
export class Purchases extends Observable<PurchasesState> {
  private stopped = false;
  private settling: Promise<void> | null = null;
  private again = false;
  private retry: ReturnType<typeof setTimeout> | null = null;
  /** Máy chủ đã từ chối dứt khoát: đừng gửi lại mỗi lần người dùng chuyển app. */
  private readonly refused = new Map<string, string>();

  constructor(
    private readonly client: Pick<ApiClient, 'billingPlans' | 'redeemPurchase'>,
    private readonly adapter: PurchaseAdapter,
    private readonly accountId: string,
    private readonly retryMs = RETRY_MS,
  ) {
    super(IDLE_PURCHASES);
  }

  start(): () => void {
    this.stopped = false;
    const unsubscribe = this.adapter.subscribe(() => void this.settle());
    void this.settle();
    this.reload().catch(() => {});
    return () => {
      this.stopped = true;
      unsubscribe();
      if (this.retry) clearTimeout(this.retry);
      this.retry = null;
    };
  }

  async reload() {
    try {
      const { plans, current, freeBytes } = await this.client.billingPlans();
      this.set({ enabled: true, current, freeBytes });
      return plans;
    } catch (e) {
      if (!toApiError(e).isNotConfigured) throw e;
      this.set({ enabled: false, current: [] });
      return [];
    }
  }

  /** Gói bán được: máy chủ nói dung lượng, cửa hàng nói giá. Thiếu một bên thì không bán. */
  async offers(): Promise<PurchaseOffer[]> {
    const plans = await this.reload();
    if (plans.length === 0) return [];
    const priced = await this.adapter.offers(plans.map(p => p.productId));
    return plans.flatMap(p => {
      const offer = priced.find(o => o.id === p.productId);
      return offer ? [{ ...offer, name: p.name, storageBytes: p.storageBytes }] : [];
    });
  }

  async buy(productId: string): Promise<BuyOutcome> {
    await this.assertCanBuy();
    const bought = await this.adapter.purchase(productId, this.accountId);
    if (bought === null) return 'cancelled';
    if (bought === 'pending') return 'pending';

    let granted: Entitlement;
    try {
      granted = await this.redeem(bought);
    } catch (e) {
      const code = toApiError(e).code;
      if (code === 'conflict') throw new UserError(OTHER_ACCOUNT);
      if (code === 'invalid_input') throw new UserError(`Đã thanh toán. ${REJECTED}`);
      this.scheduleRetry();
      throw new UserError(
        `Đã thanh toán nhưng chưa cộng được dung lượng. ${errorText(e)} Đừng mua lại: ` +
          'ứng dụng sẽ tự thử lại, và lần mở sau cũng vậy.',
      );
    }
    this.changed();
    if (!granted.active) return 'inactive';
    return granted.productId === productId ? 'active' : 'scheduled';
  }

  /**
   * Hỏi máy chủ TRƯỚC khi trừ tiền. Máy chủ hỏng, chưa cấu hình, hoặc Apple ID đang trả
   * cho tài khoản khác đều phải lộ ra ở đây chứ không phải sau khi khách đã trả.
   */
  private async assertCanBuy(): Promise<void> {
    await this.reload();
    if (!this.getSnapshot().enabled) throw new UserError('Máy chủ này chưa bật bán gói.');

    const owned = await this.adapter.entitlements();
    for (const r of owned) {
      try {
        await this.redeem(r);
      } catch (e) {
        if (toApiError(e).code === 'conflict') throw new UserError(OTHER_ACCOUNT);
        throw e;
      }
    }
    if (owned.length === 0 && this.getSnapshot().current.some(p => p.platform === 'apple')) {
      throw new UserError(OTHER_STORE_ACCOUNT);
    }
  }

  /** Người dùng bấm "Khôi phục": hỏi lại cửa hàng rồi gửi mọi thứ đang có. */
  async restore(): Promise<RestoreOutcome> {
    if (!(await this.adapter.sync())) return { cancelled: true, active: 0 };
    this.refused.clear();
    const receipts = new Map<string, PurchaseReceipt>();
    for (const r of [...(await this.adapter.unfinished()), ...(await this.adapter.entitlements())]) {
      receipts.set(r.receipt, r);
    }

    let active = 0;
    let failure: unknown = null;
    for (const r of receipts.values()) {
      try {
        if ((await this.redeem(r)).active) active++;
      } catch (e) {
        failure ??= e;
      }
    }
    this.changed();
    if (failure && active === 0) {
      const code = toApiError(failure).code;
      if (code === 'conflict') throw new UserError(OTHER_ACCOUNT);
      if (code === 'invalid_input') throw new UserError(REJECTED);
      throw failure;
    }
    this.set({ problem: null });
    return { cancelled: false, active };
  }

  async manage(): Promise<void> {
    await this.adapter.manage();
    // Người dùng vừa có thể đổi hoặc huỷ gói ở đó.
    await this.settle();
    await this.reload();
  }

  /** Gửi mọi giao dịch chưa đóng. Không ném lỗi: chạy ngầm, kết quả nằm ở `problem`. */
  settle(): Promise<void> {
    if (this.settling) {
      // Có giao dịch mới tới giữa lượt đang chạy, mà lượt đó có thể đã đọc danh sách rồi.
      this.again = true;
      return this.settling;
    }
    this.settling = (async () => {
      do {
        this.again = false;
        await this.settleOnce();
      } while (this.again && !this.stopped);
    })().finally(() => {
      this.settling = null;
    });
    return this.settling;
  }

  private async settleOnce(): Promise<void> {
    let problem: string | null = null;
    let settled = 0;
    try {
      for (const r of await this.adapter.unfinished()) {
        if (this.stopped) return;
        const known = this.refused.get(r.receipt);
        if (known) {
          problem = known;
          continue;
        }
        try {
          await this.redeem(r);
          settled++;
        } catch (e) {
          const code = toApiError(e).code;
          if (code === 'conflict' || code === 'invalid_input') {
            // Một giao dịch bị từ chối không được chặn các giao dịch sau nó.
            problem = code === 'conflict' ? OTHER_ACCOUNT : REJECTED;
            this.refused.set(r.receipt, problem);
            continue;
          }
          if (code !== 'unauthorized' && code !== 'not_configured') this.scheduleRetry();
          problem = `Có giao dịch đã trả tiền đang chờ máy chủ xác nhận. ${errorText(e)}`;
          break;
        }
      }
    } catch {
      // Không đọc được danh sách của cửa hàng: lần mở app sau đọc lại.
      return;
    }
    if (this.stopped) return;
    this.set({ problem });
    if (settled > 0) this.changed();
  }

  private async redeem(r: PurchaseReceipt): Promise<Entitlement> {
    // Đã đổi tài khoản: token đang dùng là của người khác, gửi đi là cấp nhầm người.
    if (this.stopped) throw new UserError('Bạn đã đăng xuất. Hãy đăng nhập lại để nhận gói.');
    const granted = await this.client.redeemPurchase(r.platform, r.receipt);
    // Dung lượng đã được cấp. `finish` hỏng thì cửa hàng giao lại lần sau và server
    // nhận trùng; báo lỗi ở đây chỉ khiến người dùng tưởng mua không thành.
    await r.finish().catch(() => {});
    return granted;
  }

  private changed(): void {
    this.set({ changes: this.getSnapshot().changes + 1 });
    this.reload().catch(() => {});
  }

  private scheduleRetry(): void {
    if (this.retry || this.stopped) return;
    this.retry = setTimeout(() => {
      this.retry = null;
      void this.settle();
    }, this.retryMs);
  }
}

const PERIOD: Record<PeriodUnit, string> = { day: 'ngày', week: 'tuần', month: 'tháng', year: 'năm' };

/** "tháng", "3 tháng" — ghép sau "mỗi" hoặc sau dấu gạch chéo của giá. */
export function periodLabel(p: PurchaseOffer['period']): string {
  return p.count === 1 ? PERIOD[p.unit] : `${p.count} ${PERIOD[p.unit]}`;
}
