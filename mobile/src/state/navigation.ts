/**
 * Máy trạng thái điều hướng, tách khỏi App để kiểm thử được.
 *
 * Mọi màn hình mở từ trong một buổi chụp đều MANG THEO sessionId. Trước đây chỉ
 * màn hình lưới có, nên mở một tấm ảnh là app quên mất đang ở buổi nào: chỉnh sửa
 * đã tải bị xoá sạch, và lần gắn cờ kế tiếp ghi rating 0 đè lên điểm đã chấm.
 */
interface InSession {
  sessionId: string;
  title: string;
}

export type Route =
  /** Đang kiểm tra phiên đã lưu. Không hiện form đăng nhập để rồi giật đi. */
  | { name: 'boot' }
  | { name: 'signin' }
  | { name: 'sessions' }
  | { name: 'clients' }
  | { name: 'clientDetail'; clientId: string }
  | { name: 'storage' }
  | ({ name: 'tether' } & InSession)
  /** Chỉ giữ id, không giữ ảnh: bản chụp nhanh sẽ cũ ngay khi có lượt đồng bộ mới. */
  | ({ name: 'photo'; imageId: string } & InSession)
  | ({ name: 'client'; imageId: string } & InSession)
  | ({ name: 'presets'; imageId: string } & InSession)
  | ({ name: 'suggest' } & InSession)
  | ({ name: 'share' } & InSession)
  | ({ name: 'stats' } & InSession)
  | ({ name: 'rename' } & InSession)
  /** Chọn ảnh có sẵn trên thẻ. */
  | ({ name: 'import' } & InSession)
  /**
   * `ids` null là cả buổi chụp. `imageId` có mặt khi mở từ một tấm ảnh, để quay lại
   * đúng tấm đó thay vì ra lưới.
   */
  | ({ name: 'export'; ids: readonly string[] | null; imageId?: string } & InSession);

export function sessionIdOf(route: Route): string | null {
  return 'sessionId' in route ? route.sessionId : null;
}

export function backFrom(route: Route): Route {
  switch (route.name) {
    case 'client':
    case 'presets':
      return { ...route, name: 'photo' };
    case 'photo':
      return { name: 'tether', sessionId: route.sessionId, title: route.title };
    case 'suggest':
    case 'share':
    case 'stats':
    case 'rename':
    case 'import':
      return { name: 'tether', sessionId: route.sessionId, title: route.title };
    case 'export':
      return route.imageId
        ? { name: 'photo', imageId: route.imageId, sessionId: route.sessionId, title: route.title }
        : { name: 'tether', sessionId: route.sessionId, title: route.title };
    case 'tether':
    case 'storage':
    case 'clients':
      return { name: 'sessions' };
    case 'clientDetail':
      return { name: 'clients' };
    default:
      return route;
  }
}
