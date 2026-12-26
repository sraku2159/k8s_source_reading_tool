import { ErrorDetail } from "../../ui/ErrorDetail";
import { Box, Paper, Stack, Text, UnstyledButton } from "@mantine/core";
import { useId, useState, type CSSProperties, type KeyboardEvent } from "react";
import { noticeOf, type FailureNotice } from "../../api/failure";
import type { FrameValues, Value } from "../../gen/common/v1/common_pb";
import { omissionNote } from "../trace/stepValues";
import { ExpandToggle } from "./ExpandToggle";
import { loadedValue, rowPath, toggleDescribed, toggleOpened, withLoaded } from "./stackView";
import type { StackViewControls } from "./useStackViews";
import {
  childEntries,
  doubtMark,
  frameVariableGroups,
  rowFacts,
  variableRow,
  type RowFact,
  type VariableRow,
} from "./variables";
import "./variables.css";
import { FailureText } from "../../ui/FailureAlert";

/**
 * まだ読んでいない値の中身（Value.ref）を読む関数。失敗したときは、表示する文を message に持つ Error で reject する。
 * 渡さなければ、まだ読んでいない中身は、記録したときに読まなかった値として薄く出す（記録した値は、記録のあとからは読めない）。
 */
export type LoadValue = (ref: string) => Promise<Value>;

/** 行の並びが共通に受け取るもの。path は並びの親のパス（stackView.ts の rowPath）、controls はスタックの見方。 */
interface RowsProps {
  path: string;
  controls: StackViewControls;
  load?: LoadValue;
}

/**
 * 1つのフレームの変数を、引数、ローカル変数のまとまりに分けて出す（デバッガの Variables のような一覧）。まだ値がないので
 * 出していない変数があるときは、その案内を下に出す。path はフレームごとに変える（フレームの番号など）。
 */
export function FrameVariables({
  values,
  path,
  controls,
  load,
}: RowsProps & { values: Pick<FrameValues, "args" | "locals" | "point"> }) {
  const note = omissionNote(values);
  const groups = frameVariableGroups(values);
  return (
    <Stack gap="xs" className="kd-vars">
      {groups.length > 0 ? (
        <Text size="xs" c="dimmed">
          行を押すと、値の全文、型、置き場所を出します。
        </Text>
      ) : null}
      {groups.map((g) => (
        <Box key={g.kind}>
          <Text size="xs" fw={600} c="dimmed" mb={2}>
            {g.label}
          </Text>
          <Box component="ul" aria-label={g.label} style={listStyle}>
            {g.values.map((value, i) => (
              <VariableItem
                key={i}
                value={value}
                name={value.name || `[${i}]`}
                path={rowPath(`${path}/${g.kind}`, i)}
                controls={controls}
                load={load}
              />
            ))}
          </Box>
        </Box>
      ))}
      {note ? (
        <Text size="xs" c="dimmed">
          {note}
        </Text>
      ) : null}
    </Stack>
  );
}

const listStyle: CSSProperties = { listStyle: "none", margin: 0, padding: 0 };

/** 子の並びの字下げ。どの値の中かを分かるようにする。深く開いても値の幅が残るよう、開くボタンの幅より狭くする。 */
const nestedListStyle: CSSProperties = { ...listStyle, paddingLeft: "var(--kd-var-nest)" };

type Loading = { state: "idle" } | { state: "loading" } | { state: "failed"; failure: FailureNotice };

/**
 * 変数の1行と、開いたときの子の並び。子の値（構造体のフィールド、ポインタの先など）があれば、開閉のボタンで1つ下だけを開く。
 * まだ読んでいない中身があり、load があれば、開閉のボタンを押したときに中身を読み、読めたら読んだ値に置き換えて開く。
 */
