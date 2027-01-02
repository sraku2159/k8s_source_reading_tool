import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { framePlace } from "../../api/sourceFile";
import type { Frame } from "../../gen/common/v1/common_pb";

/** 止まったところのスタックで選んだ関数の、コードの位置。 */
export interface StopCode {
  /** 止まりのキー（breakpoints.ts の stopKey）。 */
  stop: string;
  component: string;
  /** 止まった時刻。 */
  time: Timestamp | undefined;
  /** スタックのフレームの番号と、その関数の完全な名前。 */
  frame: number;
  function: string;
  file: string;
  line: number;
}

/** 止まったところのコードを、横のパネルの外（読む画面の本文）に出す操作。 */
export interface StopCodeControls {
  /** 今本文に出している止まり。frame は、本文がそのフレームの位置のとき。定義をたどって離れていれば undefined。 */
  shown: { stop: string; frame: number | undefined } | undefined;
  show: (code: StopCode) => void;
  /** 止まり stop（stopKey の値）が動き出した。そのコードを出していれば、元のコードに戻す。 */
  leave: (stop: string) => void;
  /** 止まり stop で、ソースのない関数を選んだ。そのコードを出していれば元のコードに戻し、ほかの止まりも自動では出さない。 */
  close: (stop: string) => void;
  /** スタックを読み終えたら、止まった行のコードを自動で出す止まり（stopKey の値）。 */
  opening: string | undefined;
  /** opening のコードを出せなかった（スタックを読めない、先に動き出した、ソースのある関数がない）。 */
  openFailed: () => void;
}

/** 止まった行のあるフレームの番号。コンパイラが作った関数などでソースがなければ、ソースのある一番近い呼び出し元にする。 */
export function stoppedFrame(frames: readonly Pick<Frame, "file">[]): number | undefined {
  const i = frames.findIndex((f) => framePlace(f) === "file");
  return i < 0 ? undefined : i;
}
