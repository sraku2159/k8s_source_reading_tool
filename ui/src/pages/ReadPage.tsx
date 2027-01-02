import { Anchor, Box, Button, Code, Group, Stack, Tabs, Text } from "@mantine/core";
import { useEffect, useEffectEvent, useRef, useState, type CSSProperties } from "react";
import { flushSync } from "react-dom";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { Trace } from "../gen/ui/v1/ui_pb";
import { Glyph } from "../ui/Glyph";
import type { Command } from "../ui/commands";
import { usePageCommands } from "../ui/PageCommands";
import { actionIcons } from "../ui/icons";
import { panelCommands } from "../ui/sidePanel";
import { SidePanelLayout } from "../ui/SidePanelLayout";
import { useSidePanel } from "../ui/useSidePanel";
import { BreakpointTools } from "./breakpoint/BreakpointTools";
import type { StopCode, StopCodeControls } from "./breakpoint/stopCode";
import { useAutoOpenStop } from "./breakpoint/useAutoOpenStop";
import { Loading } from "../ui/Loading";
import { DefinitionPanel } from "./read/DefinitionPanel";
import { definitionAt, type DefinitionLocation } from "./read/definitionView";
import { NeighborList } from "./read/NeighborList";
import {
  frameParam,
  neighborSteps,
  parseFrameIndex,
  parseSidePanel,
  readUrl,
  sidePanels,
  type SidePanel,
} from "./read/readView";
import { ProbeTools } from "./probes/ProbeTools";
import { ReadSource, useWrapPreference } from "./read/ReadSource";
import { StopSource } from "./read/StopSource";
import { WaitingStops } from "./read/WaitingStops";
import { SnapshotTools } from "./snapshot/SnapshotTools";
import {
  canGoBack,
  popLocation,
  pushLocation,
  startStack,
  type LocationStack,
  type SourceLocation,
} from "./read/sourceReading";
import { useDefinitionHistory, type DefinitionHistoryControls } from "./read/useDefinitionHistory";
import { StepLinks, ValuesNote } from "./trace/StepParts";
import { shortFunction } from "../api/functionName";
import { buildStepView, type StepView } from "./trace/stepView";
import { describeStep, unrelatedParam } from "./trace/traceView";
import { SourceTraceContext } from "./source/sourceTrace";
import { useStepValues } from "./trace/useStepValues";
import { useTrace } from "./trace/useTrace";
import { useGoals } from "./goal/useGoals";
import { readPageGoal } from "./read/readGoal";
import { framePlace } from "../api/sourceFile";
import { usePageGoal } from "../ui/PageGoal";
import { StackFrames } from "./values/StackFrames";
import { useStackViews, type StackViews } from "./values/useStackViews";
import { TraceFailure } from "./trace/TraceFailure";

/**
 * 読む画面（docs/decisions/0023-goal-driven-reading.md の 2 と 7）。真ん中に今のステップのいちばん上のフレームの
 * ソースを（トレースを記録したときのもので）出し、横のパネルに変数、前後のステップ、開いた定義、観測する箇所、ブレークポイント、スナップショットをタブで出す。横のパネルは開いたままで、幅を変えられる。
 * 真ん中のソースから定義を開くと、真ん中のソースはそのままにして、横のパネルの「定義」タブに開く。
 * 「外へ出る」「中へ入る」か、「変数」タブのスタックで、記録したスタックの別のフレームに移れる。「ブレークポイント」タブの
 * 止まったところのスタックで関数を選ぶと、真ん中がその関数のソースに替わり、「ステップのコードに戻る」で読んでいた場所に戻る。
 * 開いているあいだにブレークポイントで止まったら、そのタブと、止まった行のソースを自動で出す（useAutoOpenStop）。
 * 開いているタブ、定義、フレームは URL のクエリ（panel、def、frame）に持つので、ブラウザで戻ったときと URL を渡したときも
 * 同じに開く。
 */
export function ReadPage() {
  const { traceId = "", stepId = "" } = useParams();
  // 別のトレースに移ったら、状態を新しくする。
  return <ReadBody key={traceId} traceId={traceId} stepId={stepId} />;
}

