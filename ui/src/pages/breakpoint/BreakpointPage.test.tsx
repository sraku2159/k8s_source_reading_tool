import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { domainErrorHeader } from "../../api/failure";
import type {
  Breakpoint,
  BreakpointStopped,
  LoadBreakpointValueRequest,
  SetBreakpointRequest,
} from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const handler = {
  function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).scheduleOne",
  file: "pkg/scheduler/schedule_one.go",
  line: 66n,
};
const main = { function: "main.main", file: "cmd/kube-scheduler/scheduler.go", line: 30n };

/** 置いたものと止まりを覚えるフェイクの BreakpointService。続きを実行すると止まりを消す。 */
function fakeBreakpoints(overrides: FakeServices["breakpoints"] = {}) {
  const placed: Breakpoint[] = [];
  let stops: BreakpointStopped[] = [];
  const sets: SetBreakpointRequest[] = [];
  const loads: LoadBreakpointValueRequest[] = [];
  const continued: string[] = [];
  let next = 0;
  const service: FakeServices["breakpoints"] = {
    setBreakpoint: (req) => {
      sets.push(req);
      next += 1;
      const bp = { id: `b${next}`, component: req.component, location: req.location } as Breakpoint;
      placed.push(bp);
      return { breakpoint: bp };
    },
    clearBreakpoint: (req) => {
      const i = placed.findIndex((b) => b.id === req.id);
      if (i < 0) {
        throw new ConnectError("no such breakpoint", Code.NotFound);
      }
      placed.splice(i, 1);
      return {};
    },
    listBreakpoints: () => ({ breakpoints: [...placed], stops }),
    getBreakpointStack: (req) => {
      expect(req.component).toBe("kube-scheduler");
      return {
        frames: [handler, main],
        values: [{ args: [{ name: "pod", type: "*v1.Pod", ref: "r1" }] }, {}],
      };
    },
    loadBreakpointValue: (req) => {
      loads.push(req);
      return { value: { type: "*v1.Pod", children: [{ name: "Name", type: "string", text: '"web"' }] } };
    },
    continueBreakpoint: (req) => {
      continued.push(req.component);
      stops = stops.filter((s) => s.component !== req.component);
      return {};
    },
    ...overrides,
  };
  return {
    service,
    placed,
    sets,
    loads,
    continued,
    stops: () => stops,
    setStops: (s: BreakpointStopped[]) => (stops = s),
  };
}

const cluster: FakeServices["cluster"] = {
  listComponents: () => ({ components: [{ name: "etcd" }, { name: "kube-scheduler" }] }),
};

function open(
  breakpoints: FakeServices["breakpoints"],
  feed = createEventFeed(),
  overrides: FakeServices["cluster"] = {},
) {
  renderAt(
    routes,
    "/breakpoints",
    createFakeTransport({ cluster: { ...cluster, ...overrides }, breakpoints, watchEvents: feed.watchEvents }),
  );
  return feed;
}

/** 「ブレークポイントを置く」を押してモーダルを開き、その中のフォームを返す。 */
async function openForm(): Promise<HTMLElement> {
  fireEvent.click(await screen.findByRole("button", { name: "ブレークポイントを置く" }));
  return screen.findByRole("form", { name: "ブレークポイントを置く" });
}

