// API（Connect の JSON）を直接呼ぶ部品。画面で操作する前の用意と、画面に出たことの裏付けに使う。
import { expect, type APIRequestContext } from "@playwright/test";

/** kaidoku.ui.v1 の service の method を JSON で呼び、応答の本文を返す。誤りの応答なら失敗にする。 */
export async function call<T = Record<string, unknown>>(
  request: APIRequestContext,
  service: string,
  method: string,
  body: object = {},
): Promise<T> {
  const res = await request.post(`/api/kaidoku.ui.v1.${service}/${method}`, { data: body });
  expect(res.ok(), `${service}/${method}: ${res.status()} ${await res.text()}`).toBe(true);
  return (await res.json()) as T;
}

export interface ComponentState {
  component: string;
  state?: string;
  build?: string;
  buildError?: string;
}

/** 各コンポーネントの今の状態。 */
export async function statuses(request: APIRequestContext): Promise<ComponentState[]> {
  const res = await call<{ components?: ComponentState[] }>(request, "ClusterService", "GetStatus");
  return res.components ?? [];
}

/** names のコンポーネントがすべて running なら true。 */
export function allRunning(states: readonly ComponentState[], names: readonly string[]): boolean {
  return names.every((n) => states.find((s) => s.component === n)?.state === "running");
}

export interface Submitted {
  name?: string;
  namespace?: string;
  uid?: string;
  resourceVersion?: string;
}

/** オブジェクトを送信する。operation は create、update、delete。 */
export function submit(request: APIRequestContext, operation: string, manifest: string): Promise<Submitted> {
  return call<Submitted>(request, "ObjectService", "SubmitObject", { operation, manifest });
}

export interface TraceSummary {
  id: string;
  object?: { name?: string; namespace?: string; operation?: string };
  finishedAt?: string;
  stepCount?: number;
}

/** 保存したトレースの一覧。 */
export async function traces(request: APIRequestContext): Promise<TraceSummary[]> {
  const res = await call<{ traces?: TraceSummary[] }>(request, "TraceService", "ListTraces");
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