function ReadBody({ traceId, stepId }: { traceId: string; stepId: string }) {
  const { trace } = useTrace(traceId);
  // ヘッダーの下のゴールの並びに、このトレースを結んだゴールと今のサブゴールを出す（0023 の 1）。ゴールを読めないとき
  // （ゴールを残す場所がない起動のしかたなど）は出さない。
  const { list: goals } = useGoals();
  usePageGoal(
    trace.state === "loaded" && goals.state === "loaded" ? readPageGoal(goals.goals, trace.trace, stepId) : undefined,
  );
  switch (trace.state) {
    case "loading":
      return <Loading>トレースを取得中</Loading>;
    case "failed":
      return <TraceFailure failed={trace} />;
    case "loaded": {
      const view = buildStepView(trace.trace, stepId);
      if (!view) {
        return <Text size="sm">このトレースに、ID {stepId} のステップはありません。</Text>;
      }
      // 別のステップに移っても横のパネルの幅を保つため、作り直すのはソースと値だけにする（key）。
      return <ReadContent traceId={traceId} trace={trace.trace} view={view} />;
    }
  }
}

/** 横のパネルのタブ。「定義」タブのエディタがパネルの高さいっぱいに広がるよう、パネルの高さに合わせる。 */
const tabsStyle: CSSProperties = { height: "100%", display: "flex", flexDirection: "column" };

/** 真ん中のソース。止まったところのソースと入れ替えてもスクロールの位置が残るよう、それぞれの中でスクロールする。 */
const sourceStyle: CSSProperties = { overflow: "auto" };

/**
 * 止まったところのソースを出しているあいだの、今のステップのソース。書き換え中の中身とスクロールの位置を残すため、外さずに
 * 隠す。大きさを保ったまま隠すので（display: none にしない）、エディタが位置を失わない。
 */
const coveredStyle: CSSProperties = { ...sourceStyle, position: "absolute", inset: 0, visibility: "hidden" };

/** 「定義」タブの中身。タブの見出しの残りの高さを取る。 */
const definitionTabStyle: CSSProperties = { flex: "1 1 auto", minHeight: 0, display: "flex", flexDirection: "column" };

interface ReadContentProps {
  traceId: string;
  trace: Trace;
  view: StepView;
}

