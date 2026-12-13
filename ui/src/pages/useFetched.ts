import { useEffect, useEffectEvent, useState } from "react";

/** 読み込みの状態。T は読めたもの。 */
export type Fetched<T> = { state: "loading" } | { state: "failed"; message: string } | ({ state: "loaded" } & T);

/**
 * key ごとに fetch で読む。key が変わったら読み直し、別の key の結果は使わない。fetch は signal で取り消せる。
 * 読めなかったときは describe で表示する文にする。
 */
export function useFetched<T>(
  key: string,
  fetch: (signal: AbortSignal) => Promise<T>,
  describe: (err: unknown) => string,
): Fetched<T> {
  const [fetched, setFetched] = useState<{ key: string; state: Fetched<T> }>();
  // describe は表示の文を作るだけなので、変わっても読み直さない。
  const describeError = useEffectEvent(describe);
  useEffect(() => {
    const controller = new AbortController();
    fetch(controller.signal).then(
      (res) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: { state: "loaded", ...res } });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setFetched({ key, state: { state: "failed", message: describeError(err) } });
        }
      },
    );
    return () => controller.abort();
  }, [key, fetch]);
  return fetched?.key === key ? fetched.state : { state: "loading" };
}
