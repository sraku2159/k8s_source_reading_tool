// API（Connect の JSON）を直接呼ぶ部品。画面で操作する前の用意と、画面に出たことの裏付けに使う。
import { expect, type APIRequestContext, type APIResponse } from "@playwright/test";
import { cleanUpProblem, rpc, type Rpc } from "./rpc";

/** RPC を呼び、エラーの応答も失敗にせずに返す。timeout は応答を待つ上限（ミリ秒。渡さなければ Playwright のデフォルト）。 */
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
 * 後始末の RPC を呼ぶ。done は、もう済んでいたことを表すエラーの種類で、許す（デフォルトは not_found。消すものがもうない）。
 * ほかの失敗は、クラスタや Mac に残したまま次に進むと気づけないので、シナリオを失敗にする。残りの後始末は続け、本文の失敗も
 * 隠さないように、投げずに残す（expect.soft）。
 */
export async function cleanUp(
  request: APIRequestContext,
  sent: Rpc,
  done: readonly string[] = ["not_found"],
): Promise<void> {
  const res = await post(request, sent);
  const problem = cleanUpProblem(sent, res.status(), await res.text(), done);
  if (problem !== undefined) {
    expect.soft(problem).toBeUndefined();
  }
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
