import { Code, ConnectError } from "@connectrpc/connect";
import { failureMessage } from "../../api/failure";
import type { FrameValues, Value } from "../../gen/common/v1/common_pb";
import type { StepValues } from "../../gen/trace/v1/trace_pb";

/**
 * ステップの値の読み込みの状態。none は値が記録されていないステップ（GetStepValues が not_found を返した）、
 * recording は記録の途中（値は記録が終わってから読む）。
 */
export type StepValuesState =
  | { state: "loading" }
  | { state: "recording" }
  | { state: "none" }
  | { state: "failed"; message: string }
  | { state: "loaded"; values: StepValues };

/**
 * 関数の流れの深さ（いちばん外の呼び出し元が 0）を、スタックの添え字（先頭が観測した関数）にする。
 * StepValues.frames はスタックと同じ順に並ぶ（domain.StepValues）。
 */
export function stackIndex(depth: number, stackLength: number): number {
  return stackLength - 1 - depth;
}

/** スタックの添え字 index のフレームの値。値がない（引数もローカル変数もない）フレームは undefined。 */
export function frameValuesAt(values: StepValues, index: number): FrameValues | undefined {
  const frame = values.frames[index];
  return frame && frame.args.length + frame.locals.length > 0 ? frame : undefined;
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

/** 値の1行の表示。読めなかった値は理由を出す。 */
export function describeValueText(value: Pick<Value, "text" | "unreadable">): string {
  return value.unreadable === "" ? value.text : `読めませんでした（${value.unreadable}）`;
}

/**
 * まだ読んでいない中身がある値か。ポインタの先などは、記録のときに開ききれなかったら ref だけを持つ（domain.Value.Ref）。
 * 開いた子の値があるなら、そちらを出す。
 */
export function hasUnreadContent(value: Pick<Value, "ref" | "children" | "unreadable">): boolean {
  return value.ref !== "" && value.children.length === 0 && value.unreadable === "";
}

/**
 * 記録した値で、記録した深さより先にある中身の知らせ。記録した値は記録のあとからは読めないので、
 * スナップショットかブレークポイントで開くよう伝える（docs/requirements.md の「詳しく記録する関数」）。
 */
export const beyondRecordedDepthNote =
  "（記録したときには中身を読んでいません。スナップショットかブレークポイントで開けます）";

/** 値の木を開けるか（子の値があるか）。 */
export function hasChildren(value: Pick<Value, "children">): boolean {
  return value.children.length > 0;
}

/** GetStepValues の失敗を状態にする。not_found は、そのステップに値が記録されていないことを表す。 */
export function stepValuesErrorState(err: unknown): StepValuesState {
  const e = ConnectError.from(err);
  if (e.code === Code.NotFound) {
    return { state: "none" };
  }
  return { state: "failed", message: failureMessage("値の取得", e) };
}
