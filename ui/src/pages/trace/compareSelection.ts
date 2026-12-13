import type { TraceSummary } from "../../gen/ui/v1/ui_pb";

/** 比べるトレースの数。 */
export const compareCount = 2;

/** URL の検索の項目の名前。比べる2つのトレースの ID（a が前、b が後）。 */
export const compareParamA = "a";
export const compareParamB = "b";

/** 2つのトレースを比べるページの URL。 */
export function traceCompareUrl(a: string, b: string): string {
  return `/traces/compare?${new URLSearchParams({ [compareParamA]: a, [compareParamB]: b }).toString()}`;
}

/** URL の検索の項目から、比べる2つのトレースの ID を返す。どちらかがなければ undefined。 */
export function compareIds(params: URLSearchParams): { a: string; b: string } | undefined {
  const a = params.get(compareParamA) ?? "";
  const b = params.get(compareParamB) ?? "";
  return a && b ? { a, b } : undefined;
}

/**
 * 一覧で比べるトレースを選ぶ。選んだ ID を外すか、まだ compareCount 個に満たなければ足した、新しい配列を返す。
 * すでに compareCount 個選んでいれば、足さずにそのまま返す（どれを外すかは利用者が決める）。
 */
export function toggleSelection(selected: readonly string[], id: string): string[] {
  if (selected.includes(id)) {
    return selected.filter((s) => s !== id);
  }
  return selected.length < compareCount ? [...selected, id] : [...selected];
}

/**
 * 選んだ2つを、送信した時刻の前のものを a、後のものを b にして返す。前と後を比べることが多い（設定値や参照先を
 * 変える前と後）ため。traces は一覧に出した順（新しいものから）。2つ選んでいなければ undefined。
 */
export function comparePair(
  selected: readonly string[],
  traces: readonly TraceSummary[],
): { a: string; b: string } | undefined {
  if (selected.length !== compareCount) {
    return undefined;
  }
  const position = (id: string) => traces.findIndex((t) => t.id === id);
  const [newer, older] = selected.toSorted((x, y) => position(x) - position(y));
  return newer !== undefined && older !== undefined ? { a: older, b: newer } : undefined;
}
