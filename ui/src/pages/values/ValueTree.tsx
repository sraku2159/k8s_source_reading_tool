import { Badge, Box, Group, Paper, Stack, Text, UnstyledButton } from "@mantine/core";
import { Fragment, useId, useState, type CSSProperties, type KeyboardEvent } from "react";
import { errorText } from "../../api/failure";
import type { FrameValues, Value } from "../../gen/common/v1/common_pb";
import { omissionNote } from "../trace/stepValues";
import { ExpandToggle } from "./ExpandToggle";
import {
  childEntries,
  frameVariableGroups,
  rowReasons,
  spaceBadges,
  variableRow,
  type ReasonKind,
  type RowReason,
  type VariablePlace,
  type VariableRow,
} from "./variables";
import "./variables.css";

/**
 * まだ読んでいない値の中身（Value.ref）を読む関数。失敗したときは、表示する文を message に持つ Error で reject する。
 * 渡さなければ、まだ読んでいない中身は、記録したときに読まなかった値として薄く出す（記録した値は、記録のあとからは読めない）。
 */
export type LoadValue = (ref: string) => Promise<Value>;

/**
 * 1つのフレームの変数を、引数、ローカル変数のまとまりに分けて出す（デバッガの Variables のような一覧）。まだ値がないので
 * 出していない変数があるときは、その案内を下に出す。
 */
export function FrameVariables({
  values,
  load,
}: {
  values: Pick<FrameValues, "args" | "locals" | "point">;
  load?: LoadValue;
}) {
  const note = omissionNote(values);
  return (
    <Stack gap="xs">
      {frameVariableGroups(values).map((g) => (
        <ValueList key={g.kind} label={g.label} values={g.values} load={load} />
      ))}
      {note ? (
        <Text size="xs" c="dimmed">
          {note}
        </Text>
      ) : null}
    </Stack>
  );
}

/** 変数のまとまり1つ（引数、ローカル変数など）。空なら何も出さない。 */
export function ValueList({ label, values, load }: { label: string; values: readonly Value[]; load?: LoadValue }) {
  if (values.length === 0) {
    return null;
  }
  return (
    <Box>
      <Text size="xs" fw={600} c="dimmed" mb={2}>
        {label}
      </Text>
      <Box component="ul" aria-label={label} style={listStyle}>
        {values.map((value, i) => (
          <VariableItem key={i} value={value} name={value.name || `[${i}]`} load={load} />
        ))}
      </Box>
    </Box>
  );
}

const listStyle: CSSProperties = { listStyle: "none", margin: 0, padding: 0 };

/** 子の並びの字下げ。開くボタンの幅と同じだけ右にずらし、どの値の中かを分かるようにする。 */
const nestedListStyle: CSSProperties = { ...listStyle, paddingLeft: "var(--kd-var-indent)" };

type Loading = { state: "idle" } | { state: "loading" } | { state: "failed"; message: string };

/**
 * 変数の1行と、開いたときの子の並び。子の値（構造体のフィールド、ポインタの先など）があれば、開閉のボタンで1つ下だけを開く。
 * まだ読んでいない中身があり、load があれば、開閉のボタンを押したときに中身を読み、読めたら読んだ値に置き換えて開く。
 */
function VariableItem({ value, name, load }: { value: Value; name: string; load?: LoadValue }) {
  const [open, setOpen] = useState(false);
  const [loaded, setLoaded] = useState<Value>();
  const [loading, setLoading] = useState<Loading>({ state: "idle" });
  const shown = loaded ?? value;
  const row = variableRow(shown, name, load !== undefined);
  const toggle = () => {
    if (!row.loadable || !load) {
      setOpen((o) => !o);
      return;
    }
    setLoading({ state: "loading" });
    load(shown.ref).then(
      (v) => {
        setLoaded(v);
        setLoading({ state: "idle" });
        setOpen(true);
      },
      (err: unknown) => setLoading({ state: "failed", message: errorText(err) }),
    );
  };
  return (
    <Box component="li" aria-label={name} aria-busy={loading.state === "loading" || undefined}>
      <VariableLine row={row} open={open} loading={loading.state === "loading"} onToggle={toggle} />
      {loading.state === "failed" ? (
        <Text size="xs" c="danger" role="alert" aria-label={`${name} の読み込みの失敗`} pl="var(--kd-var-indent)">
          {loading.message}
        </Text>
      ) : null}
      {open && shown.children.length > 0 ? (
        <Box component="ul" aria-label={`${name} の中身`} style={nestedListStyle}>
          {childEntries(shown, name).map((child, i) => (
            <VariableItem key={i} value={child.value} name={child.name} load={load} />
          ))}
        </Box>
      ) : null}
    </Box>
  );
}

/**
 * 変数の1行。開くボタン、名前、短い型の名前、中身の要約、空間のバッジを横に並べる。行の文字（textContent）は
 * 「名前 型 要約」の並びにする。読めなかった値は要約を薄く出し、押すと理由を出す。代入する前の値かもしれない値は、要約の
 * 横に「代入前の可能性」と出し、押すと理由を出す。理由は行の下に場所を取って出し、下の行に重ねない（#974）。
 * 要約は切らずに折り返し、横のパネルが狭くても全文を読めるようにする（#702）。折り返したときも名前と型が
 * 要約の1行目にそろうよう、行の中の文字の高さを --kd-var-line にそろえて上に寄せる。
 * もう一度押すか、理由のボタンの上で Esc を押すと閉じる。ほかを押しても閉じないので、理由を見ながら下の行を開ける。
 */
