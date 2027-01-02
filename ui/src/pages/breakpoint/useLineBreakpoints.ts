import { useMemo, useState } from "react";
import type { FailureNotice } from "../../api/failure";
import type { OpenSourceResponse } from "../../gen/ui/v1/ui_pb";
import { lineMap } from "../source/lineMap";
import { splitLines } from "../source/source";
import { useBuiltContent } from "../source/useBuiltContent";
import {
  breakpointMarks,
  shiftedLines,
  toggleAction,
  withWorking,
  type BreakpointMark,
  type ShownFile,
} from "./lineBreakpoints";
import { useBreakpoints } from "./useBreakpoints";

/** 最後に押した行の結果。done は、したこと（failed は、失敗の文を failure に出す）。 */
export interface PressedLine {
  line: number;
  /** 最後のビルドの行。表示している行と同じなら undefined。 */
  builtLine: number | undefined;
  done: "working" | "placed" | "cleared" | "refused" | "failed";
  /** 置かなかった理由（refused のとき）。 */
  reason?: string;
}

/** コードの行番号の左のブレークポイントと、その操作。 */
export interface LineBreakpoints {
  component: string;
  marks: readonly BreakpointMark[];
  /** 表示している行 line に置く。もうあれば外す。 */
  toggle: (line: number) => void;
  /** 表示している行 line を押しても置かない理由。置けるか、もう置いてあれば undefined。 */
  refusal: (line: number) => string | undefined;
  /** 行番号の左から操作できないときの理由（最後にビルドしたソースか、置いたものの一覧を読めないとき）。 */
  blocked: FailureNotice | undefined;
  /** 最後にビルドしたソースか、置いたものの一覧を読み終えていないので、まだ操作できないか。 */
  loading: boolean;
  pressed: PressedLine | undefined;
  /** 最後に押した行の操作の失敗。 */
  failure: FailureNotice | undefined;
  /** 表示しているコードが、最後のビルドのソースと違うか。 */
  differs: boolean;
  /** 最後にビルドした作業ツリーに、コミットしていない変更があったか。 */
  dirty: boolean;
  /** component が、ブレークポイントで止まっているか（ほかのファイルで止まっているときも）。 */
  stopped: boolean;
  /** 表示している中身でビルドし直すと、指す行が変わるブレークポイントの行（最後のビルドの行）。 */
  shifted: readonly number[];
}

/**
 * 開いたファイル page を shown の中身で表示しているときの、行番号の左のブレークポイント。shown が最後のビルドのソースと違えば、
 * 同じ中身の行に対応させて置く（lineBreakpoints.ts）。
 */
export function useLineBreakpoints(component: string, page: OpenSourceResponse, shown: string): LineBreakpoints {
  const { list, stops, actionError, set, clear } = useBreakpoints();
  const built = useBuiltContent(component, page);
  const [pressed, setPressed] = useState<PressedLine>();
  const content = built.state === "loaded" ? built.content : undefined;
  const file = useMemo<ShownFile | undefined>(
    () =>
      content === undefined
        ? undefined
        : { component, path: page.path, built: splitLines(content), map: lineMap(content, shown) },
    [component, page.path, content, shown],
  );
  const breakpoints = list.state === "loaded" ? list.breakpoints : undefined;
  const stop = stops.get(component);
  const workingLine = pressed?.done === "working" ? pressed.line : undefined;
  const marks = useMemo(() => {
    const placed = file && breakpoints ? breakpointMarks(file, breakpoints, stop) : [];
    return workingLine === undefined ? placed : withWorking(placed, workingLine);
  }, [file, breakpoints, stop, workingLine]);
  const shifted = useMemo(() => (file && breakpoints ? shiftedLines(file, breakpoints) : []), [file, breakpoints]);

  const actionAt = (shownFile: ShownFile, line: number) =>
    toggleAction(shownFile, marks, line, splitLines(shown)[line - 1] ?? "");
  const refusal = (line: number) => {
    const action = file ? actionAt(file, line) : undefined;
    return action?.type === "refuse" ? action.reason : undefined;
  };

  const toggle = (line: number) => {
    // 操作の途中にもう一度押しても、二重に置かない。
    if (!file || !breakpoints || pressed?.done === "working") {
      return;
    }
    const action = actionAt(file, line);
    const at = (builtLine: number | undefined) => (builtLine === line ? undefined : builtLine);
    const run = (builtLine: number | undefined, done: "placed" | "cleared", operation: Promise<boolean>) => {
      setPressed({ line, builtLine: at(builtLine), done: "working" });
      void operation.then((ok) => setPressed({ line, builtLine: at(builtLine), done: ok ? done : "failed" }));
    };
    switch (action.type) {
      case "refuse":
        setPressed({ line, builtLine: undefined, done: "refused", reason: action.reason });
        return;
      case "place":
        run(action.builtLine, "placed", set(component, action.location, `${line} 行目にブレークポイントを置くこと`));
        return;
      case "clear":
        run(
          file.map.backward(line),
          "cleared",
          Promise.all(action.ids.map((id) => clear(id, `${line} 行目のブレークポイントを外すこと`))).then((oks) =>
            oks.every(Boolean),
          ),
        );
    }
  };

  return {
    component,
    marks,
    toggle,
    refusal,
    blocked: [built, list].find((v) => v.state === "failed")?.failure,
    loading: !file || !breakpoints,
    pressed,
    failure: pressed?.done === "failed" ? actionError : undefined,
    differs: file !== undefined && !file.map.same,
    dirty: built.state === "loaded" && built.dirty,
    stopped: stop !== undefined,
    shifted,
  };
}
