import { useState } from "react";
import { errorText } from "../../api/failure";
import type { Value } from "../../gen/common/v1/common_pb";
import {
  beyondRecordedDepthNote,
  describeValueText,
  describeValueType,
  hasChildren,
  hasUnreadContent,
} from "../trace/stepValues";

/**
 * まだ読んでいない値の中身（Value.ref）を読む関数。失敗したときは、表示する文を message に持つ Error で reject する。
 * 渡さなければ、中身を読むボタンを出さず、記録したときに読んだところより先だと知らせる（記録した値は、記録のあとからは読めない）。
 */
export type LoadValue = (ref: string) => Promise<Value>;

/** 引数やローカル変数のような値の並び。空なら何も出さない。 */
export function ValueList({ label, values, load }: { label: string; values: readonly Value[]; load?: LoadValue }) {
  if (values.length === 0) {
    return null;
  }
  return (
    <div>
      {label}
      <ul aria-label={label} style={{ listStyle: "none" }}>
        {values.map((value, i) => (
          <ValueItem key={i} value={value} load={load} />
        ))}
      </ul>
    </div>
  );
}

type Loading = { state: "idle" } | { state: "loading" } | { state: "failed"; message: string };

/**
 * 値の木の1つ。子の値（構造体のフィールド、ポインタの先など）があれば、開いて出す。まだ読んでいない中身があり、
 * load があれば、中身を読むボタンを出し、読めたら読んだ値に置き換えて開く。
 */
function ValueItem({ value, load }: { value: Value; load?: LoadValue }) {
  const [open, setOpen] = useState(false);
  const [loaded, setLoaded] = useState<Value>();
  const [loading, setLoading] = useState<Loading>({ state: "idle" });
  const shown = loaded ? withName(loaded, value.name) : value;
  const type = describeValueType(shown);
  const text = describeValueText(shown);
  const unread = hasUnreadContent(shown);
  const readContent = (ref: string, read: LoadValue) => {
    setLoading({ state: "loading" });
    read(ref).then(
      (v) => {
        setLoaded(v);
        setLoading({ state: "idle" });
        setOpen(true);
      },
      (err: unknown) => setLoading({ state: "failed", message: errorText(err) }),
    );
  };
  const line = (
    <>
      <code>{shown.name || "（名前なし）"}</code>
      {type ? (
        <>
          {" "}
          <code>{type}</code>
        </>
      ) : null}
      {text ? (
        <>
          {" "}
          = <code>{text}</code>
        </>
      ) : null}
      {unread && !load ? beyondRecordedDepthNote : null}
      {unread && load ? (
        <>
          {" "}
          <button
            type="button"
            disabled={loading.state === "loading"}
            aria-label={`${shown.name} の中身を読む`}
            onClick={() => readContent(shown.ref, load)}
          >
            {loading.state === "loading" ? "中身を読んでいます" : "中身を読む"}
          </button>
        </>
      ) : null}
      {loading.state === "failed" ? (
        <span role="alert" aria-label={`${shown.name} の読み込みの失敗`}>
          {" "}
          {loading.message}
        </span>
      ) : null}
    </>
  );
  if (!hasChildren(shown)) {
    return <li aria-label={shown.name}>{line}</li>;
  }
  return (
    <li aria-label={shown.name}>
      <button type="button" aria-expanded={open} aria-label={`${shown.name} を開く`} onClick={() => setOpen((o) => !o)}>
        {open ? "▾" : "▸"}
      </button>{" "}
      {line}
      {open ? (
        <ul aria-label={`${shown.name} の中身`} style={{ listStyle: "none" }}>
          {shown.children.map((child, i) => (
            <ValueItem key={i} value={child} load={load} />
          ))}
        </ul>
      ) : null}
    </li>
  );
}

/** 読んだ値に名前がなければ、元の値の名前を付ける（ポインタの先は名前を持たないことがある）。 */
function withName(v: Value, name: string): Value {
  return v.name === "" ? { ...v, name } : v;
}
