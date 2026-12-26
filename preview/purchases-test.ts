/**
 * Mua gói và đối chiếu giao dịch — chạy trong Node với cửa hàng và máy chủ giả.
 *
 * Mỗi bài dựng lại một chỗ mà tiền có thể đi mà gói không tới: mất mạng sau khi trả,
 * đổi tài khoản giữa chừng, giao dịch của người khác nằm lẫn trong hàng chờ.
 *
 * Phần Swift được test riêng bằng StoreKitTest; ở đây chỉ kiểm tầng JavaScript.
 *
 * Chạy:
 *   cd preview && npx tsx purchases-test.ts
 */

import { ApiError } from '@app/api/client';
import type { CurrentPlan, Entitlement } from '@app/account/types';
import { createStoreAdapter, type StoreModule } from '@app/platform/storeAdapter';
import { periodLabel, Purchases } from '@app/state/purchases';

let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail: unknown = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail === '' ? '' : ' — ' + JSON.stringify(detail)}`);
  }
}

async function textOf(p: Promise<unknown>): Promise<string> {
  try {
    await p;
    return 'không lỗi';
  } catch (e) {
    return (e as Error).message;
  }
}

async function settle() {
  for (let i = 0; i < 20; i++) await new Promise<void>(r => setImmediate(r));
}

const PLANS = [
  { productId: 'gb', name: '100 GB', storageBytes: 100 },
  { productId: 'tb', name: '1 TB', storageBytes: 1024 },
];

/** Cửa hàng giả giữ đúng luật của StoreKit: chưa `finish` thì còn nằm trong `unfinished`. */
function world(account = 'minh') {
  const w = {
    queue: new Map<string, string>(),
    owned: [] as string[],
    finished: [] as string[],
    charged: 0,
    chargedFor: '',
    purchase: 'bought' as 'bought' | 'pending' | 'cancelled',
    signIn: true,
    /** Mã lỗi máy chủ trả cho từng hoá đơn; '*' là mọi hoá đơn. */
    errors: new Map<string, string>(),
    plansError: '',
    current: [] as CurrentPlan[],
    sent: [] as string[],
    answer: { productId: 'tb', storageBytes: 1024, expiresAt: '', active: true } as Entitlement,
    offered: [
      { id: 'tb', priceLabel: '222 ₫', periodUnit: 'month', periodCount: 1 },
      { id: 'la', priceLabel: '1 ₫', periodUnit: 'month', periodCount: 1 },
    ],
    ping: () => {},
  };
  const receipts = (ids: Iterable<string>) => [...ids].map(id => ({ id, jws: `jws-${id}` }));
  const native: StoreModule = {
    offers: async () => w.offered,
    purchase: async (_id, accountId) => {
      if (w.purchase !== 'bought') return { status: w.purchase };
      w.charged++;
      w.chargedFor = accountId;
      w.queue.set('moi', 'moi');
      return { status: 'bought', receipt: { id: 'moi', jws: 'jws-moi' } };
    },
    unfinished: async () => receipts(w.queue.keys()),
    entitlements: async () => receipts(w.owned),
    sync: async () => w.signIn,
    finish: async id => {
      w.queue.delete(id);
      w.finished.push(id);
    },
    manageSubscriptions: async () => {},
  };
  const fail = (code: string) => {
    const status = { network: 0, conflict: 409, invalid_input: 400, not_configured: 501 }[code] ?? 500;
    return new ApiError(code as never, 'RAW', status);
  };
  const client = {
    billingPlans: async () => {
      if (w.plansError) throw fail(w.plansError);
      return { plans: PLANS, current: w.current, freeBytes: 2 };
    },
    redeemPurchase: async (_p: string, receipt: string) => {
      w.sent.push(receipt);
      const code = w.errors.get(receipt) ?? w.errors.get('*');
      if (code) throw fail(code);
      return w.answer;
    },
  };
  const adapter = createStoreAdapter(native, l => {
    w.ping = l;
    return () => {
      w.ping = () => {};
    };
  });
  return { w, native, shop: new Purchases(client, adapter, account, 20) };
}

async function main() {
  console.log('\nMua gói');
  {
    const { w, shop } = world();
    const offers = await shop.offers();
    check('chỉ hiện gói có đủ dung lượng từ máy chủ và giá từ cửa hàng',
      offers.length === 1 && offers[0]!.name === '1 TB' && offers[0]!.priceLabel === '222 ₫' &&
        periodLabel(offers[0]!.period) === 'tháng', offers);
    w.offered = [{ id: 'tb', priceLabel: '222 ₫', periodUnit: 'unknown', periodCount: 1 }];
    check('không đọc được chu kỳ thì không bán', (await shop.offers()).length === 0);
    check('chu kỳ nhiều tháng', periodLabel({ unit: 'month', count: 3 }) === '3 tháng');
  }
  {
    const { w, shop } = world();
    check('mua xong báo có hiệu lực', (await shop.buy('tb')) === 'active');
    check('giao dịch gắn với tài khoản đang đăng nhập', w.chargedFor === 'minh');
    check('máy chủ nhận rồi mới đóng', w.sent.join() === 'jws-moi' && w.finished.join() === 'moi');
    check('báo cho nơi khác đọc lại hạn mức', shop.getSnapshot().changes === 1);
    w.purchase = 'cancelled';
    check('huỷ mua không phải lỗi', (await shop.buy('tb')) === 'cancelled');
    w.purchase = 'pending';
    check('chờ duyệt không báo là đã có gói', (await shop.buy('tb')) === 'pending');
  }
  {
    const { w, shop } = world();
    check('hạ gói: báo là chưa đổi ngay', (await shop.buy('gb')) === 'scheduled');
    w.answer = { ...w.answer, active: false };
    check('hoá đơn đã hoàn tiền không báo là cộng dung lượng', (await shop.buy('tb')) === 'inactive');
  }

  console.log('\nKhông trừ tiền khi chưa chắc cấp được');
  for (const [name, setup, expected] of [
    ['mất mạng', w => (w.plansError = 'network'), 'Không kết nối'],
    ['máy chủ chưa bật bán', w => (w.plansError = 'not_configured'), 'chưa bật bán'],
    ['Apple ID đang trả cho tài khoản khác', w => { w.owned = ['cu']; w.errors.set('jws-cu', 'conflict'); }, 'tài khoản hfoto khác'],
    ['gói mua bằng Apple ID khác', w => { w.current = [{ ...PLANS[0]!, platform: 'apple', expiresAt: '', inGrace: false }]; }, 'trả tiền hai lần'],
  ] as [string, (w: ReturnType<typeof world>['w']) => void, string][]) {
    const { w, shop } = world();
    setup(w);
    const { errorText } = await import('@app/state/messages');
    const shown = await shop.buy('tb').then(() => 'không lỗi', e => errorText(e));
    check(name, w.charged === 0 && shown.includes(expected), { shown, charged: w.charged });
  }

  console.log('\nĐã trả tiền mà chưa nhận gói');
  {
    const { w, shop, native } = world();
    w.errors.set('*', 'network');
    const shown = await textOf(shop.buy('tb'));
    check('nói rõ là đã thanh toán và đừng mua lại', shown.includes('Đã thanh toán') && shown.includes('Đừng mua lại'), shown);
    check('máy chủ chưa nhận thì KHÔNG đóng', w.finished.length === 0 && w.queue.size === 1);

    // Mở lại app: một đối tượng mới, cùng hàng chờ của cửa hàng.
    w.errors.clear();
    const reopened = new Purchases(
      { billingPlans: async () => ({ plans: PLANS, current: [], freeBytes: 2 }), redeemPurchase: async () => w.answer },
      createStoreAdapter(native, () => () => {}), 'minh', 20,
    );
    const stop = reopened.start();
    await settle();
    check('mở lại app thì được cấp', w.finished.join() === 'moi' && reopened.getSnapshot().changes === 1);
    stop();
  }
  {
    const { w, shop } = world();
    w.queue.set('a', 'a');
    w.errors.set('*', 'network');
    const stop = shop.start();
    await settle();
    check('nói có giao dịch đang chờ', (shop.getSnapshot().problem ?? '').includes('đang chờ'));
    w.errors.clear();
    await new Promise(r => setTimeout(r, 60));
    check('có mạng lại thì tự gửi, không cần mở lại app', w.finished.join() === 'a' && shop.getSnapshot().problem === null);

    w.queue.set('b', 'b');
    w.ping();
    await settle();
    check('cửa hàng báo giao dịch mới (được duyệt, gia hạn) thì gửi ngay', w.finished.join() === 'a,b');
    stop();
    w.queue.set('c', 'c');
    w.ping();
    await shop.settle();
    check('đã đăng xuất thì không gửi bằng phiên của người khác', !w.sent.includes('jws-c') && w.queue.has('c'));
  }
  {
    const { w, shop } = world();
    for (const id of ['cua-lan', 'hong', 'cua-minh']) w.queue.set(id, id);
    w.errors.set('jws-cua-lan', 'conflict').set('jws-hong', 'invalid_input');
    await shop.settle();
    check('giao dịch bị từ chối không chặn giao dịch sau, và không bị đóng',
      w.finished.join() === 'cua-minh' && w.queue.size === 2, w.finished);
    const sent = w.sent.length;
    await shop.settle();
    check('không gửi lại thứ đã bị từ chối dứt khoát', w.sent.length === sent);
    await textOf(shop.restore());
    check('bấm khôi phục thì gửi lại hết', w.sent.length === sent + 2);
  }

  console.log('\nKhôi phục');
  {
    const { w, shop } = world();
    w.owned = ['cu'];
    w.queue.set('cu', 'cu');
    const res = await shop.restore();
    check('gói đã mua từ trước, mỗi giao dịch gửi một lần', res.active === 1 && w.sent.join() === 'jws-cu', w.sent);
    w.errors.set('*', 'conflict');
    check('của tài khoản khác thì nói rõ', (await textOf(shop.restore())).includes('tài khoản hfoto khác'));
    w.signIn = false;
    check('đóng hộp đăng nhập không phải lỗi', (await shop.restore()).cancelled);
  }
  {
    const { native } = world();
    const broken = createStoreAdapter(
      { ...native, purchase: async () => Promise.reject(Object.assign(new Error('SKErrorDomain 0'), { code: 'store_unknown' })) },
      () => () => {},
    );
    check('lỗi của StoreKit không lọt nguyên văn ra màn hình', !(await textOf(broken.purchase('tb', 'minh'))).includes('SKError'));
  }

  console.log(`\n${passed} đạt, ${failed} hỏng`);
  if (failed > 0) process.exit(1);
}

void main();
