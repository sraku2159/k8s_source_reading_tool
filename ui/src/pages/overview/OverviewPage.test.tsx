import type { MessageInitShape } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import {
  LaunchMode,
  type ListSourcesResponseSchema,
  type CheckVersionSkewRequest,
  type ComponentSchema,
  type PreviewStartRequest,
  type PreviewStartResponseSchema,
  type StartClusterRequest,
} from "../../gen/ui/v1/ui_pb";
import type { ListReleasesRequest, ListReleasesResponseSchema, SourceReleasesSchema } from "../../gen/ui/v1/release_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";
import { defaultPacing } from "./useCurrentPosition";

// React Flow は ResizeObserver と DOMMatrixReadOnly を使うが、jsdom にはないので、何もしないものを置く。
beforeAll(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "DOMMatrixReadOnly",
    class {
      m22 = 1;
    },
  );
  // 線のラベルの大きさを測る getBBox も jsdom にないので、決まった大きさを返すものを置く。
  Object.defineProperty(SVGElement.prototype, "getBBox", {
    configurable: true,
    value: () => ({ x: 0, y: 0, width: 40, height: 12 }),
  });
});
afterAll(() => {
  vi.unstubAllGlobals();
  Reflect.deleteProperty(SVGElement.prototype, "getBBox");
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

/**
 * 強調は1つを少なくとも defaultPacing.dwellMs 残してから次へ進むので、フェイクの時計でその長さだけ進める。フェイクの時計は
 * shouldAdvanceTime で実際の時間とともにも進め、イベントのストリームや描画の待ちはそのまま動くようにする。
 */
function useFakeClock() {
  vi.useFakeTimers({ shouldAdvanceTime: true });
}
const passDwell = () => act(() => vi.advanceTimersByTime(defaultPacing.dwellMs));
/**
 * 送った位置がすべて画面に届き、あと count か所が順番を待つまで待つ。イベントは非同期に届くので、待たずに passDwell で時計を
 * 進めると、最初の位置が進めたあとに出て、次の位置に進まないことがある。
 */
const waitQueued = (count: number) =>
  vi.waitFor(() => expect(screen.getByLabelText("強調の遅れ").textContent).toContain(`あと ${count} か所`));

const components: MessageInitShape<typeof ComponentSchema>[] = [
  { name: "etcd" },
  { name: "kube-apiserver", dependsOn: ["etcd"], connections: [{ to: "etcd", label: "storage" }] },
  { name: "kube-scheduler", dependsOn: ["kube-apiserver"], connections: [{ to: "kube-apiserver", label: "watch" }] },
];

function open(
  cluster: FakeServices["cluster"] = {},
  features: FakeServices["features"] = {},
  path = "/",
  listReleases?: NonNullable<FakeServices["releases"]>["listReleases"],
) {
  const feed = createEventFeed();
  const transport = createFakeTransport({
    cluster: { listComponents: () => ({ components }), ...cluster },
    features,
    releases: listReleases && { listReleases },
    watchEvents: feed.watchEvents,
  });
  const { router } = renderAt(routes, path, transport);
  return { feed, router };
}

/** 「クラスタを起動」を押し、開いた「起動の前の確認」で、そのまま起動を選ぶ。 */
async function startFromConfirm() {
  fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
  const dialog = await screen.findByRole("dialog", { name: "起動の前の確認" });
  fireEvent.click(within(dialog).getByRole("button", { name: "この内容で起動" }));
}

/** 「データを初期化」を押し、開いた確認を返す。 */
async function openResetConfirm() {
  fireEvent.click(await screen.findByRole("button", { name: "データを初期化" }));
  return within(await screen.findByRole("dialog", { name: "データを初期化する前の確認" }));
}

/** Kubernetes のバージョンを入れる。前に起動したバージョンが分からないときは、入れるまで起動できない。 */
async function typeVersion(version: string) {
  fireEvent.change(await screen.findByRole("combobox", { name: "Kubernetes のバージョン" }), {
    target: { value: version },
  });
}

describe("a component that cannot finish stopping", () => {
  const reason =
    "process 243 was killed but does not go away until process 276 (dlv), which is attached to it with ptrace, exits";
  const stopping = { component: "etcd", state: "shutting-down", process: "shutting-down" };

  it("shows why and what to do until it stops", async () => {
    const { feed } = open({ getStatus: () => ({ components: [{ ...stopping, reason }] }) }, {}, "/?component=etcd");
    const alert = await screen.findByRole("alert", { name: "プロセスの停止が完了しません" });
    expect(alert.textContent).toContain(reason);
    expect(alert.textContent).toContain("dlv（PID 276）を終わらせると止まります。");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("component-state", { component: "etcd", state: "stopped", process: "stopped" }));
    await vi.waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
  });

  it("tells next to the controls what stopped, what still runs and what to do", async () => {
    open({
      getStatus: () => ({
        components: [
          { component: "etcd", state: "running", process: "running" },
          { component: "kube-apiserver", state: "stopped", process: "stopped" },
          { ...stopping, component: "kube-scheduler", reason },
        ],
      }),
    });
    const alert = await screen.findByRole("alert", { name: "停止が完了しないコンポーネントがあります" });
    expect(within(alert).getByRole("link", { name: "kube-scheduler" }).getAttribute("href")).toContain(
      "component=kube-scheduler",
    );
    expect(alert.textContent).toContain("dlv（PID 276）がアタッチしているので、プロセスが残っています。");
    expect(within(alert).getByText("元のエラーを見る").closest("details")?.textContent).toContain(reason);
    expect(alert.textContent).toContain("ほかに、etcd が動いています。");
    expect(alert.textContent).toContain("そのあとで、クラスタを停止し直すか、起動し直せます。");
  });

  it("takes back the failure of the stop once the process has gone away", async () => {
    const { feed } = open({ getStatus: () => ({ components: [{ ...stopping, reason }] }) });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() =>
      feed.push("cluster-progress", { step: "stop", status: "failed", error: reason, errorKind: "unfinished-stop" }),
    );
    const failure = await screen.findByRole("alert", { name: "手順の失敗" });
    expect(failure.textContent).toContain("クラスタの停止に失敗しました。停止が完了しないコンポーネントがあります。");
    act(() => feed.push("component-state", { component: "etcd", state: "stopped", process: "stopped" }));
    await vi.waitFor(() => expect(screen.queryByRole("alert")).toBeNull());
    expect(screen.getByText(/停止が完了しなかった etcd は、そのあと止まりました。/)).toBeTruthy();
  });

  it("says nothing while a stop goes on as usual", async () => {
    open({ getStatus: () => ({ components: [stopping] }) }, {}, "/?component=etcd");
    await screen.findByRole("dialog", { name: "etcd" });
    await vi.waitFor(() => expect(screen.getByLabelText("状態").textContent).toBe("シャットダウン中"));
    expect(screen.queryByRole("alert")).toBeNull();
  });
});

