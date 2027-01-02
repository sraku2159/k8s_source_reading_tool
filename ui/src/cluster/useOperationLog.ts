import { useCallback, useEffect, useState } from "react";
import { useApi, useDropped, useEvents } from "../api/ApiProvider";
import { readNotice, type FailureNotice } from "../api/failure";
import type { GetOperationLogResponse } from "../gen/ui/v1/ui_pb";

/** 操作か、残りの履歴のダウンロードが続いているあいだと、読み取りに失敗したときに、読み直す間隔（ミリ秒）。 */
const pollInterval = 1000;

/** 最後に始めたクラスタの操作の、いまの手順とログ。 */
export interface OperationLogState {
  /** 最後に読めた応答。一度も読めていなければ undefined。 */
  log: GetOperationLogResponse | undefined;
  /** 最後の読み取りに失敗していれば、その通知。 */
  failure: FailureNotice | undefined;
}

/**
 * 最後に始めたクラスタの操作の、いまの手順とログと、残りの履歴のダウンロードの状態を返す。operation は進行中の操作
 * （useRunningOperation）。開いたとき、operation が変わったとき、手順の進み具合が届いたとき、イベントが欠けたときに読む。操作か残りの履歴の
 * ダウンロードが続いているあいだと、読み取りに失敗したときは、pollInterval ごとに読み直す。
 */
export function useOperationLog(operation: string): OperationLogState {
  const { cluster } = useApi();
  const [state, setState] = useState<OperationLogState>({ log: undefined, failure: undefined });
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  useEvents("cluster-progress", reload);
  useDropped(reload);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const settle = (next: (before: OperationLogState) => OperationLogState, again: boolean) => {
      if (controller.signal.aborted) {
        return;
      }
      setState(next);
      if (operation !== "" || again) {
        timer = setTimeout(reload, pollInterval);
      }
    };
    cluster.getOperationLog({}, { signal: controller.signal }).then(
      (log) => settle(() => ({ log, failure: undefined }), log.running || log.histories.length > 0),
      (err: unknown) => settle(({ log }) => ({ log, failure: readNotice("操作のログ", err) }), true),
    );
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [cluster, operation, reload, tick]);
  return state;
}
