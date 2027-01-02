import { Alert, Anchor, Badge, Button, Code, Grid, Group, Paper, Stack, Text, Title } from "@mantine/core";
import { useEffect, useEffectEvent, useState, type CSSProperties, type ReactNode } from "react";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Link, useOutlet, useParams, useSearchParams } from "react-router";
import type { Access, Loss, Result } from "../gen/trace/v1/trace_pb";
import type { RecordingEnd, Trace } from "../gen/ui/v1/ui_pb";
import { EmptyState } from "../ui/EmptyState";
import { Glyph } from "../ui/Glyph";
import { actionIcons, badgeIcons } from "../ui/icons";
import { Loading } from "../ui/Loading";
import { OverheadSummaryView } from "./overhead/OverheadSummaryView";
import { snapshotsUrl } from "./snapshot/snapshots";
import { TakeSnapshot } from "./snapshot/TakeSnapshot";
import { CaptureMarkList } from "./trace/CaptureMarkList";
import { PausedRecordingNote } from "./trace/PausedRecordingNote";
import { InterruptedNote, LeftUnfinishedNote } from "./trace/InterruptedNote";
import { RecordingBadge, recordingStateOf } from "./trace/RecordingBadge";
import { RecordingEndNote } from "./trace/RecordingEndNote";
import { ExitedNote } from "./trace/ExitedNote";
import { MissingValuesNote } from "./trace/MissingValuesNote";
import { originOf, type OriginView } from "./trace/origin";
import { StartupSummary } from "./trace/StartupSummary";
import { isStartup } from "./trace/startup";
import { SubmitFailureNote } from "./trace/SubmitFailureNote";
import { UnplacedProbesNote } from "./trace/UnplacedProbesNote";
import { operationLabel, traceLabel } from "./trace/traceList";
import { formatClock, formatDateTime } from "../api/timestamp";
import {
  buildTraceView,
  hasLaterTimeFirst,
  hasNumbersOutOfOrder,
  describeAccessSource,
  describeAccessTarget,
  describeFlowHook,
  describeLoss,
  describeStep,
  formatKey,
  formatNumbers,
  describeRestartReason,
  isLeftOut,
  groupLosses,
  interleaveMarks,
  mergeMarks,
  type RestartMarkRow,
  type SnapshotMarkRow,
  type StepRow,
  type TraceView,
  unrelatedParam,
} from "./trace/traceView";
import { stepNumber } from "./trace/stepNumber";
import type { TraceState } from "./trace/traceState";
import type { TraceOutlet } from "./trace/traceOutlet";
import { endOf, recordingEnded, useRecording, type RecordingStatus } from "./trace/useRecording";
import { RetentionNote } from "./trace/RetentionNote";
import { useTrace } from "./trace/useTrace";
import { createPreference, usePreference } from "../ui/preference";
import { belowGoalBar, goalBarHeight, headerHeight } from "../ui/chrome";
import { FailureAlert } from "../ui/FailureAlert";
import { TraceFailure } from "./trace/TraceFailure";

/**
 * 1つのトレース。コンポーネントをまたいだ処理のステップを処理の流れの順に並べ、workqueue で1回の処理にまとまった
 * ステップと、繰り返したステップの回数を示し、最後に関連付けられなかった処理を出す。記録の途中は、加わった
 * ステップを足していく。子のページ（ステップ）も表示し、読んだトレースを子のページに渡す（TraceOutlet）。
 * ステップを開いているときは、広い画面ではトレースとステップを左右に並べ、ステップの幅を広げられる。
 * 起動の記録では、起動がどう終わったかと、コンポーネントごとの最後のステップを先に出し、すべてのステップを1つの一覧に並べる。
 * 送信したデータに関係しない処理はデフォルトで隠し、URL の unrelated=show で出す（リンクで同じ表示を渡せるように）。
 * 記録の途中は記録の状態を読み、記録が終わったら取り直して、関連付けと関係しない処理の分け方を出す。最後に終わった記録なら、
 * 終わった理由も出す（理由はトレースに保存していないので、前のトレースには出さない）。
 * 記録の途中に取ったスナップショットは、ステップの並びの取った時刻の位置にマークとして出す。記録の途中は、
 * このページからもスナップショットを取れる（取ったら、マークが付いたトレースを取り直す）。記録の途中にコンポーネントを
 * 起動し直したときも、その時刻の位置にマークを出す（その後のステップは新しいプロセスのもの）。記録が終わったら、
 * 詳しく記録する関数の入口で取ったスナップショットを並べ、開けるようにする。
 */