function ReadContent({ traceId, trace, view }: ReadContentProps) {
  const [params, setParams] = useSearchParams();
  const [panel, select] = useSidePanel(parseSidePanel);
  // トレースのページと同じく、関係しない処理はデフォルトで並べない（docs/decisions/0016-trace-filtering.md）。
  const showUnrelated = params.get(unrelatedParam) === "show";
  const { step } = view;
  const frame = parseFrameIndex(params.get(frameParam), step.stack.length);
  // 本文に出している止まったところのコードと、そこから定義をたどって開いた位置の並び。
  const [stop, setStop] = useState<{ code: StopCode; stack: LocationStack }>();
  // 今のステップのソースを書き換えている途中か。
  const [editing, setEditing] = useState(false);
  // 自動で替えない理由。「観測する箇所」のタブのフォームは、タブを替えると中身が消える。
  const typing = editing ? "editing" : panel === "probes" ? "form" : undefined;
  const auto = useAutoOpenStop(stop?.code.stop, typing !== undefined);
  // 止まったので自動で「ブレークポイント」のタブに替える前に、開いていたタブ。
  const [panelBefore, setPanelBefore] = useState<SidePanel>();
  const [openedStop, setOpenedStop] = useState<string>();
  if (auto.opening !== openedStop) {
    setOpenedStop(auto.opening);
    if (auto.opening !== undefined && panel !== "breakpoints") {
      setPanelBefore(panel);
    }
  }
  const openStopsPanel = useEffectEvent(() => {
    if (panel !== "breakpoints") {
      select("breakpoints", { replace: true });
    }
  });
  useEffect(() => {
    if (auto.opening !== undefined) {
      openStopsPanel();
    }
  }, [auto.opening]);
  // スタックを読み終える前に別のタブに移ったら（タブを選ぶ、定義を開く、ブラウザで戻る）、開くのをやめる。
  const [lastPanel, setLastPanel] = useState(panel);
  if (panel !== lastPanel) {
    setLastPanel(panel);
    if (lastPanel === "breakpoints" && auto.opening !== undefined) {
      auto.dismiss();
    }
  }
  const selectPanel = (value: string | null) => {
    setPanelBefore(undefined);
    select(value);
  };
  // 止まったところのソースをやめて、今のステップのソースに戻る。今止まっているものは、もう自動では出さない。
  const closeStop = () => {
    setStop(undefined);
    auto.dismiss();
  };
  const selectFrame = (index: number) => {
    closeStop();
    // 開いているフレームを押し直したら、定義をたどった先から最初の位置に戻す。ブラウザの履歴は増やさない。
    if (index === frame) {
      center?.reset();
      return;
    }
    setParams((p) => {
      const next = new URLSearchParams(p);
      if (index === 0) {
        next.delete(frameParam);
      } else {
        next.set(frameParam, String(index));
      }
      return next;
    });
  };
  const navigate = useNavigate();
  const neighbors = neighborSteps(trace, step.id, showUnrelated);
  const goToStep = (id: string) => void navigate(readUrl(traceId, id, panel, showUnrelated), { viewTransition: true });
  usePageCommands(
    readCommands({
      neighbors,
      goToStep,
      panel,
      selectPanel,
      frame,
      depth: step.stack.length,
      selectFrame,
    }),
  );
  const definitions = useDefinitionHistory(step.id);
  const [wrap, setWrap] = useWrapPreference();
  const start = frameStart(view, frame);
  // 別のフレームに移ったら、真ん中のソースの開いた位置の並びをそのフレームからやり直す。
  const centerKey = `${step.id}:${frame}`;
  // 別のステップかフレームに移ったら、止まったところのソースをやめて、移った先のソースを出す。
  const [stopKey, setStopKey] = useState(centerKey);
  if (stopKey !== centerKey) {
    setStopKey(centerKey);
    closeStop();
  }
  const endStop = (key: string) => setStop((shown) => (shown?.code.stop === key ? undefined : shown));
  const stepSource = useRef<HTMLDivElement>(null);
  // 押したボタンは消えるので、キーボードの位置を元のソースに移す。
  const leaveStop = () => {
    flushSync(() => {
      closeStop();
      if (panelBefore !== undefined && panel === "breakpoints") {
        select(panelBefore, { replace: true });
      }
      setPanelBefore(undefined);
    });
    stepSource.current?.focus();
  };
  const waitingStops = <WaitingStops stops={auto.waiting} typing={typing} onOpen={auto.open} />;
  const views = useStackViews();
  const center = useCenterStack(centerKey, "location" in start ? start.location : undefined);
  const openInCenter =
    center && definitions.current?.component === step.component
      ? (location: DefinitionLocation) => {
          closeStop();
          center.push({ file: location.path, line: location.line });
        }
      : undefined;
  return (
    <SidePanelLayout
      id="reading"
      main={
        // ソースのエディタがパネルの残りの高さいっぱいに広がるよう、パネルの高さに合わせる。
        <Box pos="relative" h="100%">
          <Stack
            ref={stepSource}
            component="section"
            aria-label="今のステップのソース"
            tabIndex={-1}
            gap="xs"
            pr="xs"
            h="100%"
            style={stop ? coveredStyle : sourceStyle}
          >
            {stop ? null : waitingStops}
            <StepHeading traceId={traceId} total={trace.steps.length} view={view} />
            <StepMoves neighbors={neighbors} onMove={goToStep} />
            <FrameControls view={view} frame={frame} onSelect={selectFrame} />
            {"reason" in start ? <Text size="sm">{start.reason}</Text> : null}
            {center ? (
              <SourceTraceContext value={traceId}>
                <ReadSource
                  key={centerKey}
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
                  onEditing={setEditing}
                />
              </SourceTraceContext>
            ) : null}
          </Stack>
          {stop ? (
            <StopSource
              key={`${stop.code.stop}\n${stop.code.frame}`}
              code={stop.code}
              stack={stop.stack}
              onStack={(change) => setStop((shown) => shown && { ...shown, stack: change(shown.stack) })}
              wrap={wrap}
              onWrap={setWrap}
              onLeave={leaveStop}
              onEnded={() => endStop(stop.code.stop)}
              notice={waitingStops}
            />
          ) : null}
        </Box>
      }
      side={
        <SideTabs
          traceId={traceId}
          trace={trace}
          view={view}
          panel={panel}
          showUnrelated={showUnrelated}
          onSelect={selectPanel}
          frame={frame}
          onFrame={selectFrame}
          codeShown={stop === undefined && center !== undefined && !canGoBack(center.stack)}
          stopCode={{
            shown: stop && { stop: stop.code.stop, frame: canGoBack(stop.stack) ? undefined : stop.code.frame },
            show: (code) => {
              setStop({ code, stack: startStack({ file: code.file, line: code.line }) });
              auto.settle();
            },
            leave: endStop,
            close: (key) => {
              if (stop?.code.stop === key) {
                closeStop();
              }
            },
            opening: auto.opening,
            openFailed: auto.settle,
          }}
          views={views}
          definitions={definitions}
          wrap={wrap}
          onOpenInCenter={openInCenter}
        />
      }
    />
  );
}

