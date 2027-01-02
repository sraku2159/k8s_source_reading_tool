import { ConnectError } from "@connectrpc/connect";
import { UnreadableSchema, type Unreadable } from "../gen/ui/v1/ui_pb";

/** 読めないもの1つのうち、画面の文を決めるのに要るもの。 */
type UnreadableKind = Pick<Unreadable, "kind">;

/** 種類の表示名（domain.UnreadableKind の値ごと）。この順に並べて書く。 */
const kindNames = new Map([
  ["goal", "ゴール"],
  ["note", "メモ"],
  ["trace", "トレース"],
  ["edit", "書き換えのバージョン"],
  ["capture", "スナップショットの目録"],
]);

/** 読めないものの種類と数の見出し（例: 読めないゴールとトレースが 2 件あります）。知らない種類は、そのままの名前で書く。 */
export function unreadableTitle(items: readonly UnreadableKind[]): string {
  const kinds = new Set(items.map((u) => u.kind));
  const known = [...kindNames.keys()].filter((k) => kinds.has(k));
  const unknown = [...kinds].filter((k) => !kindNames.has(k));
  const names = [...known, ...unknown].map((k) => kindNames.get(k) ?? k);
  return `読めない${names.join("と")}が ${items.length} 件あります`;
}

/** 1つを読む操作のエラー err に付いた、読めないもの（httpapi の addUnreadable）。読めないことが理由でなければ空。 */
export function unreadableIn(err: unknown): Unreadable[] {
  return ConnectError.from(err).findDetails(UnreadableSchema);
}

/** 種類の表示名。 */
export function unreadableKindName(kind: string): string {
  return kindNames.get(kind) ?? kind;
}

/** 読めないものがあるあいだ、自動で消す処理を止めているか。ゴールとトレースは、何を残すかを決めるのに要る。 */
export function holdsCleanup(items: readonly UnreadableKind[]): boolean {
  return items.some((u) => u.kind === "goal" || u.kind === "trace");
}
