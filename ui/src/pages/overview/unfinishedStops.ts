import type { ComponentState } from "../../gen/ui/v1/ui_pb";

/** 状態のうち、プロセスを止め終えられないかを決めるもの。 */
type StopState = Pick<ComponentState, "process" | "reason">;

/** プロセスを止め終えられないか。止めている途中でも、止め終えられない理由が届くまでは false。 */
export function isUnfinishedStop({ process, reason }: StopState): boolean {
  return process === "shutting-down" && reason !== "";
}

/** 停止が完了しないコンポーネントがあるときの、クラスタの様子。 */
export interface UnfinishedStops {
  /** 停止が完了しないコンポーネントと、その理由。 */
  stuck: { name: string; reason: string }[];
  /** まだ動いている（起動の途中と、止めている途中を含む）ほかのコンポーネント。 */
  running: string[];
}

/** プロセスの状態のうち、動いていないもの。まだ起動していなければ空。 */
const notRunning: ReadonlySet<string> = new Set(["", "stopped", "failed"]);

/** 動いている（起動の途中と、止めている途中と、止め終えられないものを含む）コンポーネントの名前。 */
export function runningComponents(states: readonly Pick<ComponentState, "component" | "process">[]): string[] {
  return states.filter((s) => !notRunning.has(s.process)).map((s) => s.component);
}

/** 状態の一覧から、停止が完了しないコンポーネントと、まだ動いているほかのコンポーネントを分ける。 */
export function unfinishedStops(states: readonly (StopState & Pick<ComponentState, "component">)[]): UnfinishedStops {
  return {
    stuck: states.filter(isUnfinishedStop).map(({ component, reason }) => ({ name: component, reason })),
    running: runningComponents(states.filter((s) => !isUnfinishedStop(s))),
  };
}

/**
 * 止め終えられない理由の文（internal/adapter/componentruntime/process の unfinishedError）から、アタッチしているプロセスを読む。
 * 文の形が変わっていたら undefined にし、元のエラーをそのまま見せる。
 */
export function attachedProcess(reason: string): string | undefined {
  const m = /until process (\d+)(?: \((.+?)\))?, which is attached/.exec(reason);
  return m ? (m[2] ? `${m[2]}（PID ${m[1]}）` : `PID ${m[1]} のプロセス`) : undefined;
}

/** 止め終えられない理由を1文にする。 */
export function describeUnfinishedStop(reason: string): string {
  const attached = attachedProcess(reason);
  return attached
    ? `${attached}がアタッチしているので、プロセスが残っています。${attached}を終わらせると止まります。`
    : "強制終了しましたが、プロセスがまだ残っています。";
}