export function TracePage() {
  const { traceId = "" } = useParams();
  return (
    <Stack component="section" gap="md">
      <Title order={1} size="h2" style={{ overflowWrap: "anywhere" }}>
        トレース {traceId}
      </Title>
      {/* 別のトレースに移ったら、状態を新しくする。 */}
      <TraceBody key={traceId} traceId={traceId} />
    </Stack>
  );
}

/** 右に並べたステップを、ページを下へ動かしても見えたままにする（ヘッダーの高さ 48px の下に止める）。 */
const stepPaneStyle: CSSProperties = {
  position: "sticky",
  top: belowGoalBar,
  maxHeight: `calc(100dvh - ${headerHeight + goalBarHeight}px - 2 * var(--mantine-spacing-md))`,
  overflowY: "auto",
};

/** 右に並べたステップの幅を広げるか。ブラウザに残し、次に開いたときも同じ幅にする。 */
const wideStepPreference = createPreference<boolean>("kaidoku-dev-trace-step-wide", {
  parse: (raw) => raw === "true",
  format: String,
});

/** 保存し終えていないトレースを取り直す間隔（ミリ秒）。バックエンドが保存を試す間隔（usecase の unfinishedRetryInterval）に合わせる。 */
const leftReloadMs = 30_000;

function TraceBody({ traceId }: { traceId: string }) {
  const { trace, reload } = useTrace(traceId);
  // 開いているステップ（子のページの URL の stepId）。並びの中のその行を目立たせる。
  const { stepId } = useParams();
  const recording = trace.state === "loaded" && trace.trace.result === undefined;
  // 終わったトレースでも、終わった理由を出すために一度だけ読む。
  const { status } = useRecording({ active: trace.state === "loaded", once: !recording });
  // 終わったと分かったら取り直す（状態を読み直すたびには取り直さない）。保存し終えていなければ、間隔を置いて取り直す。
  const ended = recording && recordingEnded(traceId, status);
  // 記録が終わったと分かったあとで取り直せたか。それでも結果がなければ、保存し終えていない（バックエンドは、保存を終えてから、
  // 記録が終わったと答える）。
  const [reread, setReread] = useState(false);
  const left = ended && reread;
  const onEnded = useEffectEvent(() => {
    void reload().then((read) => {
      if (read) {
        setReread(true);
      }
    });
  });
  useEffect(() => {
    if (!ended) {
      return;
    }
    onEnded();
    const timer = setInterval(onEnded, leftReloadMs);
    return () => clearInterval(timer);
  }, [ended]);
  const [wideStep, setWideStep] = usePreference(wideStepPreference);
  const step = useOutlet({ trace } satisfies TraceOutlet);
  const summary = (
    <TraceSummary
      trace={trace}
      reload={() => void reload()}
      selected={stepId}
      status={status}
      left={left}
      traceId={traceId}
    />
  );
  if (!step) {
    return summary;
  }
  return (
    <Grid gap="md" align="flex-start">
      <Grid.Col span={{ base: 12, lg: wideStep ? 4 : 6 }}>{summary}</Grid.Col>
      <Grid.Col span={{ base: 12, lg: wideStep ? 8 : 6 }} className="kd-step-pane" style={stepPaneStyle}>
        {/* 狭い画面では上下に並び、幅はいつもいっぱいなので、ボタンを出さない。 */}
        <Group justify="flex-end" pb={4} visibleFrom="lg">
          <Button
            size="compact-xs"
            variant="subtle"
            color="neutral"
            leftSection={<Glyph icon={wideStep ? actionIcons.unwiden : actionIcons.widen} size="small" />}
            onClick={() => setWideStep(!wideStep)}
          >
            {wideStep ? "ステップの幅を元に戻す" : "ステップの幅を広げる"}
          </Button>
        </Group>
        {step}
      </Grid.Col>
    </Grid>
  );
}

