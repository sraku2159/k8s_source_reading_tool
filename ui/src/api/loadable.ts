import { useCallback, useEffect, useEffectEvent, useState } from "react";
import type { FailureNotice } from "./failure";

/** 読み込む値の状態。読めたら値の項目を state と並べて持つ（例: { state: "loaded", probes: [...] }）。 */
export type Loadable<T extends object> =
  { state: "loading" } | { state: "failed"; message: string } | ({ state: "loaded" } & T);

/**
 * fetch を始め、結果を Loadable にして set に渡す。返す関数で取り消し、取り消したあとの結果は捨てる。
 * useEffect の後片付けにそのまま返せる形にしてある。
 */
function startLoad<T extends object>(
  fetch: (signal: AbortSignal) => Promise<T>,
  failure: (err: unknown) => string,
  set: (value: Loadable<T>) => void,
): () => void {
  const controller = new AbortController();
  fetch(controller.signal).then(
    (v) => {
      if (!controller.signal.aborted) {
        set({ state: "loaded", ...v });
      }
    },
    (err: unknown) => {
      if (!controller.signal.aborted) {
        set({ state: "failed", message: failure(err) });
      }
    },
  );
  return () => controller.abort();
}

/**
 * key ごとに fetch で読む。key が変わったら読み直し、読めるまでは loading を返す（別の key の結果は使わない）。
 * fetch は読み直したいときだけ変わるもの（useCallback か、部品の外の関数）を渡す。failure は変わっても読み直さない。
 */
export function useFetched<T extends object>(
  key: string,
  fetch: (signal: AbortSignal) => Promise<T>,
  failure: (err: unknown) => string,
): Loadable<T> {
  const [fetched, setFetched] = useState<{ key: string; value: Loadable<T> }>();
  const describe = useEffectEvent(failure);
  useEffect(() => startLoad(fetch, describe, (value) => setFetched({ key, value })), [key, fetch]);
  return fetched?.key === key ? fetched.value : { state: "loading" };
}

/**
 * fetch で値を読み、reload で読み直す。読み直すあいだは前の値を出したままにする。fetch が変わるか reload すると
 * 前の読み込みを止め、止めた読み込みの結果は捨てる。
 * fetch は読み直したいときだけ変わるもの（useCallback か、部品の外の関数）を渡す。failure は変わっても読み直さない。
 */
export function useReloadable<T extends object>(
  fetch: (signal: AbortSignal) => Promise<T>,
  failure: (err: unknown) => string,
): { value: Loadable<T>; reload: () => void } {
  const [value, setValue] = useState<Loadable<T>>({ state: "loading" });
  const [tick, setTick] = useState(0);
  const reload = useCallback(() => setTick((t) => t + 1), []);
  const describe = useEffectEvent(failure);
  useEffect(() => startLoad(fetch, describe, setValue), [fetch, tick]);
  return { value, reload };
}

/** 操作の結果。成功なら操作が返した値を持つ。 */
export type ActionResult<R> = { ok: true; value: R } | { ok: false };

/**
 * 一覧を変える操作の走らせ方。act は、前の失敗の文を消してから run を行い、成否にかかわらず after（ふつうは一覧の
 * 読み直し）を呼ぶ。失敗したら describe(action, err) の文（元の誤りを分けて見せるなら FailureNotice）を error に出す。
 */
export function useAction<F extends string | FailureNotice>(
  describe: (action: string, err: unknown) => F,
  after: () => void,
) {
  const [error, setError] = useState<F>();
  const act = <R>(action: string, run: () => Promise<R>): Promise<ActionResult<R>> => {
    setError(undefined);
    return run().then(
      (value): ActionResult<R> => {
        after();
        return { ok: true, value };
      },
      (err: unknown): ActionResult<R> => {
        const failure = describe(action, err);
        setError(() => failure);
        after();
        return { ok: false };
      },
    );
  };
  return { error, act };
}
