import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import { failureNotice, type FailureNotice } from "../../api/failure";
import type { Access, CorrelationKey, Loss, Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";
import { isStartup } from "./startup";
import { recordedNumber, stepNumber } from "./stepNumber";

/** workqueue などで1回の処理にまとまったステップの組の中の1つであること。group は組の番号（1から）。 */
export interface MergeMark {
  group: number;
  size: number;
}

/** 同じ観測する箇所を繰り返し通ったうちの nth 回目（1から）であること。count は繰り返しの回数。 */
export interface RepetitionMark {
  nth: number;
  count: number;
}

/** トレースに並べる1つのステップ。 */
export interface StepRow {
  step: Step;
  merge?: MergeMark;
  repetition?: RepetitionMark;
  /** 送信したデータに関係しないとみなしたステップか（Result.unrelated）。関係しない処理も出すときだけ付く。 */
  unrelated?: boolean;
}

/** 1回の処理にまとまったステップの組。 */
export interface MergeSummary {
  group: number;
  key?: CorrelationKey;
  rows: StepRow[];
}

/** 同じ観測する箇所を繰り返し通ったステップの組。 */
export interface RepetitionSummary {
  component: string;
  probe: string;
  rows: StepRow[];
}

/** トレースのページに出すもの。 */
export interface TraceView {
  /** 記録の途中か（関連付けとまとまりは、完了したときに決まる）。 */
  recording: boolean;
  /** ステップを処理の流れの順（Trace.steps の順）に並べたもの。関連付けられなかった処理は除く。 */
  rows: StepRow[];
  merges: MergeSummary[];
  repetitions: RepetitionSummary[];
  /** 関連付けられなかった処理。Trace.steps の順。トレースの最後に出す。起動の記録では分けず、rows に入れる。 */
  unmatched: StepRow[];
  /** 送信したデータに関係しないとみなしたステップの数（出すかどうかによらない）。 */
  unrelatedCount: number;
  /** 出すアクセス（足した順）。関係しないアクセスは、関係しない処理も出すときだけ入る。 */
  accesses: AccessRow[];
}

/** 関係しない処理も出すかの、URL の検索パラメータの名前。値が show なら出す。トレースのページと読む画面で同じにする。 */
export const unrelatedParam = "unrelated";

/** トレースの中の、送信したデータに関係しないとみなしたステップとアクセスの ID（Result.unrelated）。 */
export function unrelatedIds(trace: Trace): Set<string> {
  return new Set(trace.result?.unrelated ?? []);
}

/** トレースの並びに出すアクセス。unrelated は、関係しないとみなしたアクセスか（関係しない処理も出すときだけ付く）。 */
export interface AccessRow {
  access: Access;
  unrelated?: boolean;
}

/** トレースをどう出すか。 */
export interface TraceViewOptions {
  /** 送信したデータに関係しない処理（Result.unrelated）も出すか。デフォルトでは出さない（docs/decisions/0016-trace-filtering.md）。 */
  showUnrelated?: boolean;
}

/**
 * トレースを、ページに出す形に直す。ステップは trace.steps の順に並べ、まとまりと繰り返しのマークをステップの ID で付け、
 * 関連付けられなかった処理を最後に分ける。トレースにない ID への参照は読み飛ばす。
 * 関係しない処理は、デフォルトでは除く。除くときは、関係しないステップを含むまとまりも除き（バックエンドの GetTrace と同じ）、
 * 繰り返しは残ったステップで数え直す。まとまりの番号（group）は、出すかどうかを切り替えても変わらないよう、すべての
 * まとまりで振ったものを使う。
 */
export function buildTraceView(trace: Trace, { showUnrelated = false }: TraceViewOptions = {}): TraceView {
  const result = trace.result;
  const ids = new Set(trace.steps.map((s) => s.id));
  const unrelated = new Set((result?.unrelated ?? []).filter((id) => ids.has(id)));
  const accessIds = new Set(trace.accesses.map((a) => a.id));
  const unrelatedAccesses = new Set((result?.unrelated ?? []).filter((id) => accessIds.has(id)));
  const shown = (id: string) => showUnrelated || !unrelated.has(id);

  const mergeGroups = (result?.merges ?? [])
    .map((m, i) => ({ group: i + 1, key: m.key, steps: m.steps }))
    .filter((m) => m.steps.every(shown));
  const merges = new Map<string, MergeMark>();
  for (const m of mergeGroups) {
    for (const id of m.steps) {
      if (!merges.has(id)) {
        merges.set(id, { group: m.group, size: m.steps.length });
      }
    }
  }
  const repetitionGroups = trace.repetitions
    .map((r) => ({ component: r.component, probe: r.probe, steps: r.steps.filter(shown) }))
    .filter((r) => r.steps.length >= 2);
  const repetitions = new Map<string, RepetitionMark>();
  for (const r of repetitionGroups) {
    r.steps.forEach((id, i) => repetitions.set(id, { nth: i + 1, count: r.steps.length }));
  }

  const all = trace.steps
    .map((step): StepRow => ({
      step,
      merge: merges.get(step.id),
      repetition: repetitions.get(step.id),
      ...(unrelated.has(step.id) ? { unrelated: true } : {}),
    }))
    .filter((row) => shown(row.step.id));
  const byId = new Map(all.map((row) => [row.step.id, row]));
  const rowsOf = (stepIds: readonly string[]) => stepIds.flatMap((id) => byId.get(id) ?? []);
  // 起動の処理は、送信したデータがなく、ほとんどが関連付けられない。分けると時間の順に追えないので、起動の記録では分けない。
  const uncorrelated = new Set(isStartup(trace) ? [] : (result?.uncorrelated ?? []));

  return {
    recording: result === undefined,
    rows: all.filter((row) => !uncorrelated.has(row.step.id)),
    merges: mergeGroups.map((m) => ({ group: m.group, key: m.key, rows: rowsOf(m.steps) })),
    repetitions: repetitionGroups.map((r) => ({ component: r.component, probe: r.probe, rows: rowsOf(r.steps) })),
    unmatched: all.filter((row) => uncorrelated.has(row.step.id)),
    unrelatedCount: unrelated.size + unrelatedAccesses.size,
    accesses: trace.accesses
      .filter((access) => showUnrelated || !unrelatedAccesses.has(access.id))
      .map((access): AccessRow => (unrelatedAccesses.has(access.id) ? { access, unrelated: true } : { access })),
  };
}

/** ステップで何をしたかの短い説明。 */
export function describeStep(step: Step): string {
  return step.function || step.probe || step.kind;
}

/** 捨てた数の通知の説明（例: 取りこぼしたイベント 4 件以上）。件数は分かっている数なので、実際はそれより多いことがある。 */
export function describeLoss(loss: Loss): string {
  return `取りこぼしたイベント ${loss.count} 件以上`;
}

/** 関連付けのキーの表示（例: workqueue-key=default/web）。 */
export function formatKey(key: CorrelationKey | undefined): string {
  return key ? `${key.kind}=${key.value}` : "";
}

/** ステップの番号の並びの表示（例: 3、4）。 */
export function formatNumbers(rows: readonly StepRow[]): string {
  return rows.map((r) => stepNumber(r.step.id)).join("、");
}

/** トレースを読めなかったときの文。 */
export function describeTraceError(action: string, err: unknown): FailureNotice {
  return failureNotice(action, err, { [Code.NotFound]: "トレースが見つかりません。すでに消えているかもしれません" });
}

/** トレースのステップの並びに差し込む、記録の途中に取ったスナップショットのマーク。 */
export interface SnapshotMarkRow {
  id: string;
  takenAt?: Timestamp;
}

/** トレースのステップの並びに差し込む、記録の途中にコンポーネントを起動し直したマーク。 */
export interface RestartMarkRow {
  component: string;
  at?: Timestamp;
  /** 起動し直した理由。"leader-lost" と "unrecorded"（isLeftOut）のほかは、理由の分からない起動し直しとして読む。 */
  reason: string;
}

export type StepLine = { kind: "step"; row: StepRow };
export type SnapshotLine = { kind: "snapshot"; mark: SnapshotMarkRow };
export type RestartLine = { kind: "restart"; mark: RestartMarkRow };
/** 記録の途中に観測した Service へのアクセス（Trace.accesses、docs/decisions/0030-service-access-events.md）。 */
export type AccessLine = { kind: "access"; access: Access; unrelated?: boolean };
/**
 * 記録の途中に追跡の方式か接続の観測が溜めきれずに捨てたか、すべて届いたかを確かめられなかったイベントの数（Trace.losses、
 * docs/decisions/0032-lost-events-sum-type.md）。続けて届いた通知を1行にまとめたとき（groupLosses）は、loss の件数が合計、
 * until が最後の通知の時刻になる。
 */
export type LossLine = { kind: "loss"; loss: Loss; until?: Timestamp };
/** ステップの並びに差し込むもの。ソースの位置を持たず、時刻だけで並ぶ。 */
export type MarkLine = SnapshotLine | RestartLine | AccessLine | LossLine;
/** ステップの並びの1行。ステップか、スナップショットのマークか、起動し直したマークか、アクセスか、捨てた数の通知。 */
export type TraceLine = StepLine | MarkLine;

/** 時刻をナノ秒にしたもの（比べるため）。 */
export const toNanos = (t: Timestamp): bigint => t.seconds * 1_000_000_000n + BigInt(t.nanos);

/**
 * マークの時刻（スナップショットは取った時刻、起動し直しは起動し直した時刻、アクセスは観測した時刻、捨てた数の通知は
 * 通知を作った時刻）。
 */
function markTime(line: MarkLine): Timestamp | undefined {
  switch (line.kind) {
    case "snapshot":
      return line.mark.takenAt;
    case "restart":
      return line.mark.at;
    case "access":
      return line.access.time;
    case "loss":
      return line.loss.time;
  }
}

/**
 * 時刻 at のものを、ステップの並び steps のどのステップの前に置くかの位置。at 以前の時刻を持つ最後のステップの次で、そこに続く
 * 時刻のないステップは at より前とみなす。at 以前のステップがなければ最初、at に時刻がなければ steps.length（最後）。
 * 時刻が後でも前に並べたステップ（hasLaterTimeFirst）があるので、at より後のステップを頭から探さない。
 */
export function positionAmong(steps: readonly { time?: Timestamp }[], at: Timestamp | undefined): number {
  if (!at) {
    return steps.length;
  }
  const t = toNanos(at);
  const before = steps.findLastIndex((s) => s.time !== undefined && toNanos(s.time) <= t);
  const next = steps.findIndex((s, i) => i > before && s.time !== undefined);
  return next === -1 ? steps.length : next;
}

/**
 * 後ろに並ぶ行より時刻が後の行があるか。バックエンドは、関連付けの元のステップを、先のステップより時刻が後でも前に置く
 * （domain.Trace.InFlowOrder）。
 */
export function hasLaterTimeFirst(rows: readonly StepRow[]): boolean {
  const times = rows.flatMap(({ step }) => (step.time ? [toNanos(step.time)] : []));
  return times.some((t, i) => i > 0 && t < times[i - 1]);
}

/** 番号（記録に届いた順）が、並びの順と違う行があるか。 */
export function hasNumbersOutOfOrder(rows: readonly StepRow[]): boolean {
  const numbers = rows.flatMap(({ step }) => recordedNumber(step.id) ?? []);
  return numbers.some((n, i) => i > 0 && n < numbers[i - 1]);
}

/**
 * ステップの並びに、マークをその時刻の位置で差し込む。マークは、その時刻以前の時刻を持つ最後のステップの
 * 次に置く（positionAmong）。時刻のないマークは最後に置く。
 * マークどうしは渡された順を保つ。
 */
export function interleaveMarks<M extends MarkLine>(rows: readonly StepRow[], marks: readonly M[]): (StepLine | M)[] {
  const steps = rows.map((r) => r.step);
  const placed = marks.map((mark) => ({ mark, at: positionAmong(steps, markTime(mark)) }));
  const marksAt = (i: number): M[] => placed.filter((p) => p.at === i).map((p) => p.mark);
  return [
    ...rows.flatMap((row, i): (StepLine | M)[] => [...marksAt(i), { kind: "step", row }]),
    ...marksAt(rows.length),
  ];
}

/**
 * ステップの並びに、スナップショットのマークを取った時刻の位置で差し込む（interleaveMarks）。マークどうしは渡された順
 * （取った順）を保つ。
 */
export function interleaveSnapshots(
  rows: readonly StepRow[],
  marks: readonly SnapshotMarkRow[],
): (StepLine | SnapshotLine)[] {
  return interleaveMarks(
    rows,
    marks.map((mark): SnapshotLine => ({ kind: "snapshot", mark })),
  );
}

/**
 * スナップショットのマーク、起動し直したマーク、アクセス、捨てた数の通知を、時刻の順に1つの並びにする。時刻の
 * 同じものと時刻のないものは、スナップショット、起動し直し、アクセス、捨てた数の通知の順で、それぞれ渡された順を
 * 保つ（時刻のないものは最後）。
 */
export function mergeMarks(
  snapshots: readonly SnapshotMarkRow[],
  restarts: readonly RestartMarkRow[],
  accesses: readonly AccessRow[] = [],
  losses: readonly Loss[] = [],
): MarkLine[] {
  const lines: MarkLine[] = [
    ...snapshots.map((mark): MarkLine => ({ kind: "snapshot", mark })),
    ...restarts.map((mark): MarkLine => ({ kind: "restart", mark })),
    ...accesses.map((row): MarkLine => ({ kind: "access", ...row })),
    ...losses.map((loss): MarkLine => ({ kind: "loss", loss })),
  ];
  const key = (l: MarkLine): bigint | undefined => {
    const t = markTime(l);
    return t ? toNanos(t) : undefined;
  };
  return lines.toSorted((a, b) => {
    const ka = key(a);
    const kb = key(b);
    if (ka === undefined || kb === undefined) {
      return ka === kb ? 0 : ka === undefined ? 1 : -1;
    }
    return ka < kb ? -1 : ka > kb ? 1 : 0;
  });
}

/** 行が、どのコンポーネントの観測か。スナップショットは観測ではないので undefined。 */
function observedComponent(line: TraceLine): string | undefined {
  switch (line.kind) {
    case "step":
      return line.row.step.component;
    case "restart":
      return line.mark.component;
    case "access":
      return line.access.component;
    case "loss":
      return line.loss.component;
    case "snapshot":
      return undefined;
  }
}

/**
 * 捨てた数の通知のうち、同じコンポーネントのほかの観測をはさまずに続くものを、最初の通知の行にまとめる。捨てているあいだは
 * 通知が短い間隔で何度も届くので（1回の記録で数十行になることがある）、同じ抜けを1行で読めるようにする。件数は合計にし、
 * until に最後の通知の時刻を入れる。ほかのコンポーネントの行をはさんでも、抜けは続いているのでまとめる。
 */
export function groupLosses(lines: readonly TraceLine[]): TraceLine[] {
  const grouped: TraceLine[] = [];
  // コンポーネントごとの、まだ続いている通知の行の位置。
  const open = new Map<string, number>();
  for (const line of lines) {
    const component = observedComponent(line);
    const at = component === undefined ? undefined : open.get(component);
    const first = at === undefined ? undefined : grouped[at];
    if (line.kind === "loss" && at !== undefined && first?.kind === "loss") {
      const loss = { ...first.loss, count: first.loss.count + line.loss.count };
      grouped[at] = { kind: "loss", loss, until: line.loss.time ?? first.until };
      continue;
    }
    if (line.kind === "loss") {
      open.set(line.loss.component, grouped.length);
    } else if (component !== undefined) {
      open.delete(component);
    }
    grouped.push(line);
  }
  return grouped;
}

/**
 * 起動し直した理由の表示。知らない理由と空は、理由を出さない。リースの更新が届かずにリーダーを失うのは、ほかのコンポーネント
 * （kube-apiserver や etcd）を止めたときにも起きるので、どれを止めたかは書かない（#966）。
 */
export function describeRestartReason(reason: string): string {
  return reason === "leader-lost" ? "リースを更新できず、リーダーを失って終わったため" : "";
}

/**
 * 起動し直したプロセスが、記録に入っていないか。記録の途中に、利用者がビルドし直したか、クラスタを起動し直したとき
 * （domain.RestartUnrecorded）。マークの後に、そのコンポーネントのステップはない。
 */
export function isLeftOut({ reason }: Pick<RestartMarkRow, "reason">): boolean {
  return reason === "unrecorded";
}

/** 接続の組の片方の端の表示（IP:port。IPv6 は角括弧で囲む）。 */
function endpoint(ip: string, port: number): string {
  return ip.includes(":") ? `[${ip}]:${port}` : `${ip}:${port}`;
}

/**
 * アクセスの宛先の表示。元の宛先（Service の ClusterIP:port など）と、書き換えた先（届いた Pod の IP:port）を
 * 「→」でつなぐ（例: tcp 10.96.0.100:80 → 10.244.0.9:8080）。組がなければ空。
 */
export function describeAccessTarget(access: Access): string {
  const { flow } = access;
  if (!flow?.original || !flow.reply) {
    return "";
  }
  const { original, reply } = flow;
  return `${flow.protocol} ${endpoint(original.dstIp, original.dstPort)} → ${endpoint(reply.srcIp, reply.srcPort)}`;
}

/** アクセスの送り元の表示（IP:port）。組がなければ空。 */
export function describeAccessSource(access: Access): string {
  const original = access.flow?.original;
  return original ? endpoint(original.srcIp, original.srcPort) : "";
}

/** 接続を観測したフックの表示。知らない値と空は、出さない。 */
export function describeFlowHook(hook: string): string {
  switch (hook) {
    case "prerouting":
      return "Node に入ってきた接続（Node の上の Pod か、Node の外から）";
    case "local-out":
      return "Node の中のプロセスから出た接続";
    default:
      return "";
  }
}
