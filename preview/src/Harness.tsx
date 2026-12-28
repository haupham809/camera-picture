import { useState } from 'react';
import { View, StyleSheet } from 'react-native';
import { App, type AppProps } from '@app/App';
import { NEUTRAL } from '@app/color/adjust';
import { NEUTRAL_CROP } from '@app/color/crop';
import { createDemoCaptureSource } from '@app/capture/demoCaptureSource';
import { PresetsScreen } from '@app/screens/PresetsScreen';
import { Frame } from '@app/screens/SessionTools';
import { SessionStatsPanel } from '@app/features/stats/SessionStatsPanel';
import type { ShotView } from '@app/screens/types';
import { applyCull, toRequest } from '@app/features/cull/selection';
import { fromRecord, type PhotoLook } from '@app/state/look';
import { toBasic, toToneCurveFields } from '@app/state/presets';
import { idleSnapshot } from '@app/state/tetherController';
import type { Tether } from '@app/state/useTether';
import { copyText, pickCubeFile, tabTokenStore } from './webAdapters';
import type { CredentialsActions } from '@app/screens/CredentialsSection';
import { SignInScreen } from '@app/screens/SignInScreen';
import { SessionsScreen } from '@app/screens/SessionsScreen';
import { TetherScreen } from '@app/screens/TetherScreen';
import { PhotoScreen } from '@app/screens/PhotoScreen';
import { StorageScreen } from '@app/screens/StorageScreen';
import type { PlanActions } from '@app/screens/PlansSection';
import type { StudioActions } from '@app/screens/StudioSection';
import type { BrandingActions } from '@app/screens/AlbumBrandingSection';
import { ClientReviewScreen } from '@app/screens/ClientReviewScreen';
import {
  demoCamera,
  demoPresets,
  demoSessionStats,
  demoSessions,
  demoShots,
  demoStorageOptions,
  demoUsage,
} from '@app/demo/fixtures';
import type { StorageProvider } from '@app/account/types';

/**
 * Vỏ cho bản xem trước.
 *
 * Chọn màn hình bằng hash của URL (#photo, #tether...) để chụp màn hình từng cái
 * mà không phải bấm qua từng bước. Không có hash thì chạy ứng dụng thật với điều
 * hướng đầy đủ và gọi backend thật.
 *
 * `#app-demo` cũng là ứng dụng thật với backend thật, nhưng cắm máy ảnh GIẢ, để đi
 * hết luồng chụp → đồng bộ → chấm sao mà không cần thiết bị. Đổi địa chỉ backend
 * bằng VITE_API_BASE; backend phải có địa chỉ bản xem trước trong CORS_ORIGINS.
 *
 * Điểm quan trọng: các màn hình ở đây là ĐÚNG những màn hình chạy trên máy thật,
 * chỉ khác nguồn dữ liệu. Chúng thuần trình bày và nhận dữ liệu qua props, nên
 * bản xem trước không thể trôi lệch khỏi sản phẩm.
 *
 * Các màn hình dùng useWindowDimensions như mọi màn hình React Native đúng chuẩn,
 * nên cửa sổ trình duyệt PHẢI được đặt về kích thước điện thoại. Không có khung
 * điện thoại giả — nhét khung giả vào sẽ khiến useWindowDimensions trả sai và bố
 * cục ở đây khác bố cục trên máy thật, tức là bản xem trước nói dối.
 */
const env = (import.meta as { env?: { VITE_API_BASE?: string } }).env;

// Dựng ngoài component: App đòi các adapter giữ nguyên tham chiếu, và một máy ảnh
// giả mới ở mỗi lần vẽ sẽ kết nối lại không ngừng.
const appProps: AppProps = {
  ...(env?.VITE_API_BASE ? { baseUrl: env.VITE_API_BASE } : {}),
  tokens: tabTokenStore,
  pickCubeFile,
  copyText,
};
/** Giá GIẢ để xem bố cục. Giá thật do App Store trả về lúc chạy. */
const demoPlans: PlanActions = {
  enabled: true,
  current: [
    {
      productId: 'storage_100gb_monthly',
      name: '100 GB',
      storageBytes: 100 * 1024 ** 3,
      platform: 'apple',
      expiresAt: '2027-01-25T08:00:00Z',
      inGrace: false,
    },
  ],
  freeBytes: 2 * 1024 ** 3,
  problem: null,
  offers: async () =>
    (
      [
        ['storage_100gb_monthly', '100 GB', 100, '111.111 ₫'],
        ['storage_1tb_monthly', '1 TB', 1024, '222.222 ₫'],
        ['storage_2tb_monthly', '2 TB', 2048, '333.333 ₫'],
      ] as const
    ).map(([id, name, gib, priceLabel]) => ({
      id,
      name,
      storageBytes: gib * 1024 ** 3,
      priceLabel,
      period: { unit: 'month', count: 1 },
    })),
  buy: async () => 'active',
  restore: async () => ({ cancelled: false, active: 1 }),
  manage: async () => {},
  openLegal: async () => {},
};

