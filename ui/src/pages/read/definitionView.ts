import type { SourceLink } from "../../gen/ui/v1/ui_pb";
import { panelParam } from "../../ui/sidePanel";
import type { SidePanel } from "./readView";

/*
 * 読む画面の横のパネルの「定義」タブの計算。開いた定義の位置、タブの中の履歴（前へ、次へ）、URL のクエリとの
 * 読み書きを、React に依存しない純粋な関数で置く。
 */

/** 「定義」タブで開く位置。path はリポジトリからの相対パス、line は 1 から。 */
export interface DefinitionLocation {
  component: string;
  path: string;
  line: number;
}

/** 開いている定義の位置を持つ URL のクエリの名前。値は formatDefinition の形。 */
export const definitionParam = "def";

/** 2つの位置が同じか。どちらかがなければ違うとする。 */
export function sameDefinition(a: DefinitionLocation | undefined, b: DefinitionLocation | undefined): boolean {
  return a !== undefined && b !== undefined && a.component === b.component && a.path === b.path && a.line === b.line;
}

/** component の中で探した定義や実装の位置 link を、「定義」タブで開く位置にする。パスがなければ undefined。 */
export function definitionAt(component: string, link: SourceLink): DefinitionLocation | undefined {
  const path = link.position?.path ?? "";
  if (component === "" || path === "") {
    return undefined;
  }
  return { component, path, line: Math.max(1, Number(link.position?.line ?? 1n)) };
}

/** 位置を URL のクエリの値にする（<component>:<path>:<line>）。URL に入れるときの符号化は URLSearchParams がする。 */
export function formatDefinition(location: DefinitionLocation): string {
  return `${location.component}:${location.path}:${location.line}`;
}

/**
 * URL のクエリの値を位置にする。component は最初の「:」まで、line は最後の「:」のあと（1 以上の整数）、path は
 * その間。形が違う値や、ないときは undefined。
 */
export function parseDefinition(value: string | null): DefinitionLocation | undefined {
  if (value === null) {
    return undefined;
  }
  const first = value.indexOf(":");
  const last = value.lastIndexOf(":");
  if (first <= 0 || last <= first + 1) {
    return undefined;
  }
  const line = value.slice(last + 1);
  if (!/^[1-9][0-9]*$/.test(line) || !Number.isSafeInteger(Number(line))) {
    return undefined;
  }
  return { component: value.slice(0, first), path: value.slice(first + 1, last), line: Number(line) };
}

/**
 * params に、開いている定義 location を入れた新しいクエリ。location がなければ定義のクエリを消す。panel を
 * 渡したら、そのタブも開く。params は書き換えない。
 */
export function withDefinition(
  params: URLSearchParams,
  location: DefinitionLocation | undefined,
  panel?: SidePanel,
): URLSearchParams {
  const next = new URLSearchParams(params);
  if (location) {
    next.set(definitionParam, formatDefinition(location));
  } else {
    next.delete(definitionParam);
  }
  if (panel) {
    next.set(panelParam, panel);
  }
  return next;
}

/**
 * 「定義」タブの中の履歴。entries は開いた順の位置、index は今の位置（-1 は何も開いていない）。前へと次へで index を
 * 動かし、途中から別の定義を開いたら、index より後ろを捨てて足す（ブラウザの履歴と同じ）。
 */
export interface DefinitionHistory {
  readonly entries: readonly DefinitionLocation[];
  readonly index: number;
}

/** 何も開いていない履歴。 */
export const emptyHistory: DefinitionHistory = { entries: [], index: -1 };

/** 今の位置。何も開いていなければ undefined。 */
export function currentDefinition(history: DefinitionHistory): DefinitionLocation | undefined {
  return history.entries[history.index];
}

/** location を開いた履歴。今の位置と同じなら、そのまま返す。 */
export function openDefinition(history: DefinitionHistory, location: DefinitionLocation): DefinitionHistory {
  if (sameDefinition(currentDefinition(history), location)) {
    return history;
  }
  const entries = [...history.entries.slice(0, history.index + 1), location];
  return { entries, index: entries.length - 1 };
}

/** 前の定義に戻れるか。 */
export function canGoBackDefinition(history: DefinitionHistory): boolean {
  return history.index > 0;
}

/** 次の定義に進めるか。 */
export function canGoForwardDefinition(history: DefinitionHistory): boolean {
  return history.index < history.entries.length - 1;
}

/** 前の定義に戻った履歴。戻れなければ、そのまま返す。 */
export function backDefinition(history: DefinitionHistory): DefinitionHistory {
  return canGoBackDefinition(history) ? { ...history, index: history.index - 1 } : history;
}

/** 次の定義に進んだ履歴。進めなければ、そのまま返す。 */
export function forwardDefinition(history: DefinitionHistory): DefinitionHistory {
  return canGoForwardDefinition(history) ? { ...history, index: history.index + 1 } : history;
}

/**
 * URL の位置 location に合わせた履歴。ブラウザで戻ったり進んだりして URL の定義が変わったときに使う。今の位置と
 * 同じならそのまま、1つ前か1つ後ろと同じならそこへ動かし、ほかの位置なら開いたものとして足す。location が
 * なければ、履歴は残したまま何も開いていない状態にする。
 */
export function syncHistory(history: DefinitionHistory, location: DefinitionLocation | undefined): DefinitionHistory {
  if (!location) {
    return history.index === -1 ? history : { ...history, index: -1 };
  }
  if (sameDefinition(currentDefinition(history), location)) {
    return history;
  }
  if (sameDefinition(history.entries[history.index - 1], location)) {
    return { ...history, index: history.index - 1 };
  }
  if (sameDefinition(history.entries[history.index + 1], location)) {
    return { ...history, index: history.index + 1 };
  }
  return openDefinition(history, location);
}
