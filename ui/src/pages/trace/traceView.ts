import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import type { CorrelationKey, Step } from "../../gen/trace/v1/trace_pb";
import type { Trace } from "../../gen/ui/v1/ui_pb";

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

/** トレースに並べる1つのステップ。order は記録した順の番号（1から）。 */
export interface StepRow {
  step: Step;
  order: number;
  merge?: MergeMark;
  repetition?: RepetitionMark;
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
  /** ステップを記録した順に並べたもの。関連付けられなかった処理は除く。 */
  rows: StepRow[];
  merges: MergeSummary[];
  repetitions: RepetitionSummary[];
  /** 関連付けられなかった処理（捨てたイベントを含む）。記録した順。トレースの最後に出す。 */
  unmatched: StepRow[];
}

/**
 * トレースを、ページに出す形に直す。ステップは記録した順に並べ、まとまりと繰り返しの印をステップの ID で付け、
 * 関連付けられなかった処理を最後に分ける。トレースにない ID への参照は読み飛ばす。
 */
export function buildTraceView(trace: Trace): TraceView {
  const result = trace.result;
  const merges = new Map<string, MergeMark>();
  (result?.merges ?? []).forEach((m, i) => {
    for (const id of m.steps) {
      if (!merges.has(id)) {
        merges.set(id, { group: i + 1, size: m.steps.length });
      }
    }
  });
  const repetitions = new Map<string, RepetitionMark>();
  for (const r of trace.repetitions) {
    r.steps.forEach((id, i) => repetitions.set(id, { nth: i + 1, count: r.steps.length }));
  }

  const all = trace.steps.map((step, i): StepRow => ({
    step,
    order: i + 1,
    merge: merges.get(step.id),
    repetition: repetitions.get(step.id),
  }));
  const byId = new Map(all.map((row) => [row.step.id, row]));
  const rowsOf = (ids: readonly string[]) => ids.flatMap((id) => byId.get(id) ?? []);
  const uncorrelated = new Set(result?.uncorrelated ?? []);

  return {
    recording: result === undefined,
    rows: all.filter((row) => !uncorrelated.has(row.step.id)),
    merges: (result?.merges ?? []).map((m, i) => ({ group: i + 1, key: m.key, rows: rowsOf(m.steps) })),
    repetitions: trace.repetitions.map((r) => ({ component: r.component, probe: r.probe, rows: rowsOf(r.steps) })),
    unmatched: all.filter((row) => uncorrelated.has(row.step.id)),
  };
}

/** ステップで何をしたかの短い説明。捨てたイベントのステップは、捨てた数を出す。 */
export function describeStep(step: Step): string {
  if (step.lost > 0n) {
    return `追跡の方式が捨てたイベント ${step.lost} 件`;
  }
  return step.function || step.probe || step.kind;
}

/** 関連付けのキーの表示（例: workqueue-key=default/web）。 */
export function formatKey(key: CorrelationKey | undefined): string {
  return key ? `${key.kind}=${key.value}` : "";
}

/** ステップの番号の並びの表示（例: 3、4）。 */
export function formatOrders(rows: readonly StepRow[]): string {
  return rows.map((r) => r.order).join("、");
}

const pad = (n: number, width = 2) => String(n).padStart(width, "0");

/** 時刻の表示（手元の時間帯の HH:MM:SS.mmm）。ステップの前後が分かるよう、ミリ秒まで出す。 */
export function formatClock(time: Timestamp | undefined): string {
  if (!time) {
    return "";
  }
  const d = timestampDate(time);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

/** 日時の表示（手元の時間帯の YYYY-MM-DD HH:MM:SS）。 */
export function formatDateTime(time: Timestamp | undefined): string {
  if (!time) {
    return "";
  }
  const d = timestampDate(time);
  const date = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `${date} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/** トレースを読めなかったときの文。 */
export function describeTraceError(action: string, err: unknown): string {
  const e = ConnectError.from(err);
  if (e.code === Code.NotFound) {
    return `トレースが見つかりません: ${e.rawMessage}`;
  }
  return `${action}に失敗しました（${Code[e.code]}）: ${e.rawMessage}`;
}
