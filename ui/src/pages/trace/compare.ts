import type { Trace } from "../../gen/ui/v1/ui_pb";
import { buildTraceView, type StepRow } from "./traceView";

/**
 * 比べるときに、数を比べずに「1回以上あるか」だけを比べるステップの種類（Step.kind）。要件の「同じ形のトレース」の
 * 「controller の sync の繰り返しと、workqueue にキーを積む処理は、1回以上あることだけを比べる」に当たる、組み込みの
 * 観測する箇所（probecatalog/builtin）の種類。どれも、送信した処理では最初の Add と最初の sync で必ず通る。
 *
 * - controller の sync: controller-sync（syncDeployment と syncReplicaSet の入口）、controller-sync-got
 *   （sync がオブジェクトを読んだ行）
 * - workqueue にキーを積む処理: workqueue-insert（待ちに入れる）と workqueue-push（列に積む）
 *
 * workqueue の Add の入口（workqueue-add）は、受け取った変更の数で決まり、workqueue でまとまっても変わらない
 * ので、数まで比べる（docs/experiments/0002-goroutine-correlation.md）。
 */
export const atLeastOnceKinds: ReadonlySet<string> = new Set([
  "controller-sync",
  "controller-sync-got",
  "workqueue-insert",
  "workqueue-push",
]);

/**
 * 比べないステップの種類（Step.kind）。要件の「同じ形のトレース」の「workqueue で同じキーをまとめる処理と積み直す
 * 処理は比べない」に当たる。workqueue-merged（まとめる）、workqueue-touch（まとめたキーが処理中でない）、
 * workqueue-requeue（処理中に足されたキーを積み直す）は、同じキーの2回目の Add が取り出しの前か処理中に届いたとき
 * だけ通るので、通るかどうかもタイミングで決まる（client-go v1.36.0 queue.go L233-L239、L297。#501）。
 * トレースには並べ、比べた表にも数は出すが、違いにはしない。
 */
export const notComparedKinds: ReadonlySet<string> = new Set([
  "workqueue-merged",
  "workqueue-touch",
  "workqueue-requeue",
]);

/**
 * etcd が断った書き込みのステップの ID。kube-apiserver は、キーの ModRevision を比べて書く。読んだあとにほかの書き込みが先に
 * 入ると etcd は書かずに断り（succeeded が false）、kube-apiserver は読み直してもう一度書く（apiserver v1.36.0 etcd3/store.go の
 * GuaranteedUpdate）。断られるかどうかはタイミングで決まり、書き直した分は成功した書き込みとして数に入るので、比べない。
 * 断った結果は Txn の戻りにあるので、関連付けでつながる受信（etcd-receive）も同じ書き込みとして除く。
 */
function rejectedWrites(trace: Trace): ReadonlySet<string> {
  const rejected = new Set(trace.steps.filter((s) => s.extracted.succeeded === "false").map((s) => s.id));
  const receives = new Set(trace.steps.filter((s) => s.kind === "etcd-receive").map((s) => s.id));
  const links = trace.result?.links ?? [];
  return new Set([...rejected, ...links.filter((l) => rejected.has(l.to) && receives.has(l.from)).map((l) => l.from)]);
}

/** ステップの種類の比べ方。count は数まで比べ、at-least-once は1回以上あるかだけを比べ、not-compared は比べない。 */
export type CompareRule = "count" | "at-least-once" | "not-compared";

/** ステップの種類の比べ方。 */
export function compareRuleOf(kind: string): CompareRule {
  if (notComparedKinds.has(kind)) {
    return "not-compared";
  }
  return atLeastOnceKinds.has(kind) ? "at-least-once" : "count";
}

/** コンポーネントとステップの種類の組の比べた結果。 */
export type GroupStatus = "same" | "count-differs" | "only-a" | "only-b" | "not-compared";

/** 並べて出すステップの組。片方にしかないステップは、もう片方を持たない。differs は違いとして示すか。 */
export interface StepPair {
  a?: StepRow;
  b?: StepRow;
  differs: boolean;
}

/** コンポーネントとステップの種類ごとの、2つのトレースのステップ。 */
export interface CompareGroup {
  component: string;
  kind: string;
  /** この種類の比べ方（compareRuleOf）。 */
  rule: CompareRule;
  /** トレース A と B の、この種類のステップ。処理の流れの順。 */
  a: StepRow[];
  b: StepRow[];
  status: GroupStatus;
  /** A と B の同じ種類のステップを、処理の流れの順に1つずつ組にしたもの。数が違えば、残りは片方だけになる。 */
  pairs: StepPair[];
}