describe("OverviewPage diagram", () => {
  it("draws every component with its state and follows component-state events", async () => {
    const { feed } = open({
      getStatus: () => ({
        components: [
          { component: "etcd", state: "running" },
          { component: "kube-apiserver", state: "building" },
        ],
      }),
    });
    expect((await screen.findByLabelText("kube-apiserver の状態")).textContent).toBe("ビルド中");
    expect(screen.getByLabelText("etcd の状態").textContent).toBe("起動中");
    expect(screen.getByLabelText("kube-scheduler の状態").textContent).toBe("状態を取得中");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("component-state", { component: "kube-apiserver", state: "initializing" }));
    await vi.waitFor(() => expect(screen.getByLabelText("kube-apiserver の状態").textContent).toBe("初期化中"));
    act(() => feed.push("component-state", { component: "kube-scheduler", state: "failed" }));
    await vi.waitFor(() => expect(screen.getByLabelText("kube-scheduler の状態").textContent).toBe("失敗"));
  });

  it("reloads the states when events were dropped", async () => {
    let state = "shutting-down";
    const { feed } = open({ getStatus: () => ({ components: [{ component: "etcd", state }] }) });
    await screen.findByText("シャットダウン中");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    state = "stopped";
    act(() => feed.drop(1n, 9n));
    await vi.waitFor(() => expect(screen.getByLabelText("etcd の状態").textContent).toBe("停止"));
  });

  it("highlights where the processing passes, in the order of current-position events", async () => {
    useFakeClock();
    const { feed } = open();
    await screen.findByLabelText("etcd の状態");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    expect(screen.getByLabelText("処理の現在地").textContent).toBe("処理の現在地: なし");
    const marks = () =>
      ["etcd", "kube-apiserver", "kube-scheduler"].map((name) => [
        name,
        screen.queryByLabelText(`${name} の処理`)?.textContent,
      ]);
    const passes: [string, string, (string | undefined)[]][] = [
      ["kube-scheduler", "scheduler.Schedule", [undefined, undefined, "処理が通過中"]],
      ["kube-apiserver", "handler.Create", [undefined, "処理が通過中", "直前に通過"]],
      ["etcd", "kv.Put", ["処理が通過中", "直前に通過", undefined]],
    ];
    for (const [component, fn, want] of passes) {
      act(() => feed.push("current-position", { traceId: "t1", component, frame: { function: fn } }));
      passDwell();
      // 図のノードは、上の文よりあとに描き直されることがあるので、両方がそろうまで待つ。
      await vi.waitFor(() => {
        expect(screen.getByLabelText("処理の現在地").textContent).toBe(`処理の現在地: ${component}${fn}`);
        expect(marks()).toEqual(["etcd", "kube-apiserver", "kube-scheduler"].map((name, i) => [name, want[i]]));
      });
    }
  });

  // ResizeObserver は何もしないので、ノードは一度も測られない。測らなくても線を描き、ノードの一覧を渡し直しても
  // （処理の位置が届くたびに渡し直す）線が消えないこと（flow.ts の nodeHandles）を確かめる。
  it("draws the connections without measuring the nodes and highlights the one the processing passed", async () => {
    useFakeClock();
    const { feed } = open();
    await screen.findByLabelText("etcd の状態");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    const edges = () =>
      Array.from(document.querySelectorAll(".react-flow__edge"), (e) => [
        e.getAttribute("data-id"),
        e.classList.contains("passed"),
      ]);
    await vi.waitFor(() =>
      expect(edges()).toEqual([
        ["kube-apiserver->etcd", false],
        ["kube-scheduler->kube-apiserver", false],
      ]),
    );
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-scheduler" }));
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }));
    await waitQueued(1);
    passDwell();
    await vi.waitFor(() =>
      expect(edges()).toEqual([
        ["kube-apiserver->etcd", false],
        ["kube-scheduler->kube-apiserver", true],
      ]),
    );
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd" }));
    passDwell();
    await vi.waitFor(() =>
      expect(edges()).toEqual([
        ["kube-apiserver->etcd", true],
        ["kube-scheduler->kube-apiserver", false],
      ]),
    );
  });

  it("follows the newest trace when traces interleave", async () => {
    useFakeClock();
    const { feed } = open();
    await screen.findByLabelText("etcd の状態");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }));
    act(() => feed.push("current-position", { traceId: "t2", component: "kube-scheduler" }));
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd" }));
    act(() => feed.push("current-position", { traceId: "t2", component: "kube-apiserver" }));
    await waitQueued(1);
    passDwell();
    // 図のノードは、上の文よりあとに描き直されることがあるので、両方がそろうまで待つ。
    await vi.waitFor(() => {
      expect(screen.getByLabelText("処理の現在地").textContent).toBe("処理の現在地: kube-apiserver");
      expect(screen.getByLabelText("kube-scheduler の処理").textContent).toBe("直前に通過");
    });
    expect(screen.queryByLabelText("etcd の処理")).toBeNull();
  });

  it("moves the highlight one step at a time and says how many steps are still to show", async () => {
    useFakeClock();
    const { feed } = open();
    await screen.findByLabelText("etcd の状態");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => {
      for (const component of ["kube-scheduler", "kube-apiserver", "etcd"]) {
        feed.push("current-position", { traceId: "t1", component });
      }
    });
    const caption = () => screen.getByLabelText("処理の現在地").textContent;
    await vi.waitFor(() => expect(screen.getByLabelText("強調の遅れ").textContent).toContain("あと 2 か所"));
    expect(caption()).toBe("処理の現在地: kube-scheduler");
    passDwell();
    await vi.waitFor(() => expect(caption()).toBe("処理の現在地: kube-apiserver"));
    expect(screen.getByLabelText("強調の遅れ").textContent).toContain("あと 1 か所");
    passDwell();
    await vi.waitFor(() => expect(caption()).toBe("処理の現在地: etcd"));
    expect(screen.queryByLabelText("強調の遅れ")).toBeNull();
  });

  it("opens the summary of a clicked component in the right panel without leaving the page", async () => {
    const { router } = open({ getStatus: () => ({ components: [{ component: "kube-apiserver", state: "running" }] }) });
    fireEvent.click(await screen.findByRole("link", { name: /^kube-apiserver/ }));
    const panel = await screen.findByRole("dialog", { name: "kube-apiserver" });
    expect(router.state.location.pathname).toBe("/");
    expect(router.state.location.search).toBe("?component=kube-apiserver");
    expect(within(panel).getByLabelText("状態").textContent).toBe("起動中");
    expect(within(panel).getByRole("region", { name: "つながる先" }).textContent).toBe("つながる先etcdstorage");
    expect(within(panel).getByRole("region", { name: "つながる元" }).textContent).toBe("つながる元kube-schedulerwatch");
    expect(within(panel).getByRole("region", { name: "先に起動するコンポーネント" }).textContent).toBe(
      "先に起動するコンポーネントetcd",
    );
  });

  it("moves to a page of the component from the panel", async () => {
    const { router } = open();
    fireEvent.click(await screen.findByRole("link", { name: /^kube-apiserver/ }));
    const pages = within(await screen.findByRole("dialog", { name: "kube-apiserver" })).getByRole("navigation", {
      name: "kube-apiserver のページ",
    });
    expect(
      within(pages)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["設定値", "feature gate", "参照先", "ソースコード", "書き換えのバージョン", "観測する箇所", "ログ"]);
    fireEvent.click(within(pages).getByRole("link", { name: "feature gate" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/components/kube-apiserver/feature-gates"));
  });

  it("opens the panel from the URL and switches it to a connected component", async () => {
    const feed = createEventFeed();
    const transport = createFakeTransport({
      cluster: { listComponents: () => ({ components }) },
      watchEvents: feed.watchEvents,
    });
    const { router } = renderAt(routes, "/?component=etcd", transport);
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    expect(within(panel).getByRole("region", { name: "つながる先" }).textContent).toBe("つながる先なし");
    fireEvent.click(within(panel).getByRole("link", { name: "kube-apiserver" }));
    await screen.findByRole("dialog", { name: "kube-apiserver" });
    expect(router.state.location.search).toBe("?component=kube-apiserver");
  });

  it("removes the component from the URL when the panel is closed", async () => {
    const { router } = open();
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    fireEvent.click(
      within(await screen.findByRole("dialog", { name: "etcd" })).getByRole("button", { name: "パネルを閉じる" }),
    );
    await vi.waitFor(() => expect(router.state.location.search).toBe(""));
    expect(router.state.location.pathname).toBe("/");
  });

  it("says so when the URL names a component the diagram does not draw", async () => {
    const transport = createFakeTransport({ cluster: { listComponents: () => ({ components }) } });
    renderAt(routes, "/?component=kubelet", transport);
    const panel = await screen.findByRole("dialog", { name: "kubelet" });
    expect(panel.textContent).toContain("全体図に kubelet はありません。");
  });

  it("shows where the processing passes and why the build failed", async () => {
    const { feed } = open({
      getStatus: () => ({ components: [{ component: "etcd", state: "failed", buildError: "exit 2" }] }),
    });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd", frame: { function: "kv.Put" } }));
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    await vi.waitFor(() => expect(within(panel).getByLabelText("処理").textContent).toBe("処理が通過中"));
    expect(within(panel).getByLabelText("通っている関数").textContent).toBe("通っている関数: kv.Put");
    const failure = within(panel).getByLabelText("ビルドの失敗");
    expect(failure.textContent).toContain("ビルドに失敗しました。");
    expect(failure.textContent).not.toContain("動き続けています");
    expect(within(failure).getByText("元のエラーを見る").closest("details")?.textContent).toContain("exit 2");
    expect(within(failure).getByRole("link", { name: "ビルドのログを見る" }).getAttribute("href")).toBe(
      "/components/etcd/logs?kind=build",
    );
  });

  it("shows the last lines of the last build when the build failed", async () => {
    const asked: string[] = [];
    open({
      getStatus: () => ({ components: [{ component: "etcd", state: "failed", buildError: "exit status 1" }] }),
      watchLogs: async function* (req, ctx) {
        asked.push(`${req.component}/${req.kind}`);
        const texts = ["$ cd /src && go build .", "an earlier failure", "$ cd /src && go build ."];
        yield { lines: [...texts, "go: cannot find module", "build failed: exit 1"].map((text) => ({ text })) };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    const lines = await within(panel).findByRole("region", { name: "ビルドのログの最後の行" });
    expect(lines.textContent).toContain("go: cannot find module\nbuild failed: exit 1");
    expect(lines.textContent).not.toContain("an earlier failure");
    expect(asked).toEqual(["etcd/build"]);
  });

  it("names the line that does not compile, says the last build still runs, and goes back to it", async () => {
    const rebuilt: { edit: string; flags: Record<string, string> }[] = [];
    open({
      getStatus: () => ({
        components: [
          { component: "etcd", state: "failed", process: "running", buildError: "exit status 2", edit: "last-edit" },
        ],
      }),
      getComponentSettings: () => ({ flags: [{ name: "v", value: "4", default: "0" }] }),
      rebuildComponent: (req) => {
        rebuilt.push({ edit: req.edit, flags: { ...req.settings?.flags } });
        return {};
      },
      watchLogs: async function* (_, ctx) {
        const texts = ["$ go build", "server/a.go:12:3: undefined: foo", "!!! Call tree:", "make: *** Error 1"];
        yield { lines: texts.map((text) => ({ text })) };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    const link = await screen.findByRole("link", { name: /^etcd/ });
    await vi.waitFor(() => expect(within(link).getByLabelText("etcd の状態").textContent).toBe("失敗・動作中"));
    fireEvent.click(link);
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    expect(within(panel).getByLabelText("状態").textContent).toBe("失敗（前のビルドで動作中）");
    const failure = within(panel).getByLabelText("ビルドの失敗");
    expect(failure.textContent).toContain("前のビルドのプロセスが動き続けています。");
    const errors = await within(failure).findByRole("list", { name: "コンパイルエラー" });
    expect(errors.textContent).toBe("server/a.go:12:3 undefined: foo");

    // 最後に成功したビルドの設定値と書き換えでビルドし直す。
    fireEvent.click(within(failure).getByRole("button", { name: "前のビルドに戻す" }));
    await vi.waitFor(() => expect(rebuilt).toEqual([{ edit: "last-edit", flags: { v: "4" } }]));
  });

  it("shows the exit code, the reason and the last log lines of a failed process", async () => {
    const asked: string[] = [];
    const { feed } = open({
      getStatus: () => ({ components: [{ component: "etcd", state: "running", process: "running" }] }),
      watchLogs: async function* (req, ctx) {
        asked.push(`${req.component}/${req.kind}`);
        yield { lines: Array.from({ length: 10 }, (_, i) => ({ text: `line ${i + 1}` })) };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    expect(within(panel).queryByRole("alert")).toBeNull();
    const reason = "start: exited before it became ready";
    act(() =>
      feed.push("component-state", {
        component: "etcd",
        state: "failed",
        process: "failed",
        failure: { reason, exitCode: 2 },
      }),
    );
    const failure = await within(panel).findByRole("alert", { name: "プロセスが終了コード 2 で終わりました" });
    expect(failure.textContent).toContain(reason);
    const log = within(failure).getByRole("region", { name: "最後のログ" });
    await vi.waitFor(() => expect(log.textContent).toContain("line 10"));
    expect(log.textContent).toContain("line 3");
    expect(log.textContent).not.toContain("line 2\n");
    expect(asked).toEqual(["etcd/run"]);
    expect(within(failure).getByRole("link", { name: "実行のログを見る" }).getAttribute("href")).toBe(
      "/components/etcd/logs",
    );

    act(() => feed.push("component-state", { component: "etcd", state: "running", process: "running" }));
    await vi.waitFor(() => expect(within(panel).queryByRole("alert")).toBeNull());
  });

  it("leaves out the log lines of the process before the one that failed", async () => {
    const at = (seconds: number) => ({ seconds: BigInt(seconds) });
    open({
      getStatus: () => ({
        components: [{ component: "etcd", state: "failed", failure: { exitCode: 1, startedAt: at(100) } }],
      }),
      watchLogs: async function* (_, ctx) {
        yield {
          lines: [
            { text: "Error: the previous process", time: at(99) },
            { text: "the failed process", time: at(100) },
          ],
        };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    await within(panel).findByText("the failed process");
    expect(panel.textContent).not.toContain("the previous process");
  });

  it("shows the line that looks like the cause when a long usage hides it from the last lines", async () => {
    open({
      getStatus: () => ({ components: [{ component: "etcd", state: "failed", failure: { exitCode: 1 } }] }),
      watchLogs: async function* (_, ctx) {
        const usage = Array.from({ length: 300 }, (_, i) => ({ text: `      --flag-${i} string` }));
        yield { lines: [{ text: "$ /bin/x --nope" }, { text: "Error: unknown flag: --nope" }, ...usage] };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    const cause = await within(panel).findByRole("region", { name: "原因と見られる行" });
    expect(cause.textContent).toContain("Error: unknown flag: --nope");
    expect(within(panel).getByRole("region", { name: "最後のログ" }).textContent).not.toContain("unknown flag");
  });

  it.each([
    {
      name: "ties the option changed by the user to the line that refuses it",
      log: 'F1224 server.go:377] failed validate: KubeProxyConfiguration.Mode.ProxyMode: Invalid value: "nftables": must be iptables',
      kind: "kube-proxy が設定のページで変えた起動オプションを受け取れずに終わりました。",
      note: "--proxy-mode=nftables を受け取れないというエラーを書いて、プロセスが終わりました。",
    },
    {
      name: "lists the option changed by the user without calling it the cause when no line refuses it",
      log: "F1224 server.go:379] connection refused",
      kind: "設定のページで変えた起動オプションを渡したあとの失敗です。",
      note: "変えたことが原因かどうかは分かりません。",
    },
  ])("$name", async ({ log, kind, note }) => {
    open({
      listComponents: () => ({ components: [{ name: "kube-proxy" }] }),
      getStatus: () => ({
        components: [
          {
            component: "kube-proxy",
            state: "failed",
            failure: { reason: "exited: exit status 255", exitCode: 255 },
            launchArgs: { mode: "fitted", settings: { flags: { "proxy-mode": "nftables" } } },
          },
        ],
      }),
      watchLogs: async function* (_, ctx) {
        yield { lines: [{ text: "$ /bin/kube-proxy --proxy-mode=nftables" }, { text: log }] };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: /^kube-proxy/ }));
    const panel = await screen.findByRole("dialog", { name: "kube-proxy" });
    await vi.waitFor(() => expect(within(panel).getByLabelText("失敗の種類").textContent).toContain(kind));
    expect(within(panel).getByLabelText("失敗の種類").textContent).not.toContain("変えていません");
    const part = within(panel).getByRole("region", { name: "設定のページで変えた起動オプション" });
    await vi.waitFor(() => expect(part.textContent).toContain(note));
    expect(part.textContent).toContain("--proxy-mode=nftables");
    expect(within(part).getByRole("link", { name: "設定のページ" }).getAttribute("href")).toBe(
      "/components/kube-proxy",
    );
    expect(within(panel).getByRole("region", { name: "起動オプションと環境変数" }).textContent).toContain(
      "設定のページで変えた起動オプションを渡しました: --proxy-mode=nftables",
    );
  });

  it("does not say that no line refuses the option before the log is read", async () => {
    let send = () => {};
    const sent = new Promise<void>((resolve) => (send = resolve));
    open({
      listComponents: () => ({ components: [{ name: "kube-proxy" }] }),
      getStatus: () => ({
        components: [
          {
            component: "kube-proxy",
            state: "failed",
            failure: { reason: "exited", exitCode: 1 },
            launchArgs: { mode: "fitted", settings: { flags: { "proxy-mode": "nftables" } } },
          },
        ],
      }),
      watchLogs: async function* (_, ctx) {
        await sent;
        yield { lines: [{ text: "$ /bin/kube-proxy" }] };
        await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
      },
    });
    fireEvent.click(await screen.findByRole("link", { name: /^kube-proxy/ }));
    const panel = await screen.findByRole("dialog", { name: "kube-proxy" });
    const part = await within(panel).findByRole("region", { name: "設定のページで変えた起動オプション" });
    expect(part.textContent).toContain("ログから探しています。");
    expect(part.textContent).not.toContain("見つかっていません");
    send();
    await vi.waitFor(() => expect(part.textContent).toContain("ログに見つかっていません。"));
  });

  it("marks the component whose flags the tool changed, and shows what it changed with the kind of the failure", async () => {
    open({
      getStatus: () => ({
        components: [
          { component: "etcd", state: "running", launchArgs: { mode: "fitted" } },
          {
            component: "kube-apiserver",
            state: "failed",
            failure: { reason: "exited", exitCode: 1 },
            launchArgs: {
              mode: "fitted",
              adjustments: [
                { action: "removed", arg: "--gone=1" },
                { action: "added", arg: "--storage-backend=etcd3", reason: "etcd v3 で保存します。" },
                { action: "env-set", arg: "A=1", reason: "このマシンで要ります。" },
              ],
            },
          },
        ],
      }),
    });
    const badge = await screen.findByLabelText("kube-apiserver の起動設定");
    expect(badge.textContent).toBe("起動設定に変更あり");
    expect(badge.title).toContain("起動オプションを 2 個変えました。環境変数を 1 個渡しました。");
    expect(screen.queryByLabelText("etcd の起動設定")).toBeNull();
    fireEvent.click(screen.getByRole("link", { name: /^kube-apiserver/ }));
    const panel = await screen.findByRole("dialog", { name: "kube-apiserver" });
    const flags = within(panel).getByRole("region", { name: "起動オプションと環境変数" });
    expect(flags.textContent).toContain("「合わせて起動」で起動しました。");
    expect(
      within(flags)
        .getAllByRole("listitem")
        .map((l) => l.textContent),
    ).toEqual([
      "外した: --gone=1 ビルドしたバイナリに、この起動オプションがありません。",
      "足した: --storage-backend=etcd3 etcd v3 で保存します。",
      "渡した環境変数: A=1 このマシンで要ります。",
    ]);
    expect(within(panel).getByLabelText("失敗の種類").textContent).toContain("変えたあとの失敗です");
  });

  it("shows the environment variables that the tool passed, whichever way the flags are passed", async () => {
    open({
      getStatus: () => ({
        components: [
          {
            component: "etcd",
            state: "running",
            launchArgs: {
              mode: "as-defined",
              adjustments: [{ action: "env-set", arg: "ETCD_UNSUPPORTED_ARCH=arm64", reason: "arm64 で要ります。" }],
            },
          },
        ],
      }),
    });
    // 環境変数を渡しただけなら、全体図では、起動オプションを変えたことと分けて出す。
    const badge = await screen.findByLabelText("etcd の起動設定");
    expect(badge.textContent).toBe("環境変数を渡した");
    expect(badge.title).toContain("起動のときに環境変数を 1 個渡しました。");
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    const part = await within(panel).findByRole("region", { name: "起動オプションと環境変数" });
    expect(part.textContent).toContain(
      "「そのまま起動」で起動しました。このツールが、定義の起動オプションから変えたものはありません。環境変数を 1 個渡しました。",
    );
    expect(within(part).getByRole("listitem").textContent).toBe(
      "渡した環境変数: ETCD_UNSUPPORTED_ARCH=arm64 arm64 で要ります。",
    );
  });

  it.each([
    {
      name: "says that the state is not read yet while it is being read",
      getStatus: () => new Promise<never>(() => {}),
      state: "状態を取得中",
      want: "状態をまだ読めていません。読めると、最後の起動での渡し方をここに出します。",
    },
    {
      name: "says that it does not know how a running component was started",
      getStatus: () => ({ components: [{ component: "etcd", state: "running" }] }),
      state: "起動中",
      want: "最後の起動での渡し方は分かりません。渡し方はこのツールが動いているあいだだけ覚えているので、コンポーネントを起動したあとに、このツールを起動し直したと見られます。クラスタを起動し直すと、ここに出ます。",
    },
    {
      name: "says that a component has not been started",
      getStatus: () => ({ components: [{ component: "etcd", state: "stopped" }] }),
      state: "停止",
      want: "まだ起動していません。",
    },
  ])("$name", async ({ getStatus, state, want }) => {
    open({ getStatus }, {}, "/?component=etcd");
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    await vi.waitFor(() => expect(within(panel).getByLabelText("状態").textContent).toBe(state));
    const part = within(panel).getByRole("region", { name: "起動オプションと環境変数" });
    expect(part.textContent).toBe(`起動オプションと環境変数${want}`);
  });

  it("shows which flags could not be checked", async () => {
    open({
      getStatus: () => ({
        components: [
          {
            component: "etcd",
            state: "running",
            launchArgs: {
              mode: "fitted",
              undecided: [
                { action: "kept", args: ["--a=1"], reason: "--a= --help failed", cause: "unreadable-answer" },
                { action: "kept", args: ["--b"], reason: "--b= --help failed", cause: "unreadable-answer" },
                { action: "not-added", args: ["--c=2"], reason: "--help failed", cause: "timed-out" },
                { action: "env-not-set", args: ["X=1"], reason: "--help failed" },
              ],
            },
          },
        ],
      }),
    });
    fireEvent.click(await screen.findByRole("link", { name: /^etcd/ }));
    const panel = await screen.findByRole("dialog", { name: "etcd" });
    const groups = await within(panel).findAllByLabelText("調べられなかったもの");
    const texts = groups.map((e) => [...e.querySelectorAll("p")].map((p) => p.textContent));
    expect(texts).toEqual([
      [
        "バイナリが受け取るかを調べられなかったので、外さずに渡しました: --a=1 --b",
        "理由: 調べるために実行したバイナリの出力を、このツールが読み取れませんでした。",
      ],
      [
        "足す必要があるかを調べられなかったので、足しませんでした: --c=2",
        "理由: 調べるために実行したバイナリが、時間内に終わりませんでした。",
      ],
      [
        "この環境変数が要るかを調べられなかったので、渡しませんでした: X=1",
        "理由: 原因の種類は分かりません。「元のエラーを見る」で確かめられます。",
      ],
    ]);
    // 元のエラーは、閉じた詳細に1行ずつ並べる。
    const detail = within(groups[0]!).getByText("元のエラーを見る").closest("details");
    expect(detail?.open).toBe(false);
    expect(detail?.textContent).toContain("--a= --help failed\n--b= --help failed");
  });

  it("shows when the components cannot be read", async () => {
    open({
      listComponents: () => {
        throw new ConnectError("catalog is broken", Code.Internal);
      },
    });
    const alert = await screen.findByText(/コンポーネントの一覧を読めませんでした/);
    expect(
      within(alert)
        .getByText(/catalog is broken/)
        .closest("details")?.open,
    ).toBe(false);
  });
});

describe("OverviewPage cluster controls", () => {
  it("calls the API for each button", async () => {
    const startCluster = vi.fn(() => ({}));
    const stopCluster = vi.fn(() => ({}));
    const resetData = vi.fn(() => ({}));
    open({ startCluster, stopCluster, resetData });
    for (const [label, rpc] of [
      ["クラスタを起動", startCluster],
      ["クラスタを停止", stopCluster],
      ["データを初期化", resetData],
    ] as const) {
      const button = await screen.findByRole("button", { name: label });
      await vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
      if (label === "クラスタを起動") {
        await startFromConfirm();
      } else if (label === "データを初期化") {
        fireEvent.click((await openResetConfirm()).getByRole("button", { name: "データを消す" }));
      } else {
        fireEvent.click(button);
      }
      await vi.waitFor(() => expect(rpc).toHaveBeenCalledTimes(1));
    }
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("starts the cluster from the Kubernetes version that was typed", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({ startCluster });
    const input = await screen.findByRole("combobox", { name: "Kubernetes のバージョン" });
    fireEvent.change(input, { target: { value: "v1.35.0" } });
    // どのバージョンでも、観測できない箇所は決め打ちせず、使える機能のページで確かめてもらう。
    const controls = screen.getByRole("region", { name: "クラスタの操作" });
    expect(within(controls).getByRole("link", { name: "使える機能" }).getAttribute("href")).toBe("/features");
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    expect(startCluster.mock.calls[0]?.[0].pins.kubernetes?.ref).toBe("v1.35.0");
    expect(startCluster.mock.calls[0]?.[0].pins.kubernetes?.location).toBe("");
  });

  describe("with the list of releases", () => {
    const release = (tag: string, line: string) => ({ tag, line });
    const checkedAt = timestampFromDate(new Date(2026, 11, 24, 13, 50, 12));
    const releases = (
      problem = "",
      kubernetes: Omit<MessageInitShape<typeof SourceReleasesSchema>, "$typeName"> = {},
    ): MessageInitShape<typeof ListReleasesResponseSchema> => ({
      checkInterval: { seconds: 86400n },
      sources: [
        {
          source: "kubernetes",
          components: ["kube-apiserver", "kube-scheduler"],
          releases: [release("v1.38.0", "1.38"), release("v1.37.4", "1.37"), release("v1.37.3", "1.37")],
          checkedAt,
          problem,
          ...kubernetes,
        },
        { source: "etcd", components: ["etcd"], releases: [release("v3.7.3", "3.7")], checkedAt },
      ],
    });
    const lastStarted = [
      {
        component: "kube-apiserver",
        source: { name: "kubernetes", build: { resolved: { spec: { ref: "v1.37.4" } } } },
      },
    ];
    const optionsOf = async (name: string) => {
      const input = await screen.findByRole<HTMLInputElement>("combobox", { name });
      await vi.waitFor(() => expect(input.disabled).toBe(false));
      fireEvent.click(input);
      // jsdom では大きさが 0 なので、開いた一覧も visibility: hidden になる。
      return vi.waitFor(() => {
        const list = document.getElementById(input.getAttribute("aria-controls") ?? "");
        return within(list!).getAllByRole("option", { hidden: true });
      });
    };

    it("lets the version be chosen, for the whole cluster and for one component", async () => {
      const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
      open({ startCluster, listSources: () => ({ lastStarted }) }, {}, "/", () => releases());
      await screen.findByText("最新の正式リリースは v1.38.0 です。");
      // 最後に起動したバージョンが入っていても、ほかのバージョンも選べる。
      const versions = await optionsOf("Kubernetes のバージョン");
      expect(versions.map((o) => o.textContent)).toEqual(["v1.38.0最新", "v1.37.4", "v1.37.3"]);
      fireEvent.click(versions[2]!);
      fireEvent.click(screen.getByRole("button", { name: "コンポーネントごとに変える" }));
      const etcd = await optionsOf("etcd のバージョン");
      expect(etcd.map((o) => o.textContent)).toEqual(["v3.7.3最新"]);
      fireEvent.click(etcd[0]!);
      await startFromConfirm();
      await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
      const req = startCluster.mock.calls[0]?.[0];
      expect([req?.pins.kubernetes?.ref, req?.componentPins.etcd?.ref]).toEqual(["v1.37.3", "v3.7.3"]);
    });

    it("starts the version shown as the default when the input is empty", async () => {
      const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
      const listReleases = () => releases("", { defaultRef: "v1.38.0" });
      // ListSources のデフォルトは、一覧を確かめる前のもの。
      open(
        { startCluster, listSources: () => ({ defaults: { kubernetes: { ref: "v1.36.0" } } }) },
        {},
        "/",
        listReleases,
      );
      await vi.waitFor(() =>
        expect(screen.getByLabelText("起動するバージョン").textContent).toBe(
          "入力が空なので、デフォルトの v1.38.0（最新の正式リリース）で起動します。",
        ),
      );
      await startFromConfirm();
      await vi.waitFor(() => expect(startCluster.mock.calls[0]?.[0].pins.kubernetes?.ref).toBe("v1.38.0"));
    });

    it("tells before the start what changes with a newer version that is not checked yet", async () => {
      const listReleases = () =>
        releases("", {
          releases: [{ ...release("v1.38.0", "1.38"), unchecked: true }, release("v1.37.4", "1.37")],
          checkedOldest: "1.6",
          checkedNewest: "1.37",
        });
      const previewStart = ({ plan }: PreviewStartRequest) => ({
        data: [
          {
            component: "etcd",
            sources: [
              { source: "kubernetes", newestRef: "v1.37.4", planned: plan?.pins.kubernetes, order: "not-older" },
            ],
          },
        ],
      });
      open({ previewStart, listSources: () => ({ lastStarted }) }, {}, "/", listReleases);
      const title = "このツールでまだ確かめていないバージョンです";
      const confirm = async () => {
        fireEvent.click(screen.getByRole("button", { name: "クラスタを起動" }));
        const dialog = await screen.findByRole("dialog", { name: "起動の前の確認" });
        await within(dialog).findByText(/^kubernetes v1.37.4 が書いたデータを/);
        return dialog;
      };
      await screen.findByDisplayValue("v1.37.4");
      const latest = await screen.findByRole("button", { name: "v1.38.0 を入力する" });
      const same = await confirm();
      expect(same.textContent).not.toContain("ゴールに結んでいないもの");
      expect(within(same).queryByRole("alert", { name: "前のバージョンに戻せなくなることがあります" })).toBeNull();
      expect(within(same).queryByRole("alert", { name: title })).toBeNull();
      fireEvent.click(within(same).getByRole("button", { name: "起動しない" }));
      fireEvent.click(latest);
      const newer = await confirm();
      expect(within(newer).getByRole("region", { name: "前に記録したトレース" }).textContent).toContain(
        "最後に起動したバージョンから変わります",
      );
      expect(within(newer).getByRole("alert", { name: "前のバージョンに戻せなくなることがあります" })).toBeTruthy();
      expect(within(newer).getByRole("alert", { name: title }).textContent).toContain(
        "Kubernetes v1.38.0（確かめたのは 1.6 から 1.37 まで）",
      );
    });

    it("tells that the last version is not known when the record of the last start could not be read", async () => {
      const listSources = () => ({
        defaults: { kubernetes: { ref: "v1.38.0" } },
        notRestored: [{ component: "", cause: "unreadable", detail: "unexpected end of JSON input" }],
      });
      const previewStart = () => ({ data: [{ component: "etcd", incomplete: true }] });
      open({ listSources, previewStart }, {}, "/", () => releases());
      expect(
        (await screen.findByRole("alert", { name: "前の起動の内容を読み戻せませんでした" })).textContent,
      ).toContain("最後に起動したバージョンが分からない");
      // 空のままデフォルト（最新の正式リリース）で起動させない。
      const start = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
      expect(start.disabled).toBe(true);
      expect(screen.getByLabelText("起動するバージョン").textContent).toContain(
        "起動するバージョンを入れるまで、クラスタを起動できません。",
      );
      await typeVersion("v1.38.0");
      expect(start.disabled).toBe(false);
      fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
      const dialog = await screen.findByRole("dialog", { name: "起動の前の確認" });
      await within(dialog).findByRole("alert", { name: "バージョンが変わると、データを開けないことがあります" });
      expect(dialog.textContent).toContain("最後に起動したときのバージョンと同じかどうかは分かりません。");
    });

    it("starts the version shown in the confirmation even if a newer release is found meanwhile", async () => {
      const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
      let answer: (list: ReturnType<typeof releases>) => void = () => {};
      const answered = new Promise<ReturnType<typeof releases>>((resolve) => (answer = resolve));
      open(
        { startCluster, listSources: () => ({ defaults: { kubernetes: { ref: "v1.37.4" } } }) },
        {},
        "/",
        () => answered,
      );
      const button = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
      await vi.waitFor(() => expect(button.disabled).toBe(false));
      fireEvent.click(button);
      const dialog = await screen.findByRole("dialog", { name: "起動の前の確認" });
      answer(releases("", { defaultRef: "v1.38.0" }));
      await vi.waitFor(() =>
        expect(screen.getByLabelText("起動するバージョン").textContent).toContain("デフォルトの v1.38.0"),
      );
      fireEvent.click(within(dialog).getByRole("button", { name: "この内容で起動" }));
      await vi.waitFor(() => expect(startCluster.mock.calls[0]?.[0].pins.kubernetes?.ref).toBe("v1.37.4"));
    });

    it("keeps the last started version when it cannot be read again", async () => {
      const listSources = vi
        .fn<() => MessageInitShape<typeof ListSourcesResponseSchema>>()
        .mockReturnValueOnce({ lastStarted })
        .mockImplementation(() => {
          throw new ConnectError("backend is down", Code.Unavailable);
        });
      const { feed } = open({ listSources }, {}, "/", () => releases("", { defaultRef: "v1.38.0" }));
      const input = await screen.findByDisplayValue<HTMLInputElement>("v1.37.4");
      act(() => feed.push("cluster-progress", { step: "start", status: "succeeded" }));
      const alert = await screen.findByText(/最後に起動したバージョンを読み直せませんでした/);
      expect(alert.textContent).toContain("backend is down");
      expect(input.value).toBe("v1.37.4");
      // 読めなかった起動が、違うバージョンだったかもしれない。
      expect(screen.getByLabelText("起動するバージョン").textContent).toBe("v1.37.4 で起動します。");
      fireEvent.click(screen.getByRole("button", { name: "クラスタを起動" }));
      const dialog = await screen.findByRole("dialog", { name: "起動の前の確認" });
      expect(dialog.textContent).toContain("最後に起動したときのバージョンと同じかどうかは分かりません。");
    });

    it("keeps the last started version until the newer release is chosen", async () => {
      open({ listSources: () => ({ lastStarted }) }, {}, "/", () => releases());
      const input = await screen.findByDisplayValue<HTMLInputElement>("v1.37.4");
      fireEvent.click(await screen.findByRole("button", { name: "v1.38.0 を入力する" }));
      expect(input.value).toBe("v1.38.0");
      expect(screen.queryByRole("button", { name: "v1.38.0 を入力する" })).toBeNull();
    });

    it("shows when the list was checked, checks it again, and keeps the list when that fails", async () => {
      const listReleases = vi.fn(({ refresh }: ListReleasesRequest) => releases(refresh ? "no route" : ""));
      open({}, {}, "/", listReleases);
      const section = await screen.findByRole("region", { name: "正式リリース" });
      await vi.waitFor(() =>
        expect(section.textContent).toContain("2026-12-24 13:50:12 に確かめました。24 時間たつと"),
      );
      expect(within(section).queryByRole("alert")).toBeNull();
      fireEvent.click(within(section).getByRole("button", { name: "GitHub に確かめ直す" }));
      const alert = await within(section).findByRole("alert", { name: "正式リリースを確かめられませんでした" });
      expect(alert.textContent).toContain("Kubernetes の一覧は、2026-12-24 13:50:12 に確かめたものです。");
      // 理由は日本語で出し、git のエラーの文は、開いたときだけ見せる。
      expect(alert.textContent).toContain("リポジトリからタグの一覧を取れませんでした。");
      expect(within(alert).getByText("no route").closest("details")?.open).toBe(false);
      expect(section.textContent).not.toContain("確かめました");
      expect(alert.textContent).not.toContain("etcd"); // etcd は確かめられた。
      expect(section.textContent).toContain("最新の正式リリースは v1.38.0 です。");
      expect(listReleases.mock.calls.map(([req]) => req.refresh)).toEqual([false, true]);
    });

    it("says that it is checking while it waits for GitHub", async () => {
      open({}, {}, "/", ({ refresh }) => (refresh ? new Promise<never>(() => {}) : releases()));
      fireEvent.click(await screen.findByRole("button", { name: "GitHub に確かめ直す" }));
      const button = await screen.findByRole<HTMLButtonElement>("button", { name: "GitHub に確かめています" });
      expect([button.disabled, button.getAttribute("aria-busy")]).toEqual([true, "true"]);
    });

    it("keeps the list when it cannot be read again", async () => {
      open({}, {}, "/", ({ refresh }) => {
        if (refresh) {
          throw new ConnectError("backend is down", Code.Unavailable);
        }
        return releases();
      });
      const section = await screen.findByRole("region", { name: "正式リリース" });
      await within(section).findByText("最新の正式リリースは v1.38.0 です。");
      fireEvent.click(within(section).getByRole("button", { name: "GitHub に確かめ直す" }));
      const alert = await within(section).findByRole("alert");
      expect(alert.textContent).toContain("一覧を読み直せませんでした。前に読んだ一覧を出しています。");
      expect(alert.textContent).toContain("backend is down");
      expect(section.textContent).toContain("最新の正式リリースは v1.38.0 です。");
      expect(section.textContent).toContain("出しているのは、2026-12-24 13:50:12 の時点のものです。");
    });

    it("can start from a typed version when there is no list", async () => {
      const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
      open({ startCluster }, {}, "/", () => {
        throw new ConnectError("not configured", Code.FailedPrecondition);
      });
      const section = await screen.findByRole("region", { name: "正式リリース" });
      expect((await within(section).findByRole("alert")).textContent).toContain("not configured");
      expect(section.textContent).not.toContain("確かめられていません。"); // 確かめたかどうかは分からない。
      fireEvent.change(screen.getByRole("combobox", { name: "Kubernetes のバージョン" }), {
        target: { value: "release-1.38" },
      });
      await startFromConfirm();
      await vi.waitFor(() => expect(startCluster.mock.calls[0]?.[0].pins.kubernetes?.ref).toBe("release-1.38"));
    });
  });

  it("shows the last started version and starts with the default when the input is cleared", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({
      startCluster,
      // sources が空なのは、バックエンドを作り直した直後。
      listSources: () => ({
        lastStarted: [
          {
            component: "kube-apiserver",
            source: { name: "kubernetes", build: { resolved: { spec: { ref: "v1.37.0" } } } },
          },
        ],
      }),
    });
    const input = await screen.findByDisplayValue("v1.37.0");
    fireEvent.change(input, { target: { value: "" } });
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    expect(startCluster.mock.calls[0]?.[0].pins).toEqual({});
  });

  it("waits for the last started version, so that an empty input does not turn into it", async () => {
    let answer = () => {};
    const answered = new Promise<void>((resolve) => (answer = resolve));
    open({
      listSources: async () => {
        await answered;
        return {
          defaults: { kubernetes: { ref: "v1.36.0" } },
          lastStarted: [
            {
              component: "kube-apiserver",
              source: { name: "kubernetes", build: { resolved: { spec: { ref: "v1.20.15" } } } },
            },
          ],
        };
      },
    });
    const input = await screen.findByRole<HTMLInputElement>("combobox", { name: "Kubernetes のバージョン" });
    const planned = screen.getByLabelText("起動するバージョン");
    const start = screen.getByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
    const scheduler = await screen.findByRole<HTMLInputElement>("combobox", {
      name: "kube-scheduler のバージョン",
      hidden: true, // 「コンポーネントごとに変える」を開くまで、画面には出ない。
    });
    expect([input.disabled, start.disabled, scheduler.disabled]).toEqual([true, true, true]);
    expect(planned.textContent).toContain("読み込んでいます");
    await act(async () => {
      answer();
      await answered;
    });
    await screen.findByDisplayValue("v1.20.15");
    expect([input.disabled, start.disabled, scheduler.disabled]).toEqual([false, false, false]);
    expect(planned.textContent).toBe("v1.20.15（最後に起動したバージョン）で起動します。");
    fireEvent.change(input, { target: { value: "" } });
    expect(planned.textContent).toBe("入力が空なので、デフォルトの v1.36.0 で起動します。");
  });

  it("can start with a typed version when the last started version cannot be read", async () => {
    const startCluster = vi.fn(() => ({}));
    open({
      startCluster,
      listSources: () => {
        throw new ConnectError("no sources", Code.Internal);
      },
    });
    expect((await screen.findByRole("alert", { name: "最後に起動したバージョン" })).textContent).toContain(
      "no sources",
    );
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "クラスタを起動" }).disabled).toBe(true);
    await typeVersion("v1.36.0");
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
  });

  it("starts one component from its own version, and lines all of them up again", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({ startCluster });
    expect((await screen.findByLabelText("別のバージョンにするコンポーネント")).textContent).toBe(
      "すべてのコンポーネントを、上の「Kubernetes のバージョン」に合わせて起動します。",
    );
    const toggle = screen.getByRole("button", { name: "コンポーネントごとに変える" });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(toggle);
    fireEvent.change(await screen.findByRole("combobox", { name: "kube-scheduler のバージョン" }), {
      target: { value: "v1.35.0" },
    });
    expect(screen.getByLabelText("別のバージョンにするコンポーネント").textContent).toBe(
      "kube-scheduler は v1.35.0 で起動します。",
    );
    const start = screen.getByRole("button", { name: "クラスタを起動" });
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    const sent = startCluster.mock.calls[0]?.[0];
    expect(Object.keys(sent?.componentPins ?? {})).toEqual(["kube-scheduler"]);
    expect(sent?.componentPins["kube-scheduler"]?.ref).toBe("v1.35.0");

    await vi.waitFor(() => expect((start as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("button", { name: "全部そろえる" }));
    expect(startCluster).toHaveBeenCalledTimes(1);
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(2));
    expect(startCluster.mock.calls[1]?.[0].componentPins).toEqual({});
  });

  it("offers how to pass the flags in the confirmation only when the versions differ, and says why", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({ startCluster });
    const confirm = async () => {
      fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
      return within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    };
    const same = await confirm();
    expect(same.getByRole<HTMLInputElement>("radio", { name: "合わせて起動" }).checked).toBe(true);
    expect(same.getByRole<HTMLInputElement>("radio", { name: "そのまま起動" }).disabled).toBe(true);
    expect(same.getByText(/いつも「合わせて起動」になります/)).toBeTruthy();
    fireEvent.click(same.getByRole("button", { name: "起動しない" }));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(startCluster).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole("button", { name: "コンポーネントごとに変える" }));
    fireEvent.change(await screen.findByRole("combobox", { name: "kube-scheduler のバージョン" }), {
      target: { value: "v1.35.0" },
    });
    const mixed = await confirm();
    expect(mixed.getByRole<HTMLInputElement>("radio", { name: "そのまま起動" }).checked).toBe(true);
    fireEvent.click(mixed.getByRole("radio", { name: "合わせて起動" }));
    fireEvent.click(mixed.getByRole("button", { name: "この内容で起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    expect(startCluster.mock.calls[0]?.[0].launchMode).toBe(LaunchMode.FITTED);
  });

  it("shows what the start builds, restarts and does to the data before starting", async () => {
    const startCluster = vi.fn(() => ({}));
    const previewStart = vi.fn<(req: PreviewStartRequest) => MessageInitShape<typeof PreviewStartResponseSchema>>(
      () => ({
        components: [
          { component: "etcd", previous: { ref: "v3.6.8" }, build: "undecided", reason: "follows", running: true },
          {
            component: "kube-apiserver",
            previous: { ref: "v1.36.0" },
            planned: { ref: "v1.35.0" },
            build: "build",
            reason: "changed",
            running: true,
            go: { version: "1.8.7", declared: "1.7.5", reason: "arm64 用の配布がありません。" },
          },
        ],
        data: [
          {
            component: "etcd",
            incomplete: true,
            sources: [
              { source: "kubernetes", newestRef: "v1.36.0", planned: { ref: "v1.35.0" }, order: "older" },
              { source: "etcd", newestRef: "v3.6.8", order: "unknown" },
            ],
          },
        ],
      }),
    );
    open({ startCluster, previewStart });
    fireEvent.change(await screen.findByRole("combobox", { name: "Kubernetes のバージョン" }), {
      target: { value: "v1.35.0" },
    });
    fireEvent.click(screen.getByRole("button", { name: "クラスタを起動" }));
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    const builds = await dialog.findByRole("region", { name: "ビルドと起動" });
    expect(builds.textContent).toContain("1 個をビルドします。1 個は、ビルドするかが起動してから決まります。");
    expect(
      within(builds)
        .getAllByRole("row")
        .slice(1)
        .map((r) => within(r).getAllByRole("cell")[1]?.textContent),
    ).toEqual(["v3.6.8 → 起動してから決まる", "v1.36.0 → v1.35.0"]);
    expect(within(builds).getByRole("alert").textContent).toContain(
      "kube-apiserver は、ソースに書かれた Go 1.7.5 の代わりに、Go 1.8.7 でビルドします。arm64 用の配布がありません。",
    );
    expect(builds.textContent).toContain("etcd のビルドに使う Go のバージョンは、起動してソースを読むまで決まりません");
    const data = dialog.getByRole("region", { name: "残っているデータ" });
    expect(within(data).getByRole<HTMLInputElement>("radio", { name: "残して起動" }).checked).toBe(true);
    expect(within(data).getByRole("alert").textContent).toContain("それより古い v1.35.0 で開きます");
    expect(data.textContent).toContain("記録していないデータもあります");
    expect(previewStart).toHaveBeenCalledTimes(1);
    expect(previewStart.mock.calls[0]?.[0].plan?.pins.kubernetes?.ref).toBe("v1.35.0");
    expect(startCluster).not.toHaveBeenCalled();
  });

  it("deletes the data only when it is chosen in that confirmation", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({
      startCluster,
      previewStart: () => ({
        data: [
          {
            component: "etcd",
            sources: [{ source: "etcd", newestRef: "v3.6.8", planned: { ref: "v3.6.8" }, order: "not-older" }],
          },
        ],
      }),
    });
    const confirm = async () => {
      const button = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
      await vi.waitFor(() => expect(button.disabled).toBe(false));
      fireEvent.click(button);
      const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
      await dialog.findByText("etcd v3.6.8 が書いたデータを v3.6.8 で開きます。");
      return dialog;
    };
    const first = await confirm();
    fireEvent.click(first.getByRole("radio", { name: "消して起動" }));
    expect(first.queryByText(/が書いたデータを/)).toBeNull();
    fireEvent.click(first.getByRole("button", { name: "データを消して起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const second = await confirm();
    fireEvent.click(second.getByRole("button", { name: "この内容で起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(2));
    expect(startCluster.mock.calls.map(([req]) => req.resetData)).toEqual([true, false]);
  });

  it("keeps the changed options unless they are reset in that confirmation", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({
      startCluster,
      previewStart: () => ({
        components: [
          { component: "kube-apiserver", build: "reuse", reason: "same" },
          {
            component: "kube-proxy",
            build: "reuse",
            reason: "same",
            settings: { flags: { "proxy-mode": "nftables" }, featureGates: { B: false, A: true } },
          },
        ],
      }),
    });
    const confirm = async () => {
      const button = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
      await vi.waitFor(() => expect(button.disabled).toBe(false));
      fireEvent.click(button);
      const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
      return { dialog, options: within(await dialog.findByRole("region", { name: "変えた起動オプション" })) };
    };
    const first = await confirm();
    expect(first.options.getByText("--proxy-mode=nftables --feature-gates=A=true,B=false")).toBeTruthy();
    expect(first.options.getAllByRole("radiogroup")).toHaveLength(1);
    fireEvent.click(first.options.getByRole("radio", { name: "デフォルトに戻して起動" }));
    expect(first.dialog.getByText("ビルドします。変えた起動オプションをデフォルトに戻します。")).toBeTruthy();
    fireEvent.click(first.dialog.getByRole("button", { name: "この内容で起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const second = await confirm();
    expect(second.options.getByRole<HTMLInputElement>("radio", { name: "変えた値のまま起動" }).checked).toBe(true);
    fireEvent.click(second.dialog.getByRole("button", { name: "この内容で起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(2));
    expect(startCluster.mock.calls.map(([req]) => req.resetSettings)).toEqual([["kube-proxy"], []]);
  });

  it.each([
    [{ component: "", cause: "unreadable" }, "前の起動の内容を読み戻せなかったので"],
    [{ component: "kube-proxy", cause: "old-record" }, "kube-proxy の前の起動の内容を読み戻せなかったので"],
  ])("does not say that no option was changed when the changes are lost (%o)", async (problem, want) => {
    open({
      listSources: () => ({ notRestored: [problem] }),
      previewStart: () => ({ components: [{ component: "kube-proxy", build: "build", reason: "first" }] }),
    });
    await typeVersion("v1.36.0");
    const button = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
    await vi.waitFor(() => expect(button.disabled).toBe(false));
    fireEvent.click(button);
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    const options = await dialog.findByRole("region", { name: "変えた起動オプション" });
    expect(options.textContent).toContain(want);
    expect(options.textContent).not.toContain("変えた起動オプションはありません。");
  });

  it("says that no option was changed when only the process was not restored", async () => {
    open({
      listSources: () => ({ notRestored: [{ component: "kube-proxy", cause: "other-process" }] }),
      previewStart: () => ({ components: [{ component: "kube-proxy", build: "build", reason: "first" }] }),
    });
    await typeVersion("v1.36.0");
    const button = await screen.findByRole<HTMLButtonElement>("button", { name: "クラスタを起動" });
    await vi.waitFor(() => expect(button.disabled).toBe(false));
    fireEvent.click(button);
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    const options = await dialog.findByRole("region", { name: "変えた起動オプション" });
    expect(options.textContent).toContain("変えた起動オプションはありません。");
  });

  it("explains what was not restored after the backend restarted", async () => {
    open({
      listSources: () => ({
        notRestored: [
          { component: "etcd", cause: "other-process", detail: "runs as process 7" },
          { component: "kube-proxy", cause: "other-process", detail: "runs as process 8" },
          { component: "kube-scheduler", cause: "changing" },
        ],
      }),
    });
    const alert = await screen.findByRole("alert", { name: "前の起動の内容を読み戻せませんでした" });
    expect(alert.textContent).toContain("etcd、kube-proxy: 動いているプロセスが、前の起動の記録にあるものと違います。");
    expect(alert.textContent).toContain("kube-scheduler: 起動か停止の途中でした。");
    expect(alert.textContent).toContain("runs as process 8");
    expect(alert.textContent).toContain("次のコンポーネントでは、クラスタを起動し直すまで");
  });

  it("notices what was not restored while the page stays open", async () => {
    let notRestored: { component: string; cause: string }[] = [];
    const { feed } = open({ listSources: () => ({ notRestored }) });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    await screen.findByRole("button", { name: "クラスタを起動" });
    expect(screen.queryByRole("alert", { name: "前の起動の内容を読み戻せませんでした" })).toBeNull();
    notRestored = [{ component: "kube-proxy", cause: "other-process" }];
    act(() => feed.drop(0n, 1n));
    await screen.findByRole("alert", { name: "前の起動の内容を読み戻せませんでした" });
  });

  it("can start even when it cannot tell what happens", async () => {
    const startCluster = vi.fn(() => ({}));
    open({
      startCluster,
      previewStart: () => {
        throw new ConnectError("no status", Code.Internal);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    expect((await dialog.findByRole("alert")).textContent).toContain("no status");
    fireEvent.click(dialog.getByRole("button", { name: "この内容で起動" }));
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
  });

  it("shows the component that was started from its own version, and keeps the version of the others", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    const from = (rule: string, ref: string) => ({ name: "kubernetes", rule, build: { resolved: { spec: { ref } } } });
    const sources = [
      { component: "kube-apiserver", source: from("component-pinned", "v1.35.0") },
      { component: "kube-scheduler", source: from("pinned", "v1.36.0") },
    ];
    open({
      startCluster,
      listSources: () => ({ sources, lastStarted: sources, lastLaunchMode: LaunchMode.FITTED }),
    });
    await screen.findByDisplayValue("v1.36.0");
    expect((await screen.findByLabelText("kube-apiserver だけのバージョン")).textContent).toBe("v1.35.0");
    expect(screen.queryByLabelText("kube-scheduler だけのバージョン")).toBeNull();
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    const sent = startCluster.mock.calls[0]?.[0];
    expect(sent?.pins.kubernetes?.ref).toBe("v1.36.0");
    expect(sent?.componentPins["kube-apiserver"]?.ref).toBe("v1.35.0");
    expect(sent?.launchMode).toBe(LaunchMode.FITTED);
  });

  describe("with a component that was started from its own version and is gone from the definitions", () => {
    const pinned = (component: string, ref: string) => ({
      component,
      source: { name: "kubernetes", rule: "component-pinned", build: { resolved: { spec: { ref } } } },
    });
    const listSources = () => ({ lastStarted: [pinned("old-proxy", "v1.35.0")] });
    const planned = () => screen.findByLabelText("別のバージョンにするコンポーネント");

    it("leaves it out when the components can be read", async () => {
      open({ listSources });
      await screen.findByLabelText("etcd の状態");
      await vi.waitFor(async () =>
        expect((await planned()).textContent).toBe(
          "すべてのコンポーネントを、上の「Kubernetes のバージョン」に合わせて起動します。",
        ),
      );
      expect(screen.queryByLabelText("確かめていない指定")).toBeNull();
    });

    it("says that it is not compared with the definitions when the components cannot be read", async () => {
      open({
        listSources,
        listComponents: () => {
          throw new ConnectError("catalog is broken", Code.Internal);
        },
      });
      const note = await screen.findByLabelText("確かめていない指定");
      expect(note.textContent).toContain("コンポーネントの一覧を読めなかったため");
      expect((await planned()).textContent).toBe("old-proxy は v1.35.0 を指定しています（最後の起動と同じ）。");
      fireEvent.click(screen.getByRole("button", { name: "全部そろえる" }));
      expect((await planned()).textContent).toBe(
        "すべてのコンポーネントを、上の「Kubernetes のバージョン」に合わせて起動します。",
      );
      expect(screen.queryByLabelText("確かめていない指定")).toBeNull();
    });

    it("keeps showing it while the components are being read", async () => {
      open({ listSources, listComponents: () => new Promise<never>(() => {}) });
      await vi.waitFor(async () => expect((await planned()).textContent).toBe("old-proxy は v1.35.0 で起動します。"));
      expect(screen.queryByLabelText("確かめていない指定")).toBeNull();
    });
  });

  it("tells which versions are outside the official range without stopping the start", async () => {
    const outside = {
      component: "kube-scheduler",
      reference: "kube-apiserver",
      state: "too-new",
      componentVersion: { version: "1.37" },
      referenceVersion: { version: "1.36" },
      maxOlder: 1,
    };
    let started = false;
    const checkVersionSkew = vi.fn(({ plan }: CheckVersionSkewRequest) => ({
      results: plan?.componentPins["kube-scheduler"]?.ref === "v1.37.0" || (!plan && started) ? [outside] : [],
    }));
    const { feed } = open({}, { checkVersionSkew });
    await vi.waitFor(() => expect(feed.opened).toBeGreaterThan(0));
    fireEvent.change(screen.getByRole("combobox", { name: "Kubernetes のバージョン" }), {
      target: { value: "v1.36.0" },
    });
    fireEvent.click(screen.getByRole("button", { name: "コンポーネントごとに変える" }));
    fireEvent.change(await screen.findByRole("combobox", { name: "kube-scheduler のバージョン" }), {
      target: { value: "v1.37.0" },
    });
    const notice = await screen.findByRole("alert", { name: "公式の範囲から外れるバージョンの組み合わせ" });
    expect(notice.textContent).toContain("kube-scheduler 1.37 は、kube-apiserver 1.36 より");
    expect(checkVersionSkew.mock.lastCall?.[0].plan?.pins["kubernetes"]?.ref).toBe("v1.36.0");
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "クラスタを起動" }).disabled).toBe(false);

    // 起動したあとは、図のノードと右のパネルにも出す。
    expect(screen.queryByLabelText("kube-scheduler のバージョンの組み合わせ")).toBeNull();
    started = true;
    act(() => feed.push("cluster-progress", { step: "resolve-source", status: "succeeded" }));
    expect((await screen.findByLabelText("kube-scheduler のバージョンの組み合わせ")).textContent).toBe("範囲外");
    fireEvent.click(screen.getByRole("link", { name: /^kube-scheduler/ }));
    const panel = await screen.findByRole("dialog", { name: "kube-scheduler" });
    expect(await within(panel).findByText(/kube-scheduler 1.37 は、kube-apiserver 1.36 より/)).toBeTruthy();
  });

  it("records the start when it is chosen, and says so when another trace is being recorded", async () => {
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => ({}));
    open({ startCluster });
    const button = await screen.findByRole("button", { name: "クラスタを起動" });
    const enabled = () => vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    await startFromConfirm();
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
    await enabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "起動を最初から記録する" }));
    startCluster.mockImplementation(() => {
      throw new ConnectError("trace t1 is being recorded", Code.AlreadyExists);
    });
    await startFromConfirm();
    expect((await screen.findByRole("alert")).textContent).toContain("別のトレースを記録しています");
    expect(startCluster.mock.calls.map(([req]) => req.record)).toEqual([false, true]);
  });

  it("starts nothing while another operation runs", async () => {
    open({ getStatus: () => ({ operation: "rebuild" }) });
    expect((await screen.findByLabelText("進行中の操作")).textContent).toBe(
      "コンポーネントのビルドし直しが進行中です。終わるまで、クラスタの起動、停止、データの初期化は始められません。",
    );
    for (const name of ["クラスタを起動", "クラスタを停止", "データを初期化"]) {
      expect(screen.getByRole<HTMLButtonElement>("button", { name }).disabled).toBe(true);
    }
  });

  it("asks to look again when an operation ran while the confirmation was open", async () => {
    let operation = "";
    const previewStart = vi.fn(() => ({}));
    const startCluster = vi.fn(() => ({}));
    const { feed } = open({ getStatus: () => ({ operation }), previewStart, startCluster });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    const start = dialog.getByRole<HTMLButtonElement>("button", { name: "この内容で起動" });
    await vi.waitFor(() => expect(previewStart).toHaveBeenCalled());

    operation = "rebuild";
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "started" }));
    expect((await dialog.findByRole("alert", { name: "別の操作が進行中です" })).textContent).toContain(
      "コンポーネントのビルドし直しが進行中です。終わるまで、クラスタを起動できません。",
    );
    expect(start.disabled).toBe(true);

    operation = "";
    const read = previewStart.mock.calls.length;
    act(() => feed.push("cluster-progress", { step: "start", target: "etcd", status: "succeeded" }));
    // 終わっても、確かめ直すまでは起動できない。
    await dialog.findByRole("alert", { name: "この確認を開いているあいだに、別の操作がありました" });
    expect(start.disabled).toBe(true);
    await vi.waitFor(() => expect(previewStart.mock.calls.length).toBeGreaterThan(read));
    fireEvent.click(dialog.getByRole("button", { name: "内容を確かめた" }));
    expect(start.disabled).toBe(false);
    fireEvent.click(start);
    await vi.waitFor(() => expect(startCluster).toHaveBeenCalledTimes(1));
  });

  it("keeps the confirmation and the choices open when the start is refused", async () => {
    let busy = true;
    const startCluster = vi.fn<(req: StartClusterRequest) => object>(() => {
      if (busy) {
        throw new ConnectError("busy", Code.Aborted);
      }
      return {};
    });
    open({
      startCluster,
      previewStart: () => ({ data: [{ component: "etcd", sources: [{ source: "etcd", versions: ["v3.6.0"] }] }] }),
    });
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    fireEvent.click(await dialog.findByRole("radio", { name: "消して起動" }));
    fireEvent.click(dialog.getByRole("button", { name: "データを消して起動" }));
    expect(await dialog.findByText(/別の操作が進行中だったので、始めていません/)).toBeTruthy();
    expect(dialog.getByRole<HTMLInputElement>("radio", { name: "消して起動" }).checked).toBe(true);

    busy = false;
    fireEvent.click(dialog.getByRole("button", { name: "データを消して起動" }));
    await vi.waitFor(() => expect(screen.queryByRole("dialog", { name: "起動の前の確認" })).toBeNull());
    expect(startCluster.mock.calls.map(([req]) => req.resetData)).toEqual([true, true]);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("keeps the refusal after the operation that caused it ends", async () => {
    let operation = "";
    const { feed } = open({
      getStatus: () => ({ operation }),
      startCluster: () => {
        operation = "rebuild";
        throw new ConnectError("busy", Code.Aborted);
      },
    });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    await startFromConfirm();
    const dialog = within(await screen.findByRole("dialog", { name: "起動の前の確認" }));
    await dialog.findByText(/コンポーネントのビルドし直しが進行中です/);
    await dialog.findByText(/始めていません/);
    operation = "";
    act(() => feed.push("cluster-progress", { step: "start", target: "etcd", status: "succeeded" }));
    await dialog.findByRole("alert", { name: "この確認を開いているあいだに、別の操作がありました" });
    expect(dialog.getByRole("alert", { name: "操作の失敗" }).textContent).toContain("始めていません");
  });

  it("says another operation is running when the API aborts", async () => {
    open({
      stopCluster: () => {
        throw new ConnectError("busy", Code.Aborted);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを停止" }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "クラスタの停止の開始に失敗しました。別の操作が進行中だったので、始めていません。その操作が終わってから、もう一度試してください。",
    );
  });

  it("shows other failures with their reason, and clears them on the next try", async () => {
    let fail = true;
    open({
      resetData: () => {
        if (fail) {
          throw new ConnectError("disk full", Code.Internal);
        }
        return {};
      },
    });
    const dialog = await openResetConfirm();
    const button = dialog.getByRole("button", { name: "データを消す" });
    fireEvent.click(button);
    const failure = await dialog.findByRole("alert");
    expect(failure.textContent).toContain("データの初期化の開始に失敗しました。原因は「元のエラーを見る」");
    expect(within(failure).getByText("[internal] disk full")).toBeTruthy();
    fail = false;
    await vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(button);
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("removes the data only after saying what goes, what stays and that it cannot be undone", async () => {
    const resetData = vi.fn(() => ({}));
    open({ resetData });
    const dialog = await openResetConfirm();
    dialog.getByText(
      /^etcd のデータを消します。作成した Deployment や Pod などのすべてのオブジェクトが消え.*元には戻せません。$/,
    );
    dialog.getByText(/^ゴール、トレース、スナップショットは消えません。/);
    fireEvent.click(dialog.getByRole("button", { name: "消さない" }));
    await vi.waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(resetData).not.toHaveBeenCalled();
  });

  it("does not remove the data while components run, and allows it once they stop", async () => {
    const { feed } = open({
      getStatus: () => ({
        components: [
          { component: "etcd", state: "running", process: "running" },
          { component: "kube-apiserver", state: "failed", process: "failed" },
        ],
      }),
    });
    const dialog = await openResetConfirm();
    const alert = await dialog.findByRole("alert", { name: "クラスタが動いているので、まだ消せません" });
    expect(alert.textContent).toContain("etcd が動いています。先に「クラスタを停止」を押してください。");
    const button = dialog.getByRole("button", { name: "データを消す" }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("component-state", { component: "etcd", state: "stopped", process: "stopped" }));
    await vi.waitFor(() => expect(button.disabled).toBe(false));
    expect(dialog.queryByRole("alert")).toBeNull();
  });

  it("waits for a running operation before removing the data", async () => {
    let operation = "";
    const { feed } = open({ getStatus: () => ({ operation }) });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    const dialog = await openResetConfirm();
    operation = "stop";
    act(() => feed.push("cluster-progress", { step: "stop", target: "etcd", status: "started" }));
    const alert = await dialog.findByRole("alert", { name: "別の操作が進行中です" });
    expect(alert.textContent).toContain("クラスタの停止が進行中です。終わるまで、データを消せません。");
    expect((dialog.getByRole("button", { name: "データを消す" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("shows the latest step of cluster-progress and the error of a failed step", async () => {
    const { feed } = open();
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "started" }));
    expect((await screen.findByLabelText("手順")).textContent).toBe("ビルド（etcd）: 実行中");
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "failed", error: "exit 1" }));
    await vi.waitFor(() => expect(screen.getByLabelText("手順").textContent).toBe("ビルド（etcd）: 失敗"));
    const failure = screen.getByLabelText("手順の失敗");
    expect(failure.textContent).toContain("etcd のビルドに失敗しました。");
    expect(within(failure).getByText("元のエラーを見る").closest("details")?.textContent).toContain("exit 1");
    act(() => feed.push("cluster-progress", { step: "start", status: "succeeded" }));
    await vi.waitFor(() => expect(screen.getByLabelText("手順").textContent).toBe("クラスタの起動: 完了"));
    expect(screen.queryByLabelText("手順の失敗")).toBeNull();
  });

  it("shows the running step, its progress and the log when the page is opened in the middle of an operation", async () => {
    let operation = "start";
    const progress = { step: "resolve-source", target: "kubernetes", status: "started" };
    const fetching = {
      progress,
      elapsed: { seconds: 312n },
      output: { text: "Receiving objects:  45% (1/2)", phase: "receiving", percent: 45 },
      idle: { seconds: 40n },
    };
    const getOperationLog = vi.fn(() => ({
      operation: "start",
      running: operation !== "",
      step: operation === "" ? undefined : fetching,
      lines: [
        { entry: { case: "progress" as const, value: progress } },
        { entry: { case: "text" as const, value: "git fetch https://example.com/k8s" } },
      ],
    }));
    open({ getStatus: () => ({ operation }), getOperationLog });
    expect((await screen.findByLabelText("手順")).textContent).toBe(
      "ソースのダウンロードとコミットの確認（kubernetes）: 実行中",
    );
    const activity = screen.getByRole("region", { name: "実行中の手順" });
    expect(activity.textContent).toContain("この手順の経過時間: 5分12秒");
    expect(
      within(activity)
        .getByRole("progressbar", { name: "ダウンロードしています（45%）" })
        .getAttribute("aria-valuenow"),
    ).toBe("45");
    expect(within(activity).getByRole("alert", { name: "通信の警告" }).textContent).toMatch(
      /^リポジトリからのデータが40秒間届いていません。/,
    );
    const lines = within(screen.getByRole("list", { name: "操作のログの行" })).getAllByRole("listitem");
    expect(lines.map((li) => li.textContent)).toEqual([
      "ソースのダウンロードとコミットの確認（kubernetes）: 実行中",
      "git fetch https://example.com/k8s",
    ]);

    // 進行中のあいだは、イベントが届かなくても読み直し、終わったら手順の表示だけを消す。
    operation = "";
    await vi.waitFor(() => expect(screen.queryByRole("region", { name: "実行中の手順" })).toBeNull(), {
      timeout: 3000,
    });
    expect(screen.queryByLabelText("手順")).toBeNull();
    expect(screen.getByRole("list", { name: "操作のログの行" })).toBeTruthy();
  });

  it("shows the download of the rest of the history after the operation, until it ends", async () => {
    let histories = [
      {
        location: "https://example.com/k8s",
        state: "downloading",
        output: { text: "Receiving objects:  45%", phase: "receiving", percent: 45 },
      },
      { location: "https://example.com/etcd", state: "retrying", error: "HTTP 503" },
    ];
    open({ getOperationLog: () => ({ operation: "start", histories }) });
    const section = await screen.findByRole("region", { name: "残りの変更履歴のダウンロード" });
    const items = within(section).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(within(items[0]).getByRole("progressbar").getAttribute("aria-valuenow")).toBe("45");
    expect(items[1].textContent).toContain("HTTP 503");
    histories = [];
    await vi.waitFor(() => expect(screen.queryByRole("region", { name: "残りの変更履歴のダウンロード" })).toBeNull(), {
      timeout: 3000,
    });
  });

  it("links to the log of the running build", async () => {
    open({
      getStatus: () => ({ operation: "start" }),
      getOperationLog: () => ({ step: { progress: { step: "build", target: "etcd", status: "started" } } }),
    });
    const link = await screen.findByRole("link", { name: "ビルドのログを見る" });
    expect(link.getAttribute("href")).toBe("/components/etcd/logs?kind=build");
  });

  it("drops the step when events were dropped, unless it failed and nothing else is running", async () => {
    let operation = "";
    const { feed } = open({
      getStatus: () => ({ operation }),
      getOperationLog: () =>
        operation === "" ? {} : { step: { progress: { step: "stop", target: "etcd", status: "started" } } },
    });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "started" }));
    await screen.findByLabelText("手順");
    act(() => feed.drop(1n, 9n));
    await vi.waitFor(() => expect(screen.queryByLabelText("手順")).toBeNull());
    act(() => feed.push("cluster-progress", { step: "go-version", target: "etcd", status: "succeeded" }));
    await screen.findByLabelText("手順");
    act(() => feed.drop(1n, 9n));
    await vi.waitFor(() => expect(screen.queryByLabelText("手順")).toBeNull());
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "failed", error: "exit 1" }));
    await screen.findByLabelText("手順の失敗");
    act(() => feed.drop(1n, 9n));
    await act(async () => {});
    expect(screen.getByLabelText("手順の失敗")).toBeTruthy();
    // 別のタブで始めた操作のイベントが欠けたら、前の失敗の代わりに、操作のログのいまの手順を出す。
    operation = "stop";
    act(() => feed.drop(1n, 9n));
    await vi.waitFor(() => expect(screen.getByLabelText("手順").textContent).toBe("停止（etcd）: 実行中"));
    expect(screen.queryByLabelText("手順の失敗")).toBeNull();
  });

  it("keeps the components that were not recorded next to the step, until the next operation", async () => {
    const { feed } = open();
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("cluster-progress", { step: "start", target: "etcd", status: "started" }));
    act(() => feed.push("cluster-progress", { step: "record", target: "etcd", status: "failed", error: "no tracefs" }));
    const alert = await screen.findByRole("alert", { name: "起動を記録できませんでした" });
    expect(alert.textContent).toContain("etcd の起動を記録できませんでした。元のエラーを見るno tracefs");
    expect(screen.getByLabelText("手順").textContent).toBe("起動（etcd）: 実行中");
    act(() => feed.push("cluster-progress", { step: "record", status: "failed", error: "no probes" }));
    await vi.waitFor(() => expect(alert.textContent).toContain("どのコンポーネントの起動も記録できませんでした。"));
    fireEvent.click(screen.getByRole("button", { name: "クラスタを停止" }));
    await vi.waitFor(() => expect(screen.queryByRole("alert", { name: "起動を記録できませんでした" })).toBeNull());
  });
});