function TraceSummary({
  trace,
  reload,
  selected,
  status,
  left,
  traceId,
}: {
  trace: TraceState;
  reload: () => void;
  selected: string | undefined;
  status: RecordingStatus;
  left: boolean;
  traceId: string;
}) {
  const [params] = useSearchParams();
  const showUnrelated = params.get(unrelatedParam) === "show";
  switch (trace.state) {
    case "loading":
      return <Loading>トレースを取得中</Loading>;
    case "failed":
      return <TraceFailure failed={trace} />;
    case "loaded":
      return (
        <Stack gap="md">
          <FailureAlert failure={trace.reloadError} />
          <TraceContent
            trace={trace.trace}
            view={buildTraceView(trace.trace, { showUnrelated })}
            reload={reload}
            selected={selected}
            left={left}
            recordingNow={status.state === "recording" && status.traceId === traceId}
            end={endOf(traceId, status)}
          />
        </Stack>
      );
  }
}

interface TraceContentProps {
  trace: Trace;
  view: TraceView;
  reload: () => void;
  selected: string | undefined;
  /** このトレースを今記録しているか。記録が最後まで終わらなかったトレースは、結果がなくても記録していない。 */
  recordingNow: boolean;
  /** 記録は終わったのに、結果を保存し終えていないか。 */
  left: boolean;
  /** このトレースの記録の終わり。分からなければ undefined（前に記録したトレースなど）。 */
  end: RecordingEnd | undefined;
}

/**
 * 記録が終わった時刻。途中で終わったトレースの finishedAt は、最後に記録したものの時刻で、何も記録していなければ、始めた時刻
 * startedAt と同じになる（usecase の lastRecordedAt）。そのときは「最後の記録」がないので、何も出さない。
 */
function FinishedTime({ startedAt, result }: { startedAt: Timestamp | undefined; result: Result | undefined }) {
  const finishedAt = result?.finishedAt;
  if (!finishedAt) {
    return null;
  }
  if (result.interrupted && startedAt?.seconds === finishedAt.seconds && startedAt.nanos === finishedAt.nanos) {
    return null;
  }
  return (
    <>
      {result.interrupted ? "最後の記録" : "記録の終了"}: <time>{formatDateTime(finishedAt)}</time>
    </>
  );
}

