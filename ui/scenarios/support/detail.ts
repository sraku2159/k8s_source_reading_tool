// 詳しい記録、スナップショット、ブレークポイント、観測する箇所のシナリオ（05-detail.scenario.ts）で使う部品。
import { execFileSync } from "node:child_process";
import { expect, type APIRequestContext } from "@playwright/test";
import { call, cleanUp, post, submit, type TraceSummary, waitForTrace } from "./api";
import { kubectl } from "./kubectl";
import { deployment } from "./manifests";
import { rpc } from "./rpc";

/** コンポーネントのコンテナの名前の頭。コンテナの名前は「頭 + コンポーネント + -0」（例: kaidoku-etcd-0）。 */
const boxPrefix = process.env.KAIDOKU_BOX_PREFIX ?? "kaidoku-";

/** コンテナの中でスナップショットのダンプを置くディレクトリ（cmd/kaidoku-dev/phase1.go の -snapshots）。 */
const boxSnapshotDir = "/var/lib/kaidoku/snapshots";

/** kube-controller-manager の Deployment の sync の関数（ブレークポイントと詳しく記録する関数に使う）。 */
export const syncDeploymentFn = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

/** syncDeploymentFn の短い表示（画面のフレームの名前と、ボタンの名前に使う）。 */
export const syncDeploymentShort = "deployment.(*DeploymentController).syncDeployment";

/** etcd が書き込みの Txn を受け取る関数。 */
export const etcdTxnFn = "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn";

/** etcdTxnFn の短い表示。 */
export const etcdTxnShort = "etcdserver.(*EtcdServer).Txn";

/** トレースの1つのステップ（GetTrace の JSON のうち使う所）。 */
export interface TraceStep {
  id: string;
  probe?: string;
  component?: string;
  kind?: string;
  function?: string;
}

/** 値のツリーの1つ（common.v1.Value の JSON のうち使う所）。 */
export interface ValueJson {
  name?: string;
  type?: string;
  text?: string;
  children?: ValueJson[];
}

interface StackJson {
  frames?: { function?: string }[];
  values?: { args?: ValueJson[]; locals?: ValueJson[] }[];
  /** 読む前に動き出していて、止まっていなかったこと（frames と values は空）。 */
  running?: boolean;
}

/** 記録の途中なら、終わるまで待つ。記録の途中に送ると、そのトレースに混ざって自分のトレースができないため。 */
export async function waitNoRecording(request: APIRequestContext, timeout = 5 * 60_000): Promise<void> {
  await expect
    .poll(
      async () =>
        (await call<{ recording?: boolean }>(request, rpc("TraceService", "GetRecording"))).recording ?? false,
      {
        timeout,
        intervals: [2_000, 5_000],
      },
    )
    .toBe(false);
}

/** 記録の途中でないのを待ってから Deployment を作り、そのトレースの記録が終わるまで待つ。 */
export async function submitAndWait(request: APIRequestContext, name: string, replicas = 1): Promise<TraceSummary> {
  await waitNoRecording(request);
  await submit(request, "create", deployment(name, replicas));
  return waitForTrace(request, name);
}

/** トレースのステップ（関係しない処理も含む）。 */
async function traceSteps(request: APIRequestContext, traceId: string): Promise<TraceStep[]> {
  const res = await call<{ trace?: { steps?: TraceStep[] } }>(
    request,
    rpc("TraceService", "GetTrace", {
      id: traceId,
      includeUnrelated: true,
    }),
  );
  return res.trace?.steps ?? [];
}

/** トレースの中で、観測する箇所 probe のステップのうち最初のもの。なければ失敗にする。 */
export async function firstStepOf(request: APIRequestContext, traceId: string, probe: string): Promise<TraceStep> {
  const step = (await traceSteps(request, traceId)).find((s) => s.probe === probe);
  expect(step, `トレース ${traceId} に ${probe} のステップがありません`).toBeDefined();
  return step as TraceStep;
}

/** トレースのページの URL。 */
export const traceUrl = (traceId: string) => `/traces/${encodeURIComponent(traceId)}`;

