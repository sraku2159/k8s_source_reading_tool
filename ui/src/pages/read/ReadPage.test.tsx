import type { MessageInitShape } from "@bufbuild/protobuf";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { StepValuesSchema } from "../../gen/trace/v1/trace_pb";
import type { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

// jsdom で Monaco は動かないので、真ん中のソースのエディタをフェイクのエディタに替える。
vi.mock("./MonacoSourceView", async () => ({ default: (await import("../../testing/FakeSourceView")).FakeSourceView }));

afterEach(cleanup);

const trace: MessageInitShape<typeof TraceSchema> = {
  id: "t1",
  steps: [
    { id: "s1", component: "kube-apiserver", function: "createHandler" },
    {
      id: "s2",
      component: "kube-controller-manager",
      function: "syncDeployment",
      stack: [
        {
          function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
          file: "pkg/controller/deployment/deployment_controller.go",
          line: 590n,
        },
        { function: "runtime.goexit", file: "/usr/local/go/src/runtime/asm_arm64.s", line: 1223n },
      ],
    },
    { id: "s3", component: "kube-scheduler", function: "schedulePod" },
  ],
  result: {
    links: [{ from: "s1", to: "s2", rule: "resource-version", basis: [{ kind: "resourceVersion", value: "12" }] }],
    finishedAt: { seconds: 160n },
  },
};

const values: MessageInitShape<typeof StepValuesSchema> = {
  frames: [{ args: [{ name: "key", type: "string", text: '"default/web"' }] }, {}],
};

function open(url: string, services: FakeServices = {}) {
  const opened: { component: string; file: string; line: bigint }[] = [];
  const feed = createEventFeed();
  const getStepValues = vi.fn(() => ({ values }));
  const { router } = renderAt(
    routes,
    url,
    createFakeTransport({
      traces: { getTrace: () => ({ trace }), getStepValues },
      sources: {
        openSource: (req) => {
          opened.push({ component: req.component, file: req.file, line: req.line });
          return { component: req.component, path: req.file, line: req.line, content: "package deployment\n" };
        },
      },
      watchEvents: feed.watchEvents,
      ...services,
    }),
  );
  return { router, opened, getStepValues, feed };
}

describe("ReadPage", () => {
  it("shows the source of the top frame in the middle with the goal of the step", async () => {
    const { opened } = open("/traces/t1/read/s2");
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    expect(within(center).getByLabelText("ステップの概要").textContent).toBe(
      "2 / 3 件目 kube-controller-manager syncDeployment",
    );
    expect(await within(center).findByText("pkg/controller/deployment/deployment_controller.go:590")).toBeTruthy();
    const editor = await within(center).findByRole("list", {
      name: "pkg/controller/deployment/deployment_controller.go のソース",
    });
    expect(within(editor).getByRole("listitem", { name: "1 行目" }).textContent).toBe("package deployment");
    expect(within(center).getByRole("switch", { name: "長い行を折り返す" })).toBeTruthy();
    expect(opened).toEqual([
      { component: "kube-controller-manager", file: "pkg/controller/deployment/deployment_controller.go", line: 590n },
    ]);
    const goal = screen.getByRole("navigation", { name: "ゴール" }).querySelector('[aria-current="page"]');
    expect(goal?.textContent).toBe("ID s2 のステップを読む");
    expect(within(center).getByRole("link", { name: "トレースの中で開く" }).getAttribute("href")).toBe(
      "/traces/t1/steps/s2",
    );
  });

  it("opens the source the trace was recorded with, and says when the last build is another one", async () => {
    const asked: string[] = [];
    const find = vi.fn(() => ({ links: [] }));
    open("/traces/t1/read/s2", {
      sources: {
        openSource: (req) => {
          asked.push(`open ${req.traceId}`);
          return {
            component: req.component,
            path: req.file,
            line: 1n,
            content: "package deployment\n",
            commit: "0123456789abcdef",
            traceSource: {
              match: "different",
              ref: "v1.36.0",
              currentRef: "v1.34.0",
              currentCommit: "fedcba9876543210",
            },
          };
        },
        getSourceTokens: (req) => {
          asked.push(`tokens ${req.traceId}`);
          return {};
        },
        getLineInfo: (req) => {
          asked.push(`line ${req.traceId}`);
          return {};
        },
        findDefinition: find,
      },
    });
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    expect(
      await within(center).findByText(/このトレースを記録したときのソース（v1\.36\.0、コミット 0123456789ab）/),
    ).toBeTruthy();
    // ブレークポイントを最後のビルドの行に置くため、最後のビルドのソース（トレースの ID なし）も読む。
    await waitFor(() => expect(asked.toSorted()).toEqual(["line t1", "open ", "open t1", "tokens t1"]));
    expect(within(center).getByRole<HTMLInputElement>("switch", { name: "ソースを書き換える" }).disabled).toBe(true);
    expect(within(center).getByText(/最後のビルドと違うソースなので、ここでは書き換えられません/)).toBeTruthy();
    expect(within(center).getByText(/同じ行か確かめてください/)).toBeTruthy();
  });

  it("says why the colors are missing and how to restore them when the source of the trace was removed", async () => {
    const getSourceTokens = vi.fn(() => ({}));
    open("/traces/t1/read/s2", {
      sources: {
        openSource: (req) => ({
          component: req.component,
          path: req.file,
          line: 1n,
          content: "package deployment\n",
          commit: "0123456789abcdef",
          traceSource: { match: "different", ref: "v1.36.0", navigation: "removed" },
        }),
        getSourceTokens,
      },
    });
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    expect(
      await within(center).findByText(/^定義、実装、呼び出し元の検索と、.*で起動し直すと、ソースを取り出し直して/),
    ).toBeTruthy();
    expect(within(center).getByText(/変数や関数の色分けを出せません/)).toBeTruthy();
    expect(getSourceTokens).not.toHaveBeenCalled();
  });

  it("shows the goal of the trace and the subgoal whose steps hold the step, and follows the moves", async () => {
    const { router } = open("/traces/t1/read/s2", {
      goals: {
        listGoals: () => ({
          goals: [
            {
              id: "g1",
              title: "Pod を増やすのはだれか",
              traces: ["t1"],
              subgoals: [
                { title: "済んだもの", done: true },
                { title: "手で足したもの" },
                { title: "kube-apiserver → kube-controller-manager", steps: { trace: "t1", from: "s2", to: "s2" } },
              ],
            },
          ],
        }),
      },
    });
    const bar = await screen.findByRole("navigation", { name: "ゴール" });
    const link = await within(bar).findByRole("link", { name: "開いているゴール" });
    expect(link.textContent).toBe(
      "ゴール: Pod を増やすのはだれか / サブゴール: kube-apiserver → kube-controller-manager",
    );
    expect(link.getAttribute("href")).toBe("/goals/g1");
    // 範囲に入らないステップでは、済みでない最初のサブゴールにする。
    await act(() => router.navigate("/traces/t1/read/s3"));
    await waitFor(() =>
      expect(within(bar).getByRole("link", { name: "開いているゴール" }).textContent).toBe(
        "ゴール: Pod を増やすのはだれか / サブゴール: 手で足したもの",
      ),
    );
  });

  it("shows no saved goal for a trace that no goal holds", async () => {
    open("/traces/t1/read/s2", {
      goals: { listGoals: () => ({ goals: [{ id: "g1", title: "別", traces: ["t9"] }] }) },
    });
    await screen.findByRole("region", { name: "今のステップのソース" });
    expect(
      within(screen.getByRole("navigation", { name: "ゴール" })).queryByRole("link", { name: "開いているゴール" }),
    ).toBeNull();
  });

  it("stays full screen while moving through the steps, except at a step without a source", async () => {
    const withSource = (id: string) => ({
      id,
      component: "kube-controller-manager",
      function: "syncDeployment",
      stack: [{ function: "f", file: `pkg/${id}.go`, line: 1n }],
    });
    open("/traces/t1/read/s1", {
      traces: {
        getTrace: () => ({ trace: { ...trace, steps: [withSource("s1"), withSource("s2"), { id: "s3" }] } }),
        getStepValues: () => ({ values }),
      },
    });
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    const filled = () => screen.getByRole("region", { name: "今のステップのソース" }).hasAttribute("data-kd-expanded");
    await within(center).findByText("pkg/s1.go:1");
    fireEvent.click(within(center).getByRole("button", { name: "画面いっぱいに広げる" }));
    expect(filled()).toBe(true);
    fireEvent.keyDown(document.documentElement, { key: "j", code: "KeyJ" });
    await screen.findByText("pkg/s2.go:1");
    expect(filled()).toBe(true);
    // 3件目にはソースがなく、元の大きさに戻すボタンも出ないので、広げない。
    fireEvent.keyDown(document.documentElement, { key: "j", code: "KeyJ" });
    await waitFor(() => expect(screen.queryByText("pkg/s2.go:1")).toBeNull());
    expect(filled()).toBe(false);
    // ソースのあるステップに戻っても、押さなければ広げない。
    fireEvent.keyDown(document.documentElement, { key: "k", code: "KeyK" });
    await screen.findByText("pkg/s2.go:1");
    expect(filled()).toBe(false);
  });

  it("has a resizable side panel whose variables tab shows the arguments and locals of the top frame", async () => {
    const { getStepValues } = open("/traces/t1/read/s2");
    const handle = await screen.findByRole("separator", { name: "横のパネルの幅を変える" });
    expect(handle.getAttribute("aria-orientation")).toBe("vertical");
    expect(screen.getByRole("tab", { name: "変数" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("tab", { name: "値" })).toBeNull();
    const frame = await screen.findByRole("region", { name: "スタックと変数" });
    const args = await within(frame).findByRole("list", { name: "引数" });
    expect(within(args).getByLabelText("key").textContent).toBe('key string "default/web"');
    expect(within(frame).queryByRole("list", { name: "ローカル変数" })).toBeNull();
    expect(getStepValues).toHaveBeenCalledWith(
      expect.objectContaining({ traceId: "t1", stepId: "s2" }),
      expect.anything(),
    );
  });

  it("shows the Service accesses between the step and its neighbors in the steps tab", async () => {
    const timed: MessageInitShape<typeof TraceSchema> = {
      ...trace,
      steps: [
        { id: "s1", component: "kube-apiserver", function: "createHandler", time: { seconds: 10n } },
        { id: "s2", component: "kube-controller-manager", function: "syncDeployment", time: { seconds: 20n } },
        { id: "s3", component: "kube-scheduler", function: "schedulePod", time: { seconds: 30n } },
      ],
      accesses: [
        {
          id: "n1",
          component: "pod-network",
          time: { seconds: 15n },
          flow: {
            protocol: "tcp",
            hook: "local-out",
            original: { srcIp: "10.244.0.5", srcPort: 40000, dstIp: "10.96.0.100", dstPort: 80 },
            reply: { srcIp: "10.244.0.9", srcPort: 8080, dstIp: "10.244.0.5", dstPort: 40000 },
          },
        },
        { id: "n2", component: "pod-network", time: { seconds: 40n } },
      ],
    };
    open("/traces/t1/read/s2?panel=steps", {
      traces: { getTrace: () => ({ trace: timed }), getStepValues: () => ({ values }) },
    });
    const neighbors = await screen.findByRole("region", { name: "処理の流れの順" });
    const before = within(neighbors).getByLabelText("このステップの前のアクセス");
    expect(before.textContent?.replace(/\d\d:\d\d:\d\d\.\d{3}/, "")).toBe(
      "このステップの前のアクセス:  tcp 10.96.0.100:80 → 10.244.0.9:8080 送り元 10.244.0.5:40000（pod-network で観測）",
    );
    expect(within(neighbors).queryByLabelText("このステップの後のアクセス")).toBeNull();
  });

  it("shows the previous and next steps and the links in the steps tab, and keeps the tab in the URL", async () => {
    const { router } = open("/traces/t1/read/s2");
    fireEvent.click(await screen.findByRole("tab", { name: "前後のステップ" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=steps"));

    const neighbors = screen.getByRole("region", { name: "処理の流れの順" });
    const previous = within(neighbors).getByLabelText("処理の流れの順で前のステップ");
    expect(previous.textContent).toBe("前へ: ステップ 1 kube-apiserver createHandler");
    const next = within(neighbors).getByLabelText("処理の流れの順で次のステップ");
    expect(within(next).getByRole("link", { name: "ステップ 3" }).getAttribute("href")).toBe(
      "/traces/t1/read/s3?panel=steps",
    );
    const links = screen.getByRole("region", { name: "関連付け" });
    expect(within(links).getByLabelText("前のステップ ステップ 1").textContent).toContain("resourceVersion: 12");

    fireEvent.click(within(next).getByRole("link", { name: "ステップ 3" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s3"));
    expect(screen.getByRole("tab", { name: "前後のステップ" }).getAttribute("aria-selected")).toBe("true");
    expect(
      within(screen.getByRole("region", { name: "処理の流れの順" })).getByText("次のステップはありません。"),
    ).toBeTruthy();
    expect(screen.getByRole("region", { name: "今のステップのソース" }).textContent).toContain(
      "スタックがないので、ソースを出せません。",
    );

    // 戻ると、前のステップと開いていたタブに戻る。
    await act(() => router.navigate(-1));
    expect(router.state.location.pathname).toBe("/traces/t1/read/s2");
    expect(router.state.location.search).toBe("?panel=steps");
    await act(() => router.navigate(-1));
    expect(router.state.location.search).toBe("");
    expect(screen.getByRole("tab", { name: "変数" }).getAttribute("aria-selected")).toBe("true");
  });

  it("opens the variables tab from links made with the old name of the tab (panel=values)", async () => {
    const { router } = open("/traces/t1/read/s2?panel=values");
    expect((await screen.findByRole("tab", { name: "変数" })).getAttribute("aria-selected")).toBe("true");
    expect(await screen.findByRole("region", { name: "スタックと変数" })).toBeTruthy();
    fireEvent.click(screen.getByRole("tab", { name: "前後のステップ" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=steps"));
    fireEvent.click(screen.getByRole("tab", { name: "変数" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=variables"));
  });

  it("opens the tab named in the URL and says when the step is not in the trace", async () => {
    const { router } = open("/traces/t1/read/s1?panel=steps");
    expect((await screen.findByRole("tab", { name: "前後のステップ" })).getAttribute("aria-selected")).toBe("true");
    await act(() => router.navigate("/traces/t1/read/nope"));
    expect(await screen.findByText("このトレースに、ID nope のステップはありません。")).toBeTruthy();
  });

  describe("definition tab", () => {
    const definitionSources = {
      findDefinition: (req: { position?: { path: string } }) => ({
        links: [
          req.position?.path === "pkg/controller/utils.go"
            ? { position: { path: "pkg/apis/types.go", line: 12n, column: 6n } }
            : { position: { path: "pkg/controller/utils.go", line: 60n, column: 6n } },
        ],
      }),
      findImplementations: () => ({
        links: [
          { position: { path: "pkg/controller/a.go", line: 10n, column: 1n } },
          { position: { path: "pkg/controller/b.go", line: 20n, column: 1n } },
        ],
      }),
    };

    /** フェイクの openSource の上に、定義と実装を探すフェイクの RPC を足して開く。 */
    function openWithDefinitions(url: string) {
      const opened: { file: string; line: bigint }[] = [];
      const result = open(url, {
        sources: {
          openSource: (req) => {
            opened.push({ file: req.file, line: req.line });
            return { component: req.component, path: req.file, line: req.line, content: "package deployment\n" };
          },
          ...definitionSources,
        },
      });
      return { ...result, opened };
    }

    const center = () => screen.getByRole("region", { name: "今のステップのソース" });
    const definition = () => screen.getByRole("region", { name: "定義のソース" });
    const defQuery = (path: string, line: number) =>
      new URLSearchParams({ def: `kube-controller-manager:${path}:${line}` }).get("def");

    it("says how to open a definition while nothing is open", async () => {
      open("/traces/t1/read/s2?panel=definition");
      expect((await screen.findByRole("tab", { name: "定義" })).getAttribute("aria-selected")).toBe("true");
      expect(screen.getByText(/「定義へ」を押すと、その定義をここに開きます。/)).toBeTruthy();
      expect(screen.queryByRole("region", { name: "定義のソース" })).toBeNull();
    });

    it("opens the definition from 「定義へ」 in the tab and keeps the source in the middle", async () => {
      const { router } = openWithDefinitions("/traces/t1/read/s2");
      const line = await within(await screen.findByRole("region", { name: "今のステップのソース" })).findByRole(
        "listitem",
        { name: "1 行目" },
      );
      fireEvent.click(within(line).getByRole("button", { name: "deployment" }));
      fireEvent.click(within(center()).getByRole("button", { name: "定義へ" }));

      await vi.waitFor(() =>
        expect(screen.getByRole("tab", { name: "定義" }).getAttribute("aria-selected")).toBe("true"),
      );
      expect(await within(definition()).findByText("pkg/controller/utils.go:60")).toBeTruthy();
      const editor = within(definition()).getByRole("list", { name: "pkg/controller/utils.go のソース" });
      expect(editor).toBeTruthy();
      expect(router.state.location.search).toContain("panel=definition");
      expect(new URLSearchParams(router.state.location.search).get("def")).toBe(
        defQuery("pkg/controller/utils.go", 60),
      );

      // 真ん中のソースは、今のステップの行のまま。
      expect(within(center()).getByText("pkg/controller/deployment/deployment_controller.go:590")).toBeTruthy();
      expect(within(center()).queryByRole("button", { name: "前の位置に戻る" })).toBeNull();
      expect(within(definition()).getByRole("button", { name: "定義の前へ" })).toHaveProperty("disabled", true);
      expect(within(definition()).getByRole("button", { name: "定義の次へ" })).toHaveProperty("disabled", true);
    });

    it("leaves the full screen to show the definition it opens beside the source", async () => {
      openWithDefinitions("/traces/t1/read/s2");
      const line = await within(await screen.findByRole("region", { name: "今のステップのソース" })).findByRole(
        "listitem",
        { name: "1 行目" },
      );
      fireEvent.click(within(center()).getByRole("button", { name: "画面いっぱいに広げる" }));
      expect(center().hasAttribute("data-kd-expanded")).toBe(true);
      expect(
        within(center()).getByText(/元の大きさに戻して、横のパネルの「定義」タブに定義を開きます。$/),
      ).toBeTruthy();

      fireEvent.click(within(line).getByRole("button", { name: "deployment" }), { metaKey: true });
      await within(await screen.findByRole("region", { name: "定義のソース" })).findByText(
        "pkg/controller/utils.go:60",
      );
      expect(center().hasAttribute("data-kd-expanded")).toBe(false);

      // 定義のソースも広げられ、「真ん中で開く」と元の大きさに戻る。
      fireEvent.click(await within(definition()).findByRole("button", { name: "画面いっぱいに広げる" }));
      expect(definition().hasAttribute("data-kd-expanded")).toBe(true);
      fireEvent.click(within(definition()).getByRole("button", { name: "真ん中で開く" }));
      expect(definition().hasAttribute("data-kd-expanded")).toBe(false);
      await within(center()).findByText("pkg/controller/utils.go:60");
    });

    it("opens the next definition in the tab on a Cmd or Ctrl click and goes back and forward", async () => {
      const { router } = openWithDefinitions("/traces/t1/read/s2");
      const line = await within(await screen.findByRole("region", { name: "今のステップのソース" })).findByRole(
        "listitem",
        { name: "1 行目" },
      );
      fireEvent.click(within(line).getByRole("button", { name: "deployment" }), { metaKey: true });
      await within(await screen.findByRole("region", { name: "定義のソース" })).findByText(
        "pkg/controller/utils.go:60",
      );

      const inTab = await within(definition()).findByRole("listitem", { name: "1 行目" });
      fireEvent.click(within(inTab).getByRole("button", { name: "deployment" }), { ctrlKey: true });
      await within(definition()).findByText("pkg/apis/types.go:12");
      expect(new URLSearchParams(router.state.location.search).get("def")).toBe(defQuery("pkg/apis/types.go", 12));

      fireEvent.click(within(definition()).getByRole("button", { name: "定義の前へ" }));
      await within(definition()).findByText("pkg/controller/utils.go:60");
      expect(new URLSearchParams(router.state.location.search).get("def")).toBe(
        defQuery("pkg/controller/utils.go", 60),
      );
      fireEvent.click(within(definition()).getByRole("button", { name: "定義の次へ" }));
      await within(definition()).findByText("pkg/apis/types.go:12");

      // ブラウザで戻ると、タブの中の前の定義に戻り、最初まで戻ると何も開いていない状態になる。
      await act(() => router.navigate(-1));
      await within(definition()).findByText("pkg/controller/utils.go:60");
      expect(within(definition()).getByRole("button", { name: "定義の次へ" })).toHaveProperty("disabled", false);
      await act(() => router.navigate(-3));
      expect(router.state.location.search).toBe("");
      fireEvent.click(screen.getByRole("tab", { name: "定義" }));
      expect(await screen.findByText(/その定義をここに開きます。/)).toBeTruthy();
      expect(within(center()).getByText("pkg/controller/deployment/deployment_controller.go:590")).toBeTruthy();
    });

    it("opens an implementation from the list in the tab", async () => {
      openWithDefinitions("/traces/t1/read/s2");
      const line = await within(await screen.findByRole("region", { name: "今のステップのソース" })).findByRole(
        "listitem",
        { name: "1 行目" },
      );
      fireEvent.click(within(line).getByRole("button", { name: "package" }));
      fireEvent.click(within(center()).getByRole("button", { name: "実装の一覧" }));
      const list = await within(center()).findByRole("list", { name: "package の実装" });
      fireEvent.click(within(list).getByRole("button", { name: "pkg/controller/b.go:20" }));
      expect(
        await within(await screen.findByRole("region", { name: "定義のソース" })).findByText("pkg/controller/b.go:20"),
      ).toBeTruthy();
    });

    it("moves the definition to the middle and goes back to the step's line", async () => {
      const { opened } = openWithDefinitions(
        `/traces/t1/read/s2?panel=definition&def=${encodeURIComponent("kube-controller-manager:pkg/controller/utils.go:60")}`,
      );
      // URL から開き直す。
      const side = await screen.findByRole("region", { name: "定義のソース" });
      await within(side).findByText("pkg/controller/utils.go:60");
      fireEvent.click(within(side).getByRole("button", { name: "真ん中で開く" }));

      await within(center()).findByText("pkg/controller/utils.go:60");
      expect(opened).toContainEqual({ file: "pkg/controller/utils.go", line: 60n });
      fireEvent.click(within(center()).getByRole("button", { name: "前の位置に戻る" }));
      await within(center()).findByText("pkg/controller/deployment/deployment_controller.go:590");
      expect(within(center()).queryByRole("button", { name: "前の位置に戻る" })).toBeNull();
      // 定義のタブは、そのまま残る。
      expect(within(definition()).getByText("pkg/controller/utils.go:60")).toBeTruthy();

      // 真ん中が定義に移っているあいだは、「変数」タブで関数のコードを表示中とは言わず、関数から元の位置に戻せる。
      fireEvent.click(within(definition()).getByRole("button", { name: "真ん中で開く" }));
      await within(center()).findByText("pkg/controller/utils.go:60");
      fireEvent.click(screen.getByRole("tab", { name: "変数" }));
      fireEvent.click(await screen.findByRole("button", { name: "この関数のコードを表示する" }));
      await within(center()).findByText("pkg/controller/deployment/deployment_controller.go:590");
      expect(screen.getByText("この関数のコードを表示しています。")).toBeTruthy();
    });

    it("cannot move a definition of another component to the middle", async () => {
      open(`/traces/t1/read/s2?panel=definition&def=${encodeURIComponent("etcd:server/etcdserver/server.go:10")}`);
      const side = await screen.findByRole("region", { name: "定義のソース" });
      await within(side).findByText("server/etcdserver/server.go:10");
      expect(within(side).getByRole("button", { name: "真ん中で開く" })).toHaveProperty("disabled", true);
      expect(within(side).getByText(/真ん中では開けません。/)).toBeTruthy();
    });

    it("ignores a malformed definition in the URL", async () => {
      open("/traces/t1/read/s2?panel=definition&def=nope");
      expect(await screen.findByText(/その定義をここに開きます。/)).toBeTruthy();
    });
  });

  it("uses the probes of the component of the step and the breakpoints and the snapshots of the whole cluster from the side tabs", async () => {
    const listed: string[] = [];
    const { router } = open("/traces/t1/read/s2", {
      probes: {
        listProbes: (req) => {
          listed.push(req.component);
          return { probes: [{ definition: { id: "sync-deployment" } }] };
        },
      },
      breakpoints: {
        listBreakpoints: () => ({
          breakpoints: [
            {
              id: "b1",
              component: "kube-scheduler",
              location: { function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOne" },
            },
          ],
        }),
      },
      snapshots: { listSnapshots: () => ({ snapshots: [{ id: "snap1", takenAt: { seconds: 100n } }] }) },
    });
    fireEvent.click(await screen.findByRole("tab", { name: "観測する箇所" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=probes"));
    const probes = await screen.findByRole("list", { name: "観測する箇所の一覧" });
    expect(within(probes).getByLabelText("sync-deployment")).toBeTruthy();
    expect(listed).toContain("kube-controller-manager");
    expect(screen.getByRole("form", { name: "観測する箇所を足す" })).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "ブレークポイント" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=breakpoints"));
    expect(screen.getByRole("button", { name: "ブレークポイントを置く" })).toBeTruthy();
    const placed = await screen.findByRole("list", { name: "置いたブレークポイント" });
    expect(within(placed).getByLabelText("ブレークポイント b1").textContent).toContain("kube-scheduler");
    // 真ん中のソースはそのまま。
    expect(screen.getByRole("region", { name: "今のステップのソース" })).toBeTruthy();

    fireEvent.click(screen.getByRole("tab", { name: "スナップショット" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=snapshots"));
    const snapshots = await screen.findByRole("list", { name: "スナップショット" });
    expect(within(snapshots).getByLabelText("スナップショット snap1")).toBeTruthy();
  });

  it("moves out to the caller frame and back in, showing its source and variables and keeping the frame in the URL", async () => {
    const { router, opened } = open("/traces/t1/read/s2");
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    const stack = within(center).getByRole("group", { name: "スタック" });
    expect(within(stack).getByLabelText("開いているフレーム").textContent).toBe(
      "フレーム 1 / 2 deployment.(*DeploymentController).syncDeployment",
    );
    expect(within(stack).getByRole("button", { name: "中へ入る" })).toHaveProperty("disabled", true);
    expect(await screen.findByText('"default/web"')).toBeTruthy();

    fireEvent.click(within(stack).getByRole("button", { name: "外へ出る" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?frame=1"));
    expect(within(stack).getByLabelText("開いているフレーム").textContent).toBe("フレーム 2 / 2 runtime.goexit");
    expect(within(stack).getByRole("button", { name: "外へ出る" })).toHaveProperty("disabled", true);
    expect(await within(center).findByText("/usr/local/go/src/runtime/asm_arm64.s:1223")).toBeTruthy();
    expect(opened.at(-1)).toEqual({
      component: "kube-controller-manager",
      file: "/usr/local/go/src/runtime/asm_arm64.s",
      line: 1223n,
    });
    const variables = screen.getByRole("region", { name: "スタックと変数" });
    expect(
      within(variables).getByRole("button", { name: "runtime.goexit（変数なし）" }).getAttribute("aria-expanded"),
    ).toBe("true");
    expect(variables.textContent).toContain("この関数には、出せる引数とローカル変数がありません。");

    // 操作の一覧からも中へ入れる。
    fireEvent.click(screen.getByRole("button", { name: "操作の一覧を開く" }));
    const list = await screen.findByRole("listbox", { name: "操作" });
    expect(within(list).queryByRole("option", { name: "外へ出る（呼び出し元のフレームを開く）" })).toBeNull();
    fireEvent.click(within(list).getByRole("option", { name: "中へ入る（呼び出し先のフレームを開く）" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe(""));
    expect(await screen.findByText('"default/web"')).toBeTruthy();
  });

  it("moves to a frame chosen in the stack of the variables tab", async () => {
    const { router, opened } = open("/traces/t1/read/s2");
    const stack = await screen.findByRole("list", { name: "記録したスタック" });
    fireEvent.click(await within(stack).findByRole("button", { name: "runtime.goexit（変数なし）" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?frame=1"));
    await vi.waitFor(() => expect(opened.at(-1)?.file).toBe("/usr/local/go/src/runtime/asm_arm64.s"));
  });

  it("keeps the opened variables when the tab is left and opened again, and per step", async () => {
    const args = [{ name: "pod", type: "*v1.Pod", children: [{ name: "Name", type: "string", text: '"web"' }] }];
    const stack = [{ function: "main.run", file: "main.go", line: 1n }];
    const stacked: typeof trace = {
      ...trace,
      steps: ["s1", "s2", "s3"].map((id) => ({ id, component: "kube-scheduler", function: "run", stack })),
    };
    open("/traces/t1/read/s2", {
      traces: { getTrace: () => ({ trace: stacked }), getStepValues: () => ({ values: { frames: [{ args }, {}] } }) },
    });
    fireEvent.click(await screen.findByRole("button", { name: "pod を開く" }));
    fireEvent.click(screen.getByRole("tab", { name: "前後のステップ" }));
    fireEvent.click(await screen.findByRole("tab", { name: "変数" }));
    expect(await screen.findByRole("list", { name: "pod の中身" })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "次のステップ" }));
    await screen.findByText("3 / 3 件目");
    expect((await screen.findByRole("button", { name: "pod を開く" })).getAttribute("aria-expanded")).toBe("false");
    fireEvent.click(screen.getByRole("button", { name: "前のステップ" }));
    expect(await screen.findByRole("list", { name: "pod の中身" })).toBeTruthy();
  });

  describe("止まったところのコード", () => {
    const scheduleOne = {
      function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOne",
      file: "pkg/scheduler/schedule_one.go",
      line: 66n,
    };
    const run = {
      function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).Run",
      file: "pkg/scheduler/scheduler.go",
      line: 9n,
    };
    const openStopped = async () => {
      let stops = [{ component: "kube-scheduler", goroutine: 42n, time: { seconds: 1700000000n } }];
      let reads = 0;
      const page = open("/traces/t1/read/s2?panel=breakpoints", {
        breakpoints: {
          listBreakpoints: () => ({
            breakpoints: [],
            stops,
          }),
          // 値の参照は、スタックを読むたびに新しくなる（internal/adapter/delve の Stack）。
          getBreakpointStack: () => ({
            frames: [scheduleOne, run],
            values: [{ args: [{ name: "pod", type: "*v1.Pod", text: "0xc100", ref: `r${++reads}` }] }, {}],
          }),
          loadBreakpointValue: () => ({
            value: { type: "*v1.Pod", children: [{ name: "Name", type: "string", text: '"web"' }] },
          }),
          continueBreakpoint: () => {
            stops = [];
            return {};
          },
        },
      });
      const stack = await screen.findByRole("list", { name: "kube-scheduler のスタック" });
      return { ...page, stack };
    };
    const stepSource = () => screen.queryByRole("region", { name: "今のステップのソース" });
    const stopSource = () => screen.queryByRole("region", { name: "止まったところのソース" });

    it("stays on the step until a function of the stop is chosen, then shows its code and what it is", async () => {
      const { stack, opened } = await openStopped();
      expect(within(stack).getByLabelText("pod")).toBeTruthy();
      expect([stepSource() !== null, stopSource()]).toEqual([true, null]);

      fireEvent.click(within(stack).getByRole("button", { name: "この関数のコードを表示する" }));
      const shown = within(await screen.findByRole("region", { name: "止まったところのソース" }));
      expect(shown.getByLabelText("表示しているコード").textContent).toMatch(
        /^kube-scheduler が \S+ に止まったときのスタックの scheduler\.\(\*Scheduler\)\.scheduleOne を表示しています$/,
      );
      expect(stepSource()).toBeNull();
      expect(within(stack).getByText("この関数のコードを表示しています。")).toBeTruthy();
      await vi.waitFor(() => expect(opened.at(-1)).toMatchObject({ component: "kube-scheduler", line: 66n }));

      fireEvent.click(within(stack).getByRole("button", { name: /Run（変数なし）$/ }));
      await vi.waitFor(() => expect(opened.at(-1)).toMatchObject({ file: "pkg/scheduler/scheduler.go", line: 9n }));
    });

    it("keeps the content read later when the tab is left and the stack is read again", async () => {
      const { stack } = await openStopped();
      fireEvent.click(within(stack).getByRole("button", { name: "pod を開く" }));
      await screen.findByRole("list", { name: "pod の中身" });
      fireEvent.click(screen.getByRole("tab", { name: "変数" }));
      await vi.waitFor(() => expect(screen.queryByRole("list", { name: "kube-scheduler のスタック" })).toBeNull());
      fireEvent.click(screen.getByRole("tab", { name: "ブレークポイント" }));
      expect(await screen.findByRole("list", { name: "pod の中身" })).toBeTruthy();
    });

    it("moves the focus to the row of the function when its code is shown", async () => {
      const { stack } = await openStopped();
      fireEvent.click(within(stack).getByRole("button", { name: "この関数のコードを表示する" }));
      expect(document.activeElement).toBe(
        within(stack).getByRole("button", { name: /scheduleOne の引数とローカル変数$/ }),
      );
    });

    it("goes back to the same editor of the step, keeping what was typed there", async () => {
      const { stack } = await openStopped();
      const before = within(stepSource()!).getByRole("list", { name: /のソース$/ });
      fireEvent.click(within(stack).getByRole("button", { name: "この関数のコードを表示する" }));
      fireEvent.click(await screen.findByRole("button", { name: "ステップのコードに戻る" }));
      const center = stepSource()!;
      expect(stopSource()).toBeNull();
      expect(within(center).getByRole("list", { name: /のソース$/ })).toBe(before);
      expect(document.activeElement).toBe(center);
      expect(within(stack).getByRole("button", { name: "この関数のコードを表示する" })).toBeTruthy();
    });

    it("goes back to the step when the component is resumed or another step is opened", async () => {
      const { stack } = await openStopped();
      const show = within(stack).getByRole("button", { name: "この関数のコードを表示する" });
      fireEvent.click(show);
      fireEvent.keyDown(document.body, { key: "k" });
      await vi.waitFor(() => expect(stopSource()).toBeNull());

      fireEvent.click(await screen.findByRole("button", { name: "この関数のコードを表示する" }));
      await screen.findByRole("region", { name: "止まったところのソース" });
      fireEvent.click(screen.getByRole("button", { name: "続ける" }));
      await vi.waitFor(() => expect(stopSource()).toBeNull());
      expect(stepSource()).toBeTruthy();
    });

    it("goes back to the step when the component is resumed on another page", async () => {
      const { stack, feed } = await openStopped();
      fireEvent.click(within(stack).getByRole("button", { name: "この関数のコードを表示する" }));
      await screen.findByRole("region", { name: "止まったところのソース" });
      act(() => feed.push("breakpoint-continued", { component: "kube-scheduler" }));
      await vi.waitFor(() => expect(stopSource()).toBeNull());
    });

    it("goes back to the step when the component is resumed while another tab is open", async () => {
      const { stack, feed } = await openStopped();
      fireEvent.click(within(stack).getByRole("button", { name: "この関数のコードを表示する" }));
      await screen.findByRole("region", { name: "止まったところのソース" });
      fireEvent.click(screen.getByRole("tab", { name: "変数" }));
      await vi.waitFor(() => expect(screen.queryByRole("list", { name: "kube-scheduler のスタック" })).toBeNull());
      expect(stopSource()).toBeTruthy();
      act(() => feed.push("breakpoint-continued", { component: "kube-scheduler" }));
      await vi.waitFor(() => expect(stopSource()).toBeNull());
      expect(stepSource()).toBeTruthy();
    });
  });

  it("does not carry an opened reason over to the variables of another frame", async () => {
    const unreadable = (name: string) => ({ args: [{ name, type: "string", unreadable: "optimized away" }] });
    open("/traces/t1/read/s2", {
      traces: {
        getTrace: () => ({ trace }),
        getStepValues: () => ({ values: { frames: [unreadable("key"), unreadable("fn")] } }),
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "key string 読めません" }));
    expect(screen.getByRole("note", { name: "key の説明" })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "外へ出る" }));
    expect(await screen.findByRole("button", { name: "fn string 読めません" })).toBeTruthy();
    expect(screen.queryByRole("note", { name: /の説明$/ })).toBeNull();
  });

  it("opens the frame named in the URL and moves to the top frame of the next step", async () => {
    const { router } = open("/traces/t1/read/s2?frame=1&panel=steps");
    const center = await screen.findByRole("region", { name: "今のステップのソース" });
    expect(within(center).getByLabelText("開いているフレーム").textContent).toBe("フレーム 2 / 2 runtime.goexit");
    fireEvent.click(
      within(screen.getByRole("region", { name: "処理の流れの順" })).getByRole("link", { name: "ステップ 3" }),
    );
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s3"));
    expect(router.state.location.search).toBe("?panel=steps");
    // s3 はスタックがないので、フレームをたどる操作は出さない。
    expect(within(center).queryByRole("group", { name: "スタック" })).toBeNull();
  });

  it("adds the moves to the previous and next steps, the side tabs and the source sizes to the command list", async () => {
    const { router } = open("/traces/t1/read/s2?panel=steps");
    await screen.findByRole("region", { name: "今のステップのソース" });
    fireEvent.click(screen.getByRole("button", { name: "操作の一覧を開く" }));
    const list = await screen.findByRole("listbox", { name: "操作" });
    const page = within(list).getByRole("group", { name: "このページ" });
    // 名前の右にショートカットのキーを出す（読み上げない）。
    expect(
      within(page)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual([
      "処理の流れの順で前のステップに移るK",
      "処理の流れの順で次のステップに移るJ",
      "外へ出る（呼び出し元のフレームを開く）H",
      "横のパネルで「変数」を開く",
      "横のパネルで「定義」を開く",
      "横のパネルで「観測する箇所」を開く",
      "横のパネルで「ブレークポイント」を開く",
      "横のパネルで「スナップショット」を開く",
      "ソースコードを画面いっぱいに広げる",
      "ソースコードの文字を大きくする",
      "ソースコードの文字を小さくする",
    ]);
    fireEvent.click(within(page).getByRole("option", { name: "処理の流れの順で次のステップに移る" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s3"));
    // 開いていたタブのまま移る。
    expect(router.state.location.search).toBe("?panel=steps");

    // 最後のステップでは「次」がなく、開き直すとそのページの操作になる。
    fireEvent.click(screen.getByRole("button", { name: "操作の一覧を開く" }));
    const again = within(await screen.findByRole("listbox", { name: "操作" })).getByRole("group", {
      name: "このページ",
    });
    expect(within(again).queryByRole("option", { name: "処理の流れの順で次のステップに移る" })).toBeNull();
    fireEvent.click(within(again).getByRole("option", { name: "横のパネルで「変数」を開く" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=variables"));
  });

  it("moves to the previous and next steps with the buttons and the J and K keys, keeping the open tab", async () => {
    const { router } = open("/traces/t1/read/s2?panel=steps");
    const moves = await screen.findByRole("group", { name: "ステップの移動" });
    // H と L でスタックの外と中に移る。
    fireEvent.keyDown(document.documentElement, { key: "h" });
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=steps&frame=1"));
    fireEvent.keyDown(document.documentElement, { key: "l" });
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=steps"));
    fireEvent.click(within(moves).getByRole("button", { name: "次のステップ" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s3"));
    expect(router.state.location.search).toBe("?panel=steps");
    // 最後のステップでは「次のステップ」を押せない。
    await vi.waitFor(() =>
      expect(
        (
          within(screen.getByRole("group", { name: "ステップの移動" })).getByRole("button", {
            name: "次のステップ",
          }) as HTMLButtonElement
        ).disabled,
      ).toBe(true),
    );

    fireEvent.keyDown(document.documentElement, { key: "k" });
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s2"));
    fireEvent.keyDown(document.documentElement, { key: "j" });
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s3"));
  });

  it("does not move when the key is typed into an input", async () => {
    const { router } = open("/traces/t1/read/s2");
    await screen.findByRole("group", { name: "ステップの移動" });
    const input = document.createElement("input");
    document.body.appendChild(input);
    input.focus();
    fireEvent.keyDown(input, { key: "j" });
    await new Promise((r) => setTimeout(r, 20));
    expect(router.state.location.pathname).toBe("/traces/t1/read/s2");
    input.remove();
  });

  it("is reached from the step page", async () => {
    const { router } = open("/traces/t1/steps/s2");
    const step = await screen.findByRole("region", { name: "ステップ" });
    fireEvent.click(within(step).getByRole("link", { name: "読む画面で開く" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1/read/s2"));
    expect(await screen.findByRole("region", { name: "今のステップのソース" })).toBeTruthy();
  });
});