function TraceContent({ trace, view, reload, selected, recordingNow, left, end }: TraceContentProps) {
  const op = operationLabel(trace.header?.object?.operation);
  return (
    <>
      <Group gap="xs" wrap="wrap">
        <Text size="sm" style={{ overflowWrap: "anywhere" }}>
          {traceLabel(trace.header)}
          {op ? ` の${op}` : null}
          {" ・ "}
          <time>{formatDateTime(trace.header?.startedAt)}</time>
        </Text>
        <Text size="sm" span>
          <RecordingBadge state={recordingStateOf(trace.result, left)}>
            <FinishedTime startedAt={trace.header?.startedAt} result={trace.result} />
          </RecordingBadge>
        </Text>
        {view.recording ? (
          <Button leftSection={<Glyph icon={actionIcons.reload} />} variant="default" onClick={reload}>
            トレースを読み直す
          </Button>
        ) : null}
      </Group>
      {view.recording ? null : <RetentionNote traceId={trace.id} />}
      {recordingNow ? <PausedRecordingNote linkToStop /> : null}
      {end ? <RecordingEndNote end={end} /> : null}
      {trace.result?.submitFailure ? <SubmitFailureNote failure={trace.result.submitFailure} /> : null}
      {trace.result?.interrupted ? <InterruptedNote result={trace.result} endKnown={end !== undefined} /> : null}
      {left ? <LeftUnfinishedNote /> : null}
      {view.recording && !left ? <TakeSnapshot onDone={reload} linkToList /> : null}
      <OverheadSummaryView trace={trace} />
      <StartupSummary trace={trace} />
      <ExitedNote exited={trace.header?.exited ?? []} restarts={trace.restarts} />
      <LeftOutNote restarts={trace.restarts} />
      <UnplacedProbesNote trace={trace} />
      <MissingValuesNote header={trace.header} />
      <UnrelatedToggle view={view} submitted={Boolean(trace.header?.object?.name)} origin={originOf(trace)} />
      {view.rows.length === 0 ? <EmptyState>まだステップがありません。</EmptyState> : null}
      {view.rows.length > 0 ||
      trace.snapshots.length > 0 ||
      trace.restarts.length > 0 ||
      view.accesses.length > 0 ||
      trace.losses.length > 0 ? (
        <>
          <OrderNote rows={view.rows} />
          <RowList label="ステップ">
            {groupLosses(
              interleaveMarks(view.rows, mergeMarks(trace.snapshots, trace.restarts, view.accesses, trace.losses)),
            ).map((line, i) => {
              switch (line.kind) {
                case "step":
                  return <StepItem key={line.row.step.id} row={line.row} selected={line.row.step.id === selected} />;
                case "snapshot":
                  return <SnapshotMarkItem key={`snapshot-${line.mark.id}`} mark={line.mark} />;
                case "restart":
                  return <RestartMarkItem key={`restart-${i}`} mark={line.mark} />;
                case "access":
                  return (
                    <AccessItem key={`access-${line.access.id}`} access={line.access} unrelated={line.unrelated} />
                  );
                case "loss":
                  return <LossItem key={`loss-${line.loss.id}`} loss={line.loss} until={line.until} />;
              }
            })}
          </RowList>
        </>
      ) : null}
      <CaptureMarkList trace={trace} view={view} />
      <MergeList view={view} />
      <RepetitionList view={view} />
      {isStartup(trace) ? null : <UnmatchedList view={view} selected={selected} />}
    </>
  );
}

/** 番号か時刻が、ステップの並びの順と違うときの説明。違わなければ何も出さない。 */
function OrderNote({ rows }: { rows: readonly StepRow[] }) {
  const notes = [
    hasNumbersOutOfOrder(rows)
      ? "ステップは処理の流れの順に並べています。番号は記録に届いた順に付けたものなので、並びの順とは違うことがあります。"
      : "",
    hasLaterTimeFirst(rows)
      ? "時刻は処理を観測したときのものです。etcd への書き込みのように終わったときに観測する処理は、そこから始まった処理より時刻が後でも、先に並べています。"
      : "",
  ].filter(Boolean);
  return notes.length === 0 ? null : (
    <Text size="sm" c="dimmed">
      {notes.join("")}
    </Text>
  );
}

/** 枠で囲んだ行の並び。行のあいだに区切り線を引く。 */
function RowList({ label, children }: { label?: string; children: ReactNode }) {
  return (
    <Paper withBorder radius="sm">
      <ol aria-label={label} style={{ listStyle: "none", margin: 0, padding: 0 }}>
        {children}
      </ol>
    </Paper>
  );
}

/**
 * RowList の1行。上に区切り線を引く（最初の行の線は、上に1px ずらして枠の線に重ねる）。label は行の
 * aria-label、style は行ごとの背景や薄さ。
 */
function Row({ label, style, children }: { label: string; style?: CSSProperties; children: ReactNode }) {
  return (
    <Group
      component="li"
      aria-label={label}
      gap={6}
      px="sm"
      py={4}
      wrap="wrap"
      style={{ borderTop: "1px solid var(--mantine-color-default-border)", marginTop: -1, ...style }}
    >
      {children}
    </Group>
  );
}

/**
 * 隠した処理の数と、出すかの切り替え。submitted は、送信したオブジェクトがトレースに残っているか。残っていなければ、
 * 記録の中で最初に作られたオブジェクトを基準に分けている（docs/decisions/0016-trace-filtering.md）ので、そう書く。どの
 * オブジェクトを基準にしたかがトレースに残っていれば（origin）、隠した処理がなくても出す。
 */
