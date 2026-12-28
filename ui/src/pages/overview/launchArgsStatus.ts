import type { ComponentState, LaunchArgs } from "../../gen/ui/v1/ui_pb";

/**
 * 最後の起動での起動オプションの渡し方について、分かっていること。
 *
 * - unread: コンポーネントの状態をまだ読めていないか、読めない（ComponentState.stateError）。
 * - not-started: まだ起動していない。
 * - unknown: 起動したのに、渡し方が届いていない。バックエンドは渡し方をメモリにだけ持つので、コンポーネントが動いたまま
 *   バックエンドを起動し直すとこうなる。
 * - known: 渡し方が分かっている。
 */
export type LaunchArgsStatus =
  { kind: "unread" } | { kind: "not-started" } | { kind: "unknown" } | { kind: "known"; args: LaunchArgs };

/** プロセスを起動したあとにだけなる状態（domain.ComponentState の値）。 */
const launchedStates: ReadonlySet<string> = new Set(["initializing", "running", "shutting-down"]);

/** state（まだ読めていなければ undefined）から、起動オプションの渡し方について分かっていることを返す。 */
export function launchArgsStatus(state: ComponentState | undefined): LaunchArgsStatus {
  if (state === undefined) {
    return { kind: "unread" };
  }
  if (state.launchArgs !== undefined) {
    return { kind: "known", args: state.launchArgs };
  }
  if (state.stateError !== "") {
    return { kind: "unread" };
  }
  return { kind: hasLaunched(state) ? "unknown" : "not-started" };
}

/**
 * プロセスを起動したことが、状態から分かるか。ビルド中は state が building になるので process も見る。failure は、
 * ビルドだけの失敗では載らない（api/ui/v1 の ComponentState.failure）。
 */
function hasLaunched({ state, process, failure }: ComponentState): boolean {
  return launchedStates.has(state) || launchedStates.has(process) || failure !== undefined;
}