/** ステップのページの URL。 */
export const stepUrl = (traceId: string, stepId: string) => `${traceUrl(traceId)}/steps/${encodeURIComponent(stepId)}`;

/** Deployment を kubectl で消す（UI から送らないので記録は始まらない）。なくてもエラーにしない。 */
export function deleteDeployments(names: readonly string[]): void {
  if (names.length === 0) {
    return;
  }
  kubectl(["delete", "deployment", "-n", "default", "--ignore-not-found", "--wait=false", ...names]);
}

/** 止まっているコンポーネントの名前。 */
export async function stoppedComponents(request: APIRequestContext): Promise<string[]> {
  const res = await call<{ stops?: { component?: string }[] }>(request, rpc("BreakpointService", "ListBreakpoints"));
  return (res.stops ?? []).map((s) => s.component ?? "");
}

/** 止まっているコンポーネントのスタックと値。 */
function breakpointStack(request: APIRequestContext, component: string): Promise<StackJson> {
  return call<StackJson>(request, rpc("BreakpointService", "GetBreakpointStack", { component }));
}

/** 止まったところを1行で表す。止まった関数と、その引数 key の値（ないときは空）。 */
function describeStop(stack: StackJson): string {
  return `${stack.frames?.[0]?.function ?? "（関数が分かりません）"} key=${JSON.stringify(topArgText(stack, "key"))}`;
}

/**
 * component が止まり、そのスタックが wanted を満たすまで待つ。満たさない止まり（ほかのオブジェクトの処理など）は
 * 続きを実行して、次の止まりを待つ。止まるたびに、止まった関数と引数 key の値をログに出す。待ちきれずに落ちたとき、
 * 一度も止まらなかったのか、別のもので止まったのかを分けるため。止まった回数は落ちたときの文にも出す。
 */
export async function waitStopMatching(
  request: APIRequestContext,
  component: string,
  wanted: (stack: StackJson) => boolean,
  timeout = 5 * 60_000,
): Promise<void> {
  let stops = 0;
  try {
    await expect
      .poll(
        async () => {
          if (!(await stoppedComponents(request)).includes(component)) {
            return false;
          }
          const stack = await breakpointStack(request, component);
          if (stack.running) {
            // 一覧を読んだあとに動き出した。止まりとして数えず、次の止まりを待つ。
            return false;
          }
          stops += 1;
          const matched = wanted(stack);
          console.log(
            `[waitStopMatching] ${component} が止まった（${stops} 回目、${matched ? "合う" : "合わない"}）: ${describeStop(stack)}`,
          );
          if (matched) {
            return true;
          }
          // 失敗しても、まだ止まっていれば次の回でもう一度続きを実行する。
          const res = await post(request, rpc("BreakpointService", "ContinueBreakpoint", { component }));
          if (!res.ok()) {
            console.log(`[waitStopMatching] ${component} の続きを実行できない: ${res.status()} ${await res.text()}`);
          }
          return false;
        },
        { timeout, intervals: [1_000, 2_000] },
      )
      .toBe(true);
  } catch (e) {
    // 止まった回数は待ち終わってから分かるので、落ちたときの文にあとから足す。元の文も残す。
    const original = e instanceof Error ? e.message : String(e);
    throw new Error(`${component} が条件に合うところで止まりませんでした（止まった回数 ${stops}）\n${original}`, {
      cause: e,
    });
  }
}

/** スタックの先頭のフレーム（止まった関数）の引数 name の値の文字。 */
export function topArgText(stack: StackJson, name: string): string {
  return stack.values?.[0]?.args?.find((v) => v.name === name)?.text ?? "";
}

/** component の function に置いたブレークポイントの ID。 */
export async function breakpointIds(request: APIRequestContext, component: string, fn: string): Promise<string[]> {
  const res = await call<{ breakpoints?: { id: string; component?: string; location?: { function?: string } }[] }>(
    request,
    rpc("BreakpointService", "ListBreakpoints"),
  );
  return (res.breakpoints ?? [])
    .filter((b) => b.component === component && b.location?.function === fn)
    .map((b) => b.id);
}

