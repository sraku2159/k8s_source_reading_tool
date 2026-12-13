import { useMemo, useState } from "react";
import { childSchema, initialValue, missingFields, pathLabel } from "./fields";
import { FieldInput } from "./FieldInput";
import { readManifest, updateManifest, type FieldPath, type JsonObject, type ManifestEdit } from "./manifest";
import type { JsonSchema, JsonValue } from "./schema";

/** フォームが受け取るもの。YAML のエディタと同じ YAML を受け取り、編集のたびに onChange で新しい YAML を返す。 */
export interface ManifestFormProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
  schema?: JsonSchema;
}

/**
 * マニフェストのフォーム。YAML を読んでオブジェクトにし、今あるフィールドを木の形で出す。値を変えたり、
 * スキーマにあるフィールドを選んで足したりすると、その変更を YAML に当てて返す。持つのは YAML の文字だけで、
 * オブジェクトは毎回 YAML から読むので、YAML のエディタとずれない。YAML が読めないあいだは編集させない。
 */
export function ManifestForm({ label, value, onChange, schema }: ManifestFormProps) {
  const read = useMemo(() => readManifest(value), [value]);
  // 当てられなかった変更の理由。YAML が変わったら出さない。
  const [failure, setFailure] = useState<{ text: string; message: string }>();
  const edit = (e: ManifestEdit) => {
    const result = updateManifest(value, e);
    if (result.ok) {
      onChange(result.text);
    } else {
      setFailure({ text: value, message: result.message });
    }
  };

  return (
    <section aria-label={label}>
      <h2>{label}</h2>
      {read.state === "invalid" ? (
        <p role="status">YAML を読めないので、フォームと同期できません。YAML を直すと同期します（{read.message}）</p>
      ) : null}
      {read.state === "not-object" ? (
        <p role="status">YAML の一番上がオブジェクトでないので、フォームでは編集できません</p>
      ) : null}
      {failure?.text === value ? (
        <p role="alert">フォームの変更を YAML に反映できませんでした: {failure.message}</p>
      ) : null}
      {read.state === "ok" ? <ObjectFields path={[]} value={read.value} schema={schema} onEdit={edit} /> : null}
    </section>
  );
}

interface NodeProps<T extends JsonValue> {
  path: FieldPath;
  value: T;
  schema: JsonSchema | undefined;
  onEdit: (edit: ManifestEdit) => void;
}

/** オブジェクトの今あるフィールドと、フィールドを足す欄。 */
function ObjectFields({ path, value, schema, onEdit }: NodeProps<JsonObject>) {
  return (
    <>
      <ul>
        {Object.entries(value).map(([k, v]) => (
          <li key={k}>
            <Field name={k} path={[...path, k]} value={v} schema={childSchema(schema, k)} onEdit={onEdit} />
          </li>
        ))}
      </ul>
      {schema?.properties ? (
        <AddField path={path} value={value} schema={schema} onEdit={onEdit} />
      ) : (
        <AddKey path={path} value={value} onEdit={onEdit} />
      )}
    </>
  );
}

/** 配列の要素と、要素を足すボタン。 */
function ArrayItems({ path, value, schema, onEdit }: NodeProps<JsonValue[]>) {
  return (
    <>
      <ol start={0}>
        {value.map((v, i) => (
          <li key={i}>
            <Field name={`[${i}]`} path={[...path, i]} value={v} schema={childSchema(schema, i)} onEdit={onEdit} />
          </li>
        ))}
      </ol>
      <button
        type="button"
        aria-label={`${pathLabel(path)} に要素を足す`}
        onClick={() => onEdit({ kind: "set", path: [...path, value.length], value: initialValue(schema?.items) })}
      >
        要素を足す
      </button>
    </>
  );
}

/** 1つのフィールドか要素。オブジェクトと配列は折りたためる形で、中を続けて出す。説明はホバーで出す。 */
function Field({ name, ...node }: NodeProps<JsonValue> & { name: string }) {
  const { path, value, schema, onEdit } = node;
  const remove = (
    <button type="button" aria-label={`${pathLabel(path)} を消す`} onClick={() => onEdit({ kind: "delete", path })}>
      消す
    </button>
  );
  if (value !== null && typeof value === "object") {
    return (
      <details open>
        <summary title={schema?.description}>{name}</summary>
        {remove}
        {Array.isArray(value) ? <ArrayItems {...node} value={value} /> : <ObjectFields {...node} value={value} />}
      </details>
    );
  }
  return (
    <>
      <label title={schema?.description}>
        {name} <FieldInput path={path} value={value} schema={schema} onEdit={onEdit} />
      </label>
      {remove}
    </>
  );
}

/** スキーマにあって、まだないフィールドを選んで足す。足す値は既定値か型の空の値。 */
function AddField({ path, value, schema, onEdit }: NodeProps<JsonObject>) {
  const names = missingFields(schema, value);
  if (names.length === 0) {
    return null;
  }
  return (
    <select
      aria-label={`${pathLabel(path) || "一番上"} にフィールドを足す`}
      value=""
      onChange={(e) => {
        const name = e.target.value;
        onEdit({ kind: "set", path: [...path, name], value: initialValue(childSchema(schema, name)) });
      }}
    >
      <option value="" disabled>
        フィールドを足す
      </option>
      {names.map((n) => (
        <option key={n} value={n} title={childSchema(schema, n)?.description}>
          {n}
        </option>
      ))}
    </select>
  );
}

/** スキーマにフィールドの決まりがないオブジェクト（labels など）に、名前を打ってキーを足す。値は空の文字。 */
function AddKey({ path, value, onEdit }: Omit<NodeProps<JsonObject>, "schema">) {
  const [name, setName] = useState("");
  const where = pathLabel(path) || "一番上";
  return (
    <span>
      <input aria-label={`${where} に足すキー`} value={name} onChange={(e) => setName(e.target.value)} />
      <button
        type="button"
        aria-label={`${where} にキーを足す`}
        disabled={name === "" || Object.hasOwn(value, name)}
        onClick={() => {
          onEdit({ kind: "set", path: [...path, name], value: "" });
          setName("");
        }}
      >
        キーを足す
      </button>
    </span>
  );
}
