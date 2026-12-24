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

/**
 * 止まったところのコードを、横のパネルの外（読む画面の本文）に出す操作。shown は今出しているもの。leave は、止まり stop の
 * コードを出していれば、元のコードに戻す。
 */
export interface StopCodeControls {
  shown: StopCode | undefined;
  show: (code: StopCode) => void;
  leave: (stop: string) => void;
}
