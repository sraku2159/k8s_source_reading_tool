import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  Alert,
  Button,
  Code,
  Fieldset,
  Group,
  Paper,
  Radio,
  Stack,
  Text,
  TextInput,
  Textarea,
  Title,
} from "@mantine/core";
import { useState, type FormEvent, type ReactNode } from "react";
import type { ListedProbe, ProbeDefinition, ProbeDefinitionSchema } from "../../gen/ui/v1/ui_pb";
import { EmptyState } from "../../ui/EmptyState";
import { Glyph } from "../../ui/Glyph";
import { actionIcons } from "../../ui/icons";
import { Loading } from "../../ui/Loading";
import { shortFunction } from "../../api/functionName";
import type { ChangeNote } from "./changeNote";
import { ChangeNoteAlert } from "./ChangeNoteAlert";
import {
  describePoint,
  editBlockedReason,
  emptyProbeForm,
  formFromDefinition,
  linePinNote,
  parseProbeForm,
  probeKey,
  probeLabels,
  removedMessage,
  isUnplaced,
  unplacedNote,
  whenEffectiveNote,
  type ExtractRow,
  type ProbeForm,
  type ProbePoint,
} from "./probes";
import { useProbes, type ProbeActionResult, type ProbeList } from "./useProbes";

/**
 * コンポーネント component の観測する箇所を使う部品。組み込みと足した定義を一覧し、外す・戻す・足すができる。
 * 足す定義は組み込みの probes.yaml と同じ項目を書ける。initial は足すフォームの最初の中身。
 */
export function ProbeTools({ component, initial = emptyProbeForm() }: { component: string; initial?: ProbeForm }) {
  const { list, actionError, set, remove, restore } = useProbes(component);
  const [form, setForm] = useState<ProbeForm>(initial);
  // フォームを作り直すための番号。一覧の「コピーして足す」で中身を入れ替えたら増やす。
  const [formKey, setFormKey] = useState(0);
  const [done, setDone] = useState<string>();
  const [note, setNote] = useState<ChangeNote>();

  const run = (result: Promise<ProbeActionResult>, message: string) =>
    result.then((r) => {
      setDone(r.ok ? message : undefined);
      setNote(r.ok ? r.note : undefined);
      return r.ok;
    });
  const edit = (d: ProbeDefinition) => {
    setForm(formFromDefinition(d));
    setFormKey((k) => k + 1);
    setDone(undefined);
    setNote(undefined);
  };

  return (
    <Stack gap="sm">
      <Text size="sm" c="dimmed">
        記録で値を取る位置です。追跡したまま、足したり外したりできます。
      </Text>
      <Text size="sm" c="dimmed">
        {whenEffectiveNote}
      </Text>
      {actionError ? (
        <Alert color="danger" aria-label="操作の失敗">
          {actionError}
        </Alert>
      ) : null}
      {done ? (
        <Text size="sm" role="status">
          {done}
        </Text>
      ) : null}
      {note ? (
        <ChangeNoteAlert
          note={note}
          label="反映できなかった変更"
          lead="変更は受け付けましたが、記録の途中のトレースに反映できなかったものがあります。"
        />
      ) : null}
      <ProbeListView
        list={list}
        onRemove={(p) => void run(remove(p.definition?.id ?? ""), removedMessage(p))}
        onRestore={(p) => void run(restore(p.id), `${p.id} を戻しました。`)}
        onEdit={edit}
      />
      <AddForm
        key={formKey}
        component={component}
        initial={form}
        onSet={(definition) => run(set(definition), `${definition.id ?? ""} を足しました。`)}
      />
    </Stack>
  );
}

