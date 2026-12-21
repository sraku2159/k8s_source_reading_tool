import { codeSearch, parentDir } from "../component/code";
import { componentPagePath } from "../component/componentPageLinks";
import type { JsonSchema } from "../submit/schema";

/*
 * 説明パネル（docs/decisions/0023-goal-driven-reading.md の「3. 説明パネル」）の純粋な関数。YAML の kind、
 * feature gate、起動オプションの説明を、概要、定義、フィールドのタブに分けて出す。関連と使い方は、0023 の A と B が
 * 決まってから足す。
 */

/** 説明パネルのタブ。 */
export type ExplainTab = "overview" | "definition" | "fields";

/** タブの名前。 */
export const explainTabLabels: Readonly<Record<ExplainTab, string>> = {
  overview: "概要",
  definition: "定義",
  fields: "フィールド",
};

/** 出すタブ。フィールドの木があれば（YAML の kind）フィールドのタブも出す。 */
export function explainTabs(hasFields: boolean): ExplainTab[] {
  return hasFields ? ["overview", "definition", "fields"] : ["overview", "definition"];
}

/** 定義の位置の1つの候補。path はリポジトリからの相対パス。 */
export interface DefinitionLink {
  path: string;
  line: number;
}

/**
 * 定義を調べた結果。found は、コンポーネント component の参照先の links（確からしい順の候補。空なら見つからなかった）。
 * unavailable は、調べる仕組みがないこと。notBuilt は、コンポーネントをまだビルドしていないこと。
 */
export type DefinitionLookup =
  | { state: "found"; component: string; links: DefinitionLink[] }
  | { state: "loading" }
  | { state: "notBuilt"; component: string }
  | { state: "failed"; message: string }
  | { state: "unavailable" };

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
 * フィールドの木（根は object）を、名前の順の一覧にする（kubectl explain と同じ中身）。apiVersion、kind、metadata も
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
