import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ObservedPoint } from "../../gen/common/v1/common_pb";
import type { StepValuesSchema } from "../../gen/trace/v1/trace_pb";
import type { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

function open(url: string, traces: FakeServices["traces"]) {
  const feed = createEventFeed();
  const { router } = renderAt(routes, url, createFakeTransport({ traces, watchEvents: feed.watchEvents }));
  return { feed, router };
}

const syncStack = [
  // 先頭が観測した関数で、後ろほど呼び出し元。
  {
    function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
    file: "pkg/controller/deployment/deployment_controller.go",
    line: 590n,
  },
  { function: "k8s.io/klog/v2.(*loggingT).output", file: "vendor/k8s.io/klog/v2/klog.go", line: 10n },
  { function: "sync.(*Once).Do", file: "/usr/local/go/src/sync/once.go", line: 50n },
  {
    function: "k8s.io/client-go/util/workqueue.(*Typed[...]).Get",
    file: "staging/src/k8s.io/client-go/util/workqueue/queue.go",
    line: 200n,
  },
  { function: "runtime.goexit", file: "/usr/local/go/src/runtime/asm_arm64.s", line: 1223n },
];

const trace: MessageInitShape<typeof TraceSchema> = {
  id: "t1",
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    {
      id: "s2",
      component: "etcd",
      function: "Txn",
      goroutine: 42n,
      keys: [{ kind: "etcd-key-revision", value: "/registry/deployments/default/web@12" }],
      stack: [
        {
          function: "go.etcd.io/etcd/server/v3/etcdserver.(*EtcdServer).Txn",
          file: "server/etcdserver/v3_server.go",
          line: 120n,
        },
      ],
    },
    { id: "s3", component: "kube-controller-manager", function: "syncDeployment", stack: syncStack },
    { id: "s4", component: "kube-scheduler", function: "schedulePod" },
  ],
  losses: [{ id: "s5", component: "etcd", count: 2n }],
  result: {
    links: [
      {
        from: "s1",
        to: "s2",
        rule: "etcd-key-revision",
        basis: [{ kind: "etcd-key-revision", value: "/registry/deployments/default/web@12" }],
      },
      {
        from: "s2",
        to: "s3",
        rule: "resource-version",
        basis: [
          { kind: "resourceVersion", value: "12" },
          { kind: "audit-id", value: "a-1" },
        ],
      },
    ],
    uncorrelated: ["s4"],
    finishedAt: { seconds: 160n },
  },
};

const texts = (el: HTMLElement) =>
  within(el)
    .getAllByRole("listitem")
    .map((li) => li.textContent);

