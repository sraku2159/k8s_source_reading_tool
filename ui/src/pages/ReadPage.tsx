import { Alert, Anchor, Box, Code, Divider, Group, Stack, Tabs, Text } from "@mantine/core";
import type { CSSProperties } from "react";
import { Link, useParams, useSearchParams } from "react-router";
import { Group as PanelGroup, Panel, Separator } from "react-resizable-panels";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { goalBarHeight, headerHeight } from "../ui/chrome";
import { Loading } from "./component/Loading";
import { NeighborList } from "./read/NeighborList";
import { panelParam, parseSidePanel, readUrl, sidePanels, type SidePanel } from "./read/readView";
import { ReadSource } from "./read/ReadSource";
import { StepLinks, ValuesNote } from "./trace/StepParts";
import { shortFunction } from "./trace/stepFlow";
import { frameValuesAt } from "./trace/stepValues";
import { buildStepView, type StepView } from "./trace/stepView";
import { describeStep } from "./trace/traceView";
import { useStepValues } from "./trace/useStepValues";
import { useTrace } from "./trace/useTrace";
import { ValueList } from "./values/ValueTree";

/**
 * 読む画面（docs/decisions/0023-goal-driven-reading.md の 2 と 7）。真ん中に今のステップのいちばん上のフレームの
 * ソースを出し、横のパネルに値と前後のステップをタブで出す。横のパネルは開いたままで、幅を変えられる。
 * 開いているタブは URL のクエリ（panel）に持つので、ブラウザで戻ったときと URL を渡したときも同じタブが開く。
 */
export function ReadPage() {
  const { traceId = "", stepId = "" } = useParams();
  // 別のトレースに移ったら、状態を新しくする。
  return <ReadBody key={traceId} traceId={traceId} stepId={stepId} />;
}

function ReadBody({ traceId, stepId }: { traceId: string; stepId: string }) {
  const { trace } = useTrace(traceId);
  switch (trace.state) {
    case "loading":
      return <Loading>トレースを取得中</Loading>;
    case "failed":
      return <Alert color="danger">{trace.message}</Alert>;
    case "loaded": {
      const view = buildStepView(trace.trace, stepId);
      if (!view) {
        return <Text size="sm">このトレースに、ステップ {stepId} はありません。</Text>;
      }
      // 別のステップに移っても横のパネルの幅を保つため、作り直すのはソースと値だけにする（key）。
      return <ReadContent traceId={traceId} trace={trace.trace} view={view} />;
    }
  }
}

/** 真ん中と横のパネルを並べる高さ。ヘッダーとゴールの一覧と、本文の上下の余白を除いた残り。 */
const readingHeight = `calc(100dvh - ${headerHeight + goalBarHeight}px - 2 * var(--mantine-spacing-md) - var(--mantine-spacing-sm))`;

/** 横のパネルの幅（グループの幅に対する割合）。真ん中のソースを広く取る。 */
const sideSize = { defaultSize: "35%", minSize: "20%", maxSize: "60%" } as const;

/** 真ん中のソースのいちばん狭い幅。 */
const centerMinSize = "30%";

const scrollStyle: CSSProperties = { overflow: "auto" };

const separatorStyle: CSSProperties = {
  display: "flex",
  justifyContent: "center",
  width: "var(--mantine-spacing-sm)",
};

interface ReadContentProps {
  traceId: string;
  trace: Trace;
  view: StepView;
}

