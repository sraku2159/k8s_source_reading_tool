import { useEffect, useState } from "react";
import { useApi } from "../../api/ApiProvider";
import { describeSourceError } from "./source";
import { useSourceTrace } from "./sourceTrace";
import { decodeSourceTokens, type SourceTokenSpan } from "./sourceTokens";
import { plainNotice, type FailureNotice } from "../../api/failure";

/**
 * ファイルの語の種類を引いている状態。loaded の spans が空なら、色分けができない（gopls が語を返さない実装のとき）。
 * gopls は読み込みが終わるまで答えないので、loading のまま数分かかることがある。
 */
export type SourceTokensState =
  | { state: "loading" }
  | { state: "failed"; failure: FailureNotice }
  | { state: "loaded"; spans: readonly SourceTokenSpan[] };

/**
 * component の path（リポジトリからの相対パス、OpenSourceResponse.path）の語の種類を引く。edit は開いたバージョン
 * （OpenSourceResponse.edit）で、バージョンが替わったら引き直す。blocked は、開いたソースで
 * 色分けを使えない理由（whyNoNavigation）で、あれば引かずに理由を返す。
 */
export function useSourceTokens(component: string, path: string, edit: string, blocked?: string): SourceTokensState {
  const { sources } = useApi();
  const traceId = useSourceTrace();
  // 答えは、どの指定への答えかと組にして持つ。指定が替わったら、新しい答えが来るまで loading を返す。
  const key = `${traceId}\n${component}\n${path}\n${edit}`;
  const [result, setResult] = useState<{ key: string; state: SourceTokensState }>();
  useEffect(() => {
    if (blocked !== undefined) {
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
            state: { state: "failed", failure: describeSourceError("変数や関数の色分けの読み込み", err) },
          });
        }
      },
    );
    return () => controller.abort();
  }, [sources, component, path, traceId, key, blocked]);
  if (blocked !== undefined) {
    return { state: "failed", failure: plainNotice(blocked) };
  }
  return result?.key === key ? result.state : { state: "loading" };
}

/**
 * 色分けの状態を知らせる短い文。色が付いていれば undefined（知らせない）。読み込み中は、待てば変数や関数に色が
 * 付くことを伝える。
 */
export function sourceTokensNote(state: SourceTokensState): FailureNotice | undefined {
  switch (state.state) {
    case "loading":
      return plainNotice(
        "変数や関数の色分けを待っています。gopls が参照先のソースを読み込み終えるまで、数分かかることがあります。",
      );
    case "failed":
      return { ...state.failure, text: `変数や関数の色分けを出せません。${state.failure.text}` };
    case "loaded":
      return state.spans.length === 0 ? plainNotice("このファイルでは変数や関数を色分けできません。") : undefined;
  }
}
