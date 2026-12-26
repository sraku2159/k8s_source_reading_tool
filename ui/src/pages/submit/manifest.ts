import { isCollection, isMap, isScalar, isSeq, parseDocument, visit, type Document } from "yaml";
import type { JsonValue } from "./schema";
import { unresolvedProblem, yamlProblems } from "./yamlProblem";

/** JSON のオブジェクト。 */
export type JsonObject = { [key: string]: JsonValue };

/** オブジェクトの中の位置。オブジェクトのキーと配列の添字を、外から順に並べる。 */
export type FieldPath = readonly (string | number)[];

/**
 * マニフェストの YAML を、フォームで扱うオブジェクトとして読んだ結果。invalid の problem は直す所の説明、message は yaml のエラーの文（英語。該当する YAML の行が
 * 続く）、line はエラーのある行（分かるとき）。sendable は、フォームでは扱えないが、バックエンドは読んで送れること（sendableErrors）。
 */
export type ManifestRead =
  | { state: "ok"; value: JsonObject }
  | { state: "invalid"; problem: string; message: string; line: number | undefined; sendable: boolean }
  | { state: "not-object" };

/**
 * YAML としてはエラーだが、バックエンドが読んで送れるもの。バックエンド（sigs.k8s.io/yaml）は、同じキーが2つあれば後のものを、
 * 文書が2つ以上あれば最初のものを使う。
 */
const sendableErrors: readonly string[] = ["DUPLICATE_KEY", "MULTIPLE_DOCS"];

/** フォームでの1つの変更。path の値を value にするか、path を消す。 */
export type ManifestEdit = { kind: "set"; path: FieldPath; value: JsonValue } | { kind: "delete"; path: FieldPath };

/** 変更を当てた結果。当てられなければ（別名 *alias の先を変えるなど）元のエラーの文（英語）。 */
export type ManifestUpdate = { ok: true; text: string } | { ok: false; message: string };

/** YAML の書き方のうち、変更のあとも元の YAML に合わせるもの。 */
interface YamlFormat {
  /** 入れ子の字下げの幅。 */
  indent: number;
  /** 配列の要素（- ）を、親のキーより字下げするか。kubectl と sigs.k8s.io/yaml は字下げしない。 */
  indentSeq: boolean;
  /** フローの {} と [] の内側に空白を入れるか（{ a: 1 } か {a: 1} か）。 */
  flowCollectionPadding: boolean;
}

const defaultFormat: YamlFormat = { indent: 2, indentSeq: false, flowCollectionPadding: true };

function isJsonObject(v: unknown): v is JsonObject {
  return v !== null && typeof v === "object" && !Array.isArray(v);
}

/**
 * マニフェストの YAML をオブジェクトとして読む。読めなければ（文法のエラー、複数の文書、参照先のない別名）invalid、一番上が
 * オブジェクトでなければ not-object を返す。空の YAML は空のオブジェクトとして読む。
 */
export function readManifest(text: string): ManifestRead {
  const doc = parseDocument(text);
  if (doc.errors.length > 0) {
    // 送れないエラーがあれば、それを先に知らせる。
    const error = doc.errors.find((e) => !sendableErrors.includes(e.code)) ?? doc.errors[0];
    return {
      state: "invalid",
      problem: yamlProblems[error.code],
      message: error.message.trimEnd(),
      line: error.linePos?.[0].line,
      sendable: sendableErrors.includes(error.code),
    };
  }
  let value: unknown;
  try {
    value = doc.toJS();
  } catch (e) {
    // 参照先のない別名（*名前）は、値にするときに初めて分かる。
    return {
      state: "invalid",
      problem: unresolvedProblem,
      message: e instanceof Error ? e.message : String(e),
      line: undefined,
      sendable: false,
    };
  }
  if (value === null || value === undefined) {
    return { state: "ok", value: {} };
  }
  return isJsonObject(value) ? { state: "ok", value } : { state: "not-object" };
}

/**
 * マニフェストの YAML に変更を当てた YAML を返す。YAML の文書のツリーを直接変えるので、変えていない部分のコメント、
 * キーの順、引用符の書き方は残る。値だけを変えたときは、その値に付いたコメントも残る。ツリーから書き直すので、
 * 続いた空行は1つに、行末の空白と CRLF はなくなり、数の書き方（1e3 など）は yaml の書き方になる。
 */
export function updateManifest(text: string, edit: ManifestEdit): ManifestUpdate {
  const doc = parseDocument(text);
  if (doc.errors.length > 0) {
    return { ok: false, message: doc.errors[0].message.trimEnd() };
  }
  try {
    applyEdit(doc, edit);
  } catch (e) {
    return { ok: false, message: e instanceof Error ? e.message : String(e) };
  }
  // lineWidth: 0 で、長い文字列を折り返さない（元の YAML の行をそのまま残す）。
  return { ok: true, text: doc.toString({ ...detectFormat(text, doc), lineWidth: 0 }) };
}

function applyEdit(doc: Document, edit: ManifestEdit) {
  if (edit.kind === "delete") {
    doc.deleteIn(edit.path);
    return;
  }
  // 空の {} や [] に初めて要素を足すときは、ブロックの書き方に直す（{ app: web } の形にしない）。
  const parent = doc.getIn(edit.path.slice(0, -1), true);
  if (isCollection(parent) && parent.flow && parent.items.length === 0) {
    parent.flow = false;
  }
  // 空の文字は引用符（""）でしか書けないので、その引用符は書いた人が選んだものではない。値を入れたら引用符を外す。
  const target = doc.getIn(edit.path, true);
  if (isScalar(target) && target.value === "") {
    target.type = undefined;
  }
  doc.setIn(edit.path, edit.value);
}

/** text の offset の位置の桁（0 から）。 */
function column(text: string, offset: number): number {
  return offset - (text.lastIndexOf("\n", offset - 1) + 1);
}

/** 元の YAML の書き方（字下げの幅、配列の要素の字下げ、フローの内側の空白）を、最初に見つかったものから読む。 */
function detectFormat(text: string, doc: Document): YamlFormat {
  let indent: number | undefined;
  let indentSeq: boolean | undefined;
  let flowCollectionPadding: boolean | undefined;
  visit(doc, {
    Collection(_, node) {
      if (flowCollectionPadding === undefined && node.flow && node.items.length > 0 && node.range) {
        flowCollectionPadding = text[node.range[0] + 1] === " ";
      }
    },
    Pair(_, pair) {
      const key = pair.key as { range?: [number, number, number] } | null;
      const value = pair.value;
      if (!key?.range || !(isMap(value) || isSeq(value)) || value.flow || !value.range) {
        return;
      }
      const offset = column(text, value.range[0]) - column(text, key.range[0]);
      if (isMap(value) && indent === undefined && offset > 0) {
        indent = offset;
      }
      if (isSeq(value) && indentSeq === undefined) {
        indentSeq = offset > 0;
      }
    },
  });
  return {
    indent: indent ?? defaultFormat.indent,
    indentSeq: indentSeq ?? defaultFormat.indentSeq,
    flowCollectionPadding: flowCollectionPadding ?? defaultFormat.flowCollectionPadding,
  };
}
