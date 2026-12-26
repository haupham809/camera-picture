import NativeCaptureSource, { type Spec } from './NativeCaptureSource';

/** Công tắc máy ảnh giả của bản native. Lựa chọn được giữ qua các lần mở app. */
export interface DemoMode {
  get(): Promise<boolean>;
  set(on: boolean): Promise<void>;
}

export function createDemoMode(
  native: Pick<Spec, 'getDemoMode' | 'setDemoMode'> | null,
): DemoMode | null {
  if (!native?.getDemoMode || !native.setDemoMode) return null;
  return { get: () => native.getDemoMode!(), set: on => native.setDemoMode!(on) };
}

export const demoMode: DemoMode | null = createDemoMode(NativeCaptureSource);