let demoSource: ReturnType<typeof createDemoCaptureSource> | null = null;

/** Máy ảnh phải tải cả RAW mới xem được, và không báo pin: chỉ vài đường capture có. */
const heavyTether: Tether = {
  ...idleSnapshot(),
  available: true,
  camera: { id: 'c', manufacturer: 'Nikon', model: 'Z 8', transport: 'usb', capabilities: ['remoteShutter'] },
  previewNeedsFullDownload: true,
  connect: async () => {},
  connectAddress: async () => {},
  exportDebugLog: async () => null,
  disconnect: async () => {},
  retry: () => {},
  triggerShutter: async () => {},
  browseCard: async () => [],
  importItems: () => 0,
  storageChanged: () => {},
};

const ready = { visible: true, enabled: true, reason: '' };

/** Lịch sử mẫu cho màn hình ảnh: mới nhất trước, có bản dùng preset nội bộ để đối chiếu. */
const demoHistory = [
  {
    id: 'h3', imageId: 'demo', revision: 31, presetId: 'warm', rating: 4, flagged: true, rejected: false,
    overrides: { exposure: 0.4, contrast: 0.1, amount: 0.85 }, recordedAt: '2026-08-26T10:05:00Z',
  },
  {
    id: 'h2', imageId: 'demo', revision: 24, presetId: 'warm', rating: 4, flagged: false, rejected: false,
    overrides: { exposure: 0.2, contrast: 0.1, amount: 0.85 }, recordedAt: '2026-08-26T10:02:00Z',
  },
  {
    id: 'h1', imageId: 'demo', revision: 12, rating: 2, flagged: false, rejected: false,
    overrides: { amount: 0.85 }, recordedAt: '2026-08-26T09:58:00Z',
  },
];

const demoCredentials: CredentialsActions = {
  me: async () => ({ id: 'u', email: 'minh@example.com', emailVerified: false, hasPassword: true }),
  mailEnabled: true,
  sendVerifyCode: async () => {},
  verifyEmail: async () => {},
  changePassword: async () => {},
};

