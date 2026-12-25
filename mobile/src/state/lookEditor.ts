import * as history from '../features/adjust/history';
import { sameLookState, type PhotoLook } from './look';
import { Observable } from './observable';

/**
 * Chỉnh màu MỘT tấm ảnh: giá trị đang kéo, lịch sử hoàn tác, và lúc nào thì lưu.
 *
 * Tách khỏi React vì ba luật ở đây dễ sai mà không nhìn ra được: chỉ lưu khi thả
 * tay, hoàn tác cũng phải lưu, và khi máy chủ từ chối thì nút hoàn tác không được
 * lùi về đúng thứ đang hiển thị.
 */
export class LookEditor extends Observable<history.History<PhotoLook>> {
  /** Bản gần nhất đã gửi lưu hoặc nhận về. */
  private saved: PhotoLook;

  constructor(
    saved: PhotoLook,
    private readonly save: (look: PhotoLook) => void,
  ) {
    super(history.createHistory(saved));
    this.saved = saved;
  }

  /** `gesture` khác null là đang kéo: gộp vào một bước và CHƯA lưu. */
  change(patch: Partial<PhotoLook>, gesture: string | null = null): void {
    const h = this.getSnapshot();
    this.set(history.change(h, { ...h.present, ...patch }, gesture, sameLookState));
  }

  /** Thả tay. Kéo đi rồi kéo về chỗ cũ thì không gửi gì. */
  commit(): void {
    this.set(history.endGesture(this.getSnapshot(), sameLookState));
    this.persist();
  }

  /** Một bước trọn vẹn: chọn preset, dán look. */
  apply(patch: Partial<PhotoLook>): void {
    this.commit();
    this.change(patch);
    this.persist();
  }

  undo(): void {
    this.commit();
    this.set(history.undo(this.getSnapshot()));
    this.persist();
  }

  redo(): void {
    this.commit();
    this.set(history.redo(this.getSnapshot()));
    this.persist();
  }

  /**
   * Bản ghi của ảnh vừa đổi từ bên ngoài: máy khác chỉnh, hoặc lưu hỏng và đã hoàn tác.
   *
   * Đang kéo thì bỏ qua — giật thanh trượt khỏi ngón tay còn tệ hơn, và lần thả tay
   * tới sẽ ghi giá trị người dùng chọn.
   */
  receive(saved: PhotoLook): void {
    const h = this.getSnapshot();
    if (sameLookState(saved, this.saved) || h.gesture !== null) return;
    this.saved = saved;
    if (sameLookState(saved, h.present)) return;
    const past = [...h.past];
    while (past.length > 0 && sameLookState(past[past.length - 1]!, saved)) past.pop();
    this.set({ past, present: saved, future: [], gesture: null });
  }

  private persist(): void {
    const { present } = this.getSnapshot();
    if (sameLookState(present, this.saved)) return;
    this.saved = present;
    this.save(present);
  }
}