function UnrelatedToggle({
  view,
  submitted,
  origin,
}: {
  view: TraceView;
  submitted: boolean;
  origin: OriginView | undefined;
}) {
  const [params, setParams] = useSearchParams();
  if (view.unrelatedCount === 0) {
    return origin ? (
      <Group gap="xs" aria-label="関係しない処理">
        <Text size="sm" c="dimmed">
          最初に作られたオブジェクト {origin.name} に関係しない処理はありません。
          <OriginNote origin={origin} />
        </Text>
      </Group>
    ) : null;
  }
  const shown = params.get(unrelatedParam) === "show";
  const basis = submitted ? "送信したデータ" : `最初に作られたオブジェクト${origin ? ` ${origin.name} ` : ""}`;
  const toggle = () =>
    setParams((prev) => {
      const next = new URLSearchParams(prev);
      if (shown) {
        next.delete(unrelatedParam);
      } else {
        next.set(unrelatedParam, "show");
      }
      return next;
    });
  return (
    <Group gap="xs" aria-label="関係しない処理">
      <Text size="sm" c="dimmed">
        {shown
          ? `${basis}に関係しない処理 ${view.unrelatedCount} 件も、薄い行で出しています。`
          : `${basis}に関係しない処理 ${view.unrelatedCount} 件を隠しています。`}
        {origin ? <OriginNote origin={origin} /> : null}
        {submitted || origin
          ? null
          : "送信したオブジェクトが記録にないので、最初に作られたオブジェクトを基準に分けました。コンポーネントの起動の処理は、関係しない処理に入ります。"}
      </Text>{" "}
      <Button
        variant="default"
        onClick={toggle}
        leftSection={<Glyph icon={shown ? actionIcons.hide : actionIcons.show} />}
      >
        {shown ? "関係しない処理を隠す" : "関係しない処理も出す"}
      </Button>
    </Group>
  );
}

/** 送信したオブジェクトが分からない記録で、どのオブジェクトを、なぜ基準にしたか。 */
function OriginNote({ origin }: { origin: OriginView }) {
  const facts = [origin.key, origin.requester ? `要求したユーザーは ${origin.requester}` : undefined].filter(Boolean);
  return (
    <>
      送信したオブジェクトが記録にないので、
      <Anchor component={Link} to={`steps/${encodeURIComponent(origin.stepId)}`} inherit>
        ステップ {stepNumber(origin.stepId)}
      </Anchor>{" "}
      で作られた {origin.name}
      {facts.length > 0 ? `（${facts.join("、")}）` : ""}を基準に分けました。
      {origin.requester
        ? "kube-apiserver が自分で作ったもの（Service の IPAddress など）は、基準にしません。"
        : "要求したユーザーを読めなかったので、kube-apiserver が自分で作ったものを基準にしていることがあります。"}
    </>
  );
}

/** 行の頭の、薄い色の等幅の文字（番号と時刻）。 */
function Dim({ children }: { children: ReactNode }) {
  return (
    <Text span size="xs" c="dimmed" ff="monospace">
      {children}
    </Text>
  );
}

function StepItem({ row, selected = false }: { row: StepRow; selected?: boolean }) {
  const { step, merge, repetition } = row;
  return (
    <Row
      label={`ステップ ${stepNumber(step.id)}`}
      style={{
        opacity: row.unrelated ? 0.55 : undefined,
        background: selected ? "var(--mantine-color-accent-light)" : undefined,
      }}
    >
      <Dim>{stepNumber(step.id)}.</Dim>{" "}
      {step.time ? (
        <>
          <Dim>
            <time>{formatClock(step.time)}</time>
          </Dim>{" "}
        </>
      ) : null}
      <Anchor component={Link} to={`steps/${encodeURIComponent(step.id)}`} size="sm" fw={500}>
        {step.component}
      </Anchor>{" "}
      <Code style={{ overflowWrap: "anywhere" }}>{describeStep(step)}</Code>
      {merge ? (
        <>
          {" "}
          <Badge
            leftSection={<Glyph icon={badgeIcons.group} size="small" />}
            aria-label="まとまり"
            variant="light"
            color="info"
            title={`${merge.size} 件を workqueue が1回で処理しました`}
          >
            まとまり {merge.group}（{merge.size} 件）
          </Badge>
        </>
      ) : null}
      {repetition ? (
        <>
          {" "}
          <Badge
            leftSection={<Glyph icon={badgeIcons.repeat} size="small" />}
            aria-label="繰り返し"
            variant="light"
            color="tag"
          >
            繰り返し {repetition.nth}/{repetition.count} 回目
          </Badge>
        </>
      ) : null}
      {row.unrelated ? (
        <>
          {" "}
          <Badge
            leftSection={<Glyph icon={badgeIcons.unrelated} size="small" />}
            aria-label="関係しない"
            variant="light"
            color="neutral"
          >
            関係しない
          </Badge>
        </>
      ) : null}
    </Row>
  );
}