export function Harness() {
  const [shots] = useState(() => demoShots(12));
  const [shot, setShot] = useState<ShotView>(shots[0]!);
  const [look, setLook] = useState<PhotoLook>({ ...NEUTRAL, presetId: 'warm', amount: 0.85, crop: { ...NEUTRAL_CROP } });
  const [newShots, setNewShots] = useState<PhotoLook | null>({ ...NEUTRAL, presetId: 'film', amount: 0.7, exposure: 0.3, crop: { ...NEUTRAL_CROP } });
  const [presets, setPresets] = useState(demoPresets);
  const { presetId } = look;
  const [storage, setStorage] = useState<StorageProvider>('managed');
  const hash = typeof window !== 'undefined' ? window.location.hash.replace('#', '') : '';

  const screen = (() => {
    switch (hash) {
      case 'signin':
        return (
          <SignInScreen
            apple={ready}
            google={ready}
            onOpenLegal={async () => {}}
            onEmail={async (email, password) => {
              if (!email.includes('@') || !password) return null;
              // Màn hình xem trước: mọi tài khoản đều rơi vào bước mã để thấy được giao diện MFA.
              return { ticket: 'phieu-demo', methods: ['totp', 'backup_code'] };
            }}
            onOidc={async () => {}}
            recovery={{ request: async () => {}, reset: async () => {} }}
            onMfa={async (_ticket, factor) => {
              if ('code' in factor && factor.code !== '123456') {
                throw Object.assign(new Error('mã sai'), { name: 'ApiError', code: 'unauthorized' });
              }
            }}
          />
        );

      case 'sessions':
        return (
          <SessionsScreen
            sessions={demoSessions}
            onOpenSession={() => {}}
            onOpenSettings={() => {}}
            onCreateSession={async () => {}}
          />
        );

      case 'tether':
        return (
          <TetherScreen
            title="Minh & Lan — Tiệc cưới"
            shots={shots}
            camera={demoCamera}
            presets={demoPresets}
            newShotsLook={newShots}
            onSetNewShotsLook={async l => setNewShots(l ? fromRecord(l) : null)}
            onOpenShot={() => {}}
            onBack={() => {}}
          />
        );

      case 'tether-empty':
        // Trạng thái rỗng cũng phải xem được: đây là màn hình đầu tiên người
        // dùng thấy khi mở buổi chụp mới, và nó dễ bị bỏ quên khi thiết kế.
        return (
          <TetherScreen
            title="Buổi chụp mới"
            shots={[]}
            camera={null}
            presets={demoPresets}
            onOpenShot={() => {}}
            onBack={() => {}}
          />
        );

      case 'tether-fulldownload':
        return (
          <TetherScreen
            title="Minh & Lan — Tiệc cưới"
            shots={shots.map(x => ({ ...x, uri: '' }))}
            camera={null}
            tether={heavyTether}
            presets={demoPresets}
            onOpenShot={() => {}}
            onBack={() => {}}
          />
        );

      case 'photo':
        return (
          <PhotoScreen
            shot={shot}
            presets={presets}
            look={look}
            onLookChange={(_id, next) => setLook(next)}
            newShotsLook={newShots}
            onSetNewShotsLook={async l => setNewShots(l ? fromRecord(l) : null)}
            onCull={action =>
              setShot(x => {
                const { rating, flagged, rejected } = applyCull(
                  toRequest({ ...x, imageId: x.id, revision: 0, updatedAt: '' }),
                  action,
                );
                return { ...x, rating, flagged, rejected };
              })
            }
            position={{ index: 1, total: shots.length }}
            onTagsChange={tags => setShot(x => ({ ...x, tags }))}
            onNext={() => {}}
            onExport={() => {}}
            onCopyLook={() => {}}
            onManagePresets={() => {}}
            onSavePreset={async (name, a) => setPresets(p => [...p, { id: `own-${p.length}`, name, basic: toBasic(a), ...toToneCurveFields(a) }])}
            onBack={() => {}}
            onClientMode={() => {}}
            history={{
              available: true,
              entries: demoHistory,
              loading: false,
              onOpen: () => {},
              onRetry: () => {},
              onRestore: () => {},
            }}
          />
        );

      case 'client':
        return (
          <ClientReviewScreen
            shot={shot}
            presets={demoPresets}
            presetId={presetId}
            amount={look.amount}
            adjustments={look}
            onExit={() => {}}
          />
        );

      case 'storage':
        return (
          <StorageScreen
            options={demoStorageOptions}
            selected={storage}
            usage={demoUsage}
            onSelect={async p => setStorage(p)}
            purchases={demoPlans}
            drive={{ open: async () => {}, finish: async () => {}, status: null }}
            copyText={copyText}
            credentials={demoCredentials}
            totp={{
              status: async () => ({ enabled: false, backupCodesRemaining: 0 }),
              setup: async () => ({
                secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
                otpauthUri:
                  'otpauth://totp/hfoto:minh@example.com?algorithm=SHA1&digits=6&issuer=hfoto&period=30&secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP',
              }),
              confirm: async () => [
                'ABCD-EFGH-IJKL-MNOP',
                'QRST-UVWX-YZ23-4567',
                'ABCD-EFGH-IJKL-MNOQ',
                'QRST-UVWX-YZ23-456A',
                'ABCD-EFGH-IJKL-MNOR',
                'QRST-UVWX-YZ23-456B',
                'ABCD-EFGH-IJKL-MNOS',
                'QRST-UVWX-YZ23-456C',
                'ABCD-EFGH-IJKL-MNOT',
                'QRST-UVWX-YZ23-456D',
              ],
              disable: async () => {},
              regenerate: async () => ['WXYZ-2345-6789-ABCD'],
            }}
            account={{
              email: 'minh@example.com',
              linkable: [],
              link: async () => false,
              signOut: () => {},
              signOutEverywhere: async () => {},
            }}
            delivery={{
              profile: {
                creator: 'Minh Anh Studio',
                copyright: '© 2026 Minh Anh Studio',
                credit: 'Ảnh: Minh Anh Studio',
                email: 'anh@minhanh.studio',
                website: 'https://minhanh.studio',
                usageTerms: '',
                licenseUrl: '',
                caption: '',
                provenance: false,
              },
              save: async p => p,
            }}
            studio={{
              ownerId: 'u-owner',
              role: 'owner',
              members: [
                { userId: 'u-owner', role: 'owner', name: 'Minh Anh', email: 'minh@example.com', joinedAt: '2026-01-10T08:00:00Z' },
                { userId: 'u-editor', role: 'editor', name: 'Lan', email: 'lan@example.com', joinedAt: '2026-03-02T08:00:00Z' },
                { userId: 'u-viewer', role: 'viewer', name: 'Khách', email: 'khach@example.com', joinedAt: '2026-04-11T08:00:00Z' },
              ],
              invites: [
                { id: 'inv-1', role: 'editor', createdAt: '2026-12-20T08:00:00Z', expiresAt: '2026-12-27T08:00:00Z', maxUses: 1, uses: 0, active: true },
              ],
              loading: false,
              loaded: true,
              error: null,
              onRetry: () => {},
              createInvite: async role => ({
                id: 'inv-new',
                url: `https://app.example/studio/invite/${'A'.repeat(43)}`,
                token: 'A'.repeat(43),
                role,
                expiresAt: '2027-01-04T08:00:00Z',
                maxUses: 1,
              }),
              revokeInvite: async () => {},
              changeRole: async () => {},
              removeMember: async () => {},
              transferOwnership: async () => {},
              acceptInvite: async () => 'A'.repeat(43),
              currentUserId: 'u-owner',
              copyText,
            }}
            branding={{
              branding: {
                studioName: 'Minh Anh Studio',
                accent: '#ffb000',
                resolvedAccent: '#ffb000',
                accentInk: '#000000',
                greeting: 'Cảm ơn bạn đã ghé thăm album ảnh cưới của chúng tôi!',
                logo: null,
                cover: null,
              },
              loading: false,
              loaded: true,
              error: null,
              saving: false,
              uploading: null,
              onRetry: () => {},
              save: async () => {},
              uploadImage: async () => {},
              removeImage: async () => {},
              pickImage: async () => null,
            }}
            demo={{ on: false, set: async () => {} }}
            about={{ version: '1.0 (1)', open: async () => {} }}
            audit={{
              events: [
                {
                  id: 'a3', userId: 'u', action: 'auth.totp_enable', targetKind: 'user', targetId: 'u',
                  createdAt: '2026-12-25T09:05:00Z',
                },
                {
                  id: 'a2', userId: 'u', action: 'preset.create', targetKind: 'preset', targetId: 'p1',
                  metadata: { kind: 'basic' }, createdAt: '2026-12-25T09:02:00Z',
                },
                {
                  id: 'a1', userId: 'u', action: 'auth.signin_oidc', targetKind: 'user', targetId: 'u',
                  metadata: { provider: 'google' }, createdAt: '2026-12-25T09:00:00Z',
                },
              ],
              loading: false,
              loadingMore: false,
              loaded: true,
              hasMore: true,
              available: true,
              onRetry: () => {},
              onLoadMore: () => {},
            }}
            onBack={() => {}}
          />
        );

      case 'presets':
        return (
          <PresetsScreen
            presets={[...demoPresets.filter(p => p.id !== 'none'), { id: 'own', name: 'Cưới ấm', basic: { exposure: 0.5 } }]}
            onRetry={() => {}}
            onCreate={async () => {}}
            onRename={async () => {}}
            onDelete={async () => {}}
            onBack={() => {}}
          />
        );

      case 'stats':
        return (
          <Frame title="Thống kê buổi chụp" onBack={() => {}}>
            <SessionStatsPanel
              stats={demoSessionStats}
              loading={false}
              loaded
              error={null}
              onRetry={() => {}}
            />
          </Frame>
        );

      case 'app-demo':
        demoSource ??= createDemoCaptureSource({ existingItems: 6 });
        return <App {...appProps} captureSource={demoSource} />;

      default:
        return <App {...appProps} />;
    }
  })();

  return <View style={s.fill}>{screen}</View>;
}

const s = StyleSheet.create({ fill: { flex: 1 } });
