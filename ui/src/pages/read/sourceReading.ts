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

/**
 * 開いた位置の並び。最後が今の位置。横のパネルの「定義」タブから「真ん中で開く」たびに足し、「前の位置に戻る」で
 * 最後を外す。空にはしない。
 */
export type LocationStack = readonly [SourceLocation, ...SourceLocation[]];

/** 最初の位置だけの並び。 */
export function startStack(first: SourceLocation): LocationStack {
  return [first];
}

/** 今の位置（並びの最後）。 */
export function currentLocation(stack: LocationStack): SourceLocation {
  return stack[stack.length - 1] ?? stack[0];
}

/** 位置 location を開いた並び。 */
export function pushLocation(stack: LocationStack, location: SourceLocation): LocationStack {
  return [...stack, location];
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

/** 見えている行の範囲（上から順）の、真ん中の行。1行も見えていなければ undefined。 */
export function middleLine(ranges: readonly Pick<LineSpan, "startLineNumber" | "endLineNumber">[]): number | undefined {
  const first = ranges.at(0);
  const last = ranges.at(-1);
  return first && last ? Math.round((first.startLineNumber + last.endLineNumber) / 2) : undefined;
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

/** 書き換えられるかどうかに合わせたエディタの設定。書き換えないときは、カーソルは置けて文字は打てない。 */
export function editorReadOnly(editable: boolean) {
  return { readOnly: !editable, domReadOnly: !editable } as const;
}

/**
 * 読む画面のソースの Monaco Editor の見せ方（モデルは呼ぶ側が渡す）。fontSize は文字の大きさ（px）、wrap は長い行を
 * 折り返すか、editable は書き換えられるか。Monaco の IStandaloneEditorConstructionOptions の一部と同じ形にしてあり、そのまま
 * editor.create に渡せる。
 */
export function sourceEditorOptions(
  path: string,
  fontFamily: string,
  fontSize: number,
  wrap: boolean,
  editable: boolean,
) {
  return {
    ...editorReadOnly(editable),
    ariaLabel: `${path} のソース`,
    automaticLayout: true,
    minimap: { enabled: false },
    // 行番号の左に、ブレークポイントを出す場所を空ける。
    glyphMargin: true,
    scrollBeyondLastLine: false,
    // 今の行の色と紛れないよう、カーソルの行は行番号のところだけに色を付ける。
    renderLineHighlight: "gutter",
    // 外側の関数や if の行を上に固定する表示（sticky scroll）は、その下の行を半分隠し、真ん中に出した今の行の
    // 前後を読みにくくするので使わない。
    stickyScroll: { enabled: false },
    // 折り返しは作るときから入れる。作ったあとで入れると、真ん中に出した今の行が折り返した分だけ下にずれる。
    wordWrap: wrap ? "on" : "off",
    // gopls の語の種類（semanticTokens.ts）で、変数や関数などに色を付ける。色はテーマの rules（editorTheme.ts）。
    "semanticHighlighting.enabled": true,
    fontFamily,
    fontSize,
  } as const;
}
