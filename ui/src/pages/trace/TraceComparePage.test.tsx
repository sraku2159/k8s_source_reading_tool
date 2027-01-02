import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { Operation, type StepSchema } from "../../gen/trace/v1/trace_pb";
import type { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

function open(url: string, traces: FakeServices["traces"]) {
  return renderAt(routes, url, createFakeTransport({ traces }));
}

const kcm = "kube-controller-manager";
const scheduler = "kube-scheduler";

const deployment = (replicas: number) => ({
  gvk: { group: "apps", version: "v1", kind: "Deployment" },
  namespace: "default",
  name: `web-${replicas}`,
  operation: Operation.CREATE,
});

/**
 * replicas だけを変えた Deployment の送信のトレース（要件の受入条件の例）。Pod の作成と binding が replicas の数だけ
 * あり、controller の sync の繰り返しの回数と、workqueue で同じキーをまとめる処理（touch）が通るかは、変更が届く
 * タイミングで変わる。
 */
function deploymentTrace(
  id: string,
  replicas: number,
  syncs: number,
  started: bigint,
  touches = 0,
): MessageInitShape<typeof TraceSchema> {
  const steps: MessageInitShape<typeof StepSchema>[] = [
    { component: "kube-apiserver", kind: "apiserver-etcd-write", function: "OptimisticPut" },
    { component: "etcd", kind: "etcd-write", function: "put" },
    { component: kcm, kind: "workqueue-add", function: "Add" },
    ...Array.from({ length: touches }, () => ({ component: kcm, kind: "workqueue-touch", function: "Add" })),
    ...Array.from({ length: syncs }, () => ({ component: kcm, kind: "controller-sync", function: "syncDeployment" })),
    { component: kcm, kind: "replicaset-create", function: "getNewReplicaSet" },
    ...Array.from({ length: replicas }, () => ({ component: kcm, kind: "pod-create", function: "createPods" })),
    ...Array.from({ length: replicas }, () => ({
      component: scheduler,
      kind: "scheduler-binder-bind",
      function: "Bind",
    })),
    // 関連付けられなかった処理（比べない）。
    { component: "etcd", kind: "etcd-compact", function: "compact" },
  ].map((s, i) => ({ ...s, id: `s${i + 1}` }));
  return {
    id,
    header: { object: deployment(replicas), startedAt: { seconds: started } },
    steps,
    result: { uncorrelated: [`s${steps.length}`], finishedAt: { seconds: started + 10n } },
  };
}

const traces: Record<string, MessageInitShape<typeof TraceSchema>> = {
  r2: deploymentTrace("r2", 2, 2, 100n),
  r3: deploymentTrace("r3", 3, 4, 200n),
  r3again: deploymentTrace("r3again", 3, 1, 300n),
  r3touch: deploymentTrace("r3touch", 3, 4, 400n, 1),
};

const getTrace: NonNullable<FakeServices["traces"]>["getTrace"] = (req) => {
  const trace = traces[req.id];
  if (!trace) {
    throw new ConnectError(`trace ${req.id} not found`, Code.NotFound);
  }
  return { trace };
};

/** 表の行ごとのセルの文。 */
const rowsOf = (table: HTMLElement) =>
  within(table)
    .getAllByRole("row")
    .slice(1)
    .map((tr) =>
      within(tr)
        .getAllByRole("cell")
        .map((td) => td.textContent),
    );

describe("TraceComparePage", () => {
  it("shows which steps differ between two Deployments that differ only in replicas", async () => {
    open("/traces/compare?a=r2&b=r3", { getTrace });
    const result = await screen.findByLabelText("比べた結果");
    expect(result.textContent).toBe("数が違うステップの種類が 2 個あります。");

    // 種類ごとの数は、最初は違う行だけを出す。
    expect(rowsOf(screen.getByRole("table", { name: "ステップの種類ごとの数" }))).toEqual([
      [kcm, "pod-create", "2", "3", "数が違う"],
      [scheduler, "scheduler-binder-bind", "2", "3", "数が違う"],
    ]);
    fireEvent.click(screen.getByRole("button", { name: "すべての行を出す（ほかに 5 行）" }));
    const counts = screen.getByRole("table", { name: "ステップの種類ごとの数" });
    expect(rowsOf(counts)).toEqual([
      ["kube-apiserver", "apiserver-etcd-write", "1", "1", "同じ"],
      ["etcd", "etcd-write", "1", "1", "同じ"],
      [kcm, "workqueue-add", "1", "1", "同じ"],
      // sync の繰り返しの回数（2 と 4）は比べない。
      [kcm, "controller-sync（1回以上あるかだけを比べる）", "2", "4", "同じ"],
      [kcm, "replicaset-create", "1", "1", "同じ"],
      [kcm, "pod-create", "2", "3", "数が違う"],
      [scheduler, "scheduler-binder-bind", "2", "3", "数が違う"],
    ]);
    expect(
      screen.getByText(
        /関係しない処理、関連付けられなかった処理、ほかの書き込みと重なって etcd が断った書き込み（A 1 件、B 1 件）は比べません/,
      ),
    ).toBeTruthy();

    // 違うステップだけを、A と B を横に並べて出す。
    const differing = screen.getByRole("region", { name: "違うステップ" });
    const pods = within(differing).getByRole("table", { name: `${kcm} pod-create` });
    expect(within(pods).getByText(/A 2 件、B 3 件（数が違う）/)).toBeTruthy();
    expect(rowsOf(pods)).toEqual([
      ["7. createPods", "9. createPods"],
      ["8. createPods", "10. createPods"],
      ["—", "11. createPods"],
    ]);
    expect(within(differing).getByRole("table", { name: `${scheduler} scheduler-binder-bind` })).toBeTruthy();
    expect(within(differing).queryByRole("table", { name: `${kcm} controller-sync` })).toBeNull();

    // ステップを押すと、そのトレースのステップのページを開ける。
    expect(within(pods).getByRole("link", { name: "11. createPods" }).getAttribute("href")).toBe(
      "/traces/r3/steps/s11",
    );
    // 比べた2つのトレースを開ける。
    const headers = screen.getByRole("table", { name: "比べたトレース" });
    // 時刻のセルは手元の時間帯で変わるので除く。
    const sides = within(headers)
      .getAllByRole("row")
      .map((tr) =>
        within(tr)
          .getAllByRole("cell")
          .map((td) => td.textContent),
      );
    expect(sides.map(([id, object, , state]) => [id, object, state])).toEqual([
      ["r2", "apps/v1 Deployment default/web-2 の作成", "完了"],
      ["r3", "apps/v1 Deployment default/web-3 の作成", "完了"],
    ]);
  });

  it("says the shape is the same when only the repetitions differ", async () => {
    open("/traces/compare?a=r3&b=r3again", { getTrace });
    expect((await screen.findByLabelText("比べた結果")).textContent).toBe("ステップの種類ごとの数がすべて同じです。");
    expect(screen.queryByRole("region", { name: "違うステップ" })).toBeNull();
  });

  it("shows the workqueue touch on one side but does not count it as a difference (#501)", async () => {
    open("/traces/compare?a=r3&b=r3touch", { getTrace });
    expect((await screen.findByLabelText("比べた結果")).textContent).toBe("ステップの種類ごとの数がすべて同じです。");
    // 違う行がないので、表は出さず、押すと全部の行を出す。
    expect(screen.queryByRole("table", { name: "ステップの種類ごとの数" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /^すべての行を出す/ }));
    const counts = screen.getByRole("table", { name: "ステップの種類ごとの数" });
    expect(rowsOf(counts)).toContainEqual([
      kcm,
      "workqueue-touch（タイミングで変わるので比べない）",
      "0",
      "1",
      "比べない",
    ]);
    expect(screen.queryByRole("region", { name: "違うステップ" })).toBeNull();
  });

  it("asks to choose two traces when the URL does not name them", async () => {
    open("/traces/compare?a=r2", { getTrace });
    await act(async () => {});
    expect(screen.getByText(/比べるトレースを2つ、/)).toBeTruthy();
    expect(screen.getByRole("link", { name: "トレースの一覧" }).getAttribute("href")).toBe("/traces");
  });

  it("shows which trace could not be read", async () => {
    open("/traces/compare?a=r2&b=missing", { getTrace });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "トレース B: トレースの取得に失敗しました。トレースが見つかりません。すでに消えているかもしれません。元のエラーを見る[not_found] trace missing not found",
    );
  });
});

