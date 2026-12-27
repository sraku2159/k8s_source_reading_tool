// トレースを API で読み、受入条件の言葉（「同じ形のトレース」など）で確かめる部品。記録の始まりと終わりを待つ部品もここに置く。
import { expect, type APIRequestContext } from "@playwright/test";
import { call, traces, type TraceSummary } from "./api";
import { rpc } from "./rpc";

/** 関連付けのキー（kaidoku.trace.v1.CorrelationKey）。 */
export interface KeyJson {
  kind: string;
  value: string;
}

/** トレースのステップ（kaidoku.trace.v1.Step の JSON）。int64 は文字列。 */
export interface StepJson {
  id: string;
  probe?: string;
  component?: string;
  kind?: string;
  function?: string;
  goroutine?: string;
  keys?: KeyJson[];
  /** 観測する箇所で取り出した値。 */
  extracted?: Record<string, string>;
}

/** ステップどうしの関連付け（kaidoku.trace.v1.Link の JSON）。 */
export interface LinkJson {
  from: string;
  to: string;
  rule?: string;
  basis?: KeyJson[];
}

/** GetTrace の応答のトレース（kaidoku.ui.v1.Trace の JSON）。 */
export interface TraceJson {
  id: string;
  steps?: StepJson[];
  result?: {
    links?: LinkJson[];
    uncorrelated?: string[];
    unrelated?: string[];
    finishedAt?: string;
  };
}

/** 送信の操作の JSON の値（kaidoku.trace.v1.Operation）。 */
type OperationJson = "OPERATION_CREATE" | "OPERATION_UPDATE" | "OPERATION_DELETE";

/** トレースの記録を終えるまで待つ時間。リースの更新のように送信と関係なく届くステップがあると、上限の2分まで続く。 */
export const recordingTimeoutMs = 5 * 60_000;

/** GetTrace でトレースを読む。includeUnrelated は、送信したデータに関係しない処理も含めるか（画面はこれで読む）。 */
export async function getTrace(request: APIRequestContext, id: string, includeUnrelated = false): Promise<TraceJson> {
  const res = await call<{ trace?: TraceJson }>(request, rpc("TraceService", "GetTrace", { id, includeUnrelated }));
  expect(res.trace, `GetTrace ${id} の応答が空`).toBeDefined();
  return res.trace as TraceJson;
}

/** 今の記録の状態。 */
export async function recording(request: APIRequestContext): Promise<{ recording?: boolean; traceId?: string }> {
  return call(request, rpc("TraceService", "GetRecording"));
}

/**
 * 記録の途中でなくなるまで待つ。記録の途中に送ると、その送信は前の記録に入ってしまう（1回の送信を1つのトレースに
 * するため）ので、送る前に呼ぶ。
 */
export async function waitIdle(request: APIRequestContext, timeout = recordingTimeoutMs): Promise<void> {
  await expect
    .poll(async () => (await recording(request)).recording === true, { timeout, intervals: [2_000, 5_000] })
    .toBe(false);
}

/** トレース id の記録が終わる（result.finishedAt が入る）まで待ち、関係しない処理を除いたトレースを返す。 */
export async function waitFinished(
  request: APIRequestContext,
  id: string,
  timeout = recordingTimeoutMs,
): Promise<TraceJson> {
  await expect
    .poll(async () => (await getTrace(request, id)).result?.finishedAt !== undefined, {
      timeout,
      intervals: [2_000, 5_000],
    })
    .toBe(true);
  return getTrace(request, id);
}

/** name のオブジェクトを operation で送ったトレースが、記録を終えるまで待ち、その要約を返す。 */
export async function waitForTraceOf(
  request: APIRequestContext,
  name: string,
  operation: OperationJson,
  timeout = recordingTimeoutMs,
): Promise<TraceSummary> {
  const match = (t: TraceSummary) =>
    t.object?.name === name && t.object?.operation === operation && t.finishedAt !== undefined;
  let found: TraceSummary | undefined;
  await expect
    .poll(
      async () => {
        found = (await traces(request)).find(match);
        return found !== undefined;
      },
      { timeout, intervals: [2_000, 5_000] },
    )
    .toBe(true);
  return found as TraceSummary;
}

/**
 * 記録しないで送信する。前の行の用意と後片付けに使い、それで記録を始めない（記録の途中なら、その記録に入るので、
 * waitIdle のあとに呼ぶ）。
 */
export async function submitWithoutRecording(
  request: APIRequestContext,
  operation: string,
  manifest: string,
): Promise<{ resourceVersion?: string; uid?: string }> {
  return call(request, rpc("ObjectService", "SubmitObject", { operation, manifest, withoutRecording: true }));
}

/** 画面でステップを呼ぶ番号（「ステップ N」の N）。ID（sN）の番号と同じ。 */
export function stepNumber(trace: TraceJson, stepId: string): string {
  expect(
    (trace.steps ?? []).some((s) => s.id === stepId),
    `トレースにステップ ${stepId} がない`,
  ).toBe(true);
  return stepId.replace(/^s/, "");
}

/** component の kind の種類のステップ。 */
export function stepsOf(trace: TraceJson, component: string, kind: string): StepJson[] {
  return (trace.steps ?? []).filter((s) => s.component === component && s.kind === kind);
}