function VariableItem({ value, name, path, controls, load }: RowsProps & { value: Value; name: string }) {
  const { view, update } = controls;
  const [loading, setLoading] = useState<Loading>({ state: "idle" });
  const shown = loadedValue(view, path, value);
  const row = variableRow(shown, name, load !== undefined);
  const open = view.opened.has(path) && shown.children.length > 0;
  const toggle = () => {
    if (!row.loadable || !load) {
      update((v) => toggleOpened(v, path));
      return;
    }
    setLoading({ state: "loading" });
    load(shown.ref).then(
      (v) => {
        update((view) => withLoaded(view, path, v));
        setLoading({ state: "idle" });
      },
      (err: unknown) => setLoading({ state: "failed", failure: noticeOf("中身の読み込み", err) }),
    );
  };
  return (
    <Box component="li" aria-label={name} aria-busy={loading.state === "loading" || undefined}>
      <VariableLine
        row={row}
        open={open}
        loading={loading.state === "loading"}
        onToggle={toggle}
        described={view.described.has(path)}
        onDescribe={() => update((v) => toggleDescribed(v, path))}
      />
      {loading.state === "failed" ? (
        <Text
          component="div"
          size="xs"
          c="danger"
          role="alert"
          aria-label={`${name} の読み込みの失敗`}
          pl="var(--kd-var-indent)"
        >
          <FailureText failure={loading.failure} />
        </Text>
      ) : null}
      {open ? (
        <Box component="ul" aria-label={`${name} の中身`} style={nestedListStyle}>
          {childEntries(shown, name).map((child, i) => (
            <VariableItem
              key={i}
              value={child.value}
              name={child.name}
              path={rowPath(path, i)}
              controls={controls}
              load={load}
            />
          ))}
        </Box>
      ) : null}
    </Box>
  );
}

/**
 * 変数の1行。開くボタンと、名前、値の要約、短い型の名前を1行に並べる。行の文字（textContent）は「名前 型 要約」の並びにする。
 * はみ出す分は「…」にし、折り返さない。折り返すと、横のパネルが狭いときに値が数文字ごとに縦に伸びるため（#991。要約を
 * 切らずに折り返す #702 の決まりを変えた）。行を押すと、値の全文、型、置き場所、読めなかった理由などを行の下に出す。
 * 場所を取って出し、下の行に重ねない（#974）。もう一度押すか、行の上で Esc を押すと閉じる。ほかを押しても閉じないので、
 * 説明を見ながら下の行を開ける。
 */
export function VariableLine({
  row,
  open = false,
  loading = false,
  onToggle = () => {},
  described = false,
  onDescribe = () => {},
}: {
  row: VariableRow;
  open?: boolean;
  loading?: boolean;
  onToggle?: () => void;
  described?: boolean;
  onDescribe?: () => void;
}) {
  const id = useId();
  const closeOnEscape = (e: KeyboardEvent) => {
    if (e.key === "Escape" && described) {
      onDescribe();
    }
  };
  const read = row.state === "read" && !loading;
  return (
    <>
      <div className="kd-var-row">
        {row.expandable ? (
          <ExpandToggle open={open} label={`${row.name} を開く`} onToggle={onToggle} />
        ) : (
          <Box w="var(--kd-var-indent)" style={{ flexShrink: 0 }} />
        )}
        <UnstyledButton
          className="kd-var-line"
          aria-expanded={described}
          aria-controls={described ? id : undefined}
          onClick={onDescribe}
          onKeyDown={closeOnEscape}
        >
          <Text span inherit fw={500} className="kd-cut">
            {row.name}
          </Text>{" "}
          {row.type ? (
            <>
              <Text span inherit c="dimmed" className="kd-cut kd-var-type">
                {row.type}
              </Text>{" "}
            </>
          ) : null}
          <span className="kd-var-value">
            <Text span inherit className="kd-cut" c={read ? undefined : "dimmed"} fs={read ? undefined : "italic"}>
              {loading ? "中身を読んでいます" : row.summary}
            </Text>
            {row.doubt !== "" && !loading ? (
              <>
                {" "}
                <Text span inherit c="dimmed" fs="italic" style={{ flexShrink: 0 }}>
                  {doubtMark}
                </Text>
              </>
            ) : null}
          </span>
        </UnstyledButton>
      </div>
      {described ? <VariableDetail id={id} name={row.name} facts={rowFacts(row)} /> : null}
    </>
  );
}

/** 行の説明。行と子の並びのあいだに、名前と同じ字下げで置く。長い値は折り返し、とても長ければこの中でスクロールする。 */
function VariableDetail({ id, name, facts }: { id: string; name: string; facts: readonly RowFact[] }) {
  return (
    <Paper id={id} role="note" aria-label={`${name} の説明`} withBorder px="xs" py={4} radius="sm" style={detailStyle}>
      {facts.map((f) => (
        <Text component="div" key={f.label} size="xs" style={{ overflowWrap: "anywhere" }}>
          <Text span inherit c="dimmed">
            {f.label}
          </Text>{" "}
          {f.value}
          <ErrorDetail text={f.detail ?? ""} />
        </Text>
      ))}
    </Paper>
  );
}

const detailStyle: CSSProperties = {
  marginInlineStart: "var(--kd-var-indent)",
  marginBlock: "2px 4px",
  maxHeight: "16rem",
  overflow: "auto",
};