interface SideTabsProps extends ReadContentProps {
  panel: SidePanel;
  /** 関係しない処理も並べるか（URL の unrelated=show）。 */
  showUnrelated: boolean;
  /** 真ん中に開いているスタックのフレームの番号。「変数」タブはこのフレームの変数を出す。 */
  frame: number;
  onFrame: (index: number) => void;
  /** 真ん中に、選んだフレームのソースが出ているか（止まったところのソースや、定義をたどった先を出していれば false）。 */
  codeShown: boolean;
  /** 止まったところのコードを真ん中に出す操作。 */
  stopCode: StopCodeControls;
  /** スタックの見方（開いた変数など）。タブを移っても残るよう、タブの外に持つ。 */
  views: StackViews;
  onSelect: (value: string | null) => void;
  definitions: DefinitionHistoryControls;
  wrap: boolean;
  onOpenInCenter: ((location: DefinitionLocation) => void) | undefined;
}

/** 横のパネルのタブ（変数、前後のステップ、定義、観測する箇所、ブレークポイント、スナップショット）。 */
function SideTabs({
  traceId,
  trace,
  view,
  panel,
  showUnrelated,
  onSelect,
  frame,
  onFrame,
  codeShown,
  stopCode,
  views,
  definitions,
  wrap,
  onOpenInCenter,
}: SideTabsProps) {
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
        <StepStack
          key={step.id}
          traceId={traceId}
          view={view}
          frame={frame}
          onFrame={onFrame}
          codeShown={codeShown}
          views={views}
        />
      </Tabs.Panel>
      <Tabs.Panel value="steps" pt="xs">
        <Stack gap="sm">
          <NeighborList
            trace={trace}
            stepId={step.id}
            showUnrelated={showUnrelated}
            linkTo={(id) => readUrl(traceId, id, panel, showUnrelated)}
          />
          <StepLinks view={view} linkTo={(id) => readUrl(traceId, id, panel, showUnrelated)} />
        </Stack>
      </Tabs.Panel>
      <Tabs.Panel value="definition" pt="xs" style={definitionTabStyle}>
        <SourceTraceContext value={traceId}>
          <DefinitionPanel definitions={definitions} wrap={wrap} onOpenInCenter={onOpenInCenter} />
        </SourceTraceContext>
      </Tabs.Panel>
      {/* ゴールを保存する形（0023 の C）が決まるまでは、ゴールごとでなくクラスタ全体のものを出す。 */}
      <Tabs.Panel value="probes" pt="xs">
        <Stack gap="xs">
          <Text size="sm">
            <Code>{step.component}</Code> の観測する箇所
          </Text>
          <ProbeTools key={step.component} component={step.component} />
        </Stack>
      </Tabs.Panel>
      <Tabs.Panel value="breakpoints" pt="xs">
        <BreakpointTools code={stopCode} views={views} />
      </Tabs.Panel>
      <Tabs.Panel value="snapshots" pt="xs">
        <SnapshotTools />
      </Tabs.Panel>
    </Tabs>
  );
}

/** 真ん中のソースの、開いた位置の並びと、それを動かす操作。 */
interface CenterStack {
  stack: LocationStack;
  push: (location: SourceLocation) => void;
  pop: () => void;
  /** 最初の位置だけに戻す。 */
  reset: () => void;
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
    reset: () => setOpened({ stepId, stack: startStack(start) }),
  };
}

const panelLabels: Record<SidePanel, string> = {
  variables: "変数",
  steps: "前後のステップ",
  definition: "定義",
  probes: "観測する箇所",
  breakpoints: "ブレークポイント",
  snapshots: "スナップショット",
};