/** ステップのキーのどれかの値が fragment を含むか（etcd のキー、workqueue のキーなどで対象を見分ける）。 */
export function mentions(step: StepJson, fragment: string): boolean {
  return (step.keys ?? []).some((k) => k.value.includes(fragment));
}

/** ステップの etcd のキーと revision の組の値（`<キー>@<revision>`）。 */
export function etcdKeyRevisions(step: StepJson): string[] {
  return (step.keys ?? []).filter((k) => k.kind === "etcd-key-revision").map((k) => k.value);
}

/**
 * 「同じ形のトレース」で、数を比べずに1回以上あるかだけを比べるステップの種類（要件の「受入条件で使う言葉」）。
 * controller の sync の繰り返し（controller-sync、controller-sync-got）と、workqueue にキーを積む処理。
 * 種類の名前は internal/adapter/probecatalog/builtin/probes.yaml の stepKind。workqueue の Add の入口
 * （workqueue-add）は受け取った変更の数で決まるので、数まで比べる（画面の比較 ui/src/pages/trace/compare.ts と同じ）。
 */
export const atLeastOnceKinds: ReadonlySet<string> = new Set([
  "controller-sync",
  "controller-sync-got",
  "workqueue-insert",
  "workqueue-push",
]);

/**
 * 「同じ形のトレース」で比べないステップの種類。workqueue で同じキーをまとめる処理と積み直す処理は、通るかどうかも
 * タイミングで決まる（#501。画面の比較 ui/src/pages/trace/compare.ts の notComparedKinds と同じ）。
 */
export const notComparedKinds: ReadonlySet<string> = new Set([
  "workqueue-merged",
  "workqueue-touch",
  "workqueue-requeue",
]);

/**
 * etcd が断った書き込みのステップの ID。読んだあとにほかの書き込みが先に入ると、etcd は断り、kube-apiserver は読み直して書き直す。
 * 断られるかどうかはタイミングで決まる（画面の比較 ui/src/pages/trace/compare.ts の rejectedWrites と同じ）。
 */
function rejectedWrites(trace: TraceJson): Set<string> {
  const steps = trace.steps ?? [];
  const rejected = new Set(steps.filter((s) => s.extracted?.succeeded === "false").map((s) => s.id));
  const receives = new Set(steps.filter((s) => s.kind === "etcd-receive").map((s) => s.id));
  const links = trace.result?.links ?? [];
  return new Set([...rejected, ...links.filter((l) => rejected.has(l.to) && receives.has(l.from)).map((l) => l.from)]);
}

/**
 * 比べるステップ。関係しない処理（GetTrace がデフォルトで除く）、関連付けられなかった処理、etcd が断った書き込みを除く（画面の比較
 * ui/src/pages/trace/compare.ts と同じ）。取りこぼしたイベントの数（Trace.losses）はステップではないので入らない。
 */
function comparableSteps(trace: TraceJson): StepJson[] {
  const unrelated = new Set(trace.result?.unrelated ?? []);
  const uncorrelated = new Set(trace.result?.uncorrelated ?? []);
  const rejected = rejectedWrites(trace);
  return (trace.steps ?? []).filter((s) => !unrelated.has(s.id) && !uncorrelated.has(s.id) && !rejected.has(s.id));
}

/**
 * トレースの形。コンポーネントとステップの種類ごとの数で、atLeastOnceKinds の種類は1にそろえ、notComparedKinds の
 * 種類は入れない。ID、時刻、ステップの順序も入れない（要件の「同じ形のトレース」）。
 */
export function shapeOf(trace: TraceJson): Map<string, number> {
  const shape = new Map<string, number>();
  for (const s of comparableSteps(trace).filter((step) => !notComparedKinds.has(step.kind ?? ""))) {
    const key = `${s.component ?? ""} ${s.kind ?? ""}`;
    shape.set(key, (shape.get(key) ?? 0) + 1);
  }
  for (const [key, n] of shape) {
    if (atLeastOnceKinds.has(key.split(" ")[1] ?? "")) {
      shape.set(key, Math.min(n, 1));
    }
  }
  return shape;
}

/** 2つの形の違い（「コンポーネント 種類: a 件 / b 件」）。同じ形なら空の配列。 */
export function shapeDiff(a: Map<string, number>, b: Map<string, number>): string[] {
  const keys = [...new Set([...a.keys(), ...b.keys()])].sort();
  return keys.filter((k) => a.get(k) !== b.get(k)).map((k) => `${k}: ${a.get(k) ?? 0} 件 / ${b.get(k) ?? 0} 件`);
}

/**
 * 送信した内容で数が決まるステップの数（要件の「同じ形のトレース」の3つ目）。replicas の Deployment では、Pod の
 * POST と binding の POST が replicas 回ずつある。
 */
function expectedCounts(replicas: number): Map<string, number> {
  return new Map([
    ["kube-controller-manager pod-create", replicas],
    ["kube-scheduler scheduler-bind", replicas],
    ["kube-scheduler scheduler-binder-bind", replicas],
  ]);
}

/** 送信した内容で数が決まるステップが、その数だけそろっていないもの（「コンポーネント 種類: 実際 / 期待」）。 */
export function missingCounts(trace: TraceJson, replicas: number): string[] {
  const shape = shapeOf(trace);
  return [...expectedCounts(replicas)]
    .filter(([key, n]) => shape.get(key) !== n)
    .map(([key, n]) => `${key}: ${shape.get(key) ?? 0} 件 / ${n} 件`);
}
