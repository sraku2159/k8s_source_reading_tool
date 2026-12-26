import { codeSearch, parentDir } from "../component/code";
import { componentPagePath } from "../component/componentPageLinks";
import type { JsonSchema } from "../submit/schema";
import type { FailureNotice } from "../../api/failure";

/*
 * 説明パネル（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」）の純粋な関数。YAML の kind、
 * feature gate、起動オプションの説明を、概要、定義、フィールド、関連のタブに分けて出す。関連は、名前を使っている箇所を
 * ソースの参照検索で探した結果（0023 の B の案1）。使い方は、公式ドキュメントで名前が出てくるページ（0023 の A の案1、
 * usage.ts）。
 */

/** 説明パネルのタブ。 */
export type ExplainTab = "overview" | "definition" | "fields" | "related" | "usage";

/** タブの名前。 */
export const explainTabLabels: Readonly<Record<ExplainTab, string>> = {
  overview: "概要",
  definition: "定義",
  fields: "フィールド",
  related: "関連",
  usage: "使い方",
};

/** 出すタブ。フィールドのツリーがあれば（YAML の kind）フィールドのタブも出す。 */
export function explainTabs(hasFields: boolean): ExplainTab[] {
  return hasFields
    ? ["overview", "definition", "fields", "related", "usage"]
    : ["overview", "definition", "related", "usage"];
}

/** 定義の位置の1つの候補。path はリポジトリからの相対パス。 */
export interface DefinitionLink {
  path: string;
  line: number;
}

/**
 * 名前について調べている途中か、調べられなかったこと（定義と関連で同じ）。unavailable は、調べる仕組みがないこと。
 * notBuilt は、コンポーネントをまだビルドしていないこと。
 */
export type PendingLookup =
  | { state: "loading" }
  | { state: "notBuilt"; component: string }
  | { state: "failed"; failure: FailureNotice }
  | { state: "unavailable" };

/** 定義を調べた結果。found は、コンポーネント component の参照先の links（確からしい順の候補。空なら見つからなかった）。 */
export type DefinitionLookup = { state: "found"; component: string; links: DefinitionLink[] } | PendingLookup;

/** 調べる仕組みがない定義。 */
export const definitionUnavailable: DefinitionLookup = { state: "unavailable" };

/** API の位置（SourcePosition）の並び（欠けたものは除く）を、定義を調べた結果にする。 */
export function definitionFound(
  component: string,
  positions: readonly ({ path: string; line: bigint } | undefined)[],
): DefinitionLookup {
  return {
    state: "found",
    component,
    links: positions.flatMap((p) => (p ? [{ path: p.path, line: Number(p.line) }] : [])),
  };
}

/** 定義の位置を、コンポーネント component のソースコードのページで開く URL。 */
export function definitionUrl(component: string, link: DefinitionLink): string {
  return componentPagePath(component, "code") + codeSearch(parentDir(link.path), link.path, link.line);
}

/** フィールドの一覧の1行。path は根からのフィールドの名前を . でつないだもの（配列の要素は [] を付ける）。 */
export interface FieldEntry {
  path: string;
  name: string;
  type: string;
  required: boolean;
  description: string;
  /** 子のフィールド。配列なら要素のフィールド。 */
  children: FieldEntry[];
}

/** フィールドの型の表示名。配列は要素の型に [] を付ける。型がなければ空。 */
export function fieldTypeLabel(schema: JsonSchema): string {
  const type = Array.isArray(schema.type) ? schema.type.join(" | ") : (schema.type ?? "");
  if (type === "array") {
    const item = schema.items ? fieldTypeLabel(schema.items) : "";
    return `${item === "" ? "any" : item}[]`;
  }
  return type;
}

/**
 * フィールドのツリー（根は object）を、名前の順の一覧にする（kubectl explain と同じ中身）。apiVersion、kind、metadata も
 * 含める。配列のフィールドの子は、要素のフィールド。
 */
export function fieldEntries(schema: JsonSchema, prefix = ""): FieldEntry[] {
  const required = new Set(schema.required ?? []);
  return Object.entries(schema.properties ?? {})
    .toSorted(([a], [b]) => a.localeCompare(b))
    .map(([name, child]) => {
      const path = prefix === "" ? name : `${prefix}.${name}`;
      const inner = child.items ?? child;
      return {
        path,
        name,
        type: fieldTypeLabel(child),
        required: required.has(name),
        description: child.description ?? "",
        children: fieldEntries(inner, child.items ? `${path}[]` : path),
      };
    });
}

/** 関連のタブで、使っている箇所を探す名前。 */
export type RelatedSubject =
  { type: "kind"; name: string } | { type: "featureGate"; name: string } | { type: "flag"; name: string };

/** 名前を使っている1つの箇所。function は囲む関数（関数の外なら空）。 */
export interface ReferenceItem {
  path: string;
  line: number;
  function: string;
}

/** 同じディレクトリ（Go のパッケージ）の、使っている箇所。 */
export interface ReferenceGroup {
  dir: string;
  items: ReferenceItem[];
}

/**
 * 使っている箇所を探した結果。found の searched が false なら、探し始める位置が見つからず探していない。groups は
 * ディレクトリごとにまとめた箇所（空なら見つからなかった）。
 */
export type ReferencesLookup =
  { state: "found"; component: string; searched: boolean; groups: ReferenceGroup[] } | PendingLookup;

/** パスと行の順に並んだ箇所を、ディレクトリごとにまとめる（順はそのまま）。 */
export function groupReferences(items: readonly ReferenceItem[]): ReferenceGroup[] {
  const groups: ReferenceGroup[] = [];
  for (const item of items) {
    const dir = parentDir(item.path);
    const last = groups.at(-1);
    if (last?.dir === dir) {
      last.items.push(item);
    } else {
      groups.push({ dir, items: [item] });
    }
  }
  return groups;
}

/** 関連のタブの初めに出す、何を探した結果かの説明。 */
export function relatedDescription(subject: RelatedSubject, component: string): string {
  const where = `${component} を最後にビルドしたときの参照先のソースで、`;
  const common = "各箇所を押すと、そのファイルをソースコードのページで開きます。";
  switch (subject.type) {
    case "kind":
      return (
        `${where}${subject.name} の informer を取り出している箇所を gopls の参照検索で探した結果です。` +
        `コントローラが ${subject.name} を watch するときは、ここで informer を取り出します。dynamic informer など、ほかの書き方で watch している箇所は出ません。テストのファイルは除いています。` +
        common
      );
    case "featureGate":
      return (
        `${where}${subject.name} を定義した const を参照している箇所を gopls の参照検索で探した結果です。` +
        `Enabled(features.${subject.name}) で有効かどうかを調べている箇所などが出ます。feature gate の一覧への登録と、テストのファイルは除いています。` +
        common
      );
    case "flag":
      return (
        `${where}--${subject.name} の値を入れる変数を参照している箇所を gopls の参照検索で探した結果です。` +
        `値を設定にコピーする箇所や、値を使う箇所が出ます。テストのファイルは除いています。` +
        common
      );
  }
}

/** 探し始める位置が見つからず、探さなかったときの説明。 */
export function relatedNotSearched(subject: RelatedSubject): string {
  switch (subject.type) {
    case "kind":
      return `参照先のソースに ${subject.name} の informer が見つからないので、使っている箇所を探せません。CRD は Go の型がないので探せません。`;
    case "featureGate":
      return `${subject.name} を定義した場所が分からないので、使っている箇所を探せません。`;
    case "flag":
      return `--${subject.name} の値を入れる変数をソースから読み取れなかったので、使っている箇所を探せません。`;
  }
}