function ProbeListView({
  list,
  onRemove,
  onRestore,
  onEdit,
}: {
  list: ProbeList;
  onRemove: (p: ListedProbe) => void;
  onRestore: (p: ProbeDefinition) => void;
  onEdit: (p: ProbeDefinition) => void;
}) {
  switch (list.state) {
    case "loading":
      return <Loading>一覧を読んでいます。</Loading>;
    case "failed":
      return <Alert color="danger">{list.message}</Alert>;
    case "loaded":
      if (list.probes.length === 0) {
        return <EmptyState>このコンポーネントには観測する箇所がありません。</EmptyState>;
      }
      return (
        <Stack component="ul" aria-label="観測する箇所の一覧" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
          {list.probes.map((p) => (
            <ProbeItem key={probeKey(p)} probe={p} onRemove={onRemove} onRestore={onRestore} onEdit={onEdit} />
          ))}
        </Stack>
      );
  }
}

function ProbeItem({
  probe,
  onRemove,
  onRestore,
  onEdit,
}: {
  probe: ListedProbe;
  onRemove: (p: ListedProbe) => void;
  onRestore: (p: ProbeDefinition) => void;
  onEdit: (p: ProbeDefinition) => void;
}) {
  const d = probe.definition;
  if (!d) {
    return null;
  }
  if (probe.missing) {
    return <MissingProbeItem definition={d} onRestore={onRestore} />;
  }
  const blocked = editBlockedReason(probe);
  const unplaced = isUnplaced(probe);
  const note = unplacedNote(probe);
  // 足した定義と、置けなかった組み込みの定義は「直す」。置けた組み込みの定義は「コピーして足す」。
  const editLabel = probe.added || unplaced ? "直す" : "コピーして足す";
  return (
    <Paper component="li" aria-label={d.id} withBorder p="sm" radius="sm">
      <Group justify="space-between" align="flex-start" gap="sm">
        <Stack gap={4} style={{ flex: "1 1 24em", minWidth: 0 }}>
          <Group gap="xs">
            <Code fw={600}>{d.id}</Code>
            <Text component="span" size="xs" c="dimmed">
              （{probeLabels(probe).join("、")}）
            </Text>
          </Group>
          <Text size="sm" style={{ overflowWrap: "anywhere" }}>
            <Code title={d.function}>{shortFunction(d.function)}</Code> の{describePoint(d, unplaced)}
          </Text>
          <Text size="sm" c="dimmed" style={{ overflowWrap: "anywhere" }}>
            ステップの種類 <Code>{d.stepKind}</Code>
            {d.condition !== "" ? (
              <>
                、条件 <Code>{d.condition}</Code>
              </>
            ) : null}
            {d.extract.length > 0 ? (
              <>
                、取り出す値{" "}
                {d.extract.map((e, i) => (
                  <span key={e.name}>
                    {i > 0 ? " " : null}
                    <Code>
                      {e.name}={e.expr}
                    </Code>
                  </span>
                ))}
              </>
            ) : null}
          </Text>
          {d.description !== "" ? <Text size="sm">{d.description}</Text> : null}
          {note !== undefined ? (
            <Alert color="warning" aria-label={`${d.id} を置けない理由`} p="xs">
              {note}
            </Alert>
          ) : null}
          {blocked !== undefined ? (
            <Text size="sm" c="dimmed">
              {blocked}
            </Text>
          ) : null}
        </Stack>
        <Group gap="xs">
          {probe.removed ? (
            <Button
              leftSection={<Glyph icon={actionIcons.undo} />}
              variant="default"
              aria-label={`${d.id} を戻す`}
              onClick={() => onRestore(d)}
            >
              戻す
            </Button>
          ) : (
            <Button
              leftSection={<Glyph icon={actionIcons.detach} />}
              color="danger"
              variant="light"
              aria-label={`${d.id} を外す`}
              onClick={() => onRemove(probe)}
            >
              外す
            </Button>
          )}
          <Button
            leftSection={<Glyph icon={probe.added ? actionIcons.edit : actionIcons.copyAndAdd} />}
            variant="default"
            aria-label={`${d.id} を${editLabel}`}
            disabled={blocked !== undefined}
            onClick={() => onEdit(d)}
          >
            {editLabel}
          </Button>
        </Group>
      </Group>
    </Paper>
  );
}

