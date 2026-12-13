import { useState, type FormEvent } from "react";
import { useSearchParams } from "react-router";
import type { DetailedFunction } from "../gen/ui/v1/ui_pb";
import {
  detailedKey,
  effectiveLimit,
  limitChoices,
  limitExplanation,
  limitLabel,
  parseFunctionName,
  whenEffectiveNote,
  type CaptureLimits,
} from "./detailed/detailed";
import { useDetailedFunctions, type DetailedList } from "./detailed/useDetailedFunctions";
import { ComponentListError, ComponentSelect, useComponentChoice } from "./overview/ComponentSelect";
import { shortFunction } from "./trace/stepFlow";

/**
 * 詳しく記録する関数のページ。コンポーネントと関数の名前と、スナップショットを取る回数を選んで指定し、指定した関数の
 * 回数を変えたり外したりする。指定した関数を通ったステップでは、スタックのすべてのフレームの引数とローカル変数を記録する。
 * ステップのページのフレームから開くと、そのコンポーネントと関数（?component=&function=）が入った状態で開く。
 */
export function DetailedFunctionPage() {
  const { list, actionError, set, remove } = useDetailedFunctions();
  const [done, setDone] = useState<string>();
  const limits = list.state === "loaded" ? list.limits : undefined;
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
        の値は、入っている値の型も記録します。
      </p>
      {limits ? <p>{limitExplanation(limits)}</p> : null}
      <p>{whenEffectiveNote}</p>
      {limits ? (
        <SetForm
          limits={limits}
          onSet={(component, fn, limit) =>
            run(
              set(component, fn, limit),
              `${shortFunction(fn)} を指定しました。スナップショットを取る回数は ${limit} です。`,
            )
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
        onLimit={(f, limit) =>
          void run(
            set(f.component, f.function, limit),
            `${shortFunction(f.function)} のスナップショットを取る回数を ${limit} にしました。`,
          )
        }
        onRemove={(f) => void run(remove(f.component, f.function), `${shortFunction(f.function)} を外しました。`)}
      />
    </section>
  );
}

function SetForm({
  limits,
  onSet,
}: {
  limits: CaptureLimits;
  onSet: (component: string, fn: string, limit: number) => Promise<boolean>;
}) {
  const [params] = useSearchParams();
  const choice = useComponentChoice(params.get("component") ?? "");
  const [text, setText] = useState(params.get("function") ?? "");
  const [limit, setLimit] = useState(limits.defaultLimit);
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const { selected } = choice;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parseFunctionName(text);
    if (!parsed.ok) {
      setInputError(parsed.message);
      return;
    }
    setInputError(undefined);
    setBusy(true);
    void onSet(selected, parsed.function, limit).then((ok) => {
      setBusy(false);
      if (ok) {
        setText("");
      }
    });
  };

  return (
    <form aria-label="詳しく記録する関数を指定する" onSubmit={submit}>
      <ComponentSelect choice={choice} />{" "}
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
      <LimitSelect name="スナップショットを取る回数" limits={limits} value={limit} onChange={setLimit} />{" "}
      <button type="submit" disabled={busy || selected === ""}>
        指定する
      </button>
      <ComponentListError choice={choice} />
      {inputError ? (
        <p role="alert" aria-label="関数の指定の誤り">
          {inputError}
        </p>
      ) : null}
    </form>
  );
}

/** スナップショットを取る回数を選ぶフィールド。name は読み上げの名前（例: syncDeployment のスナップショットを取る回数）。 */
function LimitSelect({
  name,
  limits,
  value,
  onChange,
}: {
  name: string;
  limits: CaptureLimits;
  value: number;
  onChange: (limit: number) => void;
}) {
  return (
    <label>
      スナップショットを取る回数{" "}
      <select aria-label={name} value={value} onChange={(e) => onChange(Number(e.target.value))}>
        {limitChoices(limits).map((n) => (
          <option key={n} value={n}>
            {limitLabel(n, limits)}
          </option>
        ))}
      </select>
    </label>
  );
}

function DetailedListView({
  list,
  onLimit,
  onRemove,
}: {
  list: DetailedList;
  onLimit: (f: DetailedFunction, limit: number) => void;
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
                <LimitSelect
                  name={`${name} のスナップショットを取る回数`}
                  limits={list.limits}
                  value={effectiveLimit(f, list.limits)}
                  onChange={(n) => onLimit(f, n)}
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
