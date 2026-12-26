import {
  Alert,
  Box,
  Button,
  Group,
  NativeSelect,
  Paper,
  Stack,
  Text,
  TextInput,
  Title,
  UnstyledButton,
} from "@mantine/core";
import { useMemo, useState, type ReactNode } from "react";
import { DisclosureGlyph, Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { childSchema, initialValue, missingFields, pathLabel } from "./fields";
import { FieldInput } from "./FieldInput";
import { ErrorDetail } from "../../ui/ErrorDetail";
import { readManifest, updateManifest, type FieldPath, type JsonObject, type ManifestEdit } from "./manifest";
import type { JsonSchema, JsonValue } from "./schema";
import { unexplainedNotice } from "../../api/failure";
import { FailureAlert } from "../../ui/FailureAlert";

/** フォームが受け取るもの。YAML のエディタと同じ YAML を受け取り、編集のたびに onChange で新しい YAML を返す。 */
export interface ManifestFormProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
  schema?: JsonSchema;
}

/**
 * マニフェストのフォーム。YAML を読んでオブジェクトにし、今あるフィールドをツリーの形で出す。値を変えたり、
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
    <Paper component="section" aria-label={label} withBorder p="sm" radius="sm">
      <Stack gap="sm">
        <Title order={2} size="h3">
          {label}
        </Title>
        {read.state === "invalid" ? (
          <Alert color="warning" role="status">
            YAML を読めないので、フォームと同期できません。{read.line === undefined ? null : `${read.line}行目の近く: `}
            {read.problem}。YAML を直すと同期します。
            <ErrorDetail text={read.message} />
          </Alert>
        ) : null}
        {read.state === "not-object" ? (
          <Alert color="warning" role="status">
            YAML の一番上がオブジェクトでないので、フォームでは編集できません
          </Alert>
        ) : null}
        {failure?.text === value ? (
          <FailureAlert failure={unexplainedNotice("フォームの変更を YAML に反映できませんでした", failure.message)} />
        ) : null}
        {read.state === "ok" ? (
          // フィールドが多いと縦に長くなるので、枠の中で送る。
          <Box mah="70vh" style={{ overflowY: "auto" }}>
            <ObjectFields path={[]} value={read.value} schema={schema} onEdit={edit} />
          </Box>
        ) : null}
      </Stack>
    </Paper>
  );
}

interface NodeProps<T extends JsonValue> {
  path: FieldPath;
  value: T;
  schema: JsonSchema | undefined;
  onEdit: (edit: ManifestEdit) => void;
}

/** 子のフィールドや要素の並び。左に線を引いて字下げし、どのフィールドの中かを分かるようにする。 */
function Children({ component, children }: { component: "ul" | "ol"; children: ReactNode }) {
  return (
    <Stack component={component} gap={4} m={0} p={0} style={{ listStyle: "none" }}>
      {children}
    </Stack>
  );
}

/** 中身を出すフィールドの下に置く、字下げした枠。 */
function Nested({ children }: { children: ReactNode }) {
  return (
    <Stack gap={4} mt={4} ml={6} pl="sm" style={{ borderLeft: "1px solid var(--mantine-color-default-border)" }}>
      {children}
    </Stack>
  );
}

/** オブジェクトの今あるフィールドと、フィールドを足す入力。 */
function ObjectFields({ path, value, schema, onEdit }: NodeProps<JsonObject>) {
  return (
    <>
      <Children component="ul">
        {Object.entries(value).map(([k, v]) => (
          <li key={k}>
            <Field name={k} path={[...path, k]} value={v} schema={childSchema(schema, k)} onEdit={onEdit} />
          </li>
        ))}
      </Children>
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
      <Children component="ol">
        {value.map((v, i) => (
          <li key={i}>
            <Field name={`[${i}]`} path={[...path, i]} value={v} schema={childSchema(schema, i)} onEdit={onEdit} />
          </li>
        ))}
      </Children>
      <Group>
        <Button
          leftSection={<Glyph icon={actionIcons.add} size="small" />}
          variant="default"
          size="compact-xs"
          aria-label={`${pathLabel(path)} に要素を足す`}
          onClick={() => onEdit({ kind: "set", path: [...path, value.length], value: initialValue(schema?.items) })}
        >
          要素を足す
        </Button>
      </Group>
    </>
  );
}

