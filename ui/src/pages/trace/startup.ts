import type { Trace } from "../../gen/ui/v1/ui_pb";
import type { Step } from "../../gen/trace/v1/trace_pb";

/** 起動の記録で、1つのコンポーネントについて記録したステップの数と、最後のステップ。 */
export interface ComponentProgress {
  component: string;
  count: number;
  /** 最後に記録したステップと、その番号（1から）。1つもなければ持たない。 */
  last?: { step: Step; order: number };
  /** 取りこぼしたイベント（Trace.losses）があるか。あれば、最後のステップより先に進んでいたかもしれない。 */
  lost: boolean;
}

/** コンポーネントの起動を最初から記録したトレースか（Header.startup）。 */
export function isStartup(trace: Trace): boolean {
  return (trace.header?.startup.length ?? 0) > 0;
}

/**
 * 起動の記録の、起動するコンポーネント（起動の順）ごとの最後のステップ。起動に失敗したコンポーネントが、どこまで
 * 進んだかを見るのに使う。ステップのないコンポーネントも、記録がないことが分かるように入れる。
 */
export function startupProgress(trace: Trace): ComponentProgress[] {
  const lost = new Set(trace.losses.map((l) => l.component));
  const progress = new Map<string, Omit<ComponentProgress, "component" | "lost">>(
    (trace.header?.startup ?? []).map((component) => [component, { count: 0 }]),
  );
  trace.steps.forEach((step, i) => {
    const before = progress.get(step.component);
    if (before) {
      progress.set(step.component, { count: before.count + 1, last: { step, order: i + 1 } });
    }
  });
  return [...progress].map(([component, p]) => ({ component, ...p, lost: lost.has(component) }));
}