/** ステップの並びの中の、スナップショットのマーク。押すとスナップショットの一覧のその行を開く。 */
function SnapshotMarkItem({ mark }: { mark: SnapshotMarkRow }) {
  return (
    <Row label={`スナップショット ${mark.id}`} style={{ background: "var(--mantine-color-snapshot-light)" }}>
      <Badge leftSection={<Glyph icon={badgeIcons.snapshot} size="small" />} variant="filled" color="snapshot">
        スナップショット
      </Badge>{" "}
      {mark.takenAt ? (
        <>
          <Dim>
            <time>{formatClock(mark.takenAt)}</time>
          </Dim>{" "}
        </>
      ) : null}
      <Anchor component={Link} to={snapshotsUrl(mark.id)} size="sm">
        {mark.id}
      </Anchor>
    </Row>
  );
}

/**
 * 記録の途中に観測した Service へのアクセスの行。ソースの位置を持たないので、ステップと違って開けない。
 * 元の宛先と書き換えた先、送り元、観測したコンポーネントとフックを出す。
 */
function AccessItem({ access, unrelated }: { access: Access; unrelated?: boolean }) {
  const target = describeAccessTarget(access);
  const source = describeAccessSource(access);
  const hook = describeFlowHook(access.flow?.hook ?? "");
  return (
    <Row label={`Service へのアクセス ${target}`} style={unrelated ? { opacity: 0.55 } : undefined}>
      <Badge leftSection={<Glyph icon={badgeIcons.access} size="small" />} variant="light" color="info">
        アクセス
      </Badge>{" "}
      {access.time ? (
        <>
          <Dim>
            <time>{formatClock(access.time)}</time>
          </Dim>{" "}
        </>
      ) : null}
      <Code>{target}</Code>{" "}
      <Text span size="sm" c="dimmed">
        {[source ? `送り元 ${source}` : "", `${access.component} で観測`].filter(Boolean).join("、")}
        {hook ? `（${hook}）` : ""}
      </Text>
    </Row>
  );
}

/**
 * ステップの並びの中の、追跡の方式か接続の観測が溜めきれずにイベントを捨てたか、通信が切れるなどで、すべて届いたかを
 * 確かめられなかったことの通知。この位置の前後で、そのコンポーネントの観測に抜けがあるとみなす。続けて捨てたものを1行にまとめたとき（groupLosses）は、until が最後の時刻。
 */
function LossItem({ loss, until }: { loss: Loss; until?: Timestamp }) {
  const text = describeLoss(loss);
  return (
    <Row label={`${loss.component} の${text}`} style={{ background: "var(--mantine-color-warning-light)" }}>
      <Badge leftSection={<Glyph icon={badgeIcons.lost} size="small" />} variant="light" color="warning">
        取りこぼし
      </Badge>{" "}
      {loss.time ? (
        <>
          <Dim>
            <time>{formatClock(loss.time)}</time>
            {until ? (
              <>
                〜<time>{formatClock(until)}</time>
              </>
            ) : null}
          </Dim>{" "}
        </>
      ) : null}
      <Text span size="sm">
        {loss.component} の{text}
        。追跡が追いつかずに捨てたか、すべて届いたかを確かめられないまま追跡が終わりました。この前後の {
          loss.component
        }{" "}
        の観測には抜けがあると考えてください
      </Text>
    </Row>
  );
}

