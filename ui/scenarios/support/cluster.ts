// クラスタを起動して、すべてのコンポーネントが動くまで待つ部品。
import { expect, type APIRequestContext } from "@playwright/test";
import { call, clusterStatus, post, settledRunning } from "./api";
import { components, kubernetesRef, startTimeoutMs } from "./env";
import { rpc } from "./rpc";

/**
 * 進行中の操作がなく、すべてのコンポーネントが running になるまで待つ。そうでなければ、先に kubernetesRef での起動を頼む
 * （起動の途中なら aborted が返るので、それは待つ）。
 */
export async function ensureClusterRunning(request: APIRequestContext, timeout = startTimeoutMs): Promise<void> {
  if (settledRunning(await clusterStatus(request), components)) {
    return;
  }
  const start = rpc("ClusterService", "StartCluster", { pins: { kubernetes: { ref: kubernetesRef } } });
  const res = await post(request, start);
  // 409（aborted）は別の操作が進行中のとき。起動の途中とみなして待つ。
  expect([200, 409], `StartCluster: ${res.status()} ${await res.text()}`).toContain(res.status());
  await waitRunning(request, timeout);
}

/** 進行中の操作が終わり、すべてのコンポーネントが running になるまで待つ。 */
export async function waitRunning(request: APIRequestContext, timeout = startTimeoutMs): Promise<void> {
  await expect
    .poll(async () => settledRunning(await clusterStatus(request), components), {
      timeout,
      intervals: [5_000, 20_000],
    })
    .toBe(true);
}

/** クラスタを停止する（データは残す）。 */
export async function stopCluster(request: APIRequestContext): Promise<void> {
  await call(request, rpc("ClusterService", "StopCluster"));
}