describe("BreakpointPage", () => {
  it("is in the navigation, so that it can be opened without a goal", async () => {
    const { router } = renderAt(routes, "/", createFakeTransport({ cluster }));
    const nav = await screen.findByRole("navigation", { name: "ページ" });
    expect(within(nav).getByRole("link", { name: "スナップショット" }).getAttribute("href")).toBe("/snapshots");
    fireEvent.click(within(nav).getByRole("link", { name: "ブレークポイント" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/breakpoints"));
  });

  it("places a breakpoint at a file and line, lists it and clears it", async () => {
    const fake = fakeBreakpoints();
    open(fake.service);
    expect(await screen.findByText("ブレークポイントはまだありません")).toBeTruthy();
    const form = await openForm();
    await within(form).findByRole("option", { name: "kube-scheduler" });
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "kube-scheduler" } });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "pkg/scheduler/schedule_one.go:66" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));

    const item = await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(item.textContent).toContain("kube-scheduler: pkg/scheduler/schedule_one.go:66");
    expect(fake.sets[0]?.component).toBe("kube-scheduler");
    expect(fake.sets[0]?.location?.line).toBe(66n);
    // 置けたらモーダルを閉じる。
    await waitFor(() => expect(screen.queryByRole("form", { name: "ブレークポイントを置く" })).toBeNull());

    fireEvent.click(within(item).getByRole("button", { name: "ブレークポイント b1 を外す" }));
    expect(await screen.findByText("ブレークポイントはまだありません")).toBeTruthy();
  });

  it("tells that a breakpoint on an observed line does not stop, and keeps it", async () => {
    const fake = fakeBreakpoints({
      setBreakpoint: (req) => {
        const bp = { id: "b1", component: req.component, location: req.location, overlaps: ["kcm-line"] } as Breakpoint;
        fake.placed.push(bp);
        return { breakpoint: bp };
      },
    });
    open(fake.service);
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "pkg/controller/deployment/sync.go:233" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    const item = await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(within(item).getByRole("note", { name: "ブレークポイント b1 の通知" }).textContent).toBe(
      "この行には観測する箇所があるので止まりません。1行ずらしてください（観測する箇所: kcm-line）",
    );
  });

  it("shows no notice for a breakpoint that does not overlap", async () => {
    const fake = fakeBreakpoints();
    open(fake.service);
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "pkg/controller/deployment/sync.go:234" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    const item = await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(within(item).queryByRole("note")).toBeNull();
  });

  it("uses the first component when none is chosen, and places by function name", async () => {
    const fake = fakeBreakpoints();
    open(fake.service);
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.main" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(fake.sets[0]?.component).toBe("etcd");
    expect(fake.sets[0]?.location?.function).toBe("main.main");
  });

  it("checks the location before sending", async () => {
    const fake = fakeBreakpoints();
    open(fake.service);
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.go:0" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    expect(screen.getByRole("alert", { name: "位置の指定のエラー" }).textContent).toBe("行は1以上にしてください");
    expect(fake.sets).toEqual([]);
  });

  it("says why placing failed", async () => {
    open(
      fakeBreakpoints({
        setBreakpoint: () => {
          throw new ConnectError(`component "etcd" is not running`, Code.FailedPrecondition);
        },
      }).service,
    );
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.main" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    const alert = await screen.findByRole("alert", { name: "操作の失敗" });
    expect(alert.textContent).toContain("ブレークポイントを置くことに失敗しました。");
    expect(alert.textContent).toContain('component "etcd" is not running');
    expect((within(form).getByRole("textbox") as HTMLInputElement).value).toBe("main.main");
  });

  it("says in Japanese why the place is not in the binary, and keeps the original message to open", async () => {
    const original =
      "set breakpoint in etcd: delve: set breakpoint at {File: Line:0 Function:main.nope}: could not find function main.nope";
    open(
      fakeBreakpoints({
        setBreakpoint: () => {
          throw new ConnectError(original, Code.NotFound, { [domainErrorHeader]: "function-not-in-binary" });
        },
      }).service,
    );
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.nope" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    const alert = await screen.findByRole("alert", { name: "操作の失敗" });
    expect(alert.textContent).toContain(
      "ブレークポイントを置くことに失敗しました。この関数が、動いているバイナリにありません。",
    );
    const detail = within(alert).getByText(`[not_found] ${original}`).closest("details");
    expect(detail?.open).toBe(false);
  });

  it("tells how to place a breakpoint in a component that is not running", async () => {
    open(
      fakeBreakpoints({
        setBreakpoint: () => {
          throw new ConnectError("etcd: component is not running", Code.FailedPrecondition, {
            [domainErrorHeader]: "component-not-running",
          });
        },
      }).service,
      undefined,
      {
        getStatus: () => ({
          components: [
            { component: "etcd", state: "building", process: "stopped" },
            // ビルドし直しているあいだは、前のプロセスが動いているので置ける。
            { component: "kube-scheduler", state: "building", process: "running" },
          ],
        }),
      },
    );
    const form = await openForm();
    // 置く前: 動いていないコンポーネントを選んだときだけ、どうなるかを出す。
    const note = await within(form).findByRole("note", { name: "動いていないコンポーネントの案内" });
    expect(note.textContent).toContain("etcd は動いていません。読んでいるゴールがあれば、「準備中」として");
    expect(within(note).getByRole("link", { name: "ゴールの一覧" }).getAttribute("href")).toBe("/goals");
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "kube-scheduler" } });
    expect(within(form).queryByRole("note")).toBeNull();
    fireEvent.change(within(form).getByRole("combobox"), { target: { value: "etcd" } });

    // 置けなかったとき: 読んでいるゴールがあれば覚えておけることを出す。
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.main" } });
    fireEvent.click(within(form).getByRole("button", { name: "置く" }));
    const alert = await screen.findByRole("alert", { name: "操作の失敗" });
    expect(alert.textContent).toBe(
      "ブレークポイントを置くことに失敗しました。コンポーネントが動いていません。ゴールのページで「このゴールで読む」を押してから置くと、「準備中」として場所を覚えておき、起動したときに置きます",
    );
  });

  it("shows a stop from the event, opens its values and continues", async () => {
    const fake = fakeBreakpoints();
    fake.placed.push({ id: "b1", component: "kube-scheduler", location: handler } as unknown as Breakpoint);
    const feed = open(fake.service);
    await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(screen.getByLabelText("止まっているコンポーネント").textContent).toBe(
      "止まっているコンポーネントはありません",
    );

    feed.push("breakpoint-stopped", {
      breakpointId: "b1",
      component: "kube-scheduler",
      goroutine: 42n,
      time: { seconds: 1700000000n, nanos: 0 },
    });
    const item = await screen.findByRole("listitem", { name: "止まっている kube-scheduler" });
    expect(item.textContent).toContain(
      "kube-scheduler が pkg/scheduler/schedule_one.go:66 で止まっています（goroutine 42、",
    );
    await within(item).findByRole("list", { name: "kube-scheduler のスタック" });
    fireEvent.click(
      within(item).getByRole("button", { name: /scheduler\.\(\*Scheduler\)\.scheduleOne の引数とローカル変数/ }),
    );
    fireEvent.click(await within(item).findByRole("button", { name: "pod を開く" }));
    expect(await within(item).findByText('"web"')).toBeTruthy();
    expect(fake.loads[0]?.ref).toBe("r1");
    expect(fake.loads[0]?.component).toBe("kube-scheduler");

    fireEvent.click(within(item).getByRole("button", { name: "続ける" }));
    await waitFor(() => expect(screen.queryByRole("listitem", { name: "止まっている kube-scheduler" })).toBeNull());
    expect(fake.continued).toEqual(["kube-scheduler"]);
  });

  it("says the stack was not read when the component moved on before reading, without a failure", async () => {
    const fake = fakeBreakpoints({ getBreakpointStack: () => ({ running: true }) });
    fake.setStops([{ breakpointId: "b1", component: "kube-scheduler", goroutine: 3n } as unknown as BreakpointStopped]);
    open(fake.service);
    const item = await screen.findByRole("listitem", { name: "止まっている kube-scheduler" });
    await waitFor(() =>
      expect(item.textContent).toContain(
        "スタックを読む前に kube-scheduler の実行が再開されたので、ここで止まったときのスタックと値は読めませんでした",
      ),
    );
    expect(within(item).queryByRole("alert")).toBeNull();
    expect(within(item).queryByRole("list", { name: "kube-scheduler のスタック" })).toBeNull();
  });

  it("shows the state of each breakpoint and follows the changed event", async () => {
    const fake = fakeBreakpoints();
    fake.placed.push({
      id: "b1",
      component: "kube-scheduler",
      location: handler,
      state: "pending",
      error: "",
      overlaps: [],
    } as unknown as Breakpoint);
    const feed = open(fake.service);
    const item = await screen.findByRole("listitem", { name: "ブレークポイント b1" });
    expect(within(item).getByLabelText("ブレークポイント b1 の状態").textContent).toBe("準備中");
    expect(within(item).getByLabelText("ブレークポイント b1 の状態の説明").textContent).toBe(
      "kube-scheduler が動いていないので、まだ置いていません。起動したときに置きます",
    );

    feed.push("breakpoint-changed", {
      id: "b1",
      component: "kube-scheduler",
      location: handler,
      state: "failed",
      error: "could not find statement",
      reason: "line-not-in-binary",
    });
    await waitFor(() => expect(within(item).getByLabelText("ブレークポイント b1 の状態").textContent).toBe("失敗"));
    expect(within(item).getByRole("note", { name: "ブレークポイント b1 の状態の説明" }).textContent).toContain(
      "置けませんでした。この行に当たるコードが、動いているバイナリにありません",
    );
    // 元の英語の文は、開いたときだけ見せる。
    const detail = within(item).getByText("could not find statement").closest("details");
    expect(detail?.open).toBe(false);

    feed.push("breakpoint-changed", { id: "b9", component: "etcd", location: main, state: "set" });
    feed.push("breakpoint-changed", { id: "b1", component: "kube-scheduler", location: handler, state: "set" });
    await waitFor(() => expect(within(item).getByLabelText("ブレークポイント b1 の状態").textContent).toBe("設定済み"));
    expect(within(item).queryByLabelText("ブレークポイント b1 の状態の説明")).toBeNull();
    expect(screen.queryByRole("listitem", { name: "ブレークポイント b9" })).toBeNull();
  });

  it("shows stops already there when opened, and drops them on the continued event", async () => {
    const fake = fakeBreakpoints();
    fake.setStops([{ breakpointId: "", component: "kube-scheduler", goroutine: 3n } as unknown as BreakpointStopped]);
    const feed = open(fake.service);
    const item = await screen.findByRole("listitem", { name: "止まっている kube-scheduler" });
    expect(item.textContent).toContain("（外したブレークポイント）");
    feed.push("breakpoint-continued", { component: "kube-scheduler" });
    await waitFor(() => expect(screen.queryByRole("listitem", { name: "止まっている kube-scheduler" })).toBeNull());
  });

  it("keeps what the events tell while the list is on its way, even when the list was made before them", async () => {
    // 続きを実行したあとの一覧の応答を、次に止まったことと状態が変わったことのイベントより後に届ける。
    const fake = fakeBreakpoints();
    const pending = {
      id: "b1",
      component: "kube-scheduler",
      location: handler,
      state: "pending",
      error: "",
      overlaps: [],
    } as unknown as Breakpoint;
    fake.setStops([{ breakpointId: "b1", component: "kube-scheduler", goroutine: 1n } as unknown as BreakpointStopped]);
    let deliver: (() => void) | undefined;
    let lists = 0;
    const feed = open({
      ...fake.service,
      listBreakpoints: async () => {
        lists += 1;
        const made = { breakpoints: [pending], stops: lists === 1 ? fake.stops() : [] };
        if (lists > 1) {
          await new Promise<void>((resolve) => (deliver = resolve));
        }
        return made;
      },
    });
    const stopped = { name: "止まっている kube-scheduler" };
    fireEvent.click(within(await screen.findByRole("listitem", stopped)).getByRole("button", { name: "続ける" }));
    await waitFor(() => expect(deliver).toBeDefined());

    feed.push("breakpoint-continued", { component: "kube-scheduler" });
    await waitFor(() => expect(screen.queryByRole("listitem", stopped)).toBeNull());
    feed.push("breakpoint-changed", { id: "b1", component: "kube-scheduler", location: handler, state: "set" });
    feed.push("breakpoint-stopped", { breakpointId: "b1", component: "kube-scheduler", goroutine: 42n });
    await screen.findByText(/（goroutine 42/);
    await act(async () => {
      deliver?.();
      await new Promise((r) => setTimeout(r, 20));
    });

    expect(screen.getByRole("listitem", stopped).textContent).toContain("goroutine 42");
    expect(screen.getByLabelText("ブレークポイント b1 の状態").textContent).toBe("設定済み");
  });
});
