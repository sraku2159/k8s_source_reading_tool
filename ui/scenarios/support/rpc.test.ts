import { createClient } from "@connectrpc/connect";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createApiTransport } from "../../src/api/client";
import { ClusterService } from "../../src/gen/ui/v1/ui_pb";
import { cleanUpProblem, isCallOf, rpc } from "./rpc";

type CallCluster = (cluster: ReturnType<typeof clusterClient>) => Promise<unknown>;

/** 画面と同じクライアントで ClusterService の操作を呼び、ブラウザに渡した URL を返す。送る前に止めるので、サーバーは要らない。 */
async function urlOf(call: CallCluster): Promise<string> {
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
  it.each<["RebuildComponent" | "StartCluster" | "StopCluster" | "ResetData", CallCluster]>([
    ["RebuildComponent", (c) => c.rebuildComponent({})],
    ["StartCluster", (c) => c.startCluster({})],
    ["StopCluster", (c) => c.stopCluster({})],
    ["ResetData", (c) => c.resetData({})],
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

describe("rpc", () => {
  it("makes the path and the JSON that the server reads", () => {
    expect(rpc("SnapshotService", "DeleteSnapshot", { id: "s1" })).toEqual({
      name: "SnapshotService/DeleteSnapshot",
      path: "/api/kaidoku.ui.v1.SnapshotService/DeleteSnapshot",
      body: { id: "s1" },
    });
    expect(rpc("ReleaseService", "ListReleases").body).toEqual({});
    // int64 は JSON では文字列になる。
    const location = { file: "main.go", line: 10n };
    expect(rpc("BreakpointService", "SetBreakpoint", { component: "etcd", location }).body).toEqual({
      component: "etcd",
      location: { file: "main.go", line: "10" },
    });
  });

  it("does not compile with a name that the API does not have", () => {
    // tsc -p tsconfig.e2e.json が確かめる。間違いが通るようになると、使われない @ts-expect-error がエラーになる。
    // @ts-expect-error 項目の名前が違う（正しいのは id）。
    expect(rpc("SnapshotService", "DeleteSnapshot", { snapshotId: "s1" }).body).toEqual({});
    // @ts-expect-error 項目の型が違う。
    expect(() => rpc("SnapshotService", "DeleteSnapshot", { id: 1 })).toThrow();
    // @ts-expect-error RPC の名前が違う。
    expect(() => rpc("SnapshotService", "RemoveSnapshot")).toThrow();
    // @ts-expect-error サービスの名前が違う。
    expect(() => rpc("SnapshotsService", "DeleteSnapshot")).toThrow();
  });
});

describe("cleanUpProblem", () => {
  const sent = rpc("SnapshotService", "DeleteSnapshot", { id: "s1" });
  const error = (code: string) => JSON.stringify({ code, message: "x" });
  it.each([
    ["success", 200, "{}", ["not_found"]],
    ["what is already gone", 404, error("not_found"), ["not_found"]],
    ["what the caller allows", 400, error("failed_precondition"), ["failed_precondition"]],
  ])("accepts %s", (_, status, body, done) => {
    expect(cleanUpProblem(sent, status, body, done)).toBeUndefined();
  });
  it.each([
    ["a wrong request", 400, error("invalid_argument")],
    ["a failure of the backend", 500, error("internal")],
    ["a path that is not an API", 404, "404 page not found"],
    ["an empty body", 502, ""],
  ])("tells the call and the answer for %s", (_, status, body) => {
    const problem = cleanUpProblem(sent, status, body, ["not_found"]);
    expect(problem).toContain('SnapshotService/DeleteSnapshot {"id":"s1"}');
    expect(problem).toContain(`${status} ${body}`);
  });
});
