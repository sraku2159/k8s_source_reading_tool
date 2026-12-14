import { Box, Button, Code, Text } from "@mantine/core";
import { useState, type ReactNode } from "react";
import { errorText } from "../../api/failure";
import type { Value } from "../../gen/common/v1/common_pb";
import {
  beyondRecordedDepthNote,
  describeValueText,
  describeValueType,
  hasChildren,
  hasUnreadContent,
} from "../trace/stepValues";
import { ExpandToggle } from "./ExpandToggle";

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
    <Box>
      <Text size="xs" fw={600} c="dimmed">
        {label}
      </Text>
      <ValueItems label={label}>
        {values.map((value, i) => (
          <ValueItem key={i} value={value} load={load} />
        ))}
      </ValueItems>
    </Box>
  );
}

/** 値の並び。子の並びは左に線を引いて字下げし、どの値の中かを分かるようにする。 */
function ValueItems({ label, nested = false, children }: { label: string; nested?: boolean; children: ReactNode }) {
  return (
    <Box
      component="ul"
      aria-label={label}
      m={0}
      pl={nested ? "md" : 0}
      ml={nested ? 10 : 0}
      style={{
        listStyle: "none",
        borderLeft: nested ? "1px solid var(--mantine-color-default-border)" : undefined,
      }}
    >
      {children}
    </Box>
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
  // 行の文字（textContent）は「名前 型 = 値」の並びのままにする（ステップのページのテストが読む）。
  const line = (
    <>
      <Code fw={600}>{shown.name || "（名前なし）"}</Code>
      {type ? (
        <>
          {" "}
          <Code c="dimmed">{type}</Code>
        </>
      ) : null}
      {text ? (
        <>
          {" "}
          = <Code style={{ overflowWrap: "anywhere" }}>{text}</Code>
        </>
      ) : null}
      {unread && !load ? (
        <Text span size="xs" c="dimmed">
          {beyondRecordedDepthNote}
        </Text>
      ) : null}
      {unread && load ? (
        <>
          {" "}
          <Button
            size="compact-xs"
            variant="light"
            disabled={loading.state === "loading"}
            aria-label={`${shown.name} の中身を読む`}
            onClick={() => readContent(shown.ref, load)}
          >
            {loading.state === "loading" ? "中身を読んでいます" : "中身を読む"}
          </Button>
        </>
      ) : null}
      {loading.state === "failed" ? (
        <Text span size="sm" c="danger" role="alert" aria-label={`${shown.name} の読み込みの失敗`}>
          {" "}
          {loading.message}
        </Text>
      ) : null}
    </>
  );
  if (!hasChildren(shown)) {
    return (
      <Box component="li" aria-label={shown.name} py={2} pl={26}>
        {line}
      </Box>
    );
  }
  return (
    <Box component="li" aria-label={shown.name} py={2}>
      <ExpandToggle open={open} label={`${shown.name} を開く`} onToggle={() => setOpen((o) => !o)} /> {line}
      {open ? (
        <ValueItems label={`${shown.name} の中身`} nested>
          {shown.children.map((child, i) => (
            <ValueItem key={i} value={child} load={load} />
          ))}
        </ValueItems>
      ) : null}
    </Box>
  );
}

/** 読んだ値に名前がなければ、元の値の名前を付ける（ポインタの先は名前を持たないことがある）。 */
function withName(v: Value, name: string): Value {
  return v.name === "" ? { ...v, name } : v;
}