/**
 * ブレークポイントの後始末。component の function のブレークポイントを外し（最後のものならデバッガも外れて動き出す）、
 * まだ止まっていれば続きを実行する。
 */
export async function releaseBreakpoints(request: APIRequestContext, component: string, fn: string): Promise<void> {
  for (const id of await breakpointIds(request, component, fn)) {
    await cleanUp(request, rpc("BreakpointService", "ClearBreakpoint", { id }));
  }
  if ((await stoppedComponents(request)).includes(component)) {
    await resume(request, component);
  }
}

/** 止まっている component の続きを実行する後始末。先に動き出していた（failed_precondition）ことは許す。 */
export function resume(request: APIRequestContext, component: string): Promise<void> {
  return cleanUp(request, rpc("BreakpointService", "ContinueBreakpoint", { component }), ["failed_precondition"]);
}

/** 待ちを長くして Deployment を送る（etcd を止めているあいだは、送信の応答が続きを実行するまで返らない）。 */
export async function submitSlowly(request: APIRequestContext, name: string, timeout = 10 * 60_000): Promise<number> {
  const submitted = rpc("ObjectService", "SubmitObject", { operation: "create", manifest: deployment(name, 1) });
  const res = await post(request, submitted, timeout);
  return res.status();
}

/**
 * component のコンテナの中で、component のプロセスに信号 signal を送り、送った PID を返す。STOP で止めておくと、終わる要求
 * （SIGTERM）を CONT まで受け取らないので、「シャットダウン中」を長く保てる。/proc の comm は、名前のはじめの15文字。
 */
export function signalComponent(component: string, signal: "STOP" | "CONT"): string[] {
  const script =
    'for d in /proc/[0-9]*; do if [ "$(cat "$d/comm" 2>/dev/null)" = "$1" ]; then kill "-$2" "${d#/proc/}" && echo "${d#/proc/}"; fi; done';
  const args = ["exec", `${boxPrefix}${component}-0`, "sh", "-c", script, "sh", component.slice(0, 15), signal];
  return execFileSync("docker", args, { encoding: "utf8" })
    .split("\n")
    .filter((l) => l !== "");
}

/** component のコンテナのデータディレクトリに、スナップショット snapshotId のディレクトリがあるか。 */
export function boxHasSnapshot(component: string, snapshotId: string): boolean {
  try {
    execFileSync("docker", ["exec", `${boxPrefix}${component}-0`, "test", "-e", `${boxSnapshotDir}/${snapshotId}`]);
    return true;
  } catch {
    return false;
  }
}

/** スナップショットの目録にある ID。 */
export async function snapshotIds(request: APIRequestContext): Promise<string[]> {
  const res = await call<{ snapshots?: { id: string }[] }>(request, rpc("SnapshotService", "ListSnapshots"));
  return (res.snapshots ?? []).map((s) => s.id);
}

/** 取ったスナップショット ids を消す後始末。シナリオがもう消したものは飛ばす。ids は空にする。 */
export async function deleteSnapshots(request: APIRequestContext, ids: string[]): Promise<void> {
  for (const id of ids.splice(0)) {
    await cleanUp(request, rpc("SnapshotService", "DeleteSnapshot", { id }));
  }
}

/** Deployment を送り、記録の途中にスナップショットを API で取る。取ったスナップショットと記録のトレースの ID を返す。 */
export async function snapshotWhileSubmitting(
  request: APIRequestContext,
  name: string,
): Promise<{ snapshotId: string; traceId: string }> {
  await waitNoRecording(request);
  await submit(request, "create", deployment(name, 1));
  const res = await call<{ snapshot?: { id: string }; traceId?: string }>(
    request,
    rpc("SnapshotService", "TakeSnapshot"),
  );
  expect(res.traceId, "記録の途中に取れませんでした（トレースにマークが付いていません）").toBeTruthy();
  return { snapshotId: res.snapshot?.id ?? "", traceId: res.traceId ?? "" };
}
