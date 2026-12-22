import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { describeSourceError } from "./source";
import { removedSourceNote, useSourceTrace } from "./sourceTrace";
import { decodeSourceTokens, type SourceTokenSpan } from "./sourceTokens";

/**
 * ファイルの語の種類を引いている状態。loaded の spans が空なら、色分けができない（gopls が語を返さない実装のとき）。
 * gopls は読み込みが終わるまで答えないので、loading のまま数分かかることがある。
 */
export type SourceTokensState =
  { state: "loading" } | { state: "failed"; message: string } | { state: "loaded"; spans: readonly SourceTokenSpan[] };

/**
 * component の path（リポジトリからの相対パス、OpenSourceResponse.path）の語の種類を引く。edit は開いた版
 * （OpenSourceResponse.edit）で、版が替わったら引き直す。removed は、取り出したソースが消されていること
 * （TraceSource.removed）で、そのときは gopls に聞けないので引かない。
 */
export function useSourceTokens(component: string, path: string, edit: string, removed = false): SourceTokensState {
  const { sources } = useApi();
  const traceId = useSourceTrace();
  // 答えは、どの指定への答えかと組にして持つ。指定が替わったら、新しい答えが来るまで loading を返す。
  const key = `${traceId}\n${component}\n${path}\n${edit}`;
  const [result, setResult] = useState<{ key: string; state: SourceTokensState }>();
  useEffect(() => {
    if (removed) {
      return;
    }
    const controller = new AbortController();
    sources.getSourceTokens({ component, path, traceId }, { signal: controller.signal }).then(
      (res) => {
        if (!controller.signal.aborted) {
          setResult({ key, state: { state: "loaded", spans: decodeSourceTokens(res.data) } });
        }
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setResult({
            key,
            state: { state: "failed", message: describeSourceError("変数や関数の色分けの読み込み", err) },
          });
        }
      },
    );
    return () => controller.abort();
  }, [sources, component, path, traceId, key, removed]);
  if (removed) {
    return { state: "failed", message: removedSourceNote };
  }
  return result?.key === key ? result.state : { state: "loading" };
}

/**
 * 色分けの状態を知らせる短い文。色が付いていれば undefined（知らせない）。読み込み中は、待てば変数や関数に色が
 * 付くことを伝える。
 */
export function sourceTokensNote(state: SourceTokensState): string | undefined {
  switch (state.state) {
    case "loading":
      return "変数や関数の色分けを待っています。gopls が参照先のソースを読み込み終えるまで、数分かかることがあります。";
    case "failed":
      return `変数や関数の色分けを出せません。${state.message}`;
    case "loaded":
      return state.spans.length === 0 ? "このファイルでは変数や関数を色分けできません。" : undefined;
  }
}