/**
 * 読む画面で操作の一覧（Cmd+K）に足す操作。処理の流れの順で前と次のステップに移る操作（端のステップでは片方だけ）、
 * 記録したスタックの外へ出る・中へ入る操作（端のフレームでは片方だけ）、横のパネルのタブを開く操作（今開いている
 * タブは除く）。
 */
export function readCommands({
  neighbors,
  goToStep,
  panel,
  selectPanel,
  frame,
  depth,
  selectFrame,
}: {
  neighbors: { previous?: { id: string }; next?: { id: string } };
  goToStep: (stepId: string) => void;
  panel: SidePanel;
  selectPanel: (panel: SidePanel) => void;
  /** 開いているスタックのフレームの番号と、スタックのフレームの数。 */
  frame: number;
  depth: number;
  selectFrame: (index: number) => void;
}): Command[] {
  const step = (side: "前" | "次", target: { id: string } | undefined): Command[] =>
    target
      ? [
          {
            id: `read:step:${side}`,
            group: "このページ",
            label: `処理の流れの順で${side}のステップに移る`,
            keywords: ["ステップ", side === "前" ? "戻る" : "進む"],
            shortcut: side === "前" ? readShortcuts.previousStep : readShortcuts.nextStep,
            run: () => goToStep(target.id),
          },
        ]
      : [];
  const frames: Command[] = [
    ...(frame + 1 < depth
      ? [
          {
            id: "read:frame:outer",
            group: "このページ" as const,
            label: "外へ出る（呼び出し元のフレームを開く）",
            keywords: ["スタック", "フレーム", "呼び出し元"],
            shortcut: readShortcuts.stepOut,
            run: () => selectFrame(frame + 1),
          },
        ]
      : []),
    ...(frame > 0
      ? [
          {
            id: "read:frame:inner",
            group: "このページ" as const,
            label: "中へ入る（呼び出し先のフレームを開く）",
            keywords: ["スタック", "フレーム", "呼び出し先"],
            shortcut: readShortcuts.stepIn,
            run: () => selectFrame(frame - 1),
          },
        ]
      : []),
  ];
  return [
    ...step("前", neighbors.previous),
    ...step("次", neighbors.next),
    ...frames,
    ...panelCommands({ prefix: "read", panels: sidePanels, labels: panelLabels, current: panel, select: selectPanel }),
  ];
}

/**
 * 読む画面のキーボードのショートカット（docs/decisions/0023-goal-driven-reading.md の 2、0028 の 7）。処理の流れの順の前と次は
 * 上下（K と J）、スタックの外と中は左右（H と L）にする。どれも修飾キーなしの1文字なので、入力フィールドやエディタで打って
 * いるあいだは反応しない。
 */
export const readShortcuts = { previousStep: "K", nextStep: "J", stepOut: "H", stepIn: "L" } as const;

/** フレームの関数の短い名前。名前が分からないときはそう書く。 */
const frameName = (fn: string) => shortFunction(fn) || "（名前の分からない関数）";

/**
 * 記録したスタックをたどる操作（docs/decisions/0023-goal-driven-reading.md の 2）。「外へ出る」で呼び出し元の
 * フレームに、「中へ入る」で呼び出し先のフレーム（いちばん上のフレームの側）に移る。真ん中のソースと「変数」タブが、
 * 選んだフレームのものになる。スタックが1つ以下のときは出さない。
 */
function FrameControls({
  view,
  frame,
  onSelect,
}: {
  view: StepView;
  frame: number;
  onSelect: (index: number) => void;
}) {
  const { stack } = view.step;
  const current = stack[frame];
  if (stack.length < 2 || !current) {
    return null;
  }
  const outer = stack[frame + 1];
  const inner = frame > 0 ? stack[frame - 1] : undefined;
  return (
    <Group role="group" aria-label="スタック" gap="xs" wrap="wrap">
      <Text size="sm" aria-label="開いているフレーム" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed" ff="monospace">
          フレーム {frame + 1} / {stack.length}{" "}
        </Text>
        <Code title={current.function}>{frameName(current.function)}</Code>
      </Text>
      <Group gap={4} ml="auto">
        <Button
          leftSection={<Glyph icon={actionIcons.stepIn} />}
          size="compact-sm"
          variant="default"
          disabled={!inner}
          title={inner ? `呼び出し先の ${frameName(inner.function)} に移る（${readShortcuts.stepIn}）` : undefined}
          onClick={() => onSelect(frame - 1)}
        >
          中へ入る
        </Button>
        <Button
          leftSection={<Glyph icon={actionIcons.stepOut} />}
          size="compact-sm"
          variant="default"
          disabled={!outer}
          title={outer ? `呼び出し元の ${frameName(outer.function)} に移る（${readShortcuts.stepOut}）` : undefined}
          onClick={() => onSelect(frame + 1)}
        >
          外へ出る
        </Button>
      </Group>
    </Group>
  );
}

