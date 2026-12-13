import { Code } from "@connectrpc/connect";
import type { DetailedFunction } from "../../gen/ui/v1/ui_pb";
import { failureMessage, type FailureReasons } from "../../api/failure";

/** スナップショットを取る回数のデフォルトと上限。ListDetailedFunctions が返す。 */
export interface CaptureLimits {
  /** 回数を指定していない関数（limit が 0）で、スナップショットを取る回数。 */
  defaultLimit: number;
  /** 指定できる回数の上限。下限は 1。 */
  maxLimit: number;
}

/** 選べる回数を小さい順に返す（1 から上限まで）。上限が 1 より小さければ空。 */
export function limitChoices(limits: CaptureLimits): number[] {
  return Array.from({ length: Math.max(limits.maxLimit, 0) }, (_, i) => i + 1);
}

/** 関数 f でスナップショットを取る回数。指定していなければ（0）デフォルトの回数。 */
export function effectiveLimit(f: Pick<DetailedFunction, "limit">, limits: CaptureLimits): number {
  return f.limit === 0 ? limits.defaultLimit : f.limit;
}

/** 回数の選択肢の文字。デフォルトの回数には「（デフォルト）」を付ける。 */
export function limitLabel(limit: number, limits: CaptureLimits): string {
  return limit === limits.defaultLimit ? `${limit}（デフォルト）` : `${limit}`;
}

/** スナップショットを取る回数の説明（画面に1回出す）。 */
export function limitExplanation(limits: CaptureLimits): string {
  return `指定した関数が呼ばれると、そのときのプロセスのスナップショットを取ります。1回の記録（1回の送信）で取るのは、関数ごとに、呼ばれた最初の N 回だけです。N は 1〜${limits.maxLimit} で選べて、デフォルトは ${limits.defaultLimit} です。`;
}

/** 指定がいつ効くかの説明。 */
export const whenEffectiveNote =
  "指定や回数の変更は、次に記録を始めるとき（次の送信）から効きます。記録の途中のトレースと、記録済みのトレースは変わりません。";

/** 詳しく記録する関数のページを、component と関数 fn が入った状態で開くリンク先。 */
export function detailedFunctionLink(component: string, fn: string): string {
  return `/detailed-functions?${new URLSearchParams({ component, function: fn }).toString()}`;
}

/** 詳しく記録する関数を見分けるキー（コンポーネントと関数）。 */
export function detailedKey(f: Pick<DetailedFunction, "component" | "function">): string {
  return `${f.component}\n${f.function}`;
}

export type ParsedFunction = { ok: true; function: string } | { ok: false; message: string };

/**
 * 入力した関数の名前を確かめる。前後の空白は除く。空、途中に空白がある、「ファイル:行」の形なら、直し方を返す。
 */
export function parseFunctionName(text: string): ParsedFunction {
  const name = text.trim();
  if (name === "") {
    return { ok: false, message: "関数の名前を入れてください" };
  }
  if (/\.go:\d+$/.test(name)) {
    return { ok: false, message: "「ファイル:行」ではなく、関数の名前を入れてください" };
  }
  if (/\s/.test(name)) {
    return { ok: false, message: "関数の名前に空白は入りません" };
  }
  return { ok: true, function: name };
}

/** 操作の誤りの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]: "この起動のしかたでは、詳しく記録する関数を指定できません",
  [Code.InvalidArgument]: "指定が正しくありません",
  [Code.NotFound]: "見つかりません。すでに外したのかもしれません",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** 操作 action（例: 関数の指定）に失敗したときの文。 */
export function describeDetailedError(action: string, err: unknown): string {
  return failureMessage(action, err, codeDescriptions);
}
