import { createClient } from "@connectrpc/connect";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApiTransport } from "../../src/api/client";
import { ClusterService } from "../../src/gen/ui/v1/ui_pb";
import { isCallOf } from "./rpc";

/** 画面と同じクライアントで ClusterService の操作を呼び、ブラウザに渡した URL を返す。送る前に止めるので、サーバーは要らない。 */
async function urlOf(call: (cluster: ReturnType<typeof clusterClient>) => Promise<unknown>): Promise<string> {
  const urls: string[] = [];
  vi.stubGlobal("fetch", (input: RequestInfo | URL) => {
    urls.push(new URL(input instanceof Request ? input.url : input, "http://127.0.0.1:8080").href);
    return Promise.reject(new TypeError("not sent"));
  });
  await expect(call(clusterClient())).rejects.toThrow("not sent");
  expect(urls).toHaveLength(1);
  return urls[0] ?? "";
}

const clusterClient = () => createClient(ClusterService, createApiTransport());

afterEach(() => vi.unstubAllGlobals());

describe("isCallOf", () => {
  it.each([
    ["RebuildComponent", (c: ReturnType<typeof clusterClient>) => c.rebuildComponent({})],
    ["StartCluster", (c: ReturnType<typeof clusterClient>) => c.startCluster({})],
    ["StopCluster", (c: ReturnType<typeof clusterClient>) => c.stopCluster({})],
    ["ResetData", (c: ReturnType<typeof clusterClient>) => c.resetData({})],
  ])("matches the URL that the UI really calls for %s", async (method, call) => {
    const url = await urlOf(call);
    expect(url).toBe(`http://127.0.0.1:8080/api/kaidoku.ui.v1.ClusterService/${method}`);
    expect(isCallOf(url, "ClusterService", method)).toBe(true);
  });

  it.each([
    ["another method", "/api/kaidoku.ui.v1.ClusterService/GetStatus"],
    ["a method of a longer name", "/api/kaidoku.ui.v1.ClusterService/StartClusterAgain"],
    ["another service", "/api/kaidoku.ui.v1.SourceService/StartCluster"],
    ["a page of the UI", "/components/etcd/logs"],
  ])("does not match %s", (_, path) => {
    expect(isCallOf(`http://127.0.0.1:8080${path}`, "ClusterService", "StartCluster")).toBe(false);
  });
});
