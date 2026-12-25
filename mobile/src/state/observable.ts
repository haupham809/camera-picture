/**
 * Kho trạng thái tối giản, không phụ thuộc React.
 *
 * Logic đồng bộ nằm ngoài component vì hai lý do: kiểm thử được trong Node, và
 * mỗi buổi chụp có một đối tượng riêng — kết quả mạng về muộn ghi vào ĐÚNG đối
 * tượng đã hỏi nó, nên không có đường nào để rò sang buổi chụp khác.
 */
export abstract class Observable<S> {
  private readonly listeners = new Set<() => void>();

  protected constructor(private state: S) {}

  /** Tham chiếu chỉ đổi khi nội dung đổi — `useSyncExternalStore` đòi hỏi vậy. */
  readonly getSnapshot = (): S => this.state;

  readonly subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  protected set(patch: Partial<S>): void {
    this.state = { ...this.state, ...patch };
    for (const l of [...this.listeners]) l();
  }
}
