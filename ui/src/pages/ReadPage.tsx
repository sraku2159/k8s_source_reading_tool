import { Alert, Anchor, Code, Divider, Group, Stack, Tabs, Text } from "@mantine/core";
import { useState, type CSSProperties } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import { Group as PanelGroup, Panel, Separator } from "react-resizable-panels";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { goalBarHeight, headerHeight } from "../ui/chrome";
import type { Command } from "../ui/commands";
import { usePageCommands } from "../ui/PageCommands";
import { Loading } from "./component/Loading";
import { DefinitionPanel } from "./read/DefinitionPanel";
import { definitionAt, type DefinitionLocation } from "./read/definitionView";
import { NeighborList } from "./read/NeighborList";
import { neighborSteps, panelParam, parseSidePanel, readUrl, sidePanels, type SidePanel } from "./read/readView";
import { ReadSource, useWrapPreference } from "./read/ReadSource";
import { popLocation, pushLocation, startStack, type LocationStack, type SourceLocation } from "./read/sourceReading";
import { useDefinitionHistory, type DefinitionHistoryControls } from "./read/useDefinitionHistory";
import { StepLinks, ValuesNote } from "./trace/StepParts";
import { shortFunction } from "./trace/stepFlow";
import { frameValuesAt } from "./trace/stepValues";
import { buildStepView, type StepView } from "./trace/stepView";
import { describeStep } from "./trace/traceView";
import { useStepValues } from "./trace/useStepValues";
import { useTrace } from "./trace/useTrace";
import { FrameVariables } from "./values/ValueTree";

/**
 * 読む画面（docs/decisions/0023-goal-driven-reading.md の 2 と 7）。真ん中に今のステップのいちばん上のフレームの
 * ソースを出し、横のパネルに変数、前後のステップ、開いた定義をタブで出す。横のパネルは開いたままで、幅を変えられる。
 * 真ん中のソースから定義を開くと、真ん中のソースはそのままにして、横のパネルの「定義」タブに開く。
 * 開いているタブと定義は URL のクエリ（panel と def）に持つので、ブラウザで戻ったときと URL を渡したときも同じに開く。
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

/** 横のパネルのタブ。「定義」タブのエディタがパネルの高さいっぱいに広がるよう、パネルの高さに合わせる。 */
const tabsStyle: CSSProperties = { height: "100%", display: "flex", flexDirection: "column" };

/** 「定義」タブの中身。タブの見出しの残りの高さを取る。 */
const definitionTabStyle: CSSProperties = { flex: "1 1 auto", minHeight: 0, display: "flex", flexDirection: "column" };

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
  const { step } = view;
  const navigate = useNavigate();
  usePageCommands(
    readCommands({
      neighbors: neighborSteps(trace, step.id),
      goToStep: (id) => void navigate(readUrl(traceId, id, panel), { viewTransition: true }),
      panel,
      selectPanel: select,
    }),
  );
  const definitions = useDefinitionHistory(step.id);
  const [wrap, setWrap] = useWrapPreference();
  const start = topFrameStart(view);
  const center = useCenterStack(step.id, "location" in start ? start.location : undefined);
  const openInCenter =
    center && definitions.current?.component === step.component
      ? (location: DefinitionLocation) => center.push({ file: location.path, line: location.line })
      : undefined;
  return (
    <PanelGroup orientation="horizontal" style={{ height: readingHeight }}>
      <Panel id="reading-source" minSize={centerMinSize} style={scrollStyle}>
        {/* ソースのエディタがパネルの残りの高さいっぱいに広がるよう、パネルの高さに合わせる。 */}
        <Stack component="section" aria-label="今のステップのソース" gap="xs" pr="xs" h="100%">
          <StepHeading traceId={traceId} total={trace.steps.length} view={view} />
          {"reason" in start ? <Text size="sm">{start.reason}</Text> : null}
          {center ? (
            <ReadSource
              key={step.id}
              component={step.component}
              stack={center.stack}
              onBack={center.pop}
              wrap={wrap}
              onWrap={setWrap}
              onOpen={(link) => {
                const location = definitionAt(step.component, link);
                if (location) {
                  definitions.open(location);
                }
              }}
            />
          ) : null}
        </Stack>
      </Panel>
      <Separator aria-label="横のパネルの幅を変える" style={separatorStyle}>
        <Divider orientation="vertical" />
      </Separator>
      <Panel id="reading-side" {...sideSize} style={scrollStyle}>
        <SideTabs
          traceId={traceId}
          trace={trace}
          view={view}
          panel={panel}
          onSelect={select}
          definitions={definitions}
          wrap={wrap}
          onOpenInCenter={openInCenter}
        />
      </Panel>
    </PanelGroup>
  );
}

interface SideTabsProps extends ReadContentProps {
  panel: SidePanel;
  onSelect: (value: string | null) => void;
  definitions: DefinitionHistoryControls;
  wrap: boolean;
  onOpenInCenter: ((location: DefinitionLocation) => void) | undefined;
}

