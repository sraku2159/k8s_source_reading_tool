import { SourceTokenKind } from "../../gen/ui/v1/ui_pb";
import { syntaxKinds, type SyntaxKind } from "../../ui/syntax";
import { tokenize, type SourceToken } from "./source";

/*
 * ソースの語の種類（GetSourceTokens の答え）を、画面で色を付ける形にする純粋な関数
 * （docs/decisions/0034-source-token-colors.md）。React と Monaco に依存しない。
 */

/** 1つの語の範囲と種類。行と列は 1 から数え、列と長さはバイトで数える（API の位置の決まり）。 */
export type SourceTokenSpan = { line: number; column: number; length: number; kind: SyntaxKind };

/** proto の語の種類ごとの、色の種類。 */
const syntaxKindOf: Readonly<Record<SourceTokenKind, SyntaxKind | undefined>> = {
  [SourceTokenKind.UNSPECIFIED]: undefined,
  [SourceTokenKind.KEYWORD]: "keyword",
  [SourceTokenKind.COMMENT]: "comment",
  [SourceTokenKind.STRING]: "string",
  [SourceTokenKind.NUMBER]: "number",
  [SourceTokenKind.PACKAGE]: "package",
  [SourceTokenKind.TYPE]: "type",
  [SourceTokenKind.TYPE_PARAMETER]: "typeParameter",
  [SourceTokenKind.PARAMETER]: "parameter",
  [SourceTokenKind.LOCAL_VARIABLE]: "localVariable",
  [SourceTokenKind.PACKAGE_VARIABLE]: "packageVariable",
  [SourceTokenKind.CONSTANT]: "constant",
  [SourceTokenKind.FIELD]: "field",
  [SourceTokenKind.FUNCTION]: "function",
  [SourceTokenKind.METHOD]: "method",
  [SourceTokenKind.LABEL]: "label",
};

/**
 * GetSourceTokensResponse.data（語ごとに、行、列、長さ、種類の4つの数）を、語の並びにする。知らない種類の語と、
 * 途中で切れた最後の語は落とす。
 */
export function decodeSourceTokens(data: readonly number[]): SourceTokenSpan[] {
  const spans: SourceTokenSpan[] = [];
  for (let i = 0; i + 3 < data.length; i += 4) {
    const [line = 0, column = 0, length = 0, k = 0] = data.slice(i, i + 4);
    const kind = syntaxKindOf[k as SourceTokenKind];
    if (kind && line >= 1 && column >= 1 && length >= 1) {
      spans.push({ line, column, length, kind });
    }
  }
  return spans;
}

/** 語を行ごとに分ける。行の中の並びは元の順のまま。 */
export function spansByLine(spans: readonly SourceTokenSpan[]): ReadonlyMap<number, readonly SourceTokenSpan[]> {
  const byLine = new Map<number, SourceTokenSpan[]>();
  for (const s of spans) {
    const line = byLine.get(s.line);
    if (line) {
      line.push(s);
    } else {
      byLine.set(s.line, [s]);
    }
  }
  return byLine;
}

/** UTF-8 で何バイトになる文字か。 */
const utf8Length = (codePoint: number) => (codePoint < 0x80 ? 1 : codePoint < 0x800 ? 2 : codePoint < 0x10000 ? 3 : 4);

/**
 * 1 から数えるバイトの列 column を、行 text の頭からの UTF-16 の位置（0 から）にする。行の終わり（バイトの長さ + 1）
 * までを受け付ける。文字の途中や、行の外を指すときは undefined。
 */
export function utf16Index(text: string, column: number): number | undefined {
  let bytes = 0;
  let index = 0;
  for (const ch of text) {
    if (bytes === column - 1) {
      return index;
    }
    if (bytes > column - 1) {
      return undefined;
    }
    bytes += utf8Length(ch.codePointAt(0) ?? 0);
    index += ch.length;
  }
  return bytes === column - 1 ? index : undefined;
}

/** 行の一部と、その色の種類（色を付けないところは undefined）。column はその一部の頭の、1 から数えるバイトの列。 */
export type ColoredPart = { text: string; column: number; kind: SyntaxKind | undefined };

/**
 * 行 text を、語の範囲 spans（その行の語、位置の順）で分ける。範囲の外は色のない一部にする。行の外を指す語、
 * 文字の途中を指す語、前の語と重なる語は使わない。
 */
export function colorParts(text: string, spans: readonly SourceTokenSpan[]): ColoredPart[] {
  const parts: ColoredPart[] = [];
  let last = 0; // UTF-16 の位置
  let lastColumn = 1; // バイトの列
  const plain = (end: number, endColumn: number) => {
    if (end > last) {
      parts.push({ text: text.slice(last, end), column: lastColumn, kind: undefined });
    }
    last = end;
    lastColumn = endColumn;
  };
  for (const s of spans) {
    const start = utf16Index(text, s.column);
    const end = utf16Index(text, s.column + s.length);
    if (start === undefined || end === undefined || start < last || end <= start) {
      continue;
    }
    plain(start, s.column);
    parts.push({ text: text.slice(start, end), column: s.column, kind: s.kind });
    last = end;
    lastColumn = s.column + s.length;
  }
  plain(text.length, lastColumn);
  return parts;
}

/** 識別子とそれ以外の一部（tokenize と同じ）に、色の種類を足したもの。 */
export type ColoredToken = SourceToken & { color: SyntaxKind | undefined };

/**
 * 行 text を、色の種類つきの識別子とそれ以外に分ける。識別子の列は行の頭からのバイトの位置（tokenize と同じ）。
 * 文字列やコメントの中の語も、tokenize と同じく識別子として選べる。
 */
export function coloredTokens(text: string, spans: readonly SourceTokenSpan[]): ColoredToken[] {
  return colorParts(text, spans).flatMap((part) =>
    tokenize(part.text).map((t): ColoredToken =>
      t.kind === "ident" ? { ...t, column: t.column + part.column - 1, color: part.kind } : { ...t, color: part.kind },
    ),
  );
}

/** Monaco の semantic tokens の legend。種類の名前は Monaco のテーマの rules（editorTheme.ts の syntaxRules）と同じ。 */
export const semanticLegend = { tokenTypes: [...syntaxKinds], tokenModifiers: [] as string[] };

/**
 * 語を、Monaco の semantic tokens の data（語ごとに、前の語からの行の差、列の差、長さ、種類の番号、修飾子の5つ。
 * 列と長さは UTF-16 で数える）にする。lines はファイルの行（splitLines）。行の外を指す語は落とす。
 */
export function monacoSemanticData(spans: readonly SourceTokenSpan[], lines: readonly string[]): number[] {
  const data: number[] = [];
  let prevLine = 0;
  let prevStart = 0;
  for (const s of spans) {
    const text = lines[s.line - 1];
    const start = text === undefined ? undefined : utf16Index(text, s.column);
    const end = text === undefined ? undefined : utf16Index(text, s.column + s.length);
    const line = s.line - 1;
    if (start === undefined || end === undefined || end <= start || line < prevLine) {
      continue;
    }
    const deltaLine = line - prevLine;
    const deltaStart = deltaLine === 0 ? start - prevStart : start;
    if (deltaStart < 0) {
      continue;
    }
    data.push(deltaLine, deltaStart, end - start, syntaxKinds.indexOf(s.kind), 0);
    prevLine = line;
    prevStart = start;
  }
  return data;
}
