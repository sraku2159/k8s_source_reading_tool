import type { MessageInitShape } from "@bufbuild/protobuf";
import { useState, type FormEvent } from "react";
import { useParams, useSearchParams } from "react-router";
import type { ListedProbe, ProbeDefinition, ProbeDefinitionSchema } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../trace/stepFlow";
import {
  describePoint,
  emptyProbeForm,
  formFromDefinition,
  linePinNote,
  parseProbeForm,
  probeKey,
  probeLabels,
  whenEffectiveNote,
  type ExtractRow,
  type ProbeForm,
  type ProbePoint,
} from "./probes";
import { useProbes, type ProbeActionResult, type ProbeList } from "./useProbes";

/**
 * コンポーネントの観測する箇所のページ（#399）。組み込みと足した定義を一覧し、外す・戻す・足すができる。
 * 足す定義は組み込みの probes.yaml と同じ項目を書ける。?file=&line= で開くと、その行を観測する定義を書き始めた
 * 状態で開く。
 */
export function ProbesPage() {
  const { component = "" } = useParams();
  return <ProbesView key={component} component={component} />;
}

function ProbesView({ component }: { component: string }) {
  const { list, actionError, set, remove, restore } = useProbes(component);
  const [params] = useSearchParams();
  const [form, setForm] = useState<ProbeForm>(() => initialForm(params));
  // フォームを作り直すための番号。一覧の「コピーして足す」で中身を入れ替えたら増やす。
  const [formKey, setFormKey] = useState(0);
  const [done, setDone] = useState<string>();
  const [note, setNote] = useState<string>();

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
    <section>
      <h2>観測する箇所</h2>
      <p>記録で値を取る位置です。追跡したまま、足したり外したりできます。</p>
      <p>{whenEffectiveNote}</p>
      {actionError ? (
        <p role="alert" aria-label="操作の失敗">
          {actionError}
        </p>
      ) : null}
      {done ? <p role="status">{done}</p> : null}
      {note ? (
        <p role="alert" aria-label="反映できなかった変更">
          {note}
        </p>
      ) : null}
      <ProbeListView
        list={list}
        onRemove={(p) => void run(remove(p.id), `${p.id} を外しました。`)}
        onRestore={(p) => void run(restore(p.id), `${p.id} を戻しました。`)}
        onEdit={edit}
      />
      <AddForm
        key={formKey}
        component={component}
        initial={form}
        onSet={(definition) => run(set(definition), `${definition.id ?? ""} を足しました。`)}
      />
    </section>
  );
}

/** ?file=&line= があれば、その行を観測する定義を書き始めたフォームにする。 */
function initialForm(params: URLSearchParams): ProbeForm {
  const file = params.get("file");
  const line = params.get("line");
  return file && line ? { ...emptyProbeForm(), point: "line", file, line } : emptyProbeForm();
}