function ReadContent({ traceId, trace, view }: ReadContentProps) {
  const [params, setParams] = useSearchParams();
  const panel = parseSidePanel(params.get(panelParam));
  const select = (value: string | null) =>
    setParams((p) => {
      const next = new URLSearchParams(p);
      next.set(panelParam, parseSidePanel(value));
      return next;
    });
  return (
    <PanelGroup orientation="horizontal" style={{ height: readingHeight }}>
      <Panel id="reading-source" minSize={centerMinSize} style={scrollStyle}>
        {/* ソースのエディタがパネルの残りの高さいっぱいに広がるよう、パネルの高さに合わせる。 */}
        <Stack component="section" aria-label="今のステップのソース" gap="xs" pr="xs" h="100%">
          <StepHeading traceId={traceId} total={trace.steps.length} view={view} />
          <TopFrameSource key={view.step.id} view={view} />
        </Stack>
      </Panel>
      <Separator aria-label="横のパネルの幅を変える" style={separatorStyle}>
        <Divider orientation="vertical" />
      </Separator>
      <Panel id="reading-side" {...sideSize} style={scrollStyle}>
        <Tabs value={panel} onChange={select} keepMounted={false} pl="xs">
          <Tabs.List aria-label="横のパネル">
            {sidePanels.map((p) => (
              <Tabs.Tab key={p} value={p}>
                {panelLabels[p]}
              </Tabs.Tab>
            ))}
          </Tabs.List>
          <Tabs.Panel value="values" pt="xs">
            <TopFrameValues key={view.step.id} traceId={traceId} view={view} />
          </Tabs.Panel>
          <Tabs.Panel value="steps" pt="xs">
            <Stack gap="sm">
              <NeighborList trace={trace} stepId={view.step.id} linkTo={(id) => readUrl(traceId, id, panel)} />
              <StepLinks view={view} linkTo={(id) => readUrl(traceId, id, panel)} />
            </Stack>
          </Tabs.Panel>
        </Tabs>
      </Panel>
    </PanelGroup>
  );
}

const panelLabels: Record<SidePanel, string> = { values: "値", steps: "前後のステップ" };

/** 今のステップの一言と、トレースのページで同じステップを開くリンク。 */
function StepHeading({ traceId, total, view }: { traceId: string; total: number; view: StepView }) {
  const { step } = view;
  return (
    <Group justify="space-between" align="baseline" gap="xs">
      <Text size="sm" aria-label="ステップの概要" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed" ff="monospace">
          {view.order} / {total} 件目{" "}
        </Text>
        <Text span inherit fw={500}>
          {step.component}
        </Text>{" "}
        <Code>{describeStep(step)}</Code>
        {step.goroutine > 0n ? ` ・ goroutine ${step.goroutine}` : null}
      </Text>
      <Anchor
        component={Link}
        to={`/traces/${encodeURIComponent(traceId)}/steps/${encodeURIComponent(step.id)}`}
        size="sm"
      >
        トレースの中で開く
      </Anchor>
    </Group>
  );
}

/** ステップのいちばん上のフレーム（観測した関数）のソース。ファイルが分からないときは、その旨を出す。 */
function TopFrameSource({ view }: { view: StepView }) {
  const { step } = view;
  const frame = step.stack[0];
  if (step.lost > 0n) {
    return <Text size="sm">取りこぼしたイベントのステップには、スタックがありません。</Text>;
  }
  if (!frame) {
    return <Text size="sm">スタックがないので、ソースを出せません。</Text>;
  }
  if (frame.file === "" || step.component === "") {
    return <Text size="sm">このフレームのファイルが分からないので、ソースを出せません。</Text>;
  }
  return <ReadSource component={step.component} file={frame.file} line={Number(frame.line)} />;
}

/** いちばん上のフレームの引数とローカル変数。 */
function TopFrameValues({ traceId, view }: { traceId: string; view: StepView }) {
  const { step } = view;
  const values = useStepValues(traceId, step.id, view.recording);
  const frame = step.stack[0];
  if (step.lost > 0n || !frame) {
    return <Text size="sm">スタックがないので、値はありません。</Text>;
  }
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  const frameValues = values.state === "loaded" ? frameValuesAt(values.values, 0) : undefined;
  return (
    <Stack component="section" aria-label="今のフレームの値" gap="xs">
      <Text size="sm">
        <Code title={frame.function}>{name}</Code> の引数とローカル変数
      </Text>
      <ValuesNote values={values} />
      {values.state === "loaded" && !frameValues ? (
        <Text size="sm" c="dimmed">
          この関数には、引数とローカル変数が記録されていません。
        </Text>
      ) : null}
      {frameValues ? (
        <Box>
          <ValueList label="引数" values={frameValues.args} />
          <ValueList label="ローカル変数" values={frameValues.locals} />
        </Box>
      ) : null}
    </Stack>
  );
}
