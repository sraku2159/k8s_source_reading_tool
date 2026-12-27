import { useCallback, useEffect, useRef, useState } from "react";
import { useApi, useDropped, useEvents } from "../api/ApiProvider";

/** 進行中のあいだ、終わったかを確かめる間隔（ミリ秒）。操作は、最後の進み具合のイベントのあとに終わるので、イベントだけでは分からない。 */
const pollInterval = 1000;

/** 操作の名前（GetStatusResponse.operation）ごとの表示名。 */
const operationLabels: Record<string, string> = {
  start: "クラスタの起動",
  stop: "クラスタの停止",
  "reset-data": "データの初期化",
  rebuild: "コンポーネントのビルドし直し",
  restart: "リーダーを失ったコンポーネントの起動し直し",
};

/** 操作の表示名を返す。知らない操作は値をそのまま返す（バックエンドが操作を足しても表示は崩さない）。 */
export function operationLabel(operation: string): string {
  return operationLabels[operation] ?? operation;
}

/** 進行中のクラスタの操作。 */
export interface RunningOperation {
  /** 操作の名前（GetStatusResponse.operation）。進行中の操作がないか、まだ一度も読めていなければ空。 */
  operation: string;
  /** 読み直す。 */
  reload: () => void;
}

/**
 * 進行中のクラスタの操作を返す。別の画面やタブで始めた操作と、バックエンドが自分で始めた起動し直しも入る。開いたとき、手順の進み具合が届いたとき、イベントが欠けたときに
 * 読み、進行中のあいだは終わるまで読み直す。読めなければ前に読んだものを残し、進行中だったなら読めるまで読み直す（一度読めなかった
 * だけで「進行中の操作はない」として、起動のボタンを押せるようにしないため）。
 */
export function useRunningOperation(): RunningOperation {
  const { cluster } = useApi();
  const [operation, setOperation] = useState("");
  const [tick, setTick] = useState(0);
  // 最後に読めた操作。読めなかったときに使う。
  const known = useRef("");
  const reload = useCallback(() => setTick((t) => t + 1), []);
  useEvents("cluster-progress", reload);
  useDropped(reload);
  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const show = (next: string) => {
      if (controller.signal.aborted) {
        return;
      }
      known.current = next;
      setOperation(next);
      if (next !== "") {
        timer = setTimeout(reload, pollInterval);
      }
    };
    cluster.getStatus({}, { signal: controller.signal }).then(
      (res) => show(res.operation),
      () => show(known.current),
    );
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [cluster, reload, tick]);
  return { operation, reload };
}
