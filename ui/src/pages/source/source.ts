import { Code, ConnectError } from "@connectrpc/connect";
import { codeName } from "../submit/submit";

/** ソースコードの1行の、識別子とそれ以外の部分。column は識別子の頭の、行の頭からのバイトの位置（1 から）。 */
export type SourceToken = { kind: "text"; text: string } | { kind: "ident"; text: string; column: number };

const identifier = /[A-Za-z_][A-Za-z0-9_]*/g;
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
  for (const m of line.matchAll(identifier)) {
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

/** 作業ツリーに変更があったときの知らせ。 */
export const dirtyNote =
  "参照先の作業ツリーに、コミットしていない変更がありました。行番号が permalink とずれることがあります。";

/** リポジトリの外のファイルの知らせ。 */
export const outsideRepositoryNote =
  "このファイルは参照先のリポジトリの外（Go の標準ライブラリなど）にあるので、ソースコードを出せません。";

/** 操作の誤りの種類ごとの説明。 */
const codeDescriptions: Partial<Record<Code, string>> = {
  [Code.FailedPrecondition]: "この起動のしかたでは、ソースコードを読めません",
  [Code.InvalidArgument]: "ファイルか位置の指定が正しくありません",
  [Code.NotFound]: "見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルです",
  [Code.Unavailable]: "バックエンドにつながりません",
};

/** 操作 action（例: ソースコードの読み込み）に失敗したときの文。 */
export function describeSourceError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  const reason = codeDescriptions[e.code];
  const head = reason ? `${action}に失敗しました。${reason}` : `${action}に失敗しました`;
  return `${head}（${codeName(e.code)}）: ${e.rawMessage}`;
}

/** コミットのハッシュの短い形（頭の 12 文字）。 */
export function shortCommit(commit: string): string {
  return commit.slice(0, 12);
}
