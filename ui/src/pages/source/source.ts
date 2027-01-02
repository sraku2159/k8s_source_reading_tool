import { Code } from "@connectrpc/connect";
import type { LibraryFile, SourceLink } from "../../gen/ui/v1/ui_pb";
import { failureNotice, type FailureNotice, type FailureReasons } from "../../api/failure";

/** ソースコードの1行の、識別子とそれ以外の部分。column は識別子の頭の、行の頭からのバイトの位置（1 から）。 */
export type SourceToken = { kind: "text"; text: string } | { kind: "ident"; text: string; column: number };

/** 識別子の形（ASCII の英字か _ で始まり、英数字か _ が続く）。tokenize と、読む画面のエディタで共通に使う。 */
export const identifierPattern = /[A-Za-z_][A-Za-z0-9_]*/g;
const encoder = new TextEncoder();

/** 行の頭から index 文字目（UTF-16 の位置）までのバイト数に 1 を足した、1 から数えるバイトの列。 */
export function byteColumn(line: string, index: number): number {
  return encoder.encode(line.slice(0, index)).length + 1;
}

/**
 * 行を識別子とそれ以外に分ける。識別子を選ぶと、その頭の位置で定義と実装を引く。
 * 列はバイトで数える（gopls の位置と同じ、domain.Position の決まり）。
 */
export function tokenize(line: string): SourceToken[] {
  const tokens: SourceToken[] = [];
  let last = 0;
  for (const m of line.matchAll(identifierPattern)) {
    if (m.index > last) {
      tokens.push({ kind: "text", text: line.slice(last, m.index) });
    }
    tokens.push({ kind: "ident", text: m[0], column: byteColumn(line, m.index) });
    last = m.index + m[0].length;
  }
  if (last < line.length) {
    tokens.push({ kind: "text", text: line.slice(last) });
  }
  return tokens;
}

/** ファイルの中身を行に分ける。最後の改行のあとの空の行は数えない。 */
export function splitLines(content: string): string[] {
  const lines = content.split(/\r?\n/);
  if (lines.length > 1 && lines[lines.length - 1] === "") {
    lines.pop();
  }
  return lines;
}

/** 出す行の範囲（両端を含む、1 から）。 */
export interface LineRange {
  first: number;
  last: number;
}

/** 前後に何行ずつ出すか。大きなファイルでも、選んだ行のまわりだけを出す。 */
export const contextLines = 30;

/** center 行を中心に、前後 around 行ずつの範囲を、1 から total 行に収めて返す。 */
export function rangeAround(center: number, total: number, around = contextLines): LineRange {
  const line = Math.min(Math.max(center, 1), Math.max(total, 1));
  return { first: Math.max(1, line - around), last: Math.min(total, line + around) };
}

/** 範囲を前（before）か後ろ（after）に by 行広げる。 */
export function widen(range: LineRange, total: number, side: "before" | "after", by = contextLines * 2): LineRange {
  return side === "before"
    ? { first: Math.max(1, range.first - by), last: range.last }
    : { first: range.first, last: Math.min(total, range.last + by) };
}

/** 作業ツリーに変更があったときの通知。 */
export const dirtyNote =
  "参照先の作業ツリーに、コミットしていない変更がありました。行番号が permalink とずれることがあります。";

/** 開けない場所のファイルの通知。 */
export const outsideRepositoryNote =
  "このファイルは、参照先のリポジトリにも、Go の標準ライブラリや外部のモジュールにもないので、ソースコードを出せません。";

/** ライブラリの名前とバージョン（例: Go 1.26.11 の標準ライブラリ、google.golang.org/grpc v1.81.1）。 */
export function libraryName({ module, version }: LibraryFile): string {
  return module === "" ? `Go ${version} の標準ライブラリ` : `${module} ${version}`;
}

/** 位置の表示（例: pkg/a.go:12）。ライブラリのファイルでは、ライブラリの中のパスのあとに名前とバージョンを添える。 */
export function linkText({ position, library }: SourceLink): string {
  const line = (position?.line ?? 0n).toString();
  return library ? `${library.path}:${line}（${libraryName(library)}）` : `${position?.path ?? ""}:${line}`;
}

/** 操作のエラーの種類ごとの説明。 */
const codeDescriptions: FailureReasons = {
  [Code.FailedPrecondition]: "この起動のしかたでは、ソースコードを読めません",
  [Code.InvalidArgument]: "ファイルか位置の指定が正しくありません",
  [Code.NotFound]: "見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルです",
};

/** ファイルを開くときの、エラーの種類ごとの説明。ライブラリのファイルもあるので、見つからないときの説明を変える。 */
const openDescriptions: FailureReasons = {
  ...codeDescriptions,
  [Code.NotFound]:
    "見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルか、手に入らないライブラリのファイルです",
};

/** 操作 action（例: ソースコードの読み込み）に失敗したときの文。 */
export function describeSourceError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, codeDescriptions);
}

/** ファイルを開けなかったときの文。 */
export function describeOpenError(err: unknown): FailureNotice {
  return failureNotice("ソースコードの読み込み", err, openDescriptions);
}

/** コミットのハッシュの短い形（頭の 12 文字）。 */
export function shortCommit(commit: string): string {
  return commit.slice(0, 12);
}