/**
 * 外した組み込みの定義の ID が、今の組み込みの定義にない行（ツールを新しくしてなくなった ID。ゴールに残した外した ID で
 * 起きる。docs/decisions/0031-goal-store.md の案2）。記録には効かないので、外したことの記録を消す「戻す」だけを出す。
 */
function MissingProbeItem({
  definition: d,
  onRestore,
}: {
  definition: ProbeDefinition;
  onRestore: (p: ProbeDefinition) => void;
}) {
  return (
    <Paper component="li" aria-label={d.id} withBorder p="sm" radius="sm">
      <Group justify="space-between" align="flex-start" gap="sm">
        <Stack gap={4} style={{ flex: "1 1 24em", minWidth: 0 }}>
          <Group gap="xs">
            <Code fw={600}>{d.id}</Code>
            <Text component="span" size="xs" c="dimmed">
              （組み込みに見つからない）
            </Text>
          </Group>
          <Text size="sm">
            外した組み込みの定義ですが、今のツールの組み込みにはこの ID の定義がありません。記録には影響しません。
            「戻す」を押すと、外した状態を取り消し、この行も消えます。
          </Text>
        </Stack>
        <Button
          leftSection={<Glyph icon={actionIcons.undo} />}
          variant="default"
          aria-label={`${d.id} を戻す`}
          onClick={() => onRestore(d)}
        >
          戻す
        </Button>
      </Group>
    </Paper>
  );
}

const pointChoices: { value: ProbePoint; label: string }[] = [
  { value: "entry", label: "関数の入口" },
  { value: "return", label: "関数の戻り" },
  { value: "line", label: "関数の中の行" },
];