describe("StepPage", () => {
  it("shows the links of the step with the kind and value of each basis, and opens the linked step", async () => {
    const getTrace = vi.fn(() => ({ trace }));
    const { router } = open("/traces/t1/steps/s2", { getTrace });
    const page = await screen.findByRole("region", { name: "ステップ" });
    expect(within(page).getByLabelText("ステップの概要").textContent).toBe("2. etcd Txn ・ goroutine 42");
    expect(texts(within(page).getByRole("list", { name: "このステップのキー" }))).toEqual([
      "etcd のキー: /registry/deployments/default/web",
      "revision: 12",
    ]);

    const links = within(page).getByRole("region", { name: "関連付け" });
    const before = within(links).getByLabelText("前のステップ ステップ 1");
    expect(before.textContent).toContain(
      "前のステップ: ステップ 1 kube-apiserver createHandler（ルール etcd-key-revision）",
    );
    expect(texts(within(before).getByRole("list", { name: "根拠" }))).toEqual([
      "etcd のキー: /registry/deployments/default/web",
      "revision: 12",
    ]);
    const after = within(links).getByLabelText("次のステップ ステップ 3");
    expect(after.textContent).toContain("次のステップ: ステップ 3 kube-controller-manager syncDeployment");
    expect(texts(within(after).getByRole("list", { name: "根拠" }))).toEqual(["resourceVersion: 12", "Audit-ID: a-1"]);

    fireEvent.click(within(after).getByRole("link", { name: "ステップ 3" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/steps/s3"));
    expect(screen.getByRole("heading", { name: "ID s3 のステップ" })).toBeTruthy();
    expect(
      within(screen.getByRole("region", { name: "関連付け" })).getByLabelText("前のステップ ステップ 2"),
    ).toBeTruthy();
    // ステップのページはトレースを取り直さず、親のトレースのページが読んだものを使う。
    expect(getTrace).toHaveBeenCalledTimes(1);
  });

  it("shows the values extracted at the step with what they mean, and says when none are recorded", async () => {
    const scheduled: MessageInitShape<typeof TraceSchema> = {
      id: "t1",
      steps: [
        {
          id: "s1",
          component: "kube-scheduler",
          extracted: { attempts: "2", name: "web-1", note: "", resourceVersion: "9" },
        },
        { id: "s2", component: "kube-scheduler" },
      ],
      result: { finishedAt: { seconds: 160n } },
    };
    const { router } = open("/traces/t1/steps/s1", { getTrace: () => ({ trace: scheduled }) });
    const section = () => screen.findByRole("region", { name: "取り出した値" });
    expect(texts(await section())).toEqual([
      "スケジューリングの試行回数（attempts）: 2 この Pod のスケジューリングは 2 回目です。回数には、このステップの試行も入ります。",
      "名前（name）: web-1",
      "resourceVersion: 9",
      "note: 空の文字列か、読めなかった値です",
    ]);
    await act(() => router.navigate("/traces/t1/steps/s2"));
    await screen.findByRole("heading", { name: "ID s2 のステップ" });
    expect((await section()).textContent).toContain("このステップには、取り出した値が記録されていません。");
  });

  it("shows a Service access at the other end of a link as an access, without a link to open", async () => {
    const getTrace = vi.fn(() => ({
      trace: {
        id: "t1",
        steps: [{ id: "s1", component: "kube-apiserver", function: "createHandler" }],
        accesses: [
          {
            id: "a1",
            component: "pod-network",
            flow: {
              protocol: "tcp",
              original: { srcIp: "10.244.0.5", srcPort: 40000, dstIp: "10.96.0.100", dstPort: 80 },
              reply: { srcIp: "10.244.0.9", srcPort: 8080, dstIp: "10.244.0.5", dstPort: 40000 },
            },
          },
        ],
        result: {
          links: [{ from: "s1", to: "a1", rule: "pod-endpoint", basis: [{ kind: "pod-ip", value: "10.244.0.9" }] }],
          finishedAt: { seconds: 160n },
        },
      },
    }));
    open("/traces/t1/steps/s1", { getTrace });
    const links = await screen.findByRole("region", { name: "関連付け" });
    const access = within(links).getByLabelText("次のアクセス tcp 10.96.0.100:80 → 10.244.0.9:8080");
    expect(access.textContent).toContain(
      "次のアクセス: tcp 10.96.0.100:80 → 10.244.0.9:8080 送り元 10.244.0.5:40000（pod-network で観測、ルール pod-endpoint）",
    );
    expect(within(access).queryByRole("link")).toBeNull();
    expect(within(access).getByRole("list", { name: "根拠" })).toBeTruthy();
    expect(links.textContent).not.toContain("トレースにないステップ");
  });

  it("marks the open step in the list of steps of the trace", async () => {
    const { router } = open("/traces/t1/steps/s2", { getTrace: () => ({ trace }) });
    const steps = await screen.findByRole("list", { name: "ステップ" });
    const background = (order: number) =>
      within(steps).getByRole("listitem", { name: `ステップ ${order}` }).style.background;
    expect(background(2)).toContain("--mantine-color-accent-light");
    expect(background(1)).toBe("");
    await act(() => router.navigate("/traces/t1/steps/s3"));
    expect(background(3)).toContain("--mantine-color-accent-light");
    expect(background(2)).toBe("");
  });

  it("shows the main functions of the flow and opens and closes the folded stdlib and vendor functions", async () => {
    open("/traces/t1/steps/s3", { getTrace: () => ({ trace }) });
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    const list = within(flow).getByRole("list", { name: "呼び出し元から順の関数" });
    const rows = () =>
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent);
    expect(rows()).toEqual([
      "標準ライブラリと vendor の関数 1 個（標準ライブラリ 1）",
      "workqueue.(*Typed[...]).Get staging/src/k8s.io/client-go/util/workqueue/queue.go:200 ソース 詳しく記録する",
      "標準ライブラリと vendor の関数 2 個（標準ライブラリ 1、vendor 1）",
      "deployment.(*DeploymentController).syncDeployment pkg/controller/deployment/deployment_controller.go:590 ソース 詳しく記録する",
    ]);
    expect(screen.queryByText("sync.(*Once).Do")).toBeNull();
    // 関数の行は「関数 名前」で探せる（ui/scenarios はこの名前で関数の行を探す）。
    expect(
      within(list)
        .getAllByRole("listitem", { name: /^関数 / })
        .map((li) => li.getAttribute("aria-label")),
    ).toEqual(["関数 workqueue.(*Typed[...]).Get", "関数 deployment.(*DeploymentController).syncDeployment"]);

    const middle = within(list).getByRole("button", { name: /関数 2 個/ });
    expect(middle.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(middle);
    expect(middle.getAttribute("aria-expanded")).toBe("true");
    expect(texts(within(list).getByRole("list", { name: "折りたたんだ関数" }))).toEqual([
      "sync.(*Once).Do /usr/local/go/src/sync/once.go:50 ソース 詳しく記録する",
      "v2.(*loggingT).output vendor/k8s.io/klog/v2/klog.go:10 ソース 詳しく記録する",
    ]);
    // ほかの折りたたみは閉じたまま。
    expect(
      within(list)
        .getByRole("button", { name: /関数 1 個/ })
        .getAttribute("aria-expanded"),
    ).toBe("false");

    fireEvent.click(middle);
    expect(middle.getAttribute("aria-expanded")).toBe("false");
    expect(within(list).queryByRole("list", { name: "折りたたんだ関数" })).toBeNull();
  });

  it("links each frame to the detailed functions page with its component and function", async () => {
    const { router } = open("/traces/t1/steps/s3", { getTrace: () => ({ trace }) });
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    const link = within(flow).getByRole("link", {
      name: "deployment.(*DeploymentController).syncDeployment を詳しく記録する",
    });
    const url = new URL(link.getAttribute("href") ?? "", "http://localhost");
    expect(url.pathname).toBe("/detailed-functions");
    expect(url.searchParams.get("component")).toBe("kube-controller-manager");
    expect(url.searchParams.get("function")).toBe(
      "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
    );
    fireEvent.click(link);
    expect(await screen.findByRole("heading", { name: "詳しく記録する関数" })).toBeTruthy();
    expect(router.state.location.pathname).toBe("/detailed-functions");
  });

  it("opens the source of a frame from the step's component and the frame's file and line", async () => {
    const opened: { component: string; file: string; line: bigint; traceId: string }[] = [];
    const feed = createEventFeed();
    renderAt(
      routes,
      "/traces/t1/steps/s3",
      createFakeTransport({
        traces: { getTrace: () => ({ trace }) },
        watchEvents: feed.watchEvents,
        sources: {
          openSource: (req) => {
            opened.push({ component: req.component, file: req.file, line: req.line, traceId: req.traceId });
            return { component: req.component, path: req.file, line: req.line, content: "package deployment\n" };
          },
        },
      }),
    );
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    const toggle = within(flow).getByRole("button", {
      name: "deployment.(*DeploymentController).syncDeployment のソースコード",
    });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(toggle);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(await within(flow).findByText(/pkg\/controller\/deployment\/deployment_controller\.go:/)).toBeTruthy();
    expect(opened).toEqual([
      {
        component: "kube-controller-manager",
        file: "pkg/controller/deployment/deployment_controller.go",
        line: syncStack[0]?.line,
        traceId: "t1",
      },
    ]);
  });

  it("explains the colored line of an opened source until another position is opened", async () => {
    open("/traces/t1/steps/s3", {
      getTrace: () => ({ trace }),
      getStepValues: () => ({ values: { frames: [{ point: ObservedPoint.LINE }] } }),
    });
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    expect(screen.queryByRole("note", { name: "色の付いた行が表すもの" })).toBeNull();
    fireEvent.click(
      within(flow).getByRole("button", { name: "deployment.(*DeploymentController).syncDeployment のソースコード" }),
    );
    expect((await within(flow).findByRole("note", { name: "色の付いた行が表すもの" })).textContent).toMatch(
      /^関数の途中の行に来たところを記録しました。/,
    );
  });

  it("says when the step was not correlated, has no stack, or is not in the trace", async () => {
    const { router } = open("/traces/t1/steps/s4", { getTrace: () => ({ trace }) });
    const links = await screen.findByRole("region", { name: "関連付け" });
    expect(links.textContent).toContain("このステップは、ほかのステップと関連付けられませんでした。");
    expect(screen.getByRole("region", { name: "関数の流れ" }).textContent).toContain("スタックがありません。");

    // 取りこぼしたイベントの数はステップではない。
    await act(() => router.navigate("/traces/t1/steps/s5"));
    expect(screen.getByRole("region", { name: "ステップ" }).textContent).toContain(
      "このトレースに、ID s5 のステップはありません。",
    );

    await act(() => router.navigate("/traces/t1/steps/nope"));
    expect(screen.getByRole("region", { name: "ステップ" }).textContent).toContain(
      "このトレースに、ID nope のステップはありません。",
    );
  });

  it("opens the arguments and locals of a frame, with concrete types, unread content and unreadable values", async () => {
    // syncStack と同じ順（先頭が syncDeployment、後ろほど呼び出し元）。
    const values: MessageInitShape<typeof StepValuesSchema> = {
      frames: [
        {
          args: [
            {
              name: "obj",
              type: "interface {}",
              concreteType: "*apps.Deployment",
              text: "0xc000",
              children: [
                { name: "Name", type: "string", text: '"web"' },
                {
                  name: "Spec",
                  type: "apps.DeploymentSpec",
                  children: [{ name: "Replicas", type: "int32", text: "3" }],
                },
              ],
            },
          ],
          locals: [{ name: "err", type: "error", unreadable: "optimized away" }],
        },
        {},
        {},
        { locals: [{ name: "item", type: "*string", text: "0xc100", ref: "0xc100" }] },
        {},
      ],
    };
    const getStepValues = vi.fn(() => ({ values }));
    open("/traces/t1/steps/s3", { getTrace: () => ({ trace }), getStepValues });
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    const sync = await within(flow).findByRole("button", {
      name: "deployment.(*DeploymentController).syncDeployment の引数とローカル変数",
    });
    expect(getStepValues).toHaveBeenCalledWith(
      expect.objectContaining({ traceId: "t1", stepId: "s3" }),
      expect.anything(),
    );
    // 値のないフレーム（折りたたまれた標準ライブラリなど）には、切り替えを出さない。
    expect(within(flow).getAllByRole("button", { name: /の引数とローカル変数$/ })).toHaveLength(2);

    expect(sync.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(sync);
    expect(sync.getAttribute("aria-expanded")).toBe("true");
    const args = within(flow).getByRole("list", { name: "引数" });
    expect(within(args).getByLabelText("obj").textContent).toBe("obj interface {}(*apps.Deployment) → {Name, Spec}");
    expect(within(flow).getByLabelText("err").textContent).toBe("err error 読めません");

    fireEvent.click(within(args).getByRole("button", { name: "obj を開く" }));
    const objContent = within(args).getByRole("list", { name: "obj の中身" });
    expect(within(objContent).getByLabelText("Name").textContent).toBe('Name string "web"');
    fireEvent.click(within(objContent).getByRole("button", { name: "Spec を開く" }));
    expect(within(objContent).getByLabelText("Replicas").textContent).toBe("Replicas int32 3");

    fireEvent.click(within(flow).getByRole("button", { name: "workqueue.(*Typed[...]).Get の引数とローカル変数" }));
    // 記録したときに中身を読まなかった値は薄く出し、押すと理由を出す（記録した値は、あとから開けない）。
    expect(within(flow).getByLabelText("item").textContent).toBe("item *string → 0xc100");
    expect(within(flow).queryByRole("button", { name: "item を開く" })).toBeNull();
    fireEvent.click(within(flow).getByRole("button", { name: "item *string → 0xc100" }));
    expect(within(flow).getByRole("note", { name: "item の説明" }).textContent).toContain(
      "記録したときには中身を読んでいません。スナップショットかブレークポイントで開けます。",
    );
  });

  it("says when the step has no recorded values or the values could not be loaded", async () => {
    const { router } = open("/traces/t1/steps/s3", {
      getTrace: () => ({ trace }),
      getStepValues: (req) => {
        throw req.stepId === "s3"
          ? new ConnectError("no values", Code.NotFound)
          : new ConnectError("disk", Code.Internal);
      },
    });
    const flow = await screen.findByRole("region", { name: "関数の流れ" });
    expect(await within(flow).findByText("このステップには、引数とローカル変数が記録されていません。")).toBeTruthy();
    expect(within(flow).queryByRole("button", { name: /の引数とローカル変数$/ })).toBeNull();

    await act(() => router.navigate("/traces/t1/steps/s2"));
    expect((await screen.findByRole("alert")).textContent).toBe(
      "変数の取得に失敗しました。原因は「元のエラーを見る」で確かめてください。元のエラーを見る[internal] disk",
    );
  });

  it("shows a step that arrives while recording, and waits for the links until the trace is finished", async () => {
    const getStepValues = vi.fn(() => ({}));
    const { feed } = open("/traces/t1/steps/s9", {
      getTrace: () => ({ trace: { id: "t1", steps: [{ id: "s1", component: "kube-apiserver" }] } }),
      getStepValues,
    });
    expect(await screen.findByText("このトレースに、ID s9 のステップはありません。")).toBeTruthy();
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() =>
      feed.push("trace-step", {
        traceId: "t1",
        step: {
          id: "s9",
          component: "kube-scheduler",
          function: "schedulePod",
          stack: [{ function: "runtime.goexit" }],
        },
      }),
    );
    expect((await screen.findByLabelText("ステップの概要")).textContent).toBe("9. kube-scheduler schedulePod");
    expect(screen.getByRole("region", { name: "関連付け" }).textContent).toContain(
      "関連付けは、記録が完了したときに決まります。",
    );
    expect(screen.getByRole("button", { name: /標準ライブラリ 1/ })).toBeTruthy();
    // 値は、記録が完了してトレースが保存されてから読む。
    expect(screen.getByText("引数とローカル変数は、記録が完了してから見られます。")).toBeTruthy();
    expect(getStepValues).not.toHaveBeenCalled();
  });

  it("shows nothing of the step while the trace is failing to load (the trace page shows why)", async () => {
    open("/traces/t1/steps/s1", { getTrace: () => ({}) });
    expect(await screen.findByRole("alert")).toBeTruthy();
    const page = screen.getByRole("region", { name: "ステップ" });
    expect(page.textContent).toBe("ID s1 のステップ");
  });
});
