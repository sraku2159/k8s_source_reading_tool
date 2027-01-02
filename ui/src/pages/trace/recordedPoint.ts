import { shortFunction } from "../../api/functionName";
import { ObservedPoint } from "../../gen/common/v1/common_pb";
import type { Step } from "../../gen/trace/v1/trace_pb";
import { extractedRows } from "./extractedRows";
import type { StepValuesState } from "./stepValues";

/** スタックのフレームのコードで、色の付いた行が何を表すかの説明。 */
export interface LineMeaning {
  /** どこを記録したかの1文。 */
  title: string;
  /** 色の付いた行の読み方と、そこで記録した理由。 */
  detail: string;
}

/** 関数のどこを記録したかごとの説明。UNSPECIFIED は、記録に残っていないとき。 */
const meanings: Readonly<Record<ObservedPoint, LineMeaning>> = {
  [ObservedPoint.ENTRY]: {
    title: "関数に入ったところを記録しました。",
    detail:
      "背景に色の付いた行は、この関数の宣言です。中の処理はまだ動いていませんが、引数の値は決まっているので、ここで読めます。",
  },
  [ObservedPoint.LINE]: {
    title: "関数の途中の行に来たところを記録しました。",
    detail:
      "背景に色の付いた行が、その行です。この行はまだ実行していません。処理がここまで進んだことと、前の行までに決まった変数の値が分かります。",
  },
  [ObservedPoint.RETURN]: {
    title: "関数から戻るところを記録しました。",
    detail:
      "背景に色の付いた行は、関数の処理を終えた return の行です。return を書いていない関数では、最後の } の行になります。処理の結果は関数が終わるまで決まらないので、ここで読みます。",
  },
  [ObservedPoint.UNSPECIFIED]: {
    title: "背景に色の付いた行は、記録したときに処理が来ていた行です。",
    detail:
      "関数に入ったところ、途中、戻るところのどれを記録したかは、このトレースに残っていないので分かりません。新しく記録したトレースでは、ここに出ます。",
  },
};

/** 観測した関数の引数や変数ではない値。requester はほかの関数で読み、parentGoroutine は goroutine の情報から読む。 */
const notFromFunction: ReadonlySet<string> = new Set(["requester", "parentGoroutine"]);

/** ステップで、観測した関数の引数や変数から読んだ値の名前。 */
function readValueNames(step: Pick<Step, "extracted">): string[] {
  return extractedRows(step.extracted)
    .filter((row) => row.value !== undefined && !notFromFunction.has(row.name))
    .map((row) => row.label ?? row.name);
}

/** 記録した値の読み込みの状態から分かる、関数のどこを記録したか。まだ分からないときと、読めなかったときは undefined。 */
function recordedPoint(values: StepValuesState): ObservedPoint | undefined {
  switch (values.state) {
    case "loaded":
      return values.values.frames[0]?.point ?? ObservedPoint.UNSPECIFIED;
    case "none":
      return ObservedPoint.UNSPECIFIED;
    case "loading":
    case "recording":
    case "failed":
      return undefined;
  }
}

/**
 * スタックの index 番目のフレーム（0 が観測した関数）のコードで、色の付いた行が何を表すか。呼び出し元のフレームでは、1つ内側の関数を
 * 呼んでいる行。観測した関数では、記録した値に残っている位置（FrameValues.point）から決める。観測する箇所の今の定義からは決めない。
 * 記録したあとで定義が変わると、違う説明になるため。まだ読んでいないときと、読めなかったときは undefined。
 */
export function lineMeaning(
  step: Pick<Step, "stack" | "extracted">,
  index: number,
  values: StepValuesState,
): LineMeaning | undefined {
  if (index > 0) {
    const inner = shortFunction(step.stack[index - 1]?.function ?? "") || "名前の分からない関数";
    return {
      title: `背景に色の付いた行で、${inner} を呼んでいます。`,
      detail: "記録したのは、呼んだ先の処理です。この関数の続きの行は、記録したときにはまだ動いていません。",
    };
  }
  const point = recordedPoint(values);
  if (point === undefined) {
    return undefined;
  }
  const meaning = meanings[point] ?? meanings[ObservedPoint.UNSPECIFIED];
  const names = readValueNames(step);
  return names.length === 0 ? meaning : { ...meaning, detail: `${meaning.detail}読んだ値: ${names.join("、")}。` };
}
