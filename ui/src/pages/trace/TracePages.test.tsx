import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Operation } from "../../gen/trace/v1/trace_pb";
import { RecordingEndReason, type TraceSchema, UnreadableSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

function open(url: string, traces: FakeServices["traces"], snapshots?: FakeServices["snapshots"]) {
  const feed = createEventFeed();
  const { router } = renderAt(routes, url, createFakeTransport({ traces, snapshots, watchEvents: feed.watchEvents }));
  return { feed, router };
}

const deployment = {
  gvk: { group: "apps", version: "v1", kind: "Deployment" },
  namespace: "default",
  name: "web",
  operation: Operation.CREATE,
};

/** 行の文から、時刻を除いたもの（時刻は手元の時間帯で変わるため）。 */
const stepTexts = (list: HTMLElement) =>
  within(list)
    .getAllByRole("listitem")
    .map((li) => (li.textContent ?? "").replace(/\d\d:\d\d:\d\d\.\d{3} /, ""));

describe("TraceListPage", () => {
  it("lists the traces newest first, and opens one", async () => {
    const { router } = open("/traces", {
      listTraces: () => ({
        traces: [
          { id: "old", object: deployment, startedAt: { seconds: 100n }, stepCount: 12, finished: true },
          { id: "new", object: { ...deployment, name: "api" }, startedAt: { seconds: 200n }, stepCount: 3 },
        ],
      }),
      getRecording: () => ({ recording: true, traceId: "new" }),
    });
    const list = await screen.findByRole("list", { name: "トレース" });
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => within(li).getByRole("link").textContent)).toEqual([
      "apps/v1 Deployment default/api",
      "apps/v1 Deployment default/web",
    ]);
    expect(items.map((li) => within(li).getByLabelText("記録の状態").textContent)).toEqual(["記録中", "完了"]);
    expect(items[1]?.textContent).toContain("の作成");
    expect(items[1]?.textContent).toContain("12 ステップ");
    fireEvent.click(within(list).getByRole("link", { name: "apps/v1 Deployment default/api" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/new"));
  });

  it("tells a trace of a failed start from a finished one", async () => {
    open("/traces", {
      listTraces: () => ({
        traces: [{ id: "start", object: { gvk: {} }, startup: ["etcd"], finished: true, startFailed: true }],
      }),
    });
    const list = await screen.findByRole("list", { name: "トレース" });
    expect(within(list).getByLabelText("記録の状態").textContent).toBe("起動に失敗");
  });

  it("reads the list again when the recording ends, and does not call a trace left unfinished recording", async () => {
    let finished = false;
    let recording = true;
    open("/traces", {
      listTraces: () => ({
        traces: [
          { id: "left", startedAt: { seconds: 100n } },
          { id: "now", startedAt: { seconds: 200n }, finished },
        ],
      }),
      getRecording: () => ({ recording, traceId: recording ? "now" : "" }),
    });
    const states = () => screen.getAllByLabelText("記録の状態").map((s) => s.textContent);
    await screen.findByRole("list", { name: "トレース" });
    expect(within(screen.getByRole("list", { name: "トレース" })).getAllByLabelText("記録の状態")).toHaveLength(2);
    expect(states().slice(-2)).toEqual(["記録中", "途中で終了"]);
    finished = true;
    recording = false;
    await vi.waitFor(() => expect(states()).toEqual(["完了", "途中で終了"]), { timeout: 5000 });
  });

  it("filters by the kind in the URL and can show every trace again", async () => {
    const pod = { ...deployment, gvk: { group: "", version: "v1", kind: "Pod" }, name: "one" };
    const { router } = open("/traces?kind=Deployment", {
      listTraces: () => ({
        traces: [
          { id: "t1", object: deployment },
          { id: "t2", object: pod },
        ],
      }),
    });
    const names = () =>
      within(screen.getByRole("list", { name: "トレース" }))
        .getAllByRole("link")
        .map((a) => a.textContent);
    expect((await screen.findByLabelText("絞り込み")).textContent).toContain("種類が Deployment のトレースだけ");
    await screen.findByRole("list", { name: "トレース" });
    expect(names()).toEqual(["apps/v1 Deployment default/web"]);
    fireEvent.click(screen.getByRole("link", { name: "すべて出す" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe(""));
    expect(names()).toEqual(["apps/v1 Deployment default/web", "v1 Pod default/one"]);
  });

  it("lists again when a step of a trace it does not know arrives", async () => {
    let traces: { id: string }[] = [];
    const { feed } = open("/traces", { listTraces: () => ({ traces }) });
    await screen.findByText(/保存したトレースはまだありません/);
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    traces = [{ id: "t1" }];
    act(() => feed.push("trace-step", { traceId: "t1", step: { id: "s1" } }));
    expect(await screen.findByRole("list", { name: "トレース" })).toBeTruthy();
  });

  it("shows why the traces could not be listed", async () => {
    open("/traces", {
      listTraces: () => {
        throw new ConnectError("store is down", Code.Unavailable);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "トレースの一覧の取得に失敗しました。バックエンドにつながりません。元のエラーを見る[unavailable] store is down",
    );
  });
});

const finishedTrace: MessageInitShape<typeof TraceSchema> = {
  id: "t1",
  header: { object: deployment, startedAt: { seconds: 100n } },
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    { id: "s2", component: "kube-controller-manager", probe: "workqueue-add" },
    { id: "s3", component: "kube-controller-manager", probe: "workqueue-add" },
    { id: "s4", component: "kube-controller-manager", function: "syncDeployment", probe: "sync" },
    { id: "s5", component: "kube-controller-manager", function: "syncDeployment", probe: "sync" },
    { id: "s6", component: "kube-controller-manager", function: "syncDeployment", probe: "sync" },
    { id: "s7", component: "kube-scheduler", function: "schedulePod" },
  ],
  result: {
    merges: [{ steps: ["s2", "s3"], key: { kind: "workqueue-key", value: "default/web" } }],
    uncorrelated: ["s7"],
    finishedAt: { seconds: 160n },
  },
  repetitions: [
    { component: "kube-controller-manager", probe: "workqueue-add", steps: ["s2", "s3"] },
    { component: "kube-controller-manager", probe: "sync", steps: ["s4", "s5", "s6"] },
  ],
};

describe("TracePage", () => {
  it("shows the steps in order with the lost events, the merged and repeated steps, and the uncorrelated ones last", async () => {
    const trace = { ...finishedTrace, losses: [{ id: "s8", component: "etcd", count: 2n }] };
    open("/traces/t1", { getTrace: (req) => ({ trace: req.id === "t1" ? trace : undefined }) });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(steps)).toEqual([
      "1. kube-apiserver createHandler",
      "2. kube-controller-manager workqueue-add まとまり 1（2 件） 繰り返し 1/2 回目",
      "3. kube-controller-manager workqueue-add まとまり 1（2 件） 繰り返し 2/2 回目",
      "4. kube-controller-manager syncDeployment 繰り返し 1/3 回目",
      "5. kube-controller-manager syncDeployment 繰り返し 2/3 回目",
      "6. kube-controller-manager syncDeployment 繰り返し 3/3 回目",
      "取りこぼし etcd の取りこぼしたイベント 2 件以上。追跡が追いつかずに捨てたか、すべて届いたかを確かめられないまま追跡が終わりました。この前後の etcd の観測には抜けがあると考えてください",
    ]);
    expect(within(steps).getByRole("listitem", { name: "etcd の取りこぼしたイベント 2 件以上" })).toBeTruthy();
    expect(screen.getByLabelText("記録の状態").textContent).toMatch(/^完了 記録の終了: \d/);
    const merges = screen.getByRole("region", { name: "1回の処理にまとまったステップ" });
    expect(within(merges).getByRole("listitem").textContent).toBe(
      "まとまり 1: ステップ 2、3 の 2 件を、workqueue が1回で処理しました（workqueue-key=default/web）",
    );
    const repeated = screen.getByRole("region", { name: "繰り返したステップ" });
    expect(
      within(repeated)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "kube-controller-manager の workqueue-add: 2 回（ステップ 2、3）",
      "kube-controller-manager の sync: 3 回（ステップ 4、5、6）",
    ]);
    const unmatched = screen.getByRole("region", { name: "関連付けられなかった処理" });
    // 取りこぼしたイベントの数は、関連付けられなかった処理には出さない（docs/decisions/0032-lost-events-sum-type.md）。
    expect(stepTexts(unmatched)).toEqual(["7. kube-scheduler schedulePod"]);
    // 関連付けられなかった処理は、ページの最後に出す。
    const sections = screen.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
    expect(sections.at(-1)).toBe("関連付けられなかった処理");
  });

  it("tells that the recording was cut off, and does not call it recording", async () => {
    const interrupted = { ...finishedTrace, result: { ...finishedTrace.result, interrupted: true } };
    open("/traces/t1", { getTrace: () => ({ trace: interrupted }) });
    await screen.findByRole("alert", { name: "この記録は途中で終わっています" });
    expect(screen.getByLabelText("記録の状態").textContent).toMatch(/^途中で終了 最後の記録: \d/);
    expect(screen.queryByRole("button", { name: "トレースを読み直す" })).toBeNull();
  });

  it("says that the captures are not listed only when the backend that knew them is gone", async () => {
    const lost = "一覧は残りません";
    const note = () => screen.findByRole("alert", { name: "この記録は途中で終わっています" });
    const result = { interrupted: true, finishedAt: { seconds: 160n } };
    open("/traces/t1", { getTrace: () => ({ trace: { id: "t1", result } }) });
    expect((await note()).textContent).toContain(lost);
    cleanup();

    const captures = [{ capture: "c1", component: "kcm", function: "main.f" }];
    open("/traces/t1", { getTrace: () => ({ trace: { id: "t1", result: { ...result, captures } } }) });
    expect((await note()).textContent).not.toContain(lost);
    cleanup();

    // 記録を終えたバックエンドがまだ動いているので、取っていないと分かる。
    open("/traces/t1", {
      getTrace: () => ({ trace: { id: "t1", result } }),
      getRecording: () => ({ lastEnded: { traceId: "t1", error: "disk is full" } }),
    });
    await screen.findByLabelText("記録が終わった理由");
    expect((await note()).textContent).not.toContain(lost);
  });

  it("tells what is broken, where and what to do when the trace cannot be read", async () => {
    const detail = { kind: "trace", id: "t1", path: "/work/traces/t1", error: "steps.jsonl line 3: syntax error" };
    open("/traces/t1", {
      getTrace: () => {
        throw new ConnectError("steps.jsonl line 3", Code.Internal, undefined, [
          { desc: UnreadableSchema, value: detail },
        ]);
      },
    });
    const notice = await screen.findByRole("alert", { name: "読めないトレースが 1 件あります" });
    for (const part of [detail.path, detail.error, "バックアップがあれば", "このトレースを自動で消しません"]) {
      expect(notice.textContent).toContain(part);
    }
    expect(screen.queryByText(/トレースの取得に失敗しました/)).toBeNull();
  });

  it("does not call the start time the last record when nothing was recorded", async () => {
    const empty = {
      id: "t1",
      header: { startedAt: { seconds: 100n } },
      result: { interrupted: true, finishedAt: { seconds: 100n } },
    };
    open("/traces/t1", { getTrace: () => ({ trace: empty }) });
    await screen.findByRole("alert", { name: "この記録は途中で終わっています" });
    expect(screen.getByLabelText("記録の状態").textContent?.trim()).toBe("途中で終了");
  });

  it("says that an interrupted trace in an old format has no links, and does not guess how the start ended", async () => {
    const old = { id: "t1", header: { startup: ["etcd"] }, result: { interrupted: true } };
    open("/traces/t1", { getTrace: () => ({ trace: old }) });
    const note = await screen.findByRole("alert", { name: "この記録は途中で終わっています" });
    expect(note.textContent).toContain("ステップの関連付けはありません");
    const startup = screen.getByRole("region", { name: "コンポーネントごとの最後のステップ" });
    expect(startup.textContent).toContain("etcd: ステップを記録していません。記録が終わったあとに");
    expect(startup.textContent).toContain("起動がどう終わったかも残っていません");
  });

  it("opens a step from its row", async () => {
    const { router } = open("/traces/t1", { getTrace: () => ({ trace: finishedTrace }) });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    fireEvent.click(within(within(steps).getByLabelText("ステップ 4")).getByRole("link"));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/steps/s4"));
  });

  it("adds the steps of trace-step events while recording, once each, including ones before GetTrace answered", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const { feed } = open("/traces/t1", {
      getRecording: () => ({ recording: true, traceId: "t1" }),
      getTrace: async () => {
        await gate;
        return {
          trace: {
            id: "t1",
            header: { object: deployment },
            steps: [
              { id: "s1", component: "kube-apiserver", function: "createHandler" },
              {
                id: "s2",
                component: "kube-controller-manager",
                function: "syncDeployment",
                probe: "sync",
                keys: [{ kind: "workqueue-key", value: "default/web" }],
              },
            ],
          },
        };
      },
    });
    await screen.findByText("トレースを取得中");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    // GetTrace が答える前に届いたステップ（s2 は応答にも含まれる）。
    act(() => {
      feed.push("trace-step", { traceId: "t1", step: { id: "s2", component: "kube-controller-manager" } });
      feed.push("trace-step", {
        traceId: "t1",
        step: {
          id: "s3",
          component: "kube-controller-manager",
          function: "syncDeployment",
          probe: "sync",
          keys: [{ kind: "workqueue-key", value: "default/web" }],
        },
      });
    });
    await act(async () => release());
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(screen.getByLabelText("記録の状態").textContent).toBe("記録中");
    expect(screen.queryByRole("region", { name: "関連付けられなかった処理" })).toBeNull();
    expect(stepTexts(steps)).toEqual([
      "1. kube-apiserver createHandler",
      "2. kube-controller-manager syncDeployment 繰り返し 1/2 回目",
      "3. kube-controller-manager syncDeployment 繰り返し 2/2 回目",
    ]);

    act(() => {
      feed.push("trace-step", { traceId: "other", step: { id: "x1", component: "etcd", function: "put" } });
      feed.push("trace-step", { traceId: "t1", step: { id: "s3", component: "kube-controller-manager" } });
      feed.push("trace-step", { traceId: "t1", step: { id: "s4", component: "kube-scheduler", function: "bind" } });
    });
    await vi.waitFor(() => expect(within(steps).getAllByRole("listitem")).toHaveLength(4));
    expect(stepTexts(steps).at(-1)).toBe("4. kube-scheduler bind");
  });

  it("reads the trace again when asked while recording, and shows the result once finished", async () => {
    let trace: MessageInitShape<typeof TraceSchema> = { id: "t1", steps: [{ id: "s1", component: "etcd" }] };
    open("/traces/t1", { getTrace: () => ({ trace }), getRecording: () => ({ recording: true, traceId: "t1" }) });
    await screen.findByText("記録中");
    trace = finishedTrace;
    fireEvent.click(screen.getByRole("button", { name: "トレースを読み直す" }));
    expect(await screen.findByRole("region", { name: "関連付けられなかった処理" })).toBeTruthy();
    expect(screen.getByLabelText("記録の状態").textContent).toMatch(/^完了 /);
  });

  it("reads the trace again by itself once the recording has ended", async () => {
    let trace: MessageInitShape<typeof TraceSchema> = { id: "t1", steps: [{ id: "s1", component: "etcd" }] };
    let recording = true;
    const reads: string[] = [];
    open("/traces/t1", {
      getTrace: () => {
        reads.push("trace");
        return { trace };
      },
      getRecording: () => ({ recording, traceId: recording ? "t1" : "" }),
    });
    await screen.findByText("記録中");
    trace = finishedTrace;
    recording = false;
    // 記録の状態は間隔を置いて読むので、少し待つ。
    expect(await screen.findByRole("region", { name: "関連付けられなかった処理" }, { timeout: 4000 })).toBeTruthy();
    expect(reads).toEqual(["trace", "trace"]);
  });

  it("tells why the recording ended only when it is the last recording", async () => {
    const lastEnded = { traceId: "t1", reason: RecordingEndReason.QUIET, endedAt: { seconds: 1n } };
    let reads = 0;
    open("/traces/t1", {
      getTrace: () => ({ trace: finishedTrace }),
      getRecording: () => {
        reads++;
        return { recording: true, traceId: "t2", lastEnded };
      },
    });
    const note = await screen.findByLabelText("記録が終わった理由");
    expect(note.textContent).toMatch(/^この記録は.+ に終わりました。新しいステップが10秒以上届かなかったためです。$/);
    cleanup();

    lastEnded.traceId = "t2";
    open("/traces/t1", {
      getTrace: () => ({ trace: finishedTrace }),
      getRecording: () => {
        reads++;
        return { lastEnded };
      },
    });
    await vi.waitFor(() => expect(reads).toBe(2)); // 終わったトレースでは1回ずつ読む。
    await screen.findByRole("list", { name: "ステップ" });
    expect(screen.queryByLabelText("記録が終わった理由")).toBeNull();
  });

  it("tells why the trace could not be finished, not that the recording goes on", async () => {
    const lastEnded = { traceId: "t1", reason: RecordingEndReason.QUIET, error: "disk is full" };
    renderAt(
      routes,
      "/traces/t1",
      createFakeTransport({
        traces: { getTrace: () => ({ trace: { id: "t1" } }), getRecording: () => ({ lastEnded }) },
        breakpoints: { listBreakpoints: () => ({ stops: [{ component: "etcd" }] }) },
      }),
    );
    expect((await screen.findByLabelText("記録が終わった理由")).textContent).toContain(
      "終えるときにエラーが起きたので、トレースがそろっていないことがあります。元のエラーを見るdisk is full",
    );
    expect(screen.queryByLabelText("止まっているあいだの記録")).toBeNull();
    // 終わったのに「記録中」とは出さず、保存し終えていないことと、このあとどうなるかを出す。
    expect((await screen.findByRole("alert", { name: /保存し終えていません/ })).textContent).toContain(
      "もう一度保存します",
    );
    expect(screen.getByLabelText("記録の状態").textContent?.trim()).toBe("途中で終了");
    expect(screen.queryByText("記録中")).toBeNull();
    expect(screen.getByRole("button", { name: "トレースを読み直す" })).toBeTruthy();
  });

  it("tells that the recording goes on while a component is stopped at a breakpoint", async () => {
    renderAt(
      routes,
      "/traces/t1",
      createFakeTransport({
        traces: {
          getTrace: () => ({ trace: { id: "t1" } }),
          getRecording: () => ({ recording: true, traceId: "t1" }),
        },
        breakpoints: { listBreakpoints: () => ({ stops: [{ component: "etcd" }] }) },
      }),
    );
    expect((await screen.findByLabelText("止まっているあいだの記録")).textContent).toContain("etcd がブレークポイント");
  });

  it("hides the steps unrelated to the submitted data by default, and shows them when asked", async () => {
    const requests: boolean[] = [];
    const withUnrelated: MessageInitShape<typeof TraceSchema> = {
      ...finishedTrace,
      steps: [
        ...(finishedTrace.steps ?? []),
        { id: "s9", component: "kube-controller-manager", function: "renewLease" },
      ],
      result: { ...finishedTrace.result, unrelated: ["s9"] },
    };
    const { router } = open("/traces/t1", {
      getTrace: (req) => {
        requests.push(req.includeUnrelated);
        return { trace: withUnrelated };
      },
    });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(requests).toEqual([true]);
    expect(stepTexts(steps)).toHaveLength(6);
    expect(screen.getByLabelText("関係しない処理").textContent).toContain("関係しない処理 1 件を隠しています");

    fireEvent.click(screen.getByRole("button", { name: "関係しない処理も出す" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?unrelated=show"));
    await vi.waitFor(() => expect(within(steps).getAllByRole("listitem")).toHaveLength(7));
    expect(stepTexts(steps).at(-1)).toBe("9. kube-controller-manager renewLease 関係しない");
    // 切り替えでは取り直さない。
    expect(requests).toEqual([true]);

    fireEvent.click(screen.getByRole("button", { name: "関係しない処理を隠す" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe(""));
    await vi.waitFor(() => expect(within(steps).getAllByRole("listitem")).toHaveLength(6));
  });

  it("says nothing about unrelated steps when there are none", async () => {
    open("/traces/t1", { getTrace: () => ({ trace: finishedTrace }) });
    await screen.findByRole("list", { name: "ステップ" });
    expect(screen.queryByRole("button", { name: "関係しない処理も出す" })).toBeNull();
  });

  it("says so when the trace is not found", async () => {
    open("/traces/nope", {
      getTrace: () => {
        throw new ConnectError("trace nope", Code.NotFound);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "トレースの取得に失敗しました。トレースが見つかりません。すでに消えているかもしれません。元のエラーを見る[not_found] trace nope",
    );
  });
});

describe("TracePage of a failed submission", () => {
  const refused = (outcomeUnknown: boolean): MessageInitShape<typeof TraceSchema> => ({
    id: "t1",
    header: { object: { gvk: { kind: "Deployment" }, name: "web", operation: Operation.CREATE } },
    steps: [{ id: "s1", component: "kube-apiserver", function: "create" }],
    result: { submitFailure: { reason: "selector does not match", outcomeUnknown }, finishedAt: { seconds: 160n } },
  });

  it.each([
    [false, "断られたので、オブジェクトは作られていません"],
    [true, "オブジェクトが作られたか（変わったか）は分かりません"],
  ])("shows the reason, and whether the object was created (outcome unknown: %s)", async (unknown, text) => {
    open("/traces/t1", { getTrace: () => ({ trace: refused(unknown) }) });
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("この送信に失敗しました");
    expect(within(alert).getByText("selector does not match").closest("details")?.open).toBe(false);
    expect(alert.textContent).toContain(text);
  });
});

describe("TracePage of a start", () => {
  const failedStart: MessageInitShape<typeof TraceSchema> = {
    id: "t1",
    header: { object: { gvk: {} }, startup: ["etcd", "kube-controller-manager", "kube-scheduler"] },
    steps: [
      { id: "s1", component: "etcd", function: "main.main" },
      { id: "s2", component: "kube-controller-manager", function: "main.main" },
      { id: "s3", component: "kube-controller-manager", function: "newClientBuilder" },
      { id: "s4", component: "etcd", function: "put" },
    ],
    result: {
      uncorrelated: ["s1", "s2", "s3"],
      startError: 'process runtime: start "kube-controller-manager": exited with code 1',
      finishedAt: { seconds: 160n },
    },
  };

  it("shows why the start failed, the last step of each component, and every step in one list", async () => {
    open("/traces/t1", { getTrace: () => ({ trace: failedStart }) });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(screen.getByText("クラスタの起動の記録（コンポーネント 3 個）", { exact: false })).toBeTruthy();
    expect(screen.getByLabelText("記録の状態").textContent).toMatch(/^起動に失敗 記録の終了: \d/);
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("起動に失敗しました");
    expect(alert.textContent).toContain("起動の途中でエラーが起きました");
    expect(
      within(alert)
        .getByText(/exited with code 1/)
        .closest("details")?.open,
    ).toBe(false);
    const last = screen.getByRole("region", { name: "コンポーネントごとの最後のステップ" });
    expect(
      within(last)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual([
      "etcd: ステップ 4 put（全 2 件）",
      "kube-controller-manager: ステップ 3 newClientBuilder（全 2 件）",
      "kube-scheduler: ステップを記録していません。起動する前に操作が終わったか、追跡を始められなかったか、観測する箇所を通っていません。",
    ]);
    expect(within(last).getByRole("link", { name: "ステップ 3" }).getAttribute("href")).toBe("/traces/t1/steps/s3");
    // 起動の処理はほとんど関連付けられないので、分けずに時間の順に並べる。
    expect(stepTexts(steps)).toEqual([
      "1. etcd main.main",
      "2. kube-controller-manager main.main",
      "3. kube-controller-manager newClientBuilder",
      "4. etcd put",
    ]);
    expect(screen.queryByRole("region", { name: "関連付けられなかった処理" })).toBeNull();
  });

  it("does not conclude where a component ended while recording, or when events were lost", async () => {
    const lost = { ...failedStart, losses: [{ id: "s5", component: "kube-controller-manager", count: 3n }] };
    const { router } = open("/traces/t1", {
      getTrace: (req) => ({ trace: req.id === "t1" ? lost : { ...failedStart, id: "t2", result: undefined } }),
    });
    const section = () => screen.findByRole("region", { name: "コンポーネントごとの最後のステップ" });
    expect(within(await section()).getAllByRole("listitem")[1]?.textContent).toContain(
      "取りこぼしたイベントがあるので、記録したステップより先に進んでいたかもしれません。",
    );
    await act(() => router.navigate("/traces/t2"));
    await screen.findByText(/まだステップを記録していません/);
    expect((await section()).textContent).toContain("記録の途中なので");
    expect((await section()).textContent).not.toContain("終わったとみられます");
  });

  it("does not say the start failed when it succeeded", async () => {
    const trace = { ...failedStart, result: { finishedAt: { seconds: 160n } } };
    open("/traces/t1", { getTrace: () => ({ trace }) });
    await screen.findByRole("region", { name: "コンポーネントごとの最後のステップ" });
    expect(screen.queryByText("起動に失敗しました")).toBeNull();
  });

  it("explains what the hidden steps are when the submitted object was not recorded", async () => {
    // startup を残す前の起動の記録と、kubectl で送る前に始めた記録。
    const trace: MessageInitShape<typeof TraceSchema> = {
      ...finishedTrace,
      header: { object: { gvk: {} } },
      result: { ...finishedTrace.result, unrelated: ["s1"] },
    };
    open("/traces/t1", { getTrace: () => ({ trace }) });
    await screen.findByRole("list", { name: "ステップ" });
    const note = screen.getByLabelText("関係しない処理").textContent;
    expect(note).toContain("最初に作られたオブジェクトに関係しない処理 1 件を隠しています。");
    expect(note).toContain("コンポーネントの起動の処理は、関係しない処理に入ります。");
  });

  const createdByKubectl = (requester: string, unrelated: string[]): MessageInitShape<typeof TraceSchema> => ({
    id: "t1",
    header: { object: { gvk: {} } },
    steps: [
      { id: "s1", component: "kube-apiserver", extracted: { key: "/registry/ipaddresses/10.96.0.7" } },
      { id: "s2", component: "kube-apiserver", extracted: { key: "/registry/services/specs/default/web", requester } },
    ],
    result: { finishedAt: { seconds: 160n }, unrelated, origin: { step: "s2", namespace: "default", name: "web" } },
  });

  it("names the created object the steps were narrowed from, and links to the step that created it", async () => {
    open("/traces/t1", { getTrace: () => ({ trace: createdByKubectl("system:admin", ["s1"]) }) });
    const note = await screen.findByLabelText("関係しない処理");
    expect(note.textContent).toContain(
      "最初に作られたオブジェクト default/web に関係しない処理 1 件を隠しています。送信したオブジェクトが記録にないので、ステップ 2 で作られた default/web（/registry/services/specs/default/web、要求したユーザーは system:admin）を基準に分けました。kube-apiserver が自分で作ったもの（Service の IPAddress など）は、基準にしません。",
    );
    expect(note.textContent).not.toContain("コンポーネントの起動の処理");
    expect(within(note).getByRole("link", { name: "ステップ 2" }).getAttribute("href")).toBe("/traces/t1/steps/s2");
  });

  it("names the created object when nothing was hidden, and says when its user is not known", async () => {
    open("/traces/t1", { getTrace: () => ({ trace: createdByKubectl("", []) }) });
    const note = await screen.findByLabelText("関係しない処理");
    expect(note.textContent).toContain("最初に作られたオブジェクト default/web に関係しない処理はありません。");
    expect(note.textContent).toContain(
      "要求したユーザーを読めなかったので、kube-apiserver が自分で作ったものを基準にしていることがあります。",
    );
    expect(within(note).queryByRole("button")).toBeNull();
  });
});

describe("TracePage restarts", () => {
  it("shows restart marks between the steps at their times, with the reason when known", async () => {
    open("/traces/t1", {
      getTrace: () => ({
        trace: {
          ...finishedTrace,
          steps: [
            { id: "s1", component: "kube-scheduler", function: "schedulePod", time: { seconds: 110n } },
            { id: "s2", component: "kube-scheduler", function: "schedulePod", time: { seconds: 130n } },
          ],
          snapshots: [{ id: "snap1", takenAt: { seconds: 120n } }],
          restarts: [
            { component: "kube-scheduler", at: { seconds: 120n }, reason: "leader-lost" },
            { component: "kube-controller-manager", at: { seconds: 140n } },
          ],
          result: { finishedAt: { seconds: 160n } },
          repetitions: [],
        },
      }),
    });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(steps)).toEqual([
      "1. kube-scheduler schedulePod",
      "スナップショット snap1",
      "起動し直し kube-scheduler を起動し直しました（リースを更新できず、リーダーを失って終わったため）。ここから後の kube-scheduler のステップは、新しいプロセスのものです",
      "2. kube-scheduler schedulePod",
      "起動し直し kube-controller-manager を起動し直しました。ここから後の kube-controller-manager のステップは、新しいプロセスのものです",
    ]);
    expect(within(steps).getByRole("listitem", { name: "kube-scheduler の起動し直し" })).toBeTruthy();
  });
});

describe("TracePage accesses", () => {
  it("shows the Service accesses between the steps at their times", async () => {
    open("/traces/t1", {
      getTrace: () => ({
        trace: {
          ...finishedTrace,
          steps: [
            { id: "s1", component: "kube-proxy", function: "syncProxyRules", time: { seconds: 110n } },
            { id: "s2", component: "kube-scheduler", function: "schedulePod", time: { seconds: 130n } },
          ],
          accesses: [
            {
              id: "n1",
              component: "pod-network",
              time: { seconds: 120n },
              flow: {
                protocol: "tcp",
                hook: "local-out",
                original: { srcIp: "10.244.0.5", srcPort: 40000, dstIp: "10.96.0.100", dstPort: 80 },
                reply: { srcIp: "10.244.0.9", srcPort: 8080, dstIp: "10.244.0.5", dstPort: 40000 },
              },
            },
          ],
          result: { finishedAt: { seconds: 160n } },
          repetitions: [],
        },
      }),
    });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(steps)).toEqual([
      "1. kube-proxy syncProxyRules",
      "アクセス tcp 10.96.0.100:80 → 10.244.0.9:8080 送り元 10.244.0.5:40000、pod-network で観測（Node の中のプロセスから出た接続）",
      "2. kube-scheduler schedulePod",
    ]);
    expect(
      within(steps).getByRole("listitem", { name: "Service へのアクセス tcp 10.96.0.100:80 → 10.244.0.9:8080" }),
    ).toBeTruthy();
  });
});

describe("TracePage unrelated accesses", () => {
  it("hides an unrelated access by default and shows it faded on request", async () => {
    open("/traces/t1", {
      getTrace: () => ({
        trace: {
          ...finishedTrace,
          steps: [{ id: "s1", component: "kube-scheduler", function: "schedulePod", time: { seconds: 110n } }],
          accesses: [{ id: "n1", component: "pod-network", time: { seconds: 120n } }],
          result: { finishedAt: { seconds: 160n }, unrelated: ["n1"] },
          repetitions: [],
        },
      }),
    });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(steps)).toEqual(["1. kube-scheduler schedulePod"]);
    expect(screen.getByText("送信したデータに関係しない処理 1 件を隠しています。")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "関係しない処理も出す" }));
    const access = await within(screen.getByRole("list", { name: "ステップ" })).findByRole("listitem", {
      name: /^Service へのアクセス/,
    });
    expect(access.style.opacity).toBe("0.55");
  });
});

describe("TracePage snapshots", () => {
  const timed: MessageInitShape<typeof TraceSchema> = {
    ...finishedTrace,
    steps: [
      { id: "s1", component: "kube-apiserver", function: "createHandler", time: { seconds: 110n } },
      { id: "s2", component: "kube-scheduler", function: "schedulePod", time: { seconds: 130n } },
    ],
    snapshots: [{ id: "snap1", takenAt: { seconds: 120n } }],
    result: { finishedAt: { seconds: 160n } },
    repetitions: [],
  };

  // #1015: 並びの中の位置ではなく、URL の ID と同じ番号で呼ぶ。
  it("calls each step by the number of its ID, and says why the numbers are not in order", async () => {
    const steps = [
      { id: "s2", component: "kube-apiserver", function: "OptimisticPut", time: { seconds: 1n } },
      { id: "s4", component: "etcd", function: "put", time: { seconds: 2n } },
      { id: "s1", component: "kube-apiserver", function: "parseEvent", time: { seconds: 3n } },
    ];
    const { router } = open("/traces/t1", { getTrace: () => ({ trace: { id: "t1", steps, result: {} } }) });
    const list = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(list)).toEqual(["2. kube-apiserver OptimisticPut", "4. etcd put", "1. kube-apiserver parseEvent"]);
    expect(screen.getByText(/番号は記録に届いた順に付けたものなので、並びの順とは違うことがあります/)).toBeTruthy();
    fireEvent.click(within(within(list).getByLabelText("ステップ 4")).getByRole("link"));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/steps/s4"));
    expect((await screen.findByLabelText("ステップの概要")).textContent).toContain("4. ");
  });

  it("shows a snapshot mark between the steps at the time it was taken, linking to the snapshot", async () => {
    const { router } = open("/traces/t1", { getTrace: () => ({ trace: timed }) });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    expect(stepTexts(steps)).toEqual([
      "1. kube-apiserver createHandler",
      "スナップショット snap1",
      "2. kube-scheduler schedulePod",
    ]);
    // 記録が終わったトレースでは、取るボタンを出さない。
    expect(screen.queryByRole("button", { name: "スナップショットを取る" })).toBeNull();
    fireEvent.click(within(steps).getByRole("link", { name: "snap1" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/snapshots"));
    expect(router.state.location.hash).toBe("#snapshot-snap1");
  });

  it("takes a snapshot while recording and gets the trace again to show its mark", async () => {
    let marks: { id: string; takenAt: { seconds: bigint } }[] = [];
    open(
      "/traces/t1",
      {
        getTrace: () => ({ trace: { ...timed, snapshots: marks, result: undefined } }),
        getRecording: () => ({ recording: true, traceId: "t1" }),
      },
      {
        takeSnapshot: () => {
          marks = [{ id: "snap2", takenAt: { seconds: 140n } }];
          return { snapshot: { id: "snap2", paused: { nanos: 50_000_000 } }, traceId: "t1" };
        },
      },
    );
    fireEvent.click(await screen.findByRole("button", { name: "スナップショットを取る" }));
    const result = await screen.findByLabelText("スナップショットの結果");
    expect(result.textContent).toContain("止めた時間: 50 ミリ秒");
    expect(within(result).getByRole("link", { name: "スナップショットの一覧で見る" }).getAttribute("href")).toBe(
      "/snapshots#snapshot-snap2",
    );
    const steps = screen.getByRole("list", { name: "ステップ" });
    await vi.waitFor(() => expect(stepTexts(steps).at(-1)).toBe("スナップショット snap2"));
  });
});

describe("TracePage overhead", () => {
  const ms = (n: number) => ({ seconds: BigInt(Math.trunc(n / 1000)), nanos: (n % 1000) * 1_000_000 });

  it("shows the summary of a measured trace, telling the two ranges apart", async () => {
    open("/traces/t1", {
      getTrace: () => ({
        trace: {
          ...finishedTrace,
          result: {
            finishedAt: { seconds: 160n },
            overhead: {
              withTracing: ms(1500),
              withoutTracing: ms(1200),
              runs: Array.from({ length: 6 }, () => ({ withTracing: ms(1500), withoutTracing: ms(1200) })),
            },
          },
          overheadSummary: {
            median: ms(300),
            q1: ms(250),
            q3: ms(400),
            medianLow: ms(200),
            medianHigh: ms(450),
            hasMedianRange: true,
          },
        },
      }),
    });
    const region = await screen.findByRole("region", { name: "追跡のオーバーヘッド" });
    const terms = within(region)
      .getAllByRole("term")
      .map((t) => t.textContent);
    const values = within(region)
      .getAllByRole("definition")
      .map((d) => d.textContent);
    expect(Object.fromEntries(terms.map((t, i) => [t, values[i]]))).toEqual({
      送った回数: "それぞれ 6 回",
      時間の差の中央値: "+300 ミリ秒",
      "差の中央値の95%信頼区間": "+200 ミリ秒 〜 +450 ミリ秒",
      "差の四分位範囲（25%〜75%）": "+250 ミリ秒 〜 +400 ミリ秒",
      追跡したときの時間の中央値: "1.50 秒",
      追跡しないときの時間の中央値: "1.20 秒",
    });
  });

  it("shows nothing for a trace that was not measured", async () => {
    open("/traces/t1", { getTrace: () => ({ trace: finishedTrace }) });
    await screen.findByRole("list", { name: "ステップ" });
    expect(screen.queryByRole("region", { name: "追跡のオーバーヘッド" })).toBeNull();
  });
});
