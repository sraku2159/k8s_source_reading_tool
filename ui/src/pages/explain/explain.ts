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

/**
 * 定義を引いた結果。found は、コンポーネント component の参照先のファイル path の line 行目に定義があること。
 * unavailable は、まだ引けないこと（引く仕組みがない、か、参照先に見つからない）。
 */
export type DefinitionLookup =
  { state: "found"; component: string; path: string; line: number } | { state: "unavailable" };

/** まだ引けない定義。 */
export const definitionUnavailable: DefinitionLookup = { state: "unavailable" };

/** 定義の位置を、コンポーネントのソースコードのページで開く URL。 */
export function definitionUrl(found: Extract<DefinitionLookup, { state: "found" }>): string {
  return componentPagePath(found.component, "code") + codeSearch(parentDir(found.path), found.path, found.line);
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
