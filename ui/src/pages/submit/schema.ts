import type { FieldSchema } from "../../gen/ui/v1/ui_pb";

/** JSON の値。 */
export type JsonValue = string | number | boolean | null | JsonValue[] | { [key: string]: JsonValue };

/** monaco-yaml に渡す JSON Schema（draft-07）のうち、フィールドのツリーから作る部分。 */
export interface JsonSchema {
  $schema?: string;
  type?: string | string[];
  description?: string;
  enum?: JsonValue[];
  default?: JsonValue;
  properties?: Record<string, JsonSchema>;
  required?: string[];
  items?: JsonSchema;
}

const draft07 = "http://json-schema.org/draft-07/schema#";

/** int-or-string（Service の targetPort など）は、整数か文字列のどちらか。 */
const intOrString = "int-or-string";

/** フィールドの型を JSON Schema の type にする。型がなければ（何でもよい）undefined。 */
function schemaType(type: string): string | string[] | undefined {
  if (type === "") {
    return undefined;
  }
  return type === intOrString ? ["integer", "string"] : type;
}

/** JSON として読めれば、その値を返す。読めなければ undefined。 */
function parseJson(text: string): JsonValue | undefined {
  try {
    return JSON.parse(text) as JsonValue;
  } catch {
    return undefined;
  }
}

/** 数として読めれば、その値を返す。integer なら整数だけを受け付ける。 */
function parseNumber(text: string, integer: boolean): number | undefined {
  if (text.trim() === "") {
    return undefined;
  }
  const n = Number(text);
  if (!Number.isFinite(n) || (integer && !Number.isInteger(n))) {
    return undefined;
  }
  return n;
}

/**
 * フィールドの値を文字にしたもの（FieldSchema の default と enum。文字列はそのまま、それ以外は JSON の表記）を、
 * 型に合う JSON の値に戻す。型に合わなければ undefined。
 */
export function parseValue(type: string, text: string): JsonValue | undefined {
  switch (type) {
    case "string":
      return text;
    case "integer":
    case "number":
      return parseNumber(text, type === "integer");
    case "boolean":
      return text === "true" ? true : text === "false" ? false : undefined;
    case intOrString:
      return parseNumber(text, true) ?? text;
    case "object": {
      const v = parseJson(text);
      return v !== null && typeof v === "object" && !Array.isArray(v) ? v : undefined;
    }
    case "array": {
      const v = parseJson(text);
      return Array.isArray(v) ? v : undefined;
    }
    default:
      // 型がない（何でもよい）か知らない型。JSON として読めなければ文字列とみなす。
      return parseJson(text) ?? text;
  }
}

/** フィールドのツリーのノード1つを JSON Schema にする。空の項目は持たせない。 */
function fieldToJsonSchema(f: FieldSchema): JsonSchema {
  const s: JsonSchema = {};
  const type = schemaType(f.type);
  if (type !== undefined) {
    s.type = type;
  }
  if (f.description !== "") {
    s.description = f.description;
  }
  const values = f.enum.map((e) => parseValue(f.type, e)).filter((v) => v !== undefined);
  if (values.length > 0) {
    s.enum = values;
  }
  const def = f.default === "" ? undefined : parseValue(f.type, f.default);
  if (def !== undefined) {
    s.default = def;
  }
  if (f.fields.length > 0) {
    s.properties = Object.fromEntries(f.fields.map((c) => [c.name, fieldToJsonSchema(c)]));
  }
  const required = f.fields.filter((c) => c.required).map((c) => c.name);
  if (required.length > 0) {
    s.required = required;
  }
  if (f.items) {
    s.items = fieldToJsonSchema(f.items);
  }
  return s;
}

/**
 * 種類のフィールドのツリー（GetKind の schema）を、monaco-yaml に渡す JSON Schema（draft-07）にする。
 * フィールドの説明はホバーに、選択肢とデフォルト値は補完に出る。
 */
export function toJsonSchema(root: FieldSchema): JsonSchema {
  return { $schema: draft07, ...fieldToJsonSchema(root) };
}