function ProbeListView({
  list,
  onRemove,
  onRestore,
  onEdit,
}: {
  list: ProbeList;
  onRemove: (p: ProbeDefinition) => void;
  onRestore: (p: ProbeDefinition) => void;
  onEdit: (p: ProbeDefinition) => void;
}) {
  switch (list.state) {
    case "loading":
      return <p>一覧を読んでいます。</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.probes.length === 0) {
        return <p>このコンポーネントには観測する箇所がありません。</p>;
      }
      return (
        <ul aria-label="観測する箇所の一覧">
          {list.probes.map((p) => (
            <ProbeItem key={probeKey(p)} probe={p} onRemove={onRemove} onRestore={onRestore} onEdit={onEdit} />
          ))}
        </ul>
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
  onRemove: (p: ProbeDefinition) => void;
  onRestore: (p: ProbeDefinition) => void;
  onEdit: (p: ProbeDefinition) => void;
}) {
  const d = probe.definition;
  if (!d) {
    return null;
  }
  return (
    <li aria-label={d.id}>
      <code>{d.id}</code>（{probeLabels(probe).join("、")}）:{" "}
      <code title={d.function}>{shortFunction(d.function)}</code> の{describePoint(d)}、ステップの種類{" "}
      <code>{d.stepKind}</code>
      {d.condition !== "" ? (
        <>
          、条件 <code>{d.condition}</code>
        </>
      ) : null}
      {d.extract.length > 0 ? (
        <>
          、取り出す値{" "}
          {d.extract.map((e) => (
            <code key={e.name}>
              {e.name}={e.expr}{" "}
            </code>
          ))}
        </>
      ) : null}{" "}
      {probe.removed ? (
        <button type="button" aria-label={`${d.id} を戻す`} onClick={() => onRestore(d)}>
          戻す
        </button>
      ) : (
        <button type="button" aria-label={`${d.id} を外す`} onClick={() => onRemove(d)}>
          外す
        </button>
      )}{" "}
      <button type="button" aria-label={`${d.id} をコピーして足す`} onClick={() => onEdit(d)}>
        {probe.added ? "直す" : "コピーして足す"}
      </button>
    </li>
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
    <form aria-label="観測する箇所を足す" onSubmit={submit}>
      <h3>観測する箇所を足す</h3>
      <p>同じ ID の組み込みの定義があれば、その代わりになります。{linePinNote}</p>
      <label>
        ID <input type="text" value={form.id} onChange={(e) => update({ id: e.target.value })} />
      </label>{" "}
      <label>
        関数{" "}
        <input
          type="text"
          value={form.function}
          size={70}
          placeholder="関数の完全な名前（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）"
          onChange={(e) => update({ function: e.target.value })}
        />
      </label>
      <fieldset>
        <legend>観測する位置</legend>
        {pointChoices.map((c) => (
          <label key={c.value}>
            <input
              type="radio"
              name="point"
              value={c.value}
              checked={form.point === c.value}
              onChange={() => update({ point: c.value })}
            />
            {c.label}{" "}
          </label>
        ))}
        {form.point === "line" ? (
          <>
            <label>
              ファイル{" "}
              <input
                type="text"
                value={form.file}
                size={50}
                placeholder="リポジトリからの相対パス"
                onChange={(e) => update({ file: e.target.value })}
              />
            </label>{" "}
            <label>
              行{" "}
              <input
                type="text"
                inputMode="numeric"
                value={form.line}
                size={6}
                onChange={(e) => update({ line: e.target.value })}
              />
            </label>
          </>
        ) : null}
      </fieldset>
      <label>
        条件{" "}
        <input
          type="text"
          value={form.condition}
          size={50}
          placeholder="空なら常に観測する"
          onChange={(e) => update({ condition: e.target.value })}
        />
      </label>{" "}
      <label>
        ステップの種類{" "}
        <input
          type="text"
          value={form.stepKind}
          placeholder="例: controller-sync"
          onChange={(e) => update({ stepKind: e.target.value })}
        />
      </label>
      <fieldset>
        <legend>取り出す値</legend>
        {form.extract.map((r, i) => (
          <div key={i}>
            <label>
              名前{" "}
              <input
                type="text"
                aria-label={`取り出す値 ${i + 1} の名前`}
                value={r.name}
                onChange={(e) => updateRow(i, { name: e.target.value })}
              />
            </label>{" "}
            <label>
              式{" "}
              <input
                type="text"
                aria-label={`取り出す値 ${i + 1} の式`}
                value={r.expr}
                onChange={(e) => updateRow(i, { expr: e.target.value })}
              />
            </label>{" "}
            <button
              type="button"
              aria-label={`取り出す値 ${i + 1} を消す`}
              onClick={() => setForm((f) => ({ ...f, extract: f.extract.filter((_, j) => j !== i) }))}
            >
              消す
            </button>
          </div>
        ))}
        <button type="button" onClick={() => update({ extract: [...form.extract, { name: "", expr: "" }] })}>
          取り出す値を増やす
        </button>
      </fieldset>
      <button type="submit" disabled={busy}>
        足す
      </button>
      {inputError ? (
        <p role="alert" aria-label="定義の誤り">
          {inputError}
        </p>
      ) : null}
    </form>
  );
}
