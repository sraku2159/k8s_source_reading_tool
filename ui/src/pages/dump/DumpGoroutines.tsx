import { useCallback, useState } from "react";
import type { SnapshotGoroutine } from "../../gen/ui/v1/ui_pb";
import { shortFunction } from "../trace/stepFlow";
import { FramePosition, StackFrames } from "../values/StackFrames";
import { type DumpReader, filterGoroutines, goroutineLimit, putFirst } from "./dumpReader";
import { useDumpGoroutines, useDumpStack } from "./useDump";

/**
 * ダンプを取った瞬間の goroutine を並べ、開いた goroutine のスタックと、各フレームの引数とローカル変数を出す。
 * まだ読んでいない値の中身は、ボタンで読む。entry の goroutine（詳しく記録する関数を呼んだ goroutine）があれば、先頭に出して
 * はじめから開いておく。ダンプを替えるときは key に reader.key を渡して作り直す（絞り込みと開いた状態を捨てるため）。
 */
export function DumpGoroutines({ reader, entry }: { reader: DumpReader; entry?: bigint }) {
  const goroutines = useDumpGoroutines(reader);
  const [query, setQuery] = useState("");
  switch (goroutines.state) {
    case "loading":
      return <p>ダンプを開いて goroutine の一覧を取得中です。初めて開くときは時間がかかることがあります</p>;
    case "failed":
      return <p role="alert">{goroutines.message}</p>;
    case "loaded": {
      const matched = putFirst(filterGoroutines(goroutines.goroutines, query), entry);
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
              <GoroutineItem key={g.id.toString()} goroutine={g} reader={reader} isEntry={g.id === entry} />
            ))}
          </ol>
        </>
      );
    }
  }
}

function GoroutineItem({
  goroutine,
  reader,
  isEntry,
}: {
  goroutine: SnapshotGoroutine;
  reader: DumpReader;
  isEntry: boolean;
}) {
  const [open, setOpen] = useState(isEntry);
  const label = `goroutine ${goroutine.id.toString()}`;
  return (
    <li aria-label={label}>
      <button type="button" aria-expanded={open} aria-label={`${label} を開く`} onClick={() => setOpen((o) => !o)}>
        {open ? "▾" : "▸"}
      </button>{" "}
      <strong>{label}</strong>
      {isEntry ? "（この関数を呼んだ goroutine）" : null} <FramePosition frame={goroutine.current} />
      {goroutine.start ? (
        <>
          {" ・ goroutine を始めた関数 "}
          <code title={goroutine.start}>{shortFunction(goroutine.start)}</code>
        </>
      ) : null}
      {open ? <StackView reader={reader} goroutine={goroutine.id} /> : null}
    </li>
  );
}

function StackView({ reader, goroutine }: { reader: DumpReader; goroutine: bigint }) {
  const [tick, setTick] = useState(0);
  const stack = useDumpStack(reader, goroutine, tick);
  const load = useCallback((ref: string) => reader.loadValue(ref), [reader]);
  switch (stack.state) {
    case "loading":
      return <p>スタックを取得中</p>;
    case "failed":
      return <p role="alert">{stack.message}</p>;
    case "loaded":
      return (
        <div>
          <StackFrames
            key={tick}
            label={`goroutine ${goroutine.toString()} のスタック`}
            frames={stack.frames}
            values={stack.values}
            load={load}
            component={reader.component}
          />
          <button type="button" onClick={() => setTick((t) => t + 1)}>
            スタックを開き直す
          </button>
        </div>
      );
  }
}
