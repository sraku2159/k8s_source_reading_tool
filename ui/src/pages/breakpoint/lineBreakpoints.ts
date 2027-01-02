// コードの行番号の左に出すブレークポイントの計算（画面を持たない部分）。
import { create } from "@bufbuild/protobuf";
import {
  BreakpointLocationSchema,
  type Breakpoint,
  type BreakpointLocation,
  type BreakpointStopped,
} from "../../gen/ui/v1/ui_pb";
import { functionLine } from "../source/functionLine";
import type { LineMap } from "../source/lineMap";
import { breakpointStateView, overlapNotice } from "./breakpoints";

/*
 * ブレークポイントの行は、コンポーネントを最後にビルドしたソースの行（動いているバイナリの行）で、表示しているコードの行とは
 * 限らない。前のトレースを記録したときのソースや、まだビルドしていない書き換えを表示していると、ずれる。ここでは、2つの行を
 * LineMap（最後のビルドの行 → 表示している行）で対応させ、表示している行を line、最後のビルドの行を builtLine と呼ぶ。
 */

/**
 * 行番号の左に出す形の種類。stopped は今そこで止まっている、set は置いた、no-stop は置いたが観測する箇所と重なって止まらない、
 * pending はコンポーネントが動いていないのでまだ置いていない、failed は置けなかった、working は置いているか外している途中。
 */
export type BreakpointMarkKind = "stopped" | "set" | "no-stop" | "pending" | "failed" | "working";

/** 置いたブレークポイントの種類。 */
type PlacedKind = Exclude<BreakpointMarkKind, "working">;

/** 1つの行のブレークポイント。同じ行にいくつも置いていれば、まとめて1つにする。 */
export interface BreakpointMark {
  line: number;
  builtLine: number;
  kind: BreakpointMarkKind;
  ids: readonly string[];
  /** 状態の説明（文の終わりの「。」は付けない）。 */
  text: string;
}

/** 置いたブレークポイントの BreakpointMark。 */
type PlacedMark = BreakpointMark & { kind: PlacedKind };

/** 1つの行にいくつもあるとき、先に出す順。 */
const kindOrder: readonly PlacedKind[] = ["stopped", "set", "no-stop", "pending", "failed"];

/** 表示しているファイル。built は最後のビルドのソースでの、このファイルの行。 */
export interface ShownFile {
  component: string;
  /** リポジトリからの相対パス。 */
  path: string;
  built: readonly string[];
  /** 最後のビルドの行から、表示している行への対応。 */
  map: LineMap;
}

/** ブレークポイントのファイル file（相対パスか、ビルドするコンテナの中の絶対パス）が、path のファイルか。 */
function isSameFile(file: string, path: string): boolean {
  return file === path || (file.startsWith("/") && file.endsWith(`/${path}`));
}

/** location がこのファイルで止まる行（最後のビルドの行）。ほかのファイルなら undefined。 */
function builtLineOf({ path, built }: ShownFile, location: BreakpointLocation | undefined): number | undefined {
  if (!location) {
    return undefined;
  }
  if (location.file === "") {
    return functionLine(built, path, location.function);
  }
  return isSameFile(location.file, path) ? Number(location.line) : undefined;
}

function markKind(bp: Breakpoint, stop: BreakpointStopped | undefined): PlacedKind {
  if (stop?.breakpointId === bp.id) {
    return "stopped";
  }
  switch (bp.state) {
    case "pending":
    case "failed":
      return bp.state;
    default:
      return bp.overlaps.length > 0 ? "no-stop" : "set";
  }
}

function markText(bp: Breakpoint, kind: PlacedKind): string {
  switch (kind) {
    case "stopped":
      return `${bp.component} が、ここで止まっています。スタックと値は、「ブレークポイント」のタブかページで見られます。外したあと、${bp.component} にほかのブレークポイントがなければ、実行を再開します`;
    case "set":
      return bp.location?.file === ""
        ? `関数の名前で置いたブレークポイントがあります。呼ばれると ${bp.component} が止まります`
        : `ブレークポイントがあります。処理がここを通ると ${bp.component} が止まります`;
    case "no-stop":
      return overlapNotice(bp) ?? "";
    case "pending":
      return breakpointStateView(bp)?.detail ?? "";
    case "failed":
      return `${breakpointStateView(bp)?.detail ?? ""}。元のエラーは、置いたブレークポイントの一覧で見られます`;
  }
}

/**
 * 表示しているファイル file にあるブレークポイントを、表示している行の順に返す。stop は、コンポーネントが今止まっているところ。
 * 表示しているコードに対応する行がないもの（書き換えた行など）は含めない。
 */
