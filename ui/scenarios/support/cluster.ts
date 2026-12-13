// クラスタを起動して、すべてのコンポーネントが動くまで待つ部品。
import { expect, type APIRequestContext } from "@playwright/test";
import { allRunning, call, statuses } from "./api";
import { components, startTimeoutMs } from "./env";

/**
 * すべてのコンポーネントが running になるまで待つ。running でないものがあれば、先に起動を頼む
 * （起動の途中なら aborted が返るので、それは待つ）。
 */
export async function ensureClusterRunning(request: APIRequestContext, timeout = startTimeoutMs): Promise<void> {
  if (allRunning(await statuses(request), components)) {
    return;
  }
  const res = await request.post("/api/kaidoku.ui.v1.ClusterService/StartCluster", { data: {} });
  // 409（aborted）は別の操作が進行中のとき。起動の途中とみなして待つ。
  expect([200, 409], `StartCluster: ${res.status()} ${await res.text()}`).toContain(res.status());
  await waitRunning(request, timeout);
}

/** すべてのコンポーネントが running になるまで待つ。 */
export async function waitRunning(request: APIRequestContext, timeout = startTimeoutMs): Promise<void> {
  await expect
    .poll(async () => allRunning(await statuses(request), components), { timeout, intervals: [5_000, 20_000] })
    .toBe(true);
}

/** クラスタを停止する（データは残す）。 */
export async function stopCluster(request: APIRequestContext): Promise<void> {
  await call(request, "ClusterService", "StopCluster");
}
