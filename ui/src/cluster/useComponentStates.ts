import { useCallback, useEffect, useState } from "react";
import { useApi, useDropped, useEvents } from "../api/ApiProvider";
import { readNotice, type FailureNotice } from "../api/failure";
import type { ComponentState } from "../gen/ui/v1/ui_pb";
import { applyState } from "./componentState";

/**
 * 状態を取り直す間隔（ミリ秒）。コンテナが起動し直すと、中のコンポーネントは止まるが、エージェントとの接続が切れているあいだの変化は
 * イベントで届かないので、間隔を置いて読む。読めないコンポーネントがあるあいだは、戻ったことがすぐ分かるように短くする。
 */
const reloadMs = 10_000;
const unreadableReloadMs = 3_000;

/** コンポーネントの状態の一覧と、読めなかったときのエラー。 */
export interface ComponentStates {
  states: ComponentState[];
  error?: FailureNotice;
}

/**
 * すべてのコンポーネントの今の状態を返し、component-state のイベントで更新する。開いたときと、
 * イベントが欠けたときと、間隔（reloadMs）を置いて、GetStatus で取り直す。
 */
export function useComponentStates(): ComponentStates {
  const { cluster } = useApi();
  const [result, setResult] = useState<ComponentStates>({ states: [] });

  const reload = useCallback(
    (signal?: AbortSignal) =>
      cluster.getStatus({}, { signal }).then(
        (res) => setResult((prev) => ({ states: res.components.reduce(applyState, prev.states) })),
        (err: unknown) => {
          if (!signal?.aborted) {
            setResult((prev) => ({ ...prev, error: readNotice("状態", err) }));
          }
        },
      ),
    [cluster],
  );

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);
  const unreadable = result.states.some((s) => s.stateError !== "");
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    // 応えないエージェントがあると応答が遅いので、応答を受け取ってから次までの間隔を置く。
    const schedule = () => {
      timer = setTimeout(
        () => {
          void reload(controller.signal).then(() => {
            if (!controller.signal.aborted) {
              schedule();
            }
          });
        },
        unreadable ? unreadableReloadMs : reloadMs,
      );
    };
    schedule();
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [reload, unreadable]);
  useEvents("component-state", (state) => setResult((prev) => ({ ...prev, states: applyState(prev.states, state) })));
  useDropped(() => void reload());
  return result;
}
