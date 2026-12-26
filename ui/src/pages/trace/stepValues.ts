import { Code, ConnectError } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import { ObservedPoint, ValueDoubt, type FrameValues, type Value } from "../../gen/common/v1/common_pb";
import type { StepValues } from "../../gen/trace/v1/trace_pb";

/**
 * ステップの値の読み込みの状態。none は値が記録されていないステップ（GetStepValues が not_found を返した）、
 * recording は記録の途中（値は記録が終わってから読む）。
 */
export type StepValuesState =
  | { state: "loading" }
  | { state: "recording" }
  | { state: "none" }
  | { state: "failed"; failure: FailureNotice }
  | { state: "loaded"; values: StepValues };

/**
 * 関数の流れの depth（いちばん外の呼び出し元が 0）を、スタックの添え字（先頭が観測した関数）にする。
 * StepValues.frames はスタックと同じ順に並ぶ（domain.StepValues）。
 */
export function stackIndex(depth: number, stackLength: number): number {
  return stackLength - 1 - depth;
}

/** 記録した値を観測した場所ごとの、出していない変数の案内。観測した場所が分からない値には案内がない。 */
const omissionNotes: Readonly<Partial<Record<ObservedPoint, string>>> = {
  [ObservedPoint.ENTRY]:
    "関数の入口で記録した値です。ローカル変数と名前のある戻り値には、まだ値がないので出していません。",
  [ObservedPoint.LINE]:
    "この行に来たときに記録した値です。この行と、この行より後で宣言する変数には、まだ値がないので出していません。",
  [ObservedPoint.RETURN]:
    "関数から戻るときに記録した値です。戻る行より後で宣言する変数には、まだ値がないので出していません。",
};

const unknownNote =
  "まだ値がない変数は出さないようにしていますが、このフレームには確かめられない変数があるので、「代入前の可能性」と付けて出しています。";

/** フレームの変数のうち、まだ値がないので出していないものの案内。なければ undefined。 */
export function omissionNote({
  point,
  args,
  locals,
}: Pick<FrameValues, "point" | "args" | "locals">): string | undefined {
  const unknown = [...args, ...locals].some((v) => v.doubt === ValueDoubt.NO_SOURCE);
  return unknown ? unknownNote : omissionNotes[point];
}

/** フレームに、出す変数か、まだ値がないので出していない変数の案内（omissionNote）があるか。 */
export function hasFrameContent(frame: FrameValues): boolean {
  return frame.args.length + frame.locals.length > 0 || omissionNote(frame) !== undefined;
}

/** スタックの添え字 index のフレームの値。出すもの（hasFrameContent）のないフレームは undefined。 */
export function frameValuesAt(values: Pick<StepValues, "frames">, index: number): FrameValues | undefined {
  const frame = values.frames[index];
  return frame && hasFrameContent(frame) ? frame : undefined;
}

/**
 * 値の型の表示。interface の値は、Delve と同じく、interface の型のかっこの中に入っている値の型を書く
 * （例: `io.Reader(*os.File)`、`interface {}(*apps.Deployment)`）。入っている値の型がない（nil の interface など）
 * か宣言の型と同じなら、宣言の型だけを出す。
 */
export function describeValueType(value: Pick<Value, "type" | "concreteType">): string {
  if (value.concreteType === "" || value.concreteType === value.type) {
    return value.type;
  }
  return value.type === "" ? value.concreteType : `${value.type}(${value.concreteType})`;
}

/**
 * まだ読んでいない中身がある値か。ポインタの先などは、記録のときに開ききれなかったら ref だけを持つ（domain.Value.Ref）。
 * 開いた子の値があるなら、そちらを出す。
 */
export function hasUnreadContent(value: Pick<Value, "ref" | "children" | "unreadable">): boolean {
  return value.ref !== "" && value.children.length === 0 && value.unreadable === "";
}

/** GetStepValues の失敗を状態にする。not_found は、そのステップに値が記録されていないことを表す。 */
export function stepValuesErrorState(err: unknown): StepValuesState {
  const e = ConnectError.from(err);
  if (e.code === Code.NotFound) {
    return { state: "none" };
  }
  return { state: "failed", failure: failureNotice("変数の取得", e) };
}
