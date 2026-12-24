import type { Timestamp } from "@bufbuild/protobuf/wkt";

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
  /** 止まり stop（stopKey の値）のコードを出していれば、元のコードに戻す。 */
  leave: (stop: string) => void;
}
