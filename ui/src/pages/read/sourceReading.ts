import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { byteColumn, identifierPattern } from "../source/source";
import type { SourceSelection } from "../source/useSourceNavigation";

/*
 * 読む画面の真ん中のソース（ReadSource と MonacoSourceView）の計算。React と Monaco に依存しない純粋な関数だけを置く。
 */

/** 開いている位置。file はフレームのファイル（ビルドするコンテナの中の絶対パスでもよい）か、リポジトリからの相対パス。 */
export interface SourceLocation {
  file: string;
  line: number;
}

/** 開いた位置の並び。最後が今の位置。定義や実装を開くたびに足し、「前の位置に戻る」で最後を外す。空にはしない。 */
export type LocationStack = readonly [SourceLocation, ...SourceLocation[]];

/** 最初の位置だけの並び。 */
export function startStack(first: SourceLocation): LocationStack {
  return [first];
}

/** 今の位置（並びの最後）。 */
export function currentLocation(stack: LocationStack): SourceLocation {
  return stack[stack.length - 1] ?? stack[0];
}

/** 定義や実装の位置 link を開いた並び。 */
export function pushLink(stack: LocationStack, link: SourceLink): LocationStack {
  return [...stack, { file: link.position?.path ?? "", line: Number(link.position?.line ?? 1n) }];
}

/** 前の位置に戻れるか（並びに2つ以上あるか）。 */
export function canGoBack(stack: LocationStack): boolean {
  return stack.length > 1;
}

/** 前の位置に戻った並び。最初の位置しかなければ、そのまま返す。 */
export function popLocation(stack: LocationStack): LocationStack {
  const [first, ...rest] = stack;
  return [first, ...rest.slice(0, -1)];
}

/**
 * 行 text の、Monaco の列 column（1 から、UTF-16 の位置で数える）にある識別子。カーソルが識別子の中か、すぐ後ろに
 * あるときにその識別子を返す（Monaco の getWordAtPosition と同じ）。返す column は、API の位置の決まりに合わせて、
 * 識別子の頭の、行の頭からのバイトの位置（UTF-8、1 から）にする。識別子でなければ undefined。
 */
export function identifierAt(text: string, line: number, column: number): SourceSelection | undefined {
  const index = column - 1;
  for (const m of text.matchAll(identifierPattern)) {
    if (m.index > index) {
      return undefined;
    }
    if (index <= m.index + m[0].length) {
      return { line, column: byteColumn(text, m.index), name: m[0] };
    }
  }
  return undefined;
}

/** マウスのボタンと押していたキー。Monaco のマウスの出来事から、使う分だけを取り出したもの。 */
export interface ClickModifiers {
  leftButton: boolean;
  metaKey: boolean;
  ctrlKey: boolean;
}

/** 定義へ飛ぶクリックか。左のボタンを、Cmd（Mac）か Ctrl を押しながら押したとき。 */
export function isDefinitionClick(click: ClickModifiers): boolean {
  return click.leftButton && (click.metaKey || click.ctrlKey);
}

/** Monaco の範囲（行と列はどちらも 1 から）。 */
export interface LineSpan {
  startLineNumber: number;
  startColumn: number;
  endLineNumber: number;
  endColumn: number;
}

/** 今の行の範囲。行全体に色を付けるので、列は 1 にする。行番号は 1 から lineCount に収める。 */
export function currentLineSpan(line: number, lineCount: number): LineSpan {
  const n = Math.min(Math.max(line, 1), Math.max(lineCount, 1));
  return { startLineNumber: n, startColumn: 1, endLineNumber: n, endColumn: 1 };
}

/** Monaco のエディタの言語。.go のファイルは Go の色付けにし、ほかは色を付けない。 */
export function editorLanguage(path: string): "go" | "plaintext" {
  return path.endsWith(".go") ? "go" : "plaintext";
}

/** 長い行を折り返すかを覚える localStorage のキー。 */
export const wrapStorageKey = "kaidoku.read.wrapLongLines";

/** 覚えた文字列を、折り返すかどうかにする。覚えていなければ折り返さない。 */
export function parseWrap(stored: string | null): boolean {
  return stored === "on";
}

/** 折り返すかどうかを、覚える文字列にする。 */
export function formatWrap(wrap: boolean): string {
  return wrap ? "on" : "off";
}

/** 読み書きに使う保存先（localStorage の一部）。 */
export type WrapStorage = Pick<Storage, "getItem" | "setItem">;

/** 保存先から、長い行を折り返すかを読む。保存先がないか読めないときは、折り返さない。 */
export function loadWrap(storage: WrapStorage | undefined): boolean {
  try {
    return parseWrap(storage?.getItem(wrapStorageKey) ?? null);
  } catch {
    return false;
  }
}

/** 保存先に、長い行を折り返すかを書く。書けないとき（容量の上限やブラウザの設定）は、覚えずに続ける。 */
export function saveWrap(storage: WrapStorage | undefined, wrap: boolean): void {
  try {
    storage?.setItem(wrapStorageKey, formatWrap(wrap));
  } catch {
    // 覚えられなくても、今の画面の折り返しは切り替わるので、何もしない。
  }
}

/** 2つの選んだ識別子が同じ位置か。どちらかがなければ違うとする。 */
export function sameSelection(a: SourceSelection | undefined, b: SourceSelection | undefined): boolean {
  return a !== undefined && b !== undefined && a.line === b.line && a.column === b.column;
}
