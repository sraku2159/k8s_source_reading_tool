import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { createClusterClient } from "../../api/client";
import type { ClusterService, WatchLogsRequest } from "../../gen/ui/v1/ui_pb";
import { createFakeTransport } from "../../testing/fakeApi";
import type { LogStreamEvent } from "./logLines";
import { watchLogStream } from "./logStream";

type Handler = ServiceImpl<typeof ClusterService>["watchLogs"];

/** handler のフェイクのサーバーで watchLogStream を読み、count 個の出来事を集めたら中断する。 */
async function collect(handler: Handler, count: number, heartbeatTimeoutMs?: number): Promise<LogStreamEvent[]> {
  const cluster = createClusterClient(createFakeTransport({ cluster: { watchLogs: handler } }));
  const controller = new AbortController();
  const got: LogStreamEvent[] = [];
  for await (const event of watchLogStream(cluster, "etcd", "build", {
    signal: controller.signal,
    retryDelayMs: 1,
    heartbeatTimeoutMs,
  })) {
    got.push(event);
    if (got.length === count) {
      controller.abort();
    }
  }
  return got;
}

/** 出来事を短く書き表す（opened、received:a,b、failed:not_found/stop のように）。 */
const summarize = (events: LogStreamEvent[]) =>
  events.map((e) => {
    switch (e.type) {
      case "opened":
        return "opened";
      case "received":
        return `received:${e.lines.map((l) => l.text).join(",")}`;
      case "failed":
        return `failed:${Code[e.error.code]}/${e.error.retrying ? "retry" : "stop"}`;
    }
  });

describe("watchLogStream", () => {
  it("asks for the component and kind, and passes on what arrives in order", async () => {
    const requests: WatchLogsRequest[] = [];
    const got = await collect(async function* (req) {
      requests.push(req);
      yield {};
      yield { lines: [{ text: "a" }, { text: "b" }] };
      yield {};
      yield { lines: [{ text: "c" }] };
    }, 4);
    expect(summarize(got)).toEqual(["opened", "received:a,b", "received:", "received:c"]);
    expect(requests[0]).toMatchObject({ component: "etcd", kind: "build" });
  });

  it("reopens the stream when it ends", async () => {
    let opened = 0;
    const got = await collect(async function* () {
      opened += 1;
      yield {};
      yield { lines: [{ text: `open ${opened}` }] };
    }, 4);
    expect(summarize(got)).toEqual(["opened", "received:open 1", "opened", "received:open 2"]);
  });

  it("reopens after an error that may go away", async () => {
    let opened = 0;
    const got = await collect(async function* () {
      opened += 1;
      yield {};
      if (opened === 1) {
        throw new ConnectError("gone", Code.Unavailable);
      }
      yield { lines: [{ text: "back" }] };
    }, 4);
    expect(summarize(got)).toEqual(["opened", "failed:Unavailable/retry", "opened", "received:back"]);
  });

  it("tells that the stream was cut and reopens it when nothing comes, not even the empty responses", async () => {
    let opened = 0;
    const got = await collect(
      async function* (_req, ctx) {
        opened += 1;
        yield {};
        yield { lines: [{ text: `open ${opened}` }] };
        // 切れたことが伝わらない接続のように、エラーも終わりもないまま止まる。
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve, { once: true }));
      },
      5,
      20,
    );
    expect(summarize(got)).toEqual([
      "opened",
      "received:open 1",
      "failed:DeadlineExceeded/retry",
      "opened",
      "received:open 2",
    ]);
  });

  it("keeps a quiet stream open as long as the empty responses come", async () => {
    let opened = 0;
    const got = await collect(
      async function* () {
        opened += 1;
        for (let i = 0; i < 8; i++) {
          yield {};
          await new Promise((resolve) => setTimeout(resolve, 20));
        }
        yield { lines: [{ text: "late" }] };
      },
      9,
      100,
    );
    expect(summarize(got).at(-1)).toBe("received:late");
    expect(opened).toBe(1);
  });

  it("stops on an error that would happen again", async () => {
    let opened = 0;
    // eslint-disable-next-line require-yield
    const got = await collect(async function* () {
      opened += 1;
      throw new ConnectError("no such component", Code.NotFound);
    }, 99);
    expect(summarize(got)).toEqual(["failed:NotFound/stop"]);
    expect(opened).toBe(1);
  });
});