export function breakpointMarks(
  file: ShownFile,
  breakpoints: readonly Breakpoint[],
  stop: BreakpointStopped | undefined,
): BreakpointMark[] {
  const byLine = new Map<number, PlacedMark>();
  for (const bp of breakpoints) {
    const builtLine = bp.component === file.component ? builtLineOf(file, bp.location) : undefined;
    const line = builtLine === undefined ? undefined : file.map.forward(builtLine);
    if (builtLine === undefined || line === undefined) {
      continue;
    }
    const kind = markKind(bp, stop);
    const mark = { line, builtLine, kind, ids: [bp.id], text: markText(bp, kind) };
    const other = byLine.get(line);
    byLine.set(line, other ? mergeMarks(other, mark) : mark);
  }
  return [...byLine.values()].sort((a, b) => a.line - b.line);
}

/** 同じ行の2つをまとめる。形と説明は、先に出すほう（kindOrder）のものにする。 */
function mergeMarks(a: PlacedMark, b: PlacedMark): PlacedMark {
  const shown = kindOrder.indexOf(b.kind) < kindOrder.indexOf(a.kind) ? b : a;
  return { ...shown, ids: [...a.ids, ...b.ids] };
}

/** marks の行 line を、置いているか外している途中にしたもの。 */
export function withWorking(marks: readonly BreakpointMark[], line: number): BreakpointMark[] {
  const working: BreakpointMark = { line, builtLine: line, kind: "working", ids: [], text: "操作の応答を待っています" };
  return [...marks.filter((m) => m.line !== line), working];
}

/** 空行か、行の頭からのコメントだけの行か。命令がないので、ブレークポイントを置けない。ほかの行は、置くときにバイナリで分かる。 */
function hasNoCode(text: string): boolean {
  const t = text.trim();
  return t === "" || t.startsWith("//");
}

/** 表示している行を押したときにすること。refuse は、置かずに理由を出すこと。 */
export type ToggleAction =
  | { type: "clear"; ids: readonly string[] }
  | { type: "place"; builtLine: number; location: BreakpointLocation }
  | { type: "refuse"; reason: string };

/**
 * 表示している行 line（中身は text）を押したときにすることを決める。ブレークポイントがあれば外し、なければ、対応する最後の
 * ビルドの行に置く。
 */
export function toggleAction(
  file: ShownFile,
  marks: readonly BreakpointMark[],
  line: number,
  text: string,
): ToggleAction {
  const mark = marks.find((m) => m.line === line);
  if (mark) {
    return { type: "clear", ids: mark.ids };
  }
  if (hasNoCode(text)) {
    return {
      type: "refuse",
      reason: "空行とコメントの行には、ブレークポイントを置けません。処理を書いた行を選んでください。",
    };
  }
  const builtLine = file.map.backward(line);
  if (builtLine === undefined) {
    return {
      type: "refuse",
      reason: `最後にビルドした ${file.component} のソースの同じ関数に、この行と同じ中身の行が見つからないので、ブレークポイントを置けません。この行を書き換えたのなら、ビルドし直したあとに置けます。`,
    };
  }
  return {
    type: "place",
    builtLine,
    location: create(BreakpointLocationSchema, { file: file.path, line: BigInt(builtLine) }),
  };
}

/**
 * 表示している中身でビルドし直すと、指す行が変わるブレークポイントの行（最後のビルドの行）。ブレークポイントは行番号で
 * 覚えていて、ビルドし直したあとも同じ番号に置き直すため。関数の名前で置いたものは変わらないので含めない。
 */
export function shiftedLines(file: ShownFile, breakpoints: readonly Breakpoint[]): number[] {
  const lines = breakpoints
    .filter((bp) => bp.component === file.component && bp.location?.file !== "")
    .map((bp) => builtLineOf(file, bp.location))
    .filter((line) => line !== undefined)
    .filter((line) => isShifted(file, line));
  return [...new Set(lines)].sort((a, b) => a - b);
}

/**
 * 最後のビルドの行 line の番号が、表示している中身では別の行を指すか。同じ中身の行がなければ、前後の同じ中身の行のどちらかの
 * 番号が変わったかで決める（どちらも同じ番号なら、その行の中身だけを書き換えている）。
 */
function isShifted({ built, map }: ShownFile, line: number): boolean {
  const shown = map.forward(line);
  if (shown !== undefined) {
    return shown !== line;
  }
  const nearest = (step: 1 | -1): number | undefined => {
    let n = line + step;
    while (n >= 1 && n <= built.length && map.forward(n) === undefined) {
      n += step;
    }
    return n >= 1 && n <= built.length ? n : undefined;
  };
  return [nearest(-1), nearest(1)].some((n) => n !== undefined && map.forward(n) !== n);
}