export function VariableLine({
  row,
  open = false,
  loading = false,
  onToggle = () => {},
}: {
  row: VariableRow;
  open?: boolean;
  loading?: boolean;
  onToggle?: () => void;
}) {
  const id = useId();
  const [reason, setReason] = useState<ReasonKind>();
  const reasons = rowReasons(row);
  const shown = reasons.find((r) => r.kind === reason);
  const buttonFor = (kind: ReasonKind) => {
    const r = reasons.find((r) => r.kind === kind);
    return r ? (
      <ReasonButton
        reason={r}
        noteId={shown === r ? id : undefined}
        onToggle={() => setReason(shown === r ? undefined : kind)}
        onClose={() => setReason(undefined)}
      />
    ) : null;
  };
  return (
    <>
      <Group className="kd-var-row" gap={6} wrap="nowrap" align="flex-start">
        {row.expandable ? (
          <ExpandToggle open={open} label={`${row.name} を開く`} onToggle={onToggle} />
        ) : (
          <Box w="var(--kd-var-indent)" style={{ flexShrink: 0 }} />
        )}
        <Text span size="sm" ff="monospace" fw={500} lh={lineHeight} style={{ flexShrink: 0 }}>
          {row.name}
        </Text>{" "}
        {row.type ? (
          <>
            <Text span size="xs" ff="monospace" c="dimmed" lh={lineHeight} title={row.fullType} style={typeStyle}>
              {row.type}
            </Text>{" "}
          </>
        ) : null}
        {loading ? (
          <Text span size="xs" c="dimmed" lh={lineHeight}>
            中身を読んでいます
          </Text>
        ) : row.state === "read" ? (
          <Text span size="sm" ff="monospace" lh={lineHeight} title={row.fullText || undefined} style={summaryStyle}>
            {row.summary}
          </Text>
        ) : (
          buttonFor("summary")
        )}
        {buttonFor("doubt")}
        <SpaceBadges place={row.place} />
      </Group>
      {shown ? <ReasonNote id={id} reason={shown} /> : null}
    </>
  );
}

/** 行の中の文字の高さ。開くボタンの高さと同じ（variables.css）。 */
const lineHeight = "var(--kd-var-line)";

/** 長い文字を1行に収め、はみ出す分を「…」にする。 */
const ellipsis: CSSProperties = { overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", minWidth: 0 };

const typeStyle: CSSProperties = { ...ellipsis, maxWidth: "40%", flexShrink: 1 };

/** 要約は切らずに、残りの幅で折り返す。区切りのない長い文字（番地、パス）も途中で折り返す。 */
const summaryStyle: CSSProperties = { flex: 1, minWidth: 0, overflowWrap: "anywhere" };

/** 薄く出した要約か「代入前の可能性」のボタン。押すと行の下に理由を出し、マウスを置いたときは title で理由を出す。 */
function ReasonButton({
  reason,
  noteId,
  onToggle,
  onClose,
}: {
  reason: RowReason;
  /** 開いている理由（ReasonNote）の id。閉じていれば undefined。 */
  noteId: string | undefined;
  onToggle: () => void;
  onClose: () => void;
}) {
  const closeOnEscape = (e: KeyboardEvent) => {
    if (e.key === "Escape") {
      onClose();
    }
  };
  return (
    <UnstyledButton
      aria-label={reason.label}
      aria-expanded={noteId !== undefined}
      aria-controls={noteId}
      title={reason.text}
      onClick={onToggle}
      onKeyDown={closeOnEscape}
      style={{ ...ellipsis, display: "block" }}
    >
      <Text span size="sm" ff="monospace" c="dimmed" fs="italic" lh={lineHeight}>
        {reason.button}
      </Text>
    </UnstyledButton>
  );
}

/**
 * 開いた理由。行と子の並びのあいだに、名前と同じ字下げで置く。重ねずに場所を取るので、下の行はその分だけ下がる。
 * 幅は行の右端までで折り返し、横のパネルが狭くても切れない（#702）。
 */
function ReasonNote({ id, reason }: { id: string; reason: RowReason }) {
  return (
    <Paper id={id} role="note" aria-label={reason.label} withBorder px="xs" py={4} radius="sm" style={noteStyle}>
      <Text size="xs" style={{ overflowWrap: "anywhere" }}>
        {reason.text}
      </Text>
    </Paper>
  );
}

const noteStyle: CSSProperties = { marginInlineStart: "calc(var(--kd-var-indent) + 6px)", marginBlock: "2px 4px" };

/** 変数が置かれている空間と、指す先の空間の小さなバッジ。空間が分からなければ何も出さない。 */
export function SpaceBadges({ place }: { place: VariablePlace }) {
  return spaceBadges(place).map((badge) => (
    <Fragment key={badge.kind}>
      {" "}
      <Badge size="xs" variant="light" color="neutral" radius="sm" title={badge.title} style={badgeStyle}>
        {badge.label}
      </Badge>
    </Fragment>
  ));
}

/** バッジは文字より低いので、行の文字の高さ（--kd-var-line）の真ん中に来るよう上をあける。 */
const badgeStyle: CSSProperties = {
  flexShrink: 0,
  textTransform: "none",
  marginBlockStart: "calc((var(--kd-var-line) - var(--badge-height-xs)) / 2)",
};
