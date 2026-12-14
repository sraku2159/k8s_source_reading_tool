import { Checkbox, NativeSelect, TextInput } from "@mantine/core";
import { useState } from "react";
import { formatInput, inputKind, parseInput, pathLabel, type InputKind } from "./fields";
import type { FieldPath, ManifestEdit } from "./manifest";
import type { JsonSchema, JsonValue } from "./schema";

/** フォームの1つの値を編集する部品が受け取るもの。 */
export interface FieldInputProps {
  path: FieldPath;
  value: JsonValue;
  schema: JsonSchema | undefined;
  onEdit: (edit: ManifestEdit) => void;
}

/** 文字、数、真偽、選択肢の値を1つ編集する。入力の仕方はスキーマの型と選択肢から決める。 */
export function FieldInput(props: FieldInputProps) {
  const kind = inputKind(props.schema, props.value);
  switch (kind) {
    case "enum":
      return <EnumInput {...props} />;
    case "boolean":
      return (
        <Checkbox
          size="xs"
          aria-label={pathLabel(props.path)}
          checked={props.value === true}
          onChange={(e) => props.onEdit({ kind: "set", path: props.path, value: e.currentTarget.checked })}
        />
      );
    default:
      return <TypedInput {...props} kind={kind} />;
  }
}

/** 選択肢から選ぶ。今の値が選択肢になければ、それも選べる形で出す。 */
function EnumInput({ path, value, schema, onEdit }: FieldInputProps) {
  const choices = schema?.enum ?? [];
  const options = choices.some((c) => c === value) ? choices : [value, ...choices];
  return (
    <NativeSelect
      size="xs"
      aria-label={pathLabel(path)}
      value={String(options.findIndex((o) => o === value))}
      onChange={(e) => onEdit({ kind: "set", path, value: options[Number(e.currentTarget.value)] })}
    >
      {options.map((o, i) => (
        <option key={i} value={String(i)}>
          {formatInput(o)}
        </option>
      ))}
    </NativeSelect>
  );
}

/**
 * 文字か数を打って編集する。型に合う文字になるたびに値を返す。数の入力で途中まで打った文字（空や - など）は
 * YAML に返さず、入力から離れるまで打ったまま出す。
 */
function TypedInput({ path, value, onEdit, kind }: FieldInputProps & { kind: Exclude<InputKind, "enum" | "boolean"> }) {
  const [draft, setDraft] = useState<string | null>(null);
  const numeric = kind === "integer" || kind === "number";
  return (
    <TextInput
      size="xs"
      type={numeric ? "number" : "text"}
      aria-label={pathLabel(path)}
      value={draft ?? formatInput(value)}
      onChange={(e) => {
        const text = e.currentTarget.value;
        setDraft(text);
        const parsed = parseInput(kind, text);
        if (parsed !== undefined) {
          onEdit({ kind: "set", path, value: parsed });
        }
      }}
      onBlur={() => setDraft(null)}
      styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
    />
  );
}