/** 横のパネルのタブ（変数、前後のステップ、定義）。 */
function SideTabs({ traceId, trace, view, panel, onSelect, definitions, wrap, onOpenInCenter }: SideTabsProps) {
  const { step } = view;
  return (
    <Tabs value={panel} onChange={onSelect} keepMounted={false} pl="xs" style={tabsStyle}>
      <Tabs.List aria-label="横のパネル">
        {sidePanels.map((p) => (
          <Tabs.Tab key={p} value={p}>
            {panelLabels[p]}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      <Tabs.Panel value="variables" pt="xs">
        <TopFrameValues key={step.id} traceId={traceId} view={view} />
      </Tabs.Panel>
      <Tabs.Panel value="steps" pt="xs">
        <Stack gap="sm">
          <NeighborList trace={trace} stepId={step.id} linkTo={(id) => readUrl(traceId, id, panel)} />
          <StepLinks view={view} linkTo={(id) => readUrl(traceId, id, panel)} />
        </Stack>
      </Tabs.Panel>
      <Tabs.Panel value="definition" pt="xs" style={definitionTabStyle}>
        <DefinitionPanel definitions={definitions} wrap={wrap} onOpenInCenter={onOpenInCenter} />
      </Tabs.Panel>
    </Tabs>
  );
}

/** 真ん中のソースの、開いた位置の並びと、それを動かす操作。 */
interface CenterStack {
  stack: LocationStack;
  push: (location: SourceLocation) => void;
  pop: () => void;
}

/**
 * ステップ stepId の真ん中のソースの、開いた位置の並び。start（いちばん上のフレーム）から始め、「真ん中で開く」で
 * 足し、「前の位置に戻る」で外す。別のステップに移ったら start からやり直す。start がなければ undefined。
 */
function useCenterStack(stepId: string, start: SourceLocation | undefined): CenterStack | undefined {
  const [opened, setOpened] = useState<{ stepId: string; stack: LocationStack }>();
  if (!start) {
    return undefined;
  }
  const stack = opened?.stepId === stepId ? opened.stack : startStack(start);
  return {
    stack,
    push: (location) => setOpened({ stepId, stack: pushLocation(stack, location) }),
    pop: () => setOpened({ stepId, stack: popLocation(stack) }),
  };
}

const panelLabels: Record<SidePanel, string> = { variables: "変数", steps: "前後のステップ", definition: "定義" };

/**
 * 読む画面で操作の一覧（Cmd+K）に足す操作。時間の順で前と次のステップに移る操作（端のステップでは片方だけ）と、
 * 横のパネルのタブを開く操作（今開いているタブは除く）。
 */
export function readCommands({
  neighbors,
  goToStep,
  panel,
  selectPanel,
}: {
  neighbors: { previous?: { id: string }; next?: { id: string } };
  goToStep: (stepId: string) => void;
  panel: SidePanel;
  selectPanel: (panel: SidePanel) => void;
}): Command[] {
  const step = (side: "前" | "次", target: { id: string } | undefined): Command[] =>
    target
      ? [
          {
            id: `read:step:${side}`,
            group: "このページ",
            label: `時間の順で${side}のステップに移る`,
            keywords: ["ステップ", side === "前" ? "戻る" : "進む"],
            run: () => goToStep(target.id),
          },
        ]
      : [];
  return [
    ...step("前", neighbors.previous),
    ...step("次", neighbors.next),
    ...sidePanels
      .filter((p) => p !== panel)
      .map((p): Command => ({
        id: `read:panel:${p}`,
        group: "このページ",
        label: `横のパネルで「${panelLabels[p]}」を開く`,
        keywords: ["タブ", panelLabels[p]],
        run: () => selectPanel(p),
      })),
  ];
}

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

/**
 * ステップのいちばん上のフレーム（観測した関数）のソースの位置。ファイルが分からないときは、ソースを出せない理由を
 * 返す。
 */
function topFrameStart(view: StepView): { location: SourceLocation } | { reason: string } {
  const { step } = view;
  const frame = step.stack[0];
  if (step.lost > 0n) {
    return { reason: "取りこぼしたイベントのステップには、スタックがありません。" };
  }
  if (!frame) {
    return { reason: "スタックがないので、ソースを出せません。" };
  }
  if (frame.file === "" || step.component === "") {
    return { reason: "このフレームのファイルが分からないので、ソースを出せません。" };
  }
  return { location: { file: frame.file, line: Number(frame.line) } };
}

/** いちばん上のフレームの引数とローカル変数。 */
function TopFrameValues({ traceId, view }: { traceId: string; view: StepView }) {
  const { step } = view;
  const values = useStepValues(traceId, step.id, view.recording);
  const frame = step.stack[0];
  if (step.lost > 0n || !frame) {
    return <Text size="sm">スタックがないので、変数はありません。</Text>;
  }
  const name = shortFunction(frame.function) || "（名前の分からない関数）";
  const frameValues = values.state === "loaded" ? frameValuesAt(values.values, 0) : undefined;
  return (
    <Stack component="section" aria-label="今のフレームの変数" gap="xs">
      <Text size="sm">
        <Code title={frame.function}>{name}</Code> の引数とローカル変数
      </Text>
      <ValuesNote values={values} />
      {values.state === "loaded" && !frameValues ? (
        <Text size="sm" c="dimmed">
          この関数には、引数とローカル変数が記録されていません。
        </Text>
      ) : null}
      {frameValues ? <FrameVariables values={frameValues} /> : null}
    </Stack>
  );
}
