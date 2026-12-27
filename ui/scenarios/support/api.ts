// API（Connect の JSON）を直接呼ぶ部品。画面で操作する前の用意と、画面に出たことの裏付けに使う。
import { expect, type APIRequestContext, type APIResponse } from "@playwright/test";
import { cleanUpProblem, rpc, type Rpc } from "./rpc";

/** RPC を呼び、エラーの応答も失敗にせずに返す。timeout は応答を待つ上限（ミリ秒。渡さなければ Playwright のデフォルトの30秒）。 */
export function post(request: APIRequestContext, { path, body }: Rpc, timeout?: number): Promise<APIResponse> {
  return request.post(path, { data: body, timeout });
}

/** RPC を JSON で呼び、応答の本文を返す。エラーの応答なら失敗にする。 */
export async function call<T = Record<string, unknown>>(request: APIRequestContext, sent: Rpc): Promise<T> {
  const res = await post(request, sent);
  expect(res.ok(), `${sent.name}: ${res.status()} ${await res.text()}`).toBe(true);
  return (await res.json()) as T;
}

/**
 * 後始末の1つ step を行う。失敗は、クラスタや Mac に残したまま次に進むと気づけないので、シナリオを失敗にする。残りの後始末は続け、
 * 本文の失敗も隠さないように、投げずに残す（expect.soft）。step が投げなくても、返した文があれば失敗にする。
 */
export async function cleanUpStep(step: () => unknown): Promise<void> {
  let problem: unknown;
  try {
    problem = await step();
  } catch (e) {
    problem = `後始末に失敗しました。${e instanceof Error ? e.message : String(e)}`;
  }
  if (typeof problem === "string") {
    expect.soft(problem).toBeUndefined();
  }
}

/**
 * 後始末の RPC を呼び、失敗ならその説明を返す。応答がないこと（時間切れ、切断）も失敗にする。引数は cleanUp と同じ。
 */
export async function cleanUpFailure(
  request: APIRequestContext,
  sent: Rpc,
  done: readonly string[],
  timeout?: number,
): Promise<string | undefined> {
  try {
    const res = await post(request, sent, timeout);
    return cleanUpProblem(sent, res.status(), await res.text(), done);
  } catch (e) {
    return `後始末に失敗しました。${sent.name} ${JSON.stringify(sent.body)}: ${e instanceof Error ? e.message : String(e)}`;
  }
}

/**
 * 後始末の RPC を呼ぶ。done は、もう済んでいたことを表すエラーの種類で、許す（デフォルトは not_found。消すものがもうない）。
 * ほかの失敗は cleanUpStep のとおりに残す。timeout は post と同じ。
 */
export function cleanUp(
  request: APIRequestContext,
  sent: Rpc,
  done: readonly string[] = ["not_found"],
  timeout?: number,
): Promise<void> {
  return cleanUpStep(() => cleanUpFailure(request, sent, done, timeout));
}

/**
 * 記録を止める応答を待つ上限。uprobe を外し終えるまで返らず、100 か所で 14 秒ほどかかる（internal/adapter/agent/stream.go の
 * detachTimeout）。シナリオの上限（15 分）より短くして、残りの後始末の時間を残す。
 */
const stopRecordingTimeoutMs = 5 * 60_000;

/** 記録を止める後始末。もう終わっていたことは許す。 */
export function stopRecording(request: APIRequestContext): Promise<void> {
  return cleanUp(request, rpc("TraceService", "StopRecording"), ["not_found"], stopRecordingTimeoutMs);
}

export interface ComponentState {
  component: string;
  state?: string;
  build?: string;
  buildError?: string;
  /** 最後に成功したビルドに重ねた書き換えのバージョンの ID。重ねていなければ空（なし）。 */
  edit?: string;
}

/** GetStatus の応答。operation は進行中のクラスタの操作の名前（なければ空）。 */
export interface ClusterStatus {
  components: ComponentState[];
  operation: string;
}

/** 各コンポーネントの今の状態と、進行中のクラスタの操作。 */
export async function clusterStatus(request: APIRequestContext): Promise<ClusterStatus> {
  const res = await call<{ components?: ComponentState[]; operation?: string }>(
    request,
    rpc("ClusterService", "GetStatus"),
  );
  return { components: res.components ?? [], operation: res.operation ?? "" };
}

/** 各コンポーネントの今の状態。 */
export async function statuses(request: APIRequestContext): Promise<ComponentState[]> {
  return (await clusterStatus(request)).components;
}

/** names のコンポーネントがすべて running なら true。 */
function allRunning(states: readonly ComponentState[], names: readonly string[]): boolean {
  return names.every((n) => states.find((s) => s.component === n)?.state === "running");
}

/**
 * 進行中のクラスタの操作がなく、names のコンポーネントがすべて running なら true。操作の途中の状態は、
 * 操作が止める前の古い running のことがあるので、操作が終わるまでは true にしない（#619）。
 */
export function settledRunning(status: ClusterStatus, names: readonly string[]): boolean {
  return status.operation === "" && allRunning(status.components, names);
}

export interface Submitted {
  name?: string;
  namespace?: string;
  uid?: string;
  resourceVersion?: string;
}

/** オブジェクトを送信する。operation は create、update、delete。 */
export function submit(request: APIRequestContext, operation: string, manifest: string): Promise<Submitted> {
  return call<Submitted>(request, rpc("ObjectService", "SubmitObject", { operation, manifest }));
}

export interface TraceSummary {
  id: string;
  object?: { name?: string; namespace?: string; operation?: string };
  finishedAt?: string;
  stepCount?: number;
}

/** 保存したトレースの一覧。 */
export async function traces(request: APIRequestContext): Promise<TraceSummary[]> {
  const res = await call<{ traces?: TraceSummary[] }>(request, rpc("TraceService", "ListTraces"));
  return res.traces ?? [];
}

/** name のオブジェクトを送信したトレースが、記録を終えるまで待ち、その要約を返す。 */
export async function waitForTrace(
  request: APIRequestContext,
  name: string,
  timeout = 5 * 60_000,
): Promise<TraceSummary> {
  let found: TraceSummary | undefined;
  await expect
    .poll(
      async () => {
        found = (await traces(request)).find((t) => t.object?.name === name && t.finishedAt !== undefined);
        return found !== undefined;
      },
      { timeout, intervals: [2_000, 5_000] },
    )
    .toBe(true);
  return found as TraceSummary;
}
