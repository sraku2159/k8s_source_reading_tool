import type { DescribedItem } from "../../ui/describedItems";
import { fieldTypeLabel } from "../explain/explain";
import type { FieldPath } from "./manifest";
import type { JsonSchema, JsonValue } from "./schema";

/** フォームの1つの値の入力の仕方。 */
export type InputKind = "enum" | "boolean" | "integer" | "number" | "int-or-string" | "string";

/** 位置の表示名（例: spec.template.spec.containers[0].image）。一番上は空にする。 */
export function pathLabel(path: FieldPath): string {
  return path.map((p, i) => (typeof p === "number" ? `[${p}]` : i === 0 ? p : `.${p}`)).join("");
}

/** スキーマの type を1つの名前にする。int-or-string（["integer", "string"]）は int-or-string にする。 */
function typeName(schema: JsonSchema | undefined): string | undefined {
  const t = schema?.type;
  if (Array.isArray(t)) {
    return t.includes("integer") && t.includes("string") ? "int-or-string" : t[0];
  }
  return t;
}

/** 子のスキーマ。オブジェクトならキーのフィールドの、配列なら要素のスキーマ。分からなければ undefined。 */
export function childSchema(schema: JsonSchema | undefined, key: string | number): JsonSchema | undefined {
  return typeof key === "number" ? schema?.items : schema?.properties?.[key];
}

/**
 * 値の入力の仕方を決める。スキーマに選択肢があれば選ぶ形にし、型があれば型に従う。スキーマに型がなければ
 * （labels の値など）、今の値の型に合わせる。
 */
export function inputKind(schema: JsonSchema | undefined, current: JsonValue): InputKind {
  if (schema?.enum && schema.enum.length > 0) {
    return "enum";
  }
  switch (typeName(schema)) {
    case "boolean":
      return "boolean";
    case "integer":
      return "integer";
    case "number":
      return "number";
    case "int-or-string":
      return "int-or-string";
    case "string":
      return "string";
  }
  switch (typeof current) {
    case "boolean":
      return "boolean";
    case "number":
      return "number";
    default:
      return "string";
  }
}

/** 入力フィールドに出す文字。null は空にする。 */
export function formatInput(value: JsonValue): string {
  if (value === null) {
    return "";
  }
  return typeof value === "string" ? value : typeof value === "object" ? JSON.stringify(value) : String(value);
}

function parseNumber(text: string, integer: boolean): number | undefined {
  if (text.trim() === "") {
    return undefined;
  }
  const n = Number(text);
  return Number.isFinite(n) && (!integer || Number.isInteger(n)) ? n : undefined;
}

/** 入力フィールドの文字を、入力の仕方に合う値にする。合わなければ（数のフィールドに途中まで打った文字など）undefined。 */
export function parseInput(kind: Exclude<InputKind, "enum" | "boolean">, text: string): JsonValue | undefined {
  switch (kind) {
    case "integer":
    case "number":
      return parseNumber(text, kind === "integer");
    case "int-or-string":
      return /^-?\d+$/.test(text) ? Number(text) : text;
    case "string":
      return text;
  }
}

/**
 * 新しく足すフィールドや要素の最初の値。デフォルト値、選択肢の最初、型の空の値の順に選ぶ。オブジェクトには必須のフィールドも
 * 入れる（コンテナの name など。入れないと、足しただけでは送れず、何が足りないかも分からない）。Kubernetes の OpenAPI は、必須の
 * フィールドがあるオブジェクトのデフォルト値も {} にしているので、デフォルト値にも必須のフィールドを足す。
 */
export function initialValue(schema: JsonSchema | undefined): JsonValue {
  if (typeName(schema) === "object" || isObject(schema?.default)) {
    return withRequired(schema, isObject(schema?.default) ? schema.default : {});
  }
  if (schema?.default !== undefined) {
    return schema.default;
  }
  if (schema?.enum && schema.enum.length > 0) {
    return schema.enum[0];
  }
  switch (typeName(schema)) {
    case "array":
      return [];
    case "integer":
    case "number":
      return 0;
    case "boolean":
      return false;
    default:
      return "";
  }
}

/** value に、schema の必須のフィールドのうち、ないものを最初の値で足す。 */
function withRequired(schema: JsonSchema | undefined, value: { [key: string]: JsonValue }): JsonValue {
  const missing = (schema?.required ?? []).filter((k) => !Object.hasOwn(value, k));
  return { ...value, ...Object.fromEntries(missing.map((k) => [k, initialValue(childSchema(schema, k))])) };
}

function isObject(value: JsonValue | undefined): value is { [key: string]: JsonValue } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** スキーマにあって値にまだないフィールドの名前。必須のものを先に、あとはスキーマの順に並べる。 */
export function missingFields(schema: JsonSchema | undefined, value: { [key: string]: JsonValue }): string[] {
  const names = Object.keys(schema?.properties ?? {}).filter((k) => !Object.hasOwn(value, k));
  const required = new Set(schema?.required ?? []);
  return [...names.filter((k) => required.has(k)), ...names.filter((k) => !required.has(k))];
}

/** 足せるフィールド（missingFields）を、DescribedPicker に渡す項目にする。 */
export function fieldChoices(schema: JsonSchema, value: { [key: string]: JsonValue }): DescribedItem[] {
  const required = new Set(schema.required ?? []);
  return missingFields(schema, value).map((name) => {
    const child = childSchema(schema, name) ?? {};
    return {
      value: name,
      label: name,
      meta: fieldTypeLabel(child),
      badge: required.has(name) ? { text: "必須", color: "warning" } : undefined,
      description: child.description ?? "",
    };
  });
}
