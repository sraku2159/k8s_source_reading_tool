import { useState } from "react";
import { Link, useParams } from "react-router";
import type { Frame, FrameValues } from "../gen/common/v1/common_pb";
import type { SnapshotGoroutine } from "../gen/ui/v1/ui_pb";
import { filterGoroutines, goroutineLimit } from "./snapshot/snapshotDump";
import { snapshotsUrl } from "./snapshot/snapshots";
import { useLoadSnapshotValue, useSnapshotGoroutines, useSnapshotStack } from "./snapshot/useSnapshotDump";
import { shortFunction } from "./trace/stepFlow";
import { ValueList, type LoadValue } from "./values/ValueTree";

/**
 * スナップショットの1つのコンポーネントのダンプの中を見るページ。取った瞬間の goroutine を並べ、開いた goroutine の
 * スタックと、各フレームの引数とローカル変数を出す。まだ読んでいない値の中身は、ボタンで読む。
 * ダンプは箱のエージェントが開く（docs/decisions/0011-snapshot-storage.md）。開くのに時間がかかることがある。
 */
export function SnapshotDumpPage() {
  const { snapshotId = "", component = "" } = useParams();
  return (
    <section>
      <h1>
        スナップショット {snapshotId} の {component}
      </h1>
      <p>
        スナップショットを取った瞬間の goroutine です。開くと、そのスタックと引数・ローカル変数を出します。
        <Link to={snapshotsUrl(snapshotId)}>スナップショットの一覧に戻る</Link>
      </p>
      <GoroutineSection key={`${snapshotId}\n${component}`} snapshotId={snapshotId} component={component} />
    </section>
  );
}

function GoroutineSection({ snapshotId, component }: { snapshotId: string; component: string }) {
  const goroutines = useSnapshotGoroutines(snapshotId, component);
  const load = useLoadSnapshotValue(snapshotId, component);
  const [query, setQuery] = useState("");
  switch (goroutines.state) {
    case "loading":
      return <p>ダンプを開いて goroutine の一覧を取得中です。初めて開くときは時間がかかることがあります</p>;
    case "failed":
      return <p role="alert">{goroutines.message}</p>;
    case "loaded": {
      const matched = filterGoroutines(goroutines.goroutines, query);
      const shown = matched.slice(0, goroutineLimit);
      return (
        <>
          <label>
            絞り込み{" "}
            <input
              type="search"
              value={query}
              placeholder="関数名、ファイル、ID"
              onChange={(e) => setQuery(e.target.value)}
            />
          </label>
          <p aria-label="goroutine の数">
            {query.trim() === ""
              ? `goroutine は ${goroutines.goroutines.length} 個です`
              : `${goroutines.goroutines.length} 個のうち ${matched.length} 個が一致しました`}
            {matched.length > shown.length ? `。先頭の ${shown.length} 個を出しています。絞り込んでください` : ""}
          </p>
          <ol aria-label="goroutine" style={{ listStyle: "none" }}>
            {shown.map((g) => (
              <GoroutineItem
                key={g.id.toString()}
                goroutine={g}
                snapshotId={snapshotId}
                component={component}
                load={load}
              />
            ))}
          </ol>
        </>
      );
    }
  }
}

function GoroutineItem({
  goroutine,
  snapshotId,
  component,
  load,
}: {
  goroutine: SnapshotGoroutine;
  snapshotId: string;
  component: string;
  load: LoadValue;
}) {
  const [open, setOpen] = useState(false);
  const label = `goroutine ${goroutine.id.toString()}`;
  return (
    <li aria-label={label}>
      <button type="button" aria-expanded={open} aria-label={`${label} を開く`} onClick={() => setOpen((o) => !o)}>
        {open ? "▾" : "▸"}
      </button>{" "}
      <strong>{label}</strong> <FramePosition frame={goroutine.current} />
      {goroutine.start ? (
        <>
          {" ・ 始めた関数 "}
          <code title={goroutine.start}>{shortFunction(goroutine.start)}</code>
        </>
      ) : null}
      {open ? <StackView snapshotId={snapshotId} component={component} goroutine={goroutine.id} load={load} /> : null}
    </li>
  );
}

function FramePosition({ frame }: { frame: Frame | undefined }) {
  const name = shortFunction(frame?.function ?? "") || "（分からない関数）";
  return (
    <>
      <code title={frame?.function}>{name}</code>
      {frame?.file ? ` ${frame.file}:${frame.line}` : null}
    </>
  );
}

function StackView({
  snapshotId,
  component,
  goroutine,
  load,
}: {
  snapshotId: string;
  component: string;
  goroutine: bigint;
  load: LoadValue;
}) {
  const [tick, setTick] = useState(0);
  const stack = useSnapshotStack(snapshotId, component, goroutine, tick);
  switch (stack.state) {
    case "loading":
      return <p>スタックを取得中</p>;
    case "failed":
      return <p role="alert">{stack.message}</p>;
    case "loaded":
      return (
        <div>
          <ol aria-label={`goroutine ${goroutine.toString()} のスタック`}>
            {stack.frames.map((frame, i) => (
              <FrameItem key={`${tick}-${i}`} frame={frame} values={stack.values[i]} load={load} />
            ))}
          </ol>
          <button type="button" onClick={() => setTick((t) => t + 1)}>
            スタックを開き直す
          </button>
        </div>
      );
  }
}

function FrameItem({ frame, values, load }: { frame: Frame; values: FrameValues | undefined; load: LoadValue }) {
  const [open, setOpen] = useState(false);
  const name = shortFunction(frame.function) || "（分からない関数）";
  const hasValues = values !== undefined && values.args.length + values.locals.length > 0;
  return (
    <li>
      <FramePosition frame={frame} />
      {hasValues ? (
        <>
          {" "}
          <button
            type="button"
            aria-expanded={open}
            aria-label={`${name} の引数とローカル変数`}
            onClick={() => setOpen((o) => !o)}
          >
            {open ? "▾" : "▸"} 引数とローカル変数
          </button>
          {open ? (
            <div>
              <ValueList label="引数" values={values.args} load={load} />
              <ValueList label="ローカル変数" values={values.locals} load={load} />
            </div>
          ) : null}
        </>
      ) : null}
    </li>
  );
}
