import { Code, ConnectError } from "@connectrpc/connect";
import type { DetailedFunction } from "../../gen/ui/v1/ui_pb";
import { codeName } from "../submit/submit";

/** 指定できる深さの範囲（両端を含む）。ListDetailedFunctions が返す。 */
export interface DepthRange {
  min: number;
  max: number;
}

/**
 * 新しく指定するときに入れておく深さ。1 は変数そのものと1段先（ポインタの先の構造体のフィールドまで）なので、
 * 2 にするとフィールドのポインタの先まで見える。範囲の外なら範囲に収める。
 */
const preferredDepth = 2;

/** 新しく指定するときの既定の深さ。 */
export function defaultDepth(range: DepthRange): number {
  return Math.min(Math.max(preferredDepth, range.min), range.max);
}

/** 選べる深さを小さい順に返す。範囲が空なら空。 */
export function depthChoices(range: DepthRange): number[] {
  return range.max < range.min ? [] : Array.from({ length: range.max - range.min + 1 }, (_, i) => range.min + i);
}

/** 深さの意味の一言。 */
export function describeDepth(depth: number): string {
  return depth <= 1 ? "変数そのものと、その1段先まで" : `変数から ${depth} 段先まで`;
}

/** 深さの指定の説明（画面に1回出す）。 */
export const depthExplanation =
  "深さは、ポインタ、interface、文字列やスライスの中身を、何段先まで開いて記録するかです。それより先は、スナップショットかブレークポイントで開けます。";

/** 指定がいつ効くかの説明。 */
export const whenEffectiveNote =
  "指定や深さの変更は、次に記録を始めるとき（次の送信）から効きます。記録の途中のトレースと、記録済みのトレースは変わりません。";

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
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.FailedPrecondition]: "この起動のしかたでは、詳しく記録する関数を指定できません",
  [Code.InvalidArgument]: "指定が正しくありません",
  [Code.NotFound]: "見つかりません。すでに外したのかもしれません",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** 操作 action（例: 関数の指定）に失敗したときの文。 */
export function describeDetailedError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}