function AddForm({
  component,
  initial,
  onSet,
}: {
  component: string;
  initial: ProbeForm;
  onSet: (definition: MessageInitShape<typeof ProbeDefinitionSchema>) => Promise<boolean>;
}) {
  const [form, setForm] = useState(initial);
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const update = (patch: Partial<ProbeForm>) => setForm((f) => ({ ...f, ...patch }));
  const updateRow = (i: number, patch: Partial<ExtractRow>) =>
    setForm((f) => ({ ...f, extract: f.extract.map((r, j) => (j === i ? { ...r, ...patch } : r)) }));

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parseProbeForm(component, form);
    if (!parsed.ok) {
      setInputError(parsed.message);
      return;
    }
    setInputError(undefined);
    setBusy(true);
    void onSet(parsed.definition).then((ok) => {
      setBusy(false);
      if (ok) {
        setForm(emptyProbeForm());
      }
    });
  };

  return (
    <Paper component="form" aria-label="観測する箇所を足す" onSubmit={submit} withBorder p="sm" radius="sm">
      <Stack gap="sm">
        <Title order={3} size="h4">
          観測する箇所を足す
        </Title>
        <Text size="sm" c="dimmed">
          同じ ID の組み込みの定義があれば、その代わりになります。{linePinNote}
        </Text>
        <Group gap="sm" align="flex-start">
          <Field label="ID" value={form.id} onChange={(id) => update({ id })} width="14em" />
          <Field
            label="関数"
            value={form.function}
            placeholder="関数の完全な名前（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）"
            onChange={(fn) => update({ function: fn })}
            width="40em"
            grow
            mono
          />
        </Group>
        <Fieldset legend="観測する位置" variant="unstyled">
          <Stack gap="xs">
            <Group gap="md">
              {pointChoices.map((c) => (
                <Radio
                  key={c.value}
                  name="point"
                  value={c.value}
                  label={c.label}
                  size="xs"
                  checked={form.point === c.value}
                  onChange={() => update({ point: c.value })}
                />
              ))}
            </Group>
            {form.point === "line" ? (
              <Group gap="sm" align="flex-start">
                <Field
                  label="ファイル"
                  value={form.file}
                  placeholder="リポジトリからの相対パス"
                  onChange={(file) => update({ file })}
                  width="28em"
                  grow
                  mono
                />
                <Field
                  label="行"
                  value={form.line}
                  inputMode="numeric"
                  onChange={(line) => update({ line })}
                  width="6em"
                />
              </Group>
            ) : null}
          </Stack>
        </Fieldset>
        <Group gap="sm" align="flex-start">
          <Field
            label="条件"
            value={form.condition}
            placeholder="空なら常に観測する"
            onChange={(condition) => update({ condition })}
            width="28em"
            grow
            mono
          />
          <Field
            label="ステップの種類"
            value={form.stepKind}
            placeholder="例: controller-sync"
            onChange={(stepKind) => update({ stepKind })}
            width="14em"
          />
        </Group>
        <Textarea
          size="xs"
          label="説明"
          description="このステップで何が起きるか（2〜3文。例: どのリソースを、どの関数が、何に書くか）。トレースからサブゴールを下書きするときの説明に使います。空でもかまいません。"
          value={form.description}
          onChange={(e) => update({ description: e.currentTarget.value })}
          autosize
          minRows={2}
          style={{ maxWidth: "60em" }}
        />
        <Fieldset legend="取り出す値" variant="unstyled">
          <Stack gap="xs">
            {form.extract.map((r, i) => (
              <Group key={i} gap="xs" align="center">
                <TextInput
                  size="xs"
                  aria-label={`取り出す値 ${i + 1} の名前`}
                  placeholder="名前"
                  value={r.name}
                  onChange={(e) => updateRow(i, { name: e.currentTarget.value })}
                  w="12em"
                />
                <TextInput
                  size="xs"
                  aria-label={`取り出す値 ${i + 1} の式`}
                  placeholder="式"
                  value={r.expr}
                  onChange={(e) => updateRow(i, { expr: e.currentTarget.value })}
                  styles={monoInput}
                  style={{ flex: "1 1 20em", maxWidth: "32em" }}
                />
                <Button
                  leftSection={<Glyph icon={actionIcons.remove} />}
                  color="danger"
                  variant="subtle"
                  aria-label={`取り出す値 ${i + 1} を消す`}
                  onClick={() => setForm((f) => ({ ...f, extract: f.extract.filter((_, j) => j !== i) }))}
                >
                  消す
                </Button>
              </Group>
            ))}
            <Group>
              <Button
                leftSection={<Glyph icon={actionIcons.add} />}
                variant="default"
                onClick={() => update({ extract: [...form.extract, { name: "", expr: "" }] })}
              >
                取り出す値を増やす
              </Button>
            </Group>
          </Stack>
        </Fieldset>
        <Group>
          <Button leftSection={<Glyph icon={actionIcons.add} />} type="submit" disabled={busy}>
            足す
          </Button>
        </Group>
        {inputError ? (
          <Alert color="danger" aria-label="定義の誤り">
            {inputError}
          </Alert>
        ) : null}
      </Stack>
    </Paper>
  );
}

/** コードを書く入力の文字を等幅にする。 */
const monoInput = { input: { fontFamily: "var(--mantine-font-family-monospace)" } };

/**
 * フォームの1つの文字の入力。label がそのまま入力の名前になる。width は入力の幅の目安で、grow なら横に余りがあるときに
 * 広がる。mono なら等幅の文字で出す（関数名、パス、式）。
 */
function Field({
  label,
  value,
  onChange,
  placeholder,
  inputMode,
  width,
  grow = false,
  mono = false,
}: {
  label: ReactNode;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  inputMode?: "numeric";
  width: string;
  grow?: boolean;
  mono?: boolean;
}) {
  return (
    <TextInput
      size="xs"
      label={label}
      value={value}
      placeholder={placeholder}
      inputMode={inputMode}
      onChange={(e) => onChange(e.currentTarget.value)}
      styles={mono ? monoInput : undefined}
      style={grow ? { flex: `1 1 ${width}`, maxWidth: "60em" } : { width }}
    />
  );
}
