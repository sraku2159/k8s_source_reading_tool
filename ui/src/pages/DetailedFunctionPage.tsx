import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router";
import type { DetailedFunction } from "../gen/ui/v1/ui_pb";
import {
  defaultDepth,
  depthChoices,
  depthExplanation,
  describeDepth,
  detailedKey,
  parseFunctionName,
  whenEffectiveNote,
  type DepthRange,
} from "./detailed/detailed";
import { useDetailedFunctions, type DetailedList } from "./detailed/useDetailedFunctions";
import { useComponentList } from "./overview/useComponentList";
import { shortFunction } from "./trace/stepFlow";

/**
 * 詳しく記録する関数のページ。コンポーネントと関数の名前と深さを選んで指定し、指定した関数の深さを変えたり外したり
 * する。指定した関数を通ったステップでは、スタックのすべてのフレームの引数とローカル変数を記録する。
 * ステップのページのフレームから開くと、そのコンポーネントと関数（?component=&function=）が入った状態で開く。
 */
export function DetailedFunctionPage() {
  const { list, actionError, set, remove } = useDetailedFunctions();
  const [done, setDone] = useState<string>();
  const range = list.state === "loaded" ? list.range : undefined;
  const run = (result: Promise<boolean>, message: string) =>
    result.then((ok) => {
      setDone(ok ? message : undefined);
      return ok;
    });
  return (
    <section>
      <h1>詳しく記録する関数</h1>
      <p>
        指定した関数を通ったステップでは、スタックのすべてのフレームの引数とローカル変数を記録します。interface
        の値は具象型も記録します。
      </p>
      <p>{depthExplanation}</p>
      <p>{whenEffectiveNote}</p>
      {range ? (
        <SetForm
          range={range}
          onSet={(component, fn, depth) =>
            run(set(component, fn, depth), `${shortFunction(fn)} を深さ ${depth} で指定しました。`)
          }
        />
      ) : null}
      {actionError ? (
        <p role="alert" aria-label="操作の失敗">
          {actionError}
        </p>
      ) : null}
      {done ? <p role="status">{done}</p> : null}
      <h2>指定した関数</h2>
      <DetailedListView
        list={list}
        onDepth={(f, depth) =>
          void run(set(f.component, f.function, depth), `${shortFunction(f.function)} の深さを ${depth} にしました。`)
        }
        onRemove={(f) => void run(remove(f.component, f.function), `${shortFunction(f.function)} を外しました。`)}
      />
    </section>
  );
}

function SetForm({
  range,
  onSet,
}: {
  range: DepthRange;
  onSet: (component: string, fn: string, depth: number) => Promise<boolean>;
}) {
  const [params] = useSearchParams();
  const components = useComponentList();
  const [component, setComponent] = useState(params.get("component") ?? "");
  const [text, setText] = useState(params.get("function") ?? "");
  const [depth, setDepth] = useState(defaultDepth(range));
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const names = components.state === "loaded" ? components.components.map((c) => c.name) : [];
  // 渡されたコンポーネントが一覧にまだないときも、選んだままにする（一覧を読む前に開いたときなど）。
  const options = component !== "" && !names.includes(component) ? [component, ...names] : names;
  const selected = component || names[0] || "";

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parseFunctionName(text);
    if (!parsed.ok) {
      setInputError(parsed.message);
      return;
    }
    setInputError(undefined);
    setBusy(true);
    void onSet(selected, parsed.function, depth).then((ok) => {
      setBusy(false);
      if (ok) {
        setText("");
      }
    });
  };

  return (
    <form aria-label="詳しく記録する関数を指定する" onSubmit={submit}>
      <label>
        コンポーネント{" "}
        <select value={selected} onChange={(e) => setComponent(e.target.value)} disabled={options.length === 0}>
          {options.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </label>{" "}
      <label>
        関数{" "}
        <input
          type="text"
          value={text}
          size={70}
          placeholder="関数の完全な名前（例: k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment）"
          onChange={(e) => setText(e.target.value)}
        />
      </label>{" "}
      <DepthSelect name="深さ" range={range} value={depth} onChange={setDepth} />{" "}
      <button type="submit" disabled={busy || selected === ""}>
        指定する
      </button>
      {components.state === "failed" ? (
        <p role="alert">コンポーネントの一覧を読めませんでした: {components.message}</p>
      ) : null}
      {inputError ? (
        <p role="alert" aria-label="関数の指定の誤り">
          {inputError}
        </p>
      ) : null}
    </form>
  );
}

/** 深さを選ぶ欄。name は読み上げの名前（例: syncDeployment の深さ）。 */
function DepthSelect({
  name,
  range,
  value,
  onChange,
}: {
  name: string;
  range: DepthRange;
  value: number;
  onChange: (depth: number) => void;
}) {
  return (
    <label>
      深さ{" "}
      <select aria-label={name} value={value} onChange={(e) => onChange(Number(e.target.value))}>
        {depthChoices(range).map((d) => (
          <option key={d} value={d}>
            {d}（{describeDepth(d)}）
          </option>
        ))}
      </select>
    </label>
  );
}

function DetailedListView({
  list,
  onDepth,
  onRemove,
}: {
  list: DetailedList;
  onDepth: (f: DetailedFunction, depth: number) => void;
  onRemove: (f: DetailedFunction) => void;
}) {
  switch (list.state) {
    case "loading":
      return <p>一覧を読んでいます。</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.functions.length === 0) {
        return <p>まだ指定していません。</p>;
      }
      return (
        <ul aria-label="指定した関数">
          {list.functions.map((f) => {
            const name = shortFunction(f.function);
            return (
              <li key={detailedKey(f)} aria-label={`${f.component} の ${name}`}>
                {f.component} <code title={f.function}>{name}</code>{" "}
                <DepthSelect
                  name={`${name} の深さ`}
                  range={list.range}
                  value={f.depth}
                  onChange={(d) => onDepth(f, d)}
                />{" "}
                <button type="button" aria-label={`${name} を外す`} onClick={() => onRemove(f)}>
                  外す
                </button>
              </li>
            );
          })}
        </ul>
      );
  }
}
