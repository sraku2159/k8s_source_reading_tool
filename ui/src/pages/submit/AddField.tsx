import { Button } from "@mantine/core";
import { DescribedPicker } from "../../ui/DescribedPicker";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { childSchema, fieldChoices, initialValue, pathLabel } from "./fields";
import type { FieldPath, JsonObject, ManifestEdit } from "./manifest";
import type { JsonSchema } from "./schema";

/**
 * スキーマにあって YAML にまだないフィールドを、型と説明を読みながら選んで足す。最初の値は initialValue で決める。足せる
 * フィールドの数をボタンに出し、1つもなければボタンも出さない。
 */
export function AddField({
  path,
  value,
  schema,
  onEdit,
}: {
  path: FieldPath;
  value: JsonObject;
  schema: JsonSchema;
  onEdit: (edit: ManifestEdit) => void;
}) {
  const choices = fieldChoices(schema, value);
  if (choices.length === 0) {
    return null;
  }
  const where = pathLabel(path) || "一番上";
  return (
    <DescribedPicker
      items={choices}
      note={`${pathLabel(path) || "YAML の一番上"} に足すフィールドを選びます。選ぶと、YAML にそのフィールドが入ります。最初の値は OpenAPI のデフォルト値で、デフォルト値がなければ 0、false、空の文字などになります。説明文は、クラスタの OpenAPI に書いてある英語の文です。`}
      searchLabel="足すフィールドを探す"
      onChoose={(name) =>
        onEdit({ kind: "set", path: [...path, name], value: initialValue(childSchema(schema, name)) })
      }
      target={(toggle) => (
        <Button
          leftSection={<Glyph icon={actionIcons.add} size="small" />}
          variant="default"
          size="compact-xs"
          aria-label={`${where} にフィールドを足す（あと ${choices.length} 個）`}
          onClick={toggle}
        >
          フィールドを足す（あと {choices.length} 個）
        </Button>
      )}
    />
  );
}