/** フィールドの名前。等幅で出し、長い名前は折り返す。 */
function FieldName({ children, bold = false }: { children: ReactNode; bold?: boolean }) {
  return (
    <Text span ff="monospace" size="sm" fw={bold ? 600 : undefined} style={{ overflowWrap: "anywhere" }}>
      {children}
    </Text>
  );
}

/**
 * 1つのフィールドか要素。オブジェクトと配列は名前を押すと中を隠せる形で、中を字下げして続けて出す（はじめは開いておく）。
 * 説明はホバーで出す。
 */
function Field({ name, ...node }: NodeProps<JsonValue> & { name: string }) {
  const { path, value, schema, onEdit } = node;
  const [open, setOpen] = useState(true);
  const remove = (
    <Button
      leftSection={<Glyph icon={actionIcons.remove} size="small" />}
      color="danger"
      variant="light"
      size="compact-xs"
      aria-label={`${pathLabel(path)} を消す`}
      onClick={() => onEdit({ kind: "delete", path })}
    >
      消す
    </Button>
  );
  if (value !== null && typeof value === "object") {
    return (
      <>
        <Group gap="xs" wrap="nowrap">
          <UnstyledButton aria-expanded={open} title={schema?.description} onClick={() => setOpen((o) => !o)}>
            <Group gap={4} wrap="nowrap">
              <Text span c="dimmed" style={{ display: "inline-flex" }}>
                <DisclosureGlyph open={open} size="small" />
              </Text>
              <FieldName bold>{name}</FieldName>
            </Group>
          </UnstyledButton>
          {remove}
        </Group>
        {open ? (
          <Nested>
            {Array.isArray(value) ? <ArrayItems {...node} value={value} /> : <ObjectFields {...node} value={value} />}
          </Nested>
        ) : null}
      </>
    );
  }
  return (
    <Group gap="xs" wrap="nowrap">
      {/* ラベルで入力を囲む。ラベルの title がフィールドの説明（シナリオはこの title を読む）。 */}
      <Group component="label" title={schema?.description} gap="xs" wrap="nowrap" style={{ flex: 1, minWidth: 0 }}>
        <Box style={{ flex: "0 0 auto", minWidth: "6em", maxWidth: "45%" }}>
          <FieldName>{name}</FieldName>
        </Box>
        <Box style={{ flex: 1, minWidth: 0 }}>
          <FieldInput path={path} value={value} schema={schema} onEdit={onEdit} />
        </Box>
      </Group>
      {remove}
    </Group>
  );
}

/** スキーマにあって、まだないフィールドを選んで足す。足す値はデフォルト値か型の空の値。 */
function AddField({ path, value, schema, onEdit }: NodeProps<JsonObject>) {
  const names = missingFields(schema, value);
  if (names.length === 0) {
    return null;
  }
  return (
    <NativeSelect
      size="xs"
      maw={240}
      aria-label={`${pathLabel(path) || "一番上"} にフィールドを足す`}
      value=""
      onChange={(e) => {
        const name = e.currentTarget.value;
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
    </NativeSelect>
  );
}

/** スキーマにフィールドの決まりがないオブジェクト（labels など）に、名前を打ってキーを足す。値は空の文字。 */
function AddKey({ path, value, onEdit }: Omit<NodeProps<JsonObject>, "schema">) {
  const [name, setName] = useState("");
  const where = pathLabel(path) || "一番上";
  return (
    <Group gap="xs" wrap="nowrap">
      <TextInput
        size="xs"
        maw={200}
        placeholder="キー"
        aria-label={`${where} に足すキー`}
        value={name}
        onChange={(e) => setName(e.currentTarget.value)}
        styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }}
      />
      <Button
        leftSection={<Glyph icon={actionIcons.add} size="small" />}
        variant="default"
        size="compact-xs"
        aria-label={`${where} にキーを足す`}
        disabled={name === "" || Object.hasOwn(value, name)}
        onClick={() => {
          onEdit({ kind: "set", path: [...path, name], value: "" });
          setName("");
        }}
      >
        キーを足す
      </Button>
    </Group>
  );
}
