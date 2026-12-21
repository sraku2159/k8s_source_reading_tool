import { Code, ConnectError } from "@connectrpc/connect";
import { useEffect, useEffectEvent, useState } from "react";
import { describeFailure } from "../submit/submit";
import type { PendingLookup } from "./explain";

/**
 * find で名前について調べる（説明パネルの定義と関連のタブ）。key が変わると調べ直し、前の要求はやめる。key が
 * undefined なら調べず、unavailable を返す。答えは toFound で画面の形にする。component は、まだビルドしていない
 * （not_found）ときに出すコンポーネントの名前。what は、失敗したときの説明に入れる、何を取得したか。
 */
export function useNameLookup<R, F>(
  key: string | undefined,
  component: string,
  find: (signal: AbortSignal) => Promise<R>,
  toFound: (res: R) => F,
  what: string,
): F | PendingLookup {
  const [state, setState] = useState<{ key: string; lookup: F | PendingLookup }>();
  const run = useEffectEvent((signal: AbortSignal) => find(signal).then(toFound));
  useEffect(() => {
    if (key === undefined) {
      return;
    }
    const controller = new AbortController();
    run(controller.signal).then(
      (lookup) => setState({ key, lookup }),
      (err: unknown) => {
        if (controller.signal.aborted) {
          return;
        }
        const lookup: PendingLookup =
          err instanceof ConnectError && err.code === Code.NotFound
            ? { state: "notBuilt", component }
            : { state: "failed", message: describeFailure(what, err) };
        setState({ key, lookup });
      },
    );
    return () => controller.abort();
  }, [key, component, what]);
  if (key === undefined) {
    return { state: "unavailable" };
  }
  return state?.key === key ? state.lookup : { state: "loading" };
}
