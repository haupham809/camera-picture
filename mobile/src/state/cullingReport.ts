import { toApiError } from '../api/client';
import type { CullingReport, FeaturesApi } from '../features/api';
import { errorText } from './messages';
import { Observable } from './observable';

export interface CullingState {
  /** null khi chưa phân tích lần nào. */
  report: CullingReport | null;
  analyzing: boolean;
  error: string | null;
}

const POLL_MS = 2_000;

/** Báo cáo gợi ý chọn ảnh của một buổi chụp; tự hỏi lại trong lúc máy chủ còn đo. */
export class CullingWatcher extends Observable<CullingState> {
  private run = 0;
  private asked = false;

  constructor(
    private readonly api: Pick<FeaturesApi, 'analyzeSession' | 'getCulling'>,
    private readonly sessionId: string,
    private readonly sleep = (ms: number) => new Promise<void>(r => setTimeout(r, ms)),
  ) {
    super({ report: null, analyzing: false, error: null });
  }

  /** Mở bảng gợi ý. */
  watch(): Promise<void> {
    return this.follow(++this.run);
  }

  /** Rời bảng gợi ý: thôi hỏi. */
  stop(): void {
    this.run++;
  }

  async analyze(): Promise<void> {
    const run = ++this.run;
    this.set({ analyzing: true, error: null });
    try {
      await this.api.analyzeSession(this.sessionId);
      this.asked = true;
      await this.follow(run);
    } catch (e) {
      this.set({ error: errorText(e) });
    } finally {
      this.set({ analyzing: false });
    }
  }

  private async follow(run: number): Promise<void> {
    while (run === this.run) {
      try {
        const report = await this.api.getCulling(this.sessionId);
        if (run !== this.run) return;
        const { done, pending, failed } = report.status;
        // Chưa đo tấm nào thì máy chủ vẫn trả báo cáo rỗng. Hiện nó ra là nói "không
        // có gợi ý nào" về những ảnh chưa ai xem.
        const seen = this.asked || done + pending + failed > 0;
        this.set({ report: seen ? report : null, error: null });
        if (pending === 0) return;
      } catch (e) {
        if (run !== this.run) return;
        this.set({ error: errorText(e) });
        // Mất mạng thoáng qua thì hỏi tiếp, còn lại thì hỏi nữa cũng vậy.
        if (toApiError(e).code !== 'network') return;
      }
      await this.sleep(POLL_MS);
    }
  }
}