/**
 * 処理の流れの順の前と次のステップに移るボタン（docs/decisions/0023-goal-driven-reading.md の 2）。開いているタブのまま移る。
 * 端のステップでは押せない。
 */
function StepMoves({
  neighbors,
  onMove,
}: {
  neighbors: { previous?: { id: string }; next?: { id: string } };
  onMove: (stepId: string) => void;
}) {
  const { previous, next } = neighbors;
  return (
    <Group role="group" aria-label="ステップの移動" gap={4}>
      <Button
        leftSection={<Glyph icon={actionIcons.previousStep} />}
        size="compact-sm"
        variant="default"
        disabled={!previous}
        title={`処理の流れの順で前のステップに移る（${readShortcuts.previousStep}）`}
        onClick={() => previous && onMove(previous.id)}
      >
        前のステップ
      </Button>
      <Button
        leftSection={<Glyph icon={actionIcons.nextStep} />}
        size="compact-sm"
        variant="default"
        disabled={!next}
        title={`処理の流れの順で次のステップに移る（${readShortcuts.nextStep}）`}
        onClick={() => next && onMove(next.id)}
      >
        次のステップ
      </Button>
    </Group>
  );
}

/** 今のステップの一言と、トレースのページで同じステップを開くリンク。 */
function StepHeading({ traceId, total, view }: { traceId: string; total: number; view: StepView }) {
  const { step } = view;
  return (
    <Group justify="space-between" align="baseline" gap="xs">
      <Text size="sm" aria-label="ステップの概要" style={{ overflowWrap: "anywhere" }}>
        <Text span inherit c="dimmed" ff="monospace">
          {view.position} / {total} 件目{" "}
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
 * ステップのスタックの index 番目のフレームのソースの位置。0 がいちばん上のフレーム（観測した関数）。ファイルが
 * 分からないときは、ソースを出せない理由を返す。
 */
function frameStart(view: StepView, index: number): { location: SourceLocation } | { reason: string } {
  const { step } = view;
  const frame = step.stack[index];
  if (!frame) {
    return { reason: "スタックがないので、ソースを出せません。" };
  }
  if (framePlace(frame) === "generated") {
    return {
      reason:
        "この関数はコンパイラが作ったものなので、ソースコードはありません。呼び出し元か呼び出し先の関数を選んでください。",
    };
  }
  if (framePlace(frame) !== "file" || step.component === "") {
    return { reason: "このフレームのファイルが分からないので、ソースを出せません。" };
  }
  return { location: { file: frame.file, line: Number(frame.line) } };
}

/**
 * 記録したスタックと、選んだフレームの引数とローカル変数。関数を選ぶと、真ん中のソースもそのフレームに移る。値は記録した
 * もので変わらないので、開いた変数はステップごとに覚え、別のステップから戻ったときも同じに開く。
 */
function StepStack({
  traceId,
  view,
  frame,
  onFrame,
  codeShown,
  views,
}: {
  traceId: string;
  view: StepView;
  frame: number;
  onFrame: (index: number) => void;
  codeShown: boolean;
  views: StackViews;
}) {
  const { step } = view;
  const values = useStepValues(traceId, step.id, view.recording);
  if (step.stack.length === 0) {
    return <Text size="sm">スタックがないので、変数はありません。</Text>;
  }
  return (
    <Stack component="section" aria-label="スタックと変数" gap="xs">
      <Text size="xs" c="dimmed">
        関数を押すと、その変数を開き、コードもその関数に移ります。
      </Text>
      <ValuesNote values={values} />
      <StackFrames
        label="記録したスタック"
        frames={step.stack}
        values={values.state === "loaded" ? values.values.frames : undefined}
        selected={frame}
        onSelect={onFrame}
        code={{ place: "main", shown: codeShown }}
        controls={views.of(`step\n${step.id}`)}
      />
    </Stack>
  );
}