/** 2つのトレースを比べた結果。 */
export interface TraceComparison {
  /** 同じ形か（比べない組を除いて、すべての組が same）。 */
  same: boolean;
  /** 組を、A に最初に現れた順に並べ、B にしかない組をそのあとに B に最初に現れた順に並べる。 */
  groups: CompareGroup[];
  /** 比べなかったステップ（送信したデータに関係しない処理、関連付けられなかった処理、etcd が断った書き込み）の数。 */
  excluded: { a: number; b: number };
}

/**
 * 比べるステップ（関連付けられたステップ）。処理の流れの順。送信したデータに関係しない処理は、トレースの表示のデフォルトと同じく
 * 比べない。etcd が断った書き込みも比べない（rejectedWrites）。起動の記録（isStartup）は、関係する処理に絞らず、関連付けられなかった処理も分けないので、すべてのステップを
 * 比べる。取りこぼしたイベントの数（Trace.losses）はステップではないので比べない。
 */
function comparableRows(trace: Trace): StepRow[] {
  const rejected = rejectedWrites(trace);
  return buildTraceView(trace).rows.filter((row) => !rejected.has(row.step.id));
}

const groupKey = (row: StepRow) => JSON.stringify([row.step.component, row.step.kind]);

/** 組の比べた結果が違いか。比べない組は違いにしない。 */
export function isDifference(status: GroupStatus): boolean {
  return status !== "same" && status !== "not-compared";
}

/** 組の比べた結果。 */
export function groupStatus(a: number, b: number, rule: CompareRule): GroupStatus {
  if (rule === "not-compared") {
    return "not-compared";
  }
  if (a === 0) {
    return "only-b";
  }
  if (b === 0) {
    return "only-a";
  }
  return rule === "at-least-once" || a === b ? "same" : "count-differs";
}

/**
 * 同じ種類の A と B のステップを、処理の流れの順に1つずつ組にする。数が違えば、残りは片方だけの組になる。
 * 片方だけの組は、種類の組が違うとき（数が違うか、片方にしかない）だけ違いとして示す。1回以上あることだけを
 * 比べる種類で両方にあるときと、比べない種類では、回数の差は違いにしない。
 */
function pairRows(a: readonly StepRow[], b: readonly StepRow[], status: GroupStatus): StepPair[] {
  return Array.from({ length: Math.max(a.length, b.length) }, (_, i): StepPair => {
    const pa = a[i];
    const pb = b[i];
    return { a: pa, b: pb, differs: isDifference(status) && (pa === undefined || pb === undefined) };
  });
}

/**
 * 2つのトレースを、要件の「同じ形のトレース」の決まりで比べる。ID、時刻、ステップの順序は比べず、
 * コンポーネントとステップの種類ごとの数を比べる。ただし atLeastOnceKinds の種類は1回以上あることだけを比べ、
 * notComparedKinds の種類は比べない。
 * 繰り返したステップはトレースにはすべて並んでいるので、まとめるのはここで比べるときだけにする。
 * 起動の記録のほかでは、関連付けられなかった処理と、取りこぼしたイベントの数は、送信した処理のステップではないので比べない。
 */
export function compareTraces(a: Trace, b: Trace): TraceComparison {
  const rowsA = comparableRows(a);
  const rowsB = comparableRows(b);
  // Map は最初に足した順を保つので、A に最初に現れた順、そのあと B にだけある組の順になる。
  const groups = new Map<string, { component: string; kind: string; a: StepRow[]; b: StepRow[] }>();
  const add = (row: StepRow, side: "a" | "b") => {
    const key = groupKey(row);
    const g = groups.get(key) ?? { component: row.step.component, kind: row.step.kind, a: [], b: [] };
    groups.set(key, { ...g, [side]: [...g[side], row] });
  };
  rowsA.forEach((row) => add(row, "a"));
  rowsB.forEach((row) => add(row, "b"));

  const compared = [...groups.values()].map((g): CompareGroup => {
    const rule = compareRuleOf(g.kind);
    const status = groupStatus(g.a.length, g.b.length, rule);
    return { ...g, rule, status, pairs: pairRows(g.a, g.b, status) };
  });
  return {
    same: compared.every((g) => !isDifference(g.status)),
    groups: compared,
    excluded: { a: a.steps.length - rowsA.length, b: b.steps.length - rowsB.length },
  };
}

const statusLabels: Record<GroupStatus, string> = {
  same: "同じ",
  "count-differs": "数が違う",
  "only-a": "A だけ",
  "only-b": "B だけ",
  "not-compared": "比べない",
};

/** 組の比べた結果の表示名。 */
export function statusLabel(status: GroupStatus): string {
  return statusLabels[status];
}

/** 違いのある組だけを返す。 */
export function differingGroups(comparison: TraceComparison): CompareGroup[] {
  return comparison.groups.filter((g) => isDifference(g.status));
}
