import { useCallback, useEffect, useState } from "react";

/** 読み込む値の状態。読めたら値の項目を state と並べて持つ（例: { state: "loaded", probes: [...] }）。 */
export type Loadable<T extends object> =
  { state: "loading" } | { state: "failed"; message: string } | ({ state: "loaded" } & T);

/**
 * fetch で値を読み、reload で読み直す。読み直すあいだは前の値を出したままにする。依存が変わるか reload すると前の
 * 読み込みを止め（signal）、止めた読み込みの結果は捨てる。失敗は failure で文にする。
 * fetch と failure は、読み直したいときだけ変わるもの（useCallback か、部品の外の関数）を渡す。
 */
export function useReloadable<T extends object>(
  fetch: (signal: AbortSignal) => Promise<T>,
  failure: (err: unknown) => string,
): { value: Loadable<T>; reload: () => void } {
  const [value, setValue] = useState<Loadable<T>>({ state: "loading" });
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);

  useEffect(() => {
    const controller = new AbortController();
    fetch(controller.signal).then(
      (v) => {
        if (!controller.signal.aborted) {
          setValue({ state: "loaded", ...v });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setValue({ state: "failed", message: failure(err) });
        }
      },
    );
    return () => controller.abort();
  }, [fetch, failure, tick]);

  return { value, reload };
}

/** 操作の結果。成功なら操作が返した値を持つ。 */
export type ActionResult<R> = { ok: true; value: R } | { ok: false };

/**
 * 一覧を変える操作の走らせ方。act は、前の失敗の文を消してから run を行い、成否にかかわらず after（ふつうは一覧の
 * 読み直し）を呼ぶ。失敗したら describe(action, err) の文を error に出す。
 */
export function useAction(describe: (action: string, err: unknown) => string, after: () => void) {
  const [error, setError] = useState<string>();
  const act = <R>(action: string, run: () => Promise<R>): Promise<ActionResult<R>> => {
    setError(undefined);
    return run().then(
      (value): ActionResult<R> => {
        after();
        return { ok: true, value };
      },
      (err: unknown): ActionResult<R> => {
        setError(describe(action, err));
        after();
        return { ok: false };
      },
    );
  };
  return { error, act };
}
