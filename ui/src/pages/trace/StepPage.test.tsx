import type { MessageInitShape } from "@bufbuild/protobuf";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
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
    { id: "s5", component: "etcd", lost: 2n },
  ],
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
    uncorrelated: ["s4", "s5"],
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
    expect(screen.getByRole("heading", { name: "ステップ s3" })).toBeTruthy();
    expect(
      within(screen.getByRole("region", { name: "関連付け" })).getByLabelText("前のステップ ステップ 2"),
    ).toBeTruthy();
    // ステップのページはトレースを取り直さず、親のトレースのページが読んだものを使う。
    expect(getTrace).toHaveBeenCalledTimes(1);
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
      "▸ 標準ライブラリと vendor の関数 1 個（標準ライブラリ 1）",
      "workqueue.(*Typed[...]).Get staging/src/k8s.io/client-go/util/workqueue/queue.go:200",
      "▸ 標準ライブラリと vendor の関数 2 個（標準ライブラリ 1、vendor 1）",
      "deployment.(*DeploymentController).syncDeployment pkg/controller/deployment/deployment_controller.go:590",
    ]);
    expect(screen.queryByText("sync.(*Once).Do")).toBeNull();

    const middle = within(list).getByRole("button", { name: /関数 2 個/ });
    expect(middle.getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(middle);
    expect(middle.getAttribute("aria-expanded")).toBe("true");
    expect(texts(within(list).getByRole("list", { name: "折りたたんだ関数" }))).toEqual([
      "sync.(*Once).Do /usr/local/go/src/sync/once.go:50",
      "v2.(*loggingT).output vendor/k8s.io/klog/v2/klog.go:10",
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

  it("says when the step was not correlated, has no stack, or is not in the trace", async () => {
    const { router } = open("/traces/t1/steps/s4", { getTrace: () => ({ trace }) });
    const links = await screen.findByRole("region", { name: "関連付け" });
    expect(links.textContent).toContain("このステップは、ほかのステップと関連付けられませんでした。");
    expect(screen.getByRole("region", { name: "関数の流れ" }).textContent).toContain("スタックがありません。");

    await act(() => router.navigate("/traces/t1/steps/s5"));
    expect(screen.getByRole("region", { name: "関数の流れ" }).textContent).toContain(
      "追跡の方式が捨てたイベントのステップには、スタックがありません。",
    );

    await act(() => router.navigate("/traces/t1/steps/nope"));
    expect(screen.getByRole("region", { name: "ステップ" }).textContent).toContain(
      "このトレースに、ステップ nope はありません。",
    );
  });

  it("shows a step that arrives while recording, and waits for the links until the trace is finished", async () => {
    const { feed } = open("/traces/t1/steps/s9", {
      getTrace: () => ({ trace: { id: "t1", steps: [{ id: "s1", component: "kube-apiserver" }] } }),
    });
    expect(await screen.findByText("このトレースに、ステップ s9 はありません。")).toBeTruthy();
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
    expect((await screen.findByLabelText("ステップの概要")).textContent).toBe("2. kube-scheduler schedulePod");
    expect(screen.getByRole("region", { name: "関連付け" }).textContent).toContain(
      "関連付けは、記録が完了したときに決まります。",
    );
    expect(screen.getByRole("button", { name: /標準ライブラリ 1/ })).toBeTruthy();
  });

  it("shows nothing of the step while the trace is failing to load (the trace page shows why)", async () => {
    open("/traces/t1/steps/s1", { getTrace: () => ({}) });
    expect(await screen.findByRole("alert")).toBeTruthy();
    const page = screen.getByRole("region", { name: "ステップ" });
    expect(page.textContent).toBe("ステップ s1");
  });
});
