import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type HandlerContext } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { LogLineSchema, WatchLogsRequest, WatchLogsResponseSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

type Line = MessageInitShape<typeof LogLineSchema>;
type Response = MessageInitShape<typeof WatchLogsResponseSchema>;

/** 中断されるまで待つ。 */
function untilAborted(signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve();
      return;
    }
    signal.addEventListener("abort", () => resolve(), { once: true });
  });
}

/**
 * テストから好きなときにログを流せるフェイクの WatchLogs。開いたら空の応答のあとに past(kind) を流し、そのあとは
 * push した行を、開いているすべてのストリームに流す。requests は受けた求め。
 */
function createLogFeed(past: (kind: string) => Line[] = () => []) {
  const streams = new Set<(res: Response) => void>();
  const requests: WatchLogsRequest[] = [];

  async function* watchLogs(req: WatchLogsRequest, ctx: HandlerContext): AsyncIterable<Response> {
    requests.push(req);
    const queue: Response[] = [];
    let wake: (() => void) | undefined;
    const push = (res: Response) => {
      queue.push(res);
      wake?.();
    };
    streams.add(push);
    try {
      yield {};
      yield { lines: past(req.kind) };
      while (!ctx.signal.aborted) {
        const next = queue.shift();
        if (next) {
          yield next;
          continue;
        }
        await Promise.race([new Promise<void>((r) => (wake = r)), untilAborted(ctx.signal)]);
        wake = undefined;
      }
    } finally {
      streams.delete(push);
    }
  }

  return {
    watchLogs,
    requests,
    get opened() {
      return streams.size;
    },
    push(...lines: Line[]) {
      streams.forEach((s) => s({ lines }));
    },
  };
}

const at = (h: number, m: number, s: number) => timestampFromDate(new Date(2026, 11, 13, h, m, s));

/** 表示しているログの行を「時刻 文」の形で返す。 */
function shownLines(): string[] {
  const list = screen.getByRole("list", { name: "ログの行" });
  return within(list)
    .getAllByRole("listitem")
    .map((li) => `${li.querySelector("time")?.textContent ?? ""} ${li.querySelector("span")?.textContent ?? ""}`);
}

describe("LogsPage", () => {
  it("shows the past lines and then the new ones in order", async () => {
    const feed = createLogFeed(() => [
      { time: at(9, 0, 1), text: "starting etcd" },
      { time: at(9, 0, 2), text: "listening on 127.0.0.1:2379" },
    ]);
    renderAt(routes, "/components/etcd/logs", createFakeTransport({ cluster: { watchLogs: feed.watchLogs } }));
    await screen.findByText("listening on 127.0.0.1:2379");
    expect(feed.requests[0]).toMatchObject({ component: "etcd", kind: "run" });
    expect(screen.getByRole("link", { name: "実行のログ" }).getAttribute("aria-current")).toBe("page");

    act(() => feed.push({ time: at(9, 0, 3), text: "ready to serve" }, { time: at(9, 0, 4), text: "applied" }));
    await screen.findByText("applied");
    expect(shownLines()).toEqual([
      "09:00:01 starting etcd",
      "09:00:02 listening on 127.0.0.1:2379",
      "09:00:03 ready to serve",
      "09:00:04 applied",
    ]);
  });

  it("switches between the build log and the run log by the URL", async () => {
    const feed = createLogFeed((kind) => [{ text: `${kind} log` }]);
    const { router } = renderAt(
      routes,
      "/components/etcd/logs?kind=build",
      createFakeTransport({ cluster: { watchLogs: feed.watchLogs } }),
    );
    await screen.findByText("build log");
    expect(screen.getByRole("link", { name: "ビルドのログ" }).getAttribute("aria-current")).toBe("page");

    fireEvent.click(screen.getByRole("link", { name: "実行のログ" }));
    await screen.findByText("run log");
    expect(screen.queryByText("build log")).toBeNull();
    expect(router.state.location.search).toBe("");
    // 前の種類のストリームは閉じる。
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    expect(feed.requests.at(-1)?.kind).toBe("run");
  });

  it("says when there are no lines yet", async () => {
    const feed = createLogFeed();
    renderAt(routes, "/components/etcd/logs", createFakeTransport({ cluster: { watchLogs: feed.watchLogs } }));
    await screen.findByText("まだログがありません。");
  });

  it("says the component is not defined", async () => {
    renderAt(
      routes,
      "/components/nope/logs",
      createFakeTransport({
        cluster: {
          // eslint-disable-next-line require-yield
          watchLogs: async function* () {
            throw new ConnectError("component nope: not found", Code.NotFound);
          },
        },
      }),
    );
    expect((await screen.findByRole("alert")).textContent).toBe(
      "nope は定義にないコンポーネントです。元のエラーを見る[not_found] component nope: not found",
    );
  });
});

describe("ComponentPage links to the logs", () => {
  it("has a link to the logs page", async () => {
    const { router } = renderAt(routes, "/components/etcd");
    fireEvent.click(screen.getByRole("link", { name: "ログ" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/components/etcd/logs"));
  });

  it("links from a build failure to the build log", async () => {
    const feed = createLogFeed((kind) => [{ text: `${kind}: undefined: foo` }]);
    const { router } = renderAt(
      routes,
      "/components/etcd",
      createFakeTransport({
        cluster: {
          getStatus: () => ({ components: [{ component: "etcd", state: "failed", buildError: "undefined: foo" }] }),
          watchLogs: feed.watchLogs,
        },
      }),
    );
    const alert = await screen.findByLabelText("ビルドの失敗");
    fireEvent.click(within(alert).getByRole("link", { name: "ビルドのログを見る" }));
    await screen.findByText("build: undefined: foo");
    expect(router.state.location.pathname).toBe("/components/etcd/logs");
    expect(router.state.location.search).toBe("?kind=build");
  });
});

describe("LogsPage filtering", () => {
  it("keeps only the lines containing the text and keeps adding new matching lines", async () => {
    const feed = createLogFeed(() => [
      { time: at(9, 0, 1), text: "starting etcd" },
      { time: at(9, 0, 2), text: "Listening on 127.0.0.1:2379" },
    ]);
    renderAt(routes, "/components/etcd/logs", createFakeTransport({ cluster: { watchLogs: feed.watchLogs } }));
    await screen.findByText("Listening on 127.0.0.1:2379");
    fireEvent.change(screen.getByRole("textbox", { name: "ログの絞り込み" }), { target: { value: "listening" } });
    expect(shownLines()).toEqual(["09:00:02 Listening on 127.0.0.1:2379"]);
    expect(screen.getByLabelText("表示している行数").textContent).toBe("2 行中 1 行");

    act(() => feed.push({ time: at(9, 0, 3), text: "ready" }, { time: at(9, 0, 4), text: "listening on peer" }));
    await screen.findByText("listening on peer");
    expect(shownLines()).toEqual(["09:00:02 Listening on 127.0.0.1:2379", "09:00:04 listening on peer"]);

    fireEvent.change(screen.getByRole("textbox", { name: "ログの絞り込み" }), { target: { value: "nothing" } });
    expect(screen.getByText("「nothing」を含む行はありません。")).toBeTruthy();
  });
});
