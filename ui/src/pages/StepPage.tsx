import { Alert, Anchor, Button, Code, Paper, Stack, Text, Title } from "@mantine/core";
import { useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import type { FrameValues } from "../gen/common/v1/common_pb";
import type { CorrelationKey } from "../gen/trace/v1/trace_pb";
import { detailedFunctionLink } from "./detailed/detailed";
import { FrameSource } from "./source/FrameSource";
import { callFlow, describeFolded, shortFunction, toggleOpened, type FlowFrame } from "./trace/stepFlow";
import { frameValuesAt, stackIndex, type StepValuesState } from "./trace/stepValues";
import { buildStepView, describeBasis, type StepLinkView, type StepView } from "./trace/stepView";
import type { TraceState } from "./trace/traceState";
import { useTraceOutlet } from "./trace/traceOutlet";
import { describeStep, formatClock } from "./trace/traceView";
import { useStepValues } from "./trace/useStepValues";
import { ValueList } from "./values/ValueTree";

/**
 * トレースの1つのステップ。ほかのステップとの関連付けと、その根拠になった値の種類と値、ステップの中で呼ばれた
 * 関数の流れ（主要な関数を出し、標準ライブラリと vendor の関数は折りたたむ）と、各フレームの引数とローカル変数を出す。
 * トレースは親のトレースのページが読んだものを使い、値はステップごとに GetStepValues で読む。
 */
export function StepPage() {
  const { traceId = "", stepId = "" } = useParams();
  const outlet = useTraceOutlet();
  return (
    <Paper component="section" aria-label="ステップ" withBorder p="sm" radius="sm">
      <Stack gap="sm">
        <Title order={2} size="h3" style={{ overflowWrap: "anywhere" }}>
          ステップ {stepId}
        </Title>
        {/* 別のステップに移ったら、折りたたみの状態を新しくする。 */}
        <StepBody key={stepId} traceId={traceId} stepId={stepId} trace={outlet?.trace} />
      </Stack>
    </Paper>
  );
}

interface StepBodyProps {
  traceId: string;
  stepId: string;
  trace: TraceState | undefined;
}

function StepBody({ traceId, stepId, trace }: StepBodyProps) {
  // 取得中と取得の失敗は、親のトレースのページが出す。
  if (trace?.state !== "loaded") {
    return null;
  }
  const view = buildStepView(trace.trace, stepId);
  if (!view) {
    return <Text size="sm">このトレースに、ステップ {stepId} はありません。</Text>;
  }
  return (
    <>
      <StepSummary view={view} />
      <LinkSection view={view} />
      <FlowSection view={view} traceId={traceId} />
    </>
  );
}

function StepSummary({ view }: { view: StepView }) {
  const { step } = view;
  return (
    <>
      <Text size="sm" aria-label="ステップの概要" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed" ff="monospace">
          {view.order}.{" "}
        </Text>
        {step.time ? (
          <Text span inherit c="dimmed" ff="monospace">
            <time>{formatClock(step.time)}</time>{" "}
          </Text>
        ) : null}
        <Text span inherit fw={500}>
          {step.component}
        </Text>{" "}
        <Code>{describeStep(step)}</Code>
        {step.goroutine > 0n ? ` ・ goroutine ${step.goroutine}` : null}
      </Text>
      {step.keys.length > 0 ? (
        <div>
          <Text size="sm" c="dimmed">
            このステップのキー
          </Text>
          <BasisList label="このステップのキー" basis={step.keys} />
        </div>
      ) : null}
    </>
  );
}

function LinkSection({ view }: { view: StepView }) {
  return (
    <StepSection label="関連付け">
      {view.recording ? (
        <Text size="sm">関連付けは、記録が完了したときに決まります。</Text>
      ) : view.links.length === 0 ? (
        <Text size="sm">
          {view.uncorrelated
            ? "このステップは、ほかのステップと関連付けられませんでした。"
            : "ほかのステップとの関連付けはありません。"}
        </Text>
      ) : (
        <Stack component="ul" gap="xs" m={0} p={0} style={{ listStyle: "none" }}>
          {view.links.map((link, i) => (
            <LinkItem key={i} link={link} />
          ))}
        </Stack>
      )}
    </StepSection>
  );
}

function LinkItem({ link }: { link: StepLinkView }) {
  const { other } = link;
  const side = link.direction === "from" ? "前のステップ" : "次のステップ";
  const name = `ステップ ${other.order ?? other.id}`;
  return (
    <Paper component="li" aria-label={`${side} ${name}`} withBorder p="xs" radius="sm">
      <Text size="sm" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed">
          {side}:
        </Text>{" "}
        <Anchor component={Link} to={`../steps/${encodeURIComponent(other.id)}`} inherit fw={500}>
          {name}
        </Anchor>
        {other.step ? ` ${other.step.component} ${describeStep(other.step)}` : "（トレースにないステップ）"}
        {link.rule ? `（ルール ${link.rule}）` : null}
      </Text>
      <BasisList label="根拠" basis={link.basis} />
    </Paper>
  );
}

function BasisList({ label, basis }: { label: string; basis: readonly CorrelationKey[] }) {
  return (
    <Stack component="ul" aria-label={label} gap={2} mt={4} mb={0} pl="md">
      {basis.flatMap(describeBasis).map((part, i) => (
        <Text component="li" size="sm" key={i} style={{ overflowWrap: "anywhere" }}>
          {part.label}: <Code>{part.value}</Code>
        </Text>
      ))}
    </Stack>
  );
}

function FlowSection({ view, traceId }: { view: StepView; traceId: string }) {
  const [opened, setOpened] = useState<ReadonlySet<number>>(new Set());
  const { step } = view;
  const blocks = callFlow(step.stack);
  const values = useStepValues(traceId, step.id, view.recording);
  // フレームの値。値のないフレームと、まだ読めていないときは undefined。
  const valuesOf = (flow: FlowFrame) =>
    values.state === "loaded" ? frameValuesAt(values.values, stackIndex(flow.depth, step.stack.length)) : undefined;
  return (
    <StepSection label="関数の流れ">
      {step.lost > 0n || blocks.length === 0 ? null : <ValuesNote values={values} />}
      {step.lost > 0n ? (
        <Text size="sm">取りこぼしたイベントのステップには、スタックがありません。</Text>
      ) : blocks.length === 0 ? (
        <Text size="sm">スタックがありません。</Text>
      ) : (
        <ol aria-label="呼び出し元から順の関数" style={frameListStyle}>
          {blocks.map((block, i) => {
            if (block.kind === "main") {
              return <FrameItem key={i} component={step.component} flow={block.frame} values={valuesOf(block.frame)} />;
            }
            const open = opened.has(i);
            return (
              <li key={i} style={frameRowStyle}>
                <Button
                  variant="subtle"
                  color="gray"
                  size="compact-xs"
                  aria-expanded={open}
                  onClick={() => setOpened((o) => toggleOpened(o, i))}
                  styles={wrappingButton}
                >
                  {open ? "▾" : "▸"} 標準ライブラリと vendor の関数 {block.frames.length} 個（
                  {describeFolded(block.frames)}）
                </Button>
                {open ? (
                  <ol aria-label="折りたたんだ関数" style={foldedListStyle}>
                    {block.frames.map((flow) => (
                      <FrameItem key={flow.depth} component={step.component} flow={flow} values={valuesOf(flow)} />
                    ))}
                  </ol>
                ) : null}
              </li>
            );
          })}
        </ol>
      )}
    </StepSection>
  );
}

/** 値の読み込みの状態の一言。読めたときは、値のあるフレームに「引数とローカル変数」の切り替えを出すので何も出さない。 */
function ValuesNote({ values }: { values: StepValuesState }) {
  switch (values.state) {
    case "loading":
      return (
        <Text size="sm" c="dimmed">
          引数とローカル変数を読んでいます。
        </Text>
      );
    case "recording":
      return (
        <Text size="sm" c="dimmed">
          引数とローカル変数は、記録が完了してから見られます。
        </Text>
      );
    case "none":
      return (
        <Text size="sm" c="dimmed">
          このステップには、引数とローカル変数が記録されていません。
        </Text>
      );
    case "failed":
      return <Alert color="red">{values.message}</Alert>;
    case "loaded":
      return null;
  }
}

function FrameItem({
  component,
  flow,
  values,
}: {
  component: string;
  flow: FlowFrame;
  values: FrameValues | undefined;
}) {
  const [open, setOpen] = useState(false);
  const { frame } = flow;
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  return (
    <li style={frameRowStyle} aria-label={`関数 ${name}`}>
      <Text size="sm" style={{ overflowWrap: "anywhere" }}>
        <Code title={frame.function}>{name}</Code>
        {frame.file ? (
          <Text span size="xs" c="dimmed">
            {` ${frame.file}:${frame.line}`}
          </Text>
        ) : null}
      </Text>
      <div>
        <FrameSource component={component} name={name} file={frame.file} line={frame.line}>
          {frame.function ? (
            <>
              {" "}
              <Anchor
                component={Link}
                to={detailedFunctionLink(component, frame.function)}
                aria-label={`${name} を詳しく記録する`}
                size="xs"
              >
                詳しく記録する
              </Anchor>
            </>
          ) : null}
        </FrameSource>
        {values ? (
          <>
            {" "}
            <Button
              size="compact-xs"
              variant="light"
              aria-expanded={open}
              aria-label={`${name} の引数とローカル変数`}
              onClick={() => setOpen((o) => !o)}
            >
              {open ? "▾" : "▸"} 引数とローカル変数
            </Button>
          </>
        ) : null}
      </div>
      {values && open ? (
        <Paper withBorder p="xs" mt={4} radius="sm">
          <ValueList label="引数" values={values.args} />
          <ValueList label="ローカル変数" values={values.locals} />
        </Paper>
      ) : null}
    </li>
  );
}

/** ステップの中の1区切り（関連付け、関数の流れ）。 */
function StepSection({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Stack component="section" aria-label={label} gap="xs">
      <Title order={3} size="h4">
        {label}
      </Title>
      {children}
    </Stack>
  );
}

/** 関数の流れの並び。行のあいだに区切り線を引く。 */
const frameListStyle = { listStyle: "none", margin: 0, padding: 0 } as const;

/** 関数の流れの1行。上に区切り線を引く。 */
const frameRowStyle = { borderTop: "1px solid var(--mantine-color-default-border)", padding: "4px 0" } as const;

/** 折りたたんだ関数の並び。左に線を引いて、どこまでが折りたたんだ関数かを分かるようにする。 */
const foldedListStyle = {
  listStyle: "none",
  margin: "4px 0 0",
  paddingLeft: "var(--mantine-spacing-sm)",
  borderLeft: "2px solid var(--mantine-color-default-border)",
} as const;

/** 長い文のボタンを、狭い画面で折り返せるようにする。 */
const wrappingButton = {
  root: { height: "auto", paddingBlock: 2 },
  label: { whiteSpace: "normal", textAlign: "left" },
} as const;
