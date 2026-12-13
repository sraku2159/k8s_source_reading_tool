import { useState, type FormEvent } from "react";
import type { Breakpoint, BreakpointStopped } from "../gen/ui/v1/ui_pb";
import {
  describeLocation,
  describeStopLocation,
  overlapNotice,
  parseLocation,
  sortedStops,
  stopKey,
} from "./breakpoint/breakpoints";
import { useBreakpointStack, useLoadBreakpointValue } from "./breakpoint/useBreakpointStack";
import { useBreakpoints } from "./breakpoint/useBreakpoints";
import { useComponentList } from "./overview/useComponentList";
import { formatClock } from "./trace/traceView";
import { StackFrames } from "./values/StackFrames";

/**
 * ブレークポイントのページ。コンポーネントを選んで関数か「ファイル:行」にブレークポイントを置き、止まったら
 * そのコンポーネントのスタックと引数・ローカル変数を出し、続きを実行する。置いたものは外せる。
 * 止まったことと動き出したことはイベントで届くので、ほかのページで止まっても、開けばここに出る。
 */
export function BreakpointPage() {
  const { list, stops, actionError, set, clear, resume } = useBreakpoints();
  const breakpoints = list.state === "loaded" ? list.breakpoints : [];
  return (
    <section>
      <h1>ブレークポイント</h1>
      <p>
        止めたいコンポーネントと位置を選んで置きます。処理がそこを通るとコンポーネントが止まり、スタックと値を見られます。止まっているあいだ、そのコンポーネントは応答しません。
      </p>
      <SetForm onSet={set} />
      {actionError ? (
        <p role="alert" aria-label="操作の失敗">
          {actionError}
        </p>
      ) : null}
      <StopsSection stops={sortedStops(stops)} breakpoints={breakpoints} onResume={resume} />
      <h2>置いたブレークポイント</h2>
      <BreakpointListView list={list} onClear={clear} />
    </section>
  );
}

function SetForm({ onSet }: { onSet: ReturnType<typeof useBreakpoints>["set"] }) {
  const components = useComponentList();
  const [component, setComponent] = useState("");
  const [text, setText] = useState("");
  const [inputError, setInputError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const names = components.state === "loaded" ? components.components.map((c) => c.name) : [];
  const selected = component || names[0] || "";

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const parsed = parseLocation(text);
    if (!parsed.ok) {
      setInputError(parsed.message);
      return;
    }
    setInputError(undefined);
    setBusy(true);
    void onSet(selected, parsed.location).then((ok) => {
      setBusy(false);
      if (ok) {
        setText("");
      }
    });
  };

  return (
    <form aria-label="ブレークポイントを置く" onSubmit={submit}>
      <label>
        コンポーネント{" "}
        <select value={selected} onChange={(e) => setComponent(e.target.value)} disabled={names.length === 0}>
          {names.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      </label>{" "}
      <label>
        位置{" "}
        <input
          type="text"
          value={text}
          size={60}
          placeholder="関数の名前か ファイル:行（例: pkg/controller/deployment/deployment_controller.go:590）"
          onChange={(e) => setText(e.target.value)}
        />
      </label>{" "}
      <button type="submit" disabled={busy || selected === ""}>
        置く
      </button>
      {components.state === "failed" ? (
        <p role="alert">コンポーネントの一覧を読めませんでした: {components.message}</p>
      ) : null}
      {inputError ? (
        <p role="alert" aria-label="位置の指定の誤り">
          {inputError}
        </p>
      ) : null}
    </form>
  );
}

function StopsSection({
  stops,
  breakpoints,
  onResume,
}: {
  stops: readonly BreakpointStopped[];
  breakpoints: readonly Breakpoint[];
  onResume: (component: string) => Promise<boolean>;
}) {
  if (stops.length === 0) {
    return <p aria-label="止まっているコンポーネント">止まっているコンポーネントはありません</p>;
  }
  return (
    <ol aria-label="止まっているコンポーネント" style={{ listStyle: "none" }}>
      {stops.map((s) => (
        <StopItem key={stopKey(s)} stop={s} breakpoints={breakpoints} onResume={onResume} />
      ))}
    </ol>
  );
}

function StopItem({
  stop,
  breakpoints,
  onResume,
}: {
  stop: BreakpointStopped;
  breakpoints: readonly Breakpoint[];
  onResume: (component: string) => Promise<boolean>;
}) {
  const [resuming, setResuming] = useState(false);
  const stack = useBreakpointStack(stop.component, stopKey(stop));
  const load = useLoadBreakpointValue(stop.component);
  return (
    <li aria-label={`${stop.component} の止まり`}>
      <strong>{stop.component}</strong> が <code>{describeStopLocation(stop, breakpoints)}</code>{" "}
      で止まっています（goroutine {stop.goroutine.toString()}、{formatClock(stop.time)}）{" "}
      <button
        type="button"
        disabled={resuming}
        onClick={() => {
          setResuming(true);
          void onResume(stop.component).then(() => setResuming(false));
        }}
      >
        続ける
      </button>
      {stack.state === "loading" ? <p>スタックを取得中</p> : null}
      {stack.state === "failed" ? <p role="alert">{stack.message}</p> : null}
      {stack.state === "loaded" ? (
        <StackFrames
          label={`${stop.component} のスタック`}
          frames={stack.frames}
          values={stack.values}
          load={load}
          component={stop.component}
        />
      ) : null}
    </li>
  );
}

function BreakpointListView({
  list,
  onClear,
}: {
  list: ReturnType<typeof useBreakpoints>["list"];
  onClear: (id: string) => Promise<boolean>;
}) {
  switch (list.state) {
    case "loading":
      return <p>ブレークポイントの一覧を取得中</p>;
    case "failed":
      return <p role="alert">{list.message}</p>;
    case "loaded":
      if (list.breakpoints.length === 0) {
        return <p>ブレークポイントはまだありません</p>;
      }
      return (
        <ul aria-label="置いたブレークポイント">
          {list.breakpoints.map((b) => (
            <li key={b.id} aria-label={`ブレークポイント ${b.id}`}>
              {b.component}: <code>{describeLocation(b.location)}</code>{" "}
              <button type="button" aria-label={`ブレークポイント ${b.id} を外す`} onClick={() => void onClear(b.id)}>
                外す
              </button>
              <OverlapNote breakpoint={b} />
            </li>
          ))}
        </ul>
      );
  }
}

/** 観測する箇所と同じ行に置いたブレークポイントの知らせ（止まらないので1行ずらしてもらう）。重ならなければ何も出さない。 */
function OverlapNote({ breakpoint }: { breakpoint: Breakpoint }) {
  const notice = overlapNotice(breakpoint);
  return notice ? (
    <p role="note" aria-label={`ブレークポイント ${breakpoint.id} の知らせ`}>
      {notice}
    </p>
  ) : null;
}