/**
 * 記録の途中に起動し直して、そこから先が記録に入っていないコンポーネント。並びの中のマークだけでは気づきにくいので、並びの前に出す。
 * なければ何も出さない。
 */
function LeftOutNote({ restarts }: { restarts: readonly RestartMarkRow[] }) {
  const names = [...new Set(restarts.filter(isLeftOut).map((m) => m.component))];
  return names.length === 0 ? null : (
    <Alert color="warning" title="途中から記録に入っていないコンポーネントがあります">
      記録の途中に {names.join("、")}{" "}
      をビルドし直したか、クラスタを起動し直しました。新しいプロセスは、ソースや設定値が記録を始めたときと違うことがあるので、そのステップはこのトレースに入っていません。続きを読むには、いまのプロセスで記録を始めてください。
    </Alert>
  );
}

/** ステップの並びの中の、コンポーネントを起動し直したマーク。これより後の、そのコンポーネントのステップは新しいプロセスのもの。 */
function RestartMarkItem({ mark }: { mark: RestartMarkRow }) {
  const reason = describeRestartReason(mark.reason);
  return (
    <Row label={`${mark.component} の起動し直し`} style={{ background: "var(--mantine-color-restart-light)" }}>
      <Badge leftSection={<Glyph icon={badgeIcons.restart} size="small" />} variant="filled" color="restart">
        起動し直し
      </Badge>{" "}
      {mark.at ? (
        <>
          <Dim>
            <time>{formatClock(mark.at)}</time>
          </Dim>{" "}
        </>
      ) : null}
      <Text span size="sm">
        {isLeftOut(mark) ? (
          <>
            {mark.component}{" "}
            を起動し直しました（ビルドし直したか、クラスタを起動し直したため）。新しいプロセスのステップは、このトレースに入っていません。ここから後に{" "}
            {mark.component} のステップがなくても、動いていなかったとは限りません
          </>
        ) : (
          <>
            {mark.component} を起動し直しました{reason ? `（${reason}）` : ""}。ここから後の {mark.component}{" "}
            のステップは、新しいプロセスのものです
          </>
        )}
      </Text>
    </Row>
  );
}

/** 見出しと、枠で囲んだ中身の1区切り。 */
function TraceSection({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Stack component="section" aria-label={label} gap="xs">
      <Title order={2} size="h3">
        {label}
      </Title>
      {children}
    </Stack>
  );
}

function MergeList({ view }: { view: TraceView }) {
  if (view.merges.length === 0) {
    return null;
  }
  return (
    <TraceSection label="1回の処理にまとまったステップ">
      <Stack component="ul" gap={4} m={0} pl="md">
        {view.merges.map((m) => (
          <Text component="li" size="sm" key={m.group}>
            まとまり {m.group}: ステップ {formatNumbers(m.rows)} の {m.rows.length} 件を、workqueue が1回で処理しました
            {m.key ? `（${formatKey(m.key)}）` : ""}
          </Text>
        ))}
      </Stack>
    </TraceSection>
  );
}

function RepetitionList({ view }: { view: TraceView }) {
  if (view.repetitions.length === 0) {
    return null;
  }
  return (
    <TraceSection label="繰り返したステップ">
      <Stack component="ul" gap={4} m={0} pl="md">
        {view.repetitions.map((r) => (
          <Text component="li" size="sm" key={`${r.component}/${r.probe}`}>
            {r.component} の {r.probe}: {r.rows.length} 回（ステップ {formatNumbers(r.rows)}）
          </Text>
        ))}
      </Stack>
    </TraceSection>
  );
}

function UnmatchedList({ view, selected }: { view: TraceView; selected: string | undefined }) {
  // 関連付けは完了したときに決まるので、記録の途中は出さない。
  if (view.recording) {
    return null;
  }
  return (
    <TraceSection label="関連付けられなかった処理">
      {view.unmatched.length === 0 ? (
        <Text size="sm">ありません。</Text>
      ) : (
        <RowList>
          {view.unmatched.map((row) => (
            <StepItem key={row.step.id} row={row} selected={row.step.id === selected} />
          ))}
        </RowList>
      )}
    </TraceSection>
  );
}