describe("the compare route", () => {
  it("is chosen over a trace whose ID is the path segment", async () => {
    const { router } = open("/traces/compare?a=r2&b=r3", { getTrace });
    await screen.findByLabelText("比べた結果");
    expect(router.state.matches.map((m) => m.route.id)).toEqual(["root", "traces", "trace-compare"]);
    const current = screen.getByRole("navigation", { name: "ゴール" }).querySelector('[aria-current="page"]');
    expect(current?.textContent).toBe("2つのトレースを比べる");
  });

  it("leaves the other trace IDs to the trace page", async () => {
    const { router } = open("/traces/compare-1", { getTrace });
    await act(async () => {});
    expect(router.state.matches.map((m) => m.route.id)).toEqual(["root", "traces", "trace"]);
  });
});

describe("choosing two traces in the list", () => {
  it("opens the comparison of the two chosen traces, the earlier one as A", async () => {
    const summaries = ["r3again", "r3", "r2"].map((id) => {
      const t = traces[id];
      return { id, object: t?.header?.object, startedAt: t?.header?.startedAt, finished: true };
    });
    const { router } = open("/traces", { listTraces: () => ({ traces: summaries }), getTrace });
    const list = await screen.findByRole("list", { name: "トレース" });
    const boxes = within(list).getAllByRole("checkbox");
    expect(screen.getByText(/2つ選ぶと、並べて比べられます/)).toBeTruthy();
    expect(screen.queryByRole("group", { name: "選んだトレースの操作" })).toBeNull();

    fireEvent.click(boxes[0] as HTMLElement); // r3again（新しい）
    fireEvent.click(boxes[2] as HTMLElement); // r2（古い）
    // 3つ選ぶと比べられず、比べられるのは2つのときだけと分かる。
    fireEvent.click(boxes[1] as HTMLElement);
    const actions = screen.getByRole("group", { name: "選んだトレースの操作" });
    expect(within(actions).getByText("3 件のトレースを選んでいます")).toBeTruthy();
    expect(within(actions).queryByRole("link", { name: "選んだ2つを比較する" })).toBeNull();
    expect(
      within(actions).getByRole<HTMLButtonElement>("button", { name: "ちょうど2つ選ぶと比較できます" }).disabled,
    ).toBe(true);

    // 1つ外して2つにすると、比べられる。
    fireEvent.click(boxes[1] as HTMLElement);
    const link = within(actions).getByRole("link", { name: "選んだ2つを比較する" });
    expect(link.getAttribute("href")).toBe("/traces/compare?a=r2&b=r3again");
    fireEvent.click(link);
    expect((await screen.findByLabelText("比べた結果")).textContent).toMatch(/^数が違うステップの種類が/);
    expect(router.state.location.pathname).toBe("/traces/compare");
  });
});
