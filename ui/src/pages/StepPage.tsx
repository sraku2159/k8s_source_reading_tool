import { Anchor, Button, Code, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import type { FrameValues } from "../gen/common/v1/common_pb";
import { DisclosureGlyph } from "../ui/Glyph";
import { detailedFunctionLink } from "./detailed/detailed";
import { readUrl } from "./read/readView";
import { FrameSource } from "./source/FrameSource";
import { SourceTraceContext } from "./source/sourceTrace";
import { shortFunction } from "../api/functionName";
import { describePlace } from "../api/sourceFile";
import { callFlow, describeFolded, toggleOpened, type FlowFrame } from "./trace/stepFlow";
import { ExtractedValues } from "./trace/ExtractedValues";
import { LineMeaningNote } from "./trace/LineMeaningNote";
import { lineMeaning, type LineMeaning } from "./trace/recordedPoint";
import { BasisList, StepLinks, StepSection, ValuesNote } from "./trace/StepParts";
import { frameValuesAt, stackIndex } from "./trace/stepValues";
import { buildStepView, type StepView } from "./trace/stepView";
import type { TraceState } from "./trace/traceState";
import { useTraceOutlet } from "./trace/traceOutlet";
import { formatClock } from "../api/timestamp";
import { stepNumber } from "./trace/stepNumber";
import { describeStep, unrelatedParam } from "./trace/traceView";
import { useStepValues } from "./trace/useStepValues";
import { useStackViews, type StackViewControls } from "./values/useStackViews";
import { FrameVariables } from "./values/ValueTree";

/**
 * トレースの1つのステップ。観測したときに取り出した値、ほかのステップとの関連付けと、その根拠になった値の種類と値、ステップの中で呼ばれた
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
          ID {stepId} のステップ
        </Title>
        {/* 別のステップに移ったら、折りたたみの状態を新しくする。 */}
        <SourceTraceContext value={traceId}>
          <StepBody key={stepId} traceId={traceId} stepId={stepId} trace={outlet?.trace} />
        </SourceTraceContext>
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
  // トレースのページで関係しない処理も出しているなら、読む画面でも出す。
  const [params] = useSearchParams();
  const showUnrelated = params.get(unrelatedParam) === "show";
  // 取得中と取得の失敗は、親のトレースのページが出す。
  if (trace?.state !== "loaded") {
    return null;
  }
  const view = buildStepView(trace.trace, stepId);
  if (!view) {
    return <Text size="sm">このトレースに、ID {stepId} のステップはありません。</Text>;
  }
  return (
    <>
      <Group>
        <Anchor component={Link} to={readUrl(traceId, stepId, undefined, showUnrelated)} size="sm">
          読む画面で開く
        </Anchor>
      </Group>
      <StepSummary view={view} />
      <ExtractedValues step={view.step} />
      <StepLinks view={view} linkTo={(id) => `../steps/${encodeURIComponent(id)}`} />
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
          {stepNumber(step.id)}.{" "}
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

function FlowSection({ view, traceId }: { view: StepView; traceId: string }) {
  const [opened, setOpened] = useState<ReadonlySet<number>>(new Set());
  const { step } = view;
  // 関数の変数を閉じて開き直しても、開いた値が残るよう、見方はこの並びで持つ。
  const controls = useStackViews().of(step.id);
  const blocks = callFlow(step.stack);
  const values = useStepValues(traceId, step.id, view.recording);
  // フレームの値。値のないフレームと、まだ読めていないときは undefined。
  const valuesOf = (flow: FlowFrame) =>
    values.state === "loaded" ? frameValuesAt(values.values, stackIndex(flow.depth, step.stack.length)) : undefined;
  const meaningOf = (flow: FlowFrame) => lineMeaning(step, stackIndex(flow.depth, step.stack.length), values);
  return (
    <StepSection label="関数の流れ">
      {blocks.length === 0 ? null : <ValuesNote values={values} />}
      {blocks.length === 0 ? (
        <Text size="sm">スタックがありません。</Text>
      ) : (
        <ol aria-label="呼び出し元から順の関数" style={frameListStyle}>
          {blocks.map((block, i) => {
            if (block.kind === "main") {
              return (
                <FrameItem
                  key={i}
                  component={step.component}
                  flow={block.frame}
                  values={valuesOf(block.frame)}
                  meaning={meaningOf(block.frame)}
                  controls={controls}
                />
              );
            }
            const open = opened.has(i);
            return (
              <li key={i} style={frameRowStyle}>
                <Button
                  variant="subtle"
                  color="neutral"
                  size="compact-xs"
                  aria-expanded={open}
                  onClick={() => setOpened((o) => toggleOpened(o, i))}
                  styles={wrappingButton}
                  leftSection={<DisclosureGlyph open={open} size="small" />}
                >
                  標準ライブラリと vendor の関数 {block.frames.length} 個（
                  {describeFolded(block.frames)}）
                </Button>
                {open ? (
                  <ol aria-label="折りたたんだ関数" style={foldedListStyle}>
                    {block.frames.map((flow) => (
                      <FrameItem
                        key={flow.depth}
                        component={step.component}
                        flow={flow}
                        values={valuesOf(flow)}
                        meaning={meaningOf(flow)}
                        controls={controls}
                      />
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

function FrameItem({
  component,
  flow,
  values,
  meaning,
  controls,
}: {
  component: string;
  flow: FlowFrame;
  values: FrameValues | undefined;
  /** 開いたソースコードの色の付いた行の説明。まだ分からなければ undefined。 */
  meaning: LineMeaning | undefined;
  controls: StackViewControls;
}) {
  const [open, setOpen] = useState(false);
  const { frame } = flow;
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  return (
    <li style={frameRowStyle} aria-label={`関数 ${name}`}>
      <Text size="sm" style={{ overflowWrap: "anywhere" }}>
        <Code title={frame.function}>{name}</Code>
        <Text span size="xs" c="dimmed">
          {` ${describePlace(frame)}`}
        </Text>
      </Text>
      <div>
        <FrameSource
          component={component}
          name={name}
          file={frame.file}
          line={frame.line}
          note={meaning ? <LineMeaningNote meaning={meaning} /> : undefined}
        >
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
              leftSection={<DisclosureGlyph open={open} size="small" />}
            >
              引数とローカル変数
            </Button>
          </>
        ) : null}
      </div>
      {values && open ? (
        <Paper bg="var(--mantine-color-neutral-light)" p="xs" mt={4} radius="sm">
          <FrameVariables values={values} path={flow.depth.toString()} controls={controls} />
        </Paper>
      ) : null}
    </li>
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
