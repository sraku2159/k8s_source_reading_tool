import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UnsavedProbesSchema, type GoalSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { createGoalCatalog } from "../../testing/fakeGoals";
import { renderAt } from "../../testing/routeContract";
import { readUrl } from "../read/readView";

afterEach(cleanup);

type GoalInit = MessageInitShape<typeof GoalSchema>;

const open = (goals: FakeServices["goals"], url: string, services: FakeServices = {}) =>
  renderAt(routes, url, createFakeTransport({ ...services, goals }));

describe("GoalListPage", () => {
  it("lists the goals with the subgoal progress and marks closed ones", async () => {
    const { service } = createGoalCatalog([
      { id: "g2", title: "二つ目", subgoals: [{ title: "a", done: true }], updatedAt: { seconds: 2n } },
      { id: "g1", title: "一つ目", closed: true, updatedAt: { seconds: 1n } },
    ]);
    open(service, "/goals");
    const list = await screen.findByRole("list", { name: "ゴール" });
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["二つ目", "一つ目"]);
    expect(items[0]?.textContent).toContain("サブゴール 1/1 済み");
    expect(items[1]?.textContent).toContain("閉じた");
    expect(
      within(items[0] as HTMLElement)
        .getByRole("link", { name: "二つ目" })
        .getAttribute("href"),
    ).toBe("/goals/g2");
  });

  it("says so when there are no goals", async () => {
    open(createGoalCatalog([]).service, "/goals");
    expect(await screen.findByText(/ゴールはまだありません/)).toBeTruthy();
  });

  it("creates a goal and opens it", async () => {
    const fake = createGoalCatalog([]);
    const { router } = open(fake.service, "/goals");
    const button = await screen.findByRole("button", { name: "ゴールを立てる" });
    expect((button as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByRole("textbox", { name: "知りたいこと" }), {
      target: { value: " だれが増やすか " },
    });
    fireEvent.click(button);
    await waitFor(() => expect(router.state.location.pathname).toBe("/goals/new-1"));
    expect(await screen.findByRole("heading", { name: "だれが増やすか" })).toBeTruthy();
    // 立てただけでは、ブレークポイントと観測する箇所を替えない。
    expect(fake.opened).toEqual([]);
  });

  it("offers the two ways to start, with the newest traces that are in no goal", async () => {
    const fake = createGoalCatalog([{ id: "g1", title: "一つ目", traces: ["t1"] }]);
    open(fake.service, "/goals", {
      traces: {
        listTraces: () => ({
          traces: ["t1", "t2", "t3", "t4", "t5"].map((id, i) => ({
            id,
            object: { name: id },
            startedAt: { seconds: BigInt(i) },
          })),
        }),
      },
    });
    const first = await screen.findByRole("region", { name: "知りたいことから始める" });
    expect(within(first).getAllByRole("listitem")[0]?.textContent).toContain("知りたいことを書いて、ゴールを立てる");
    const second = screen.getByRole("region", { name: "先に記録して、読みながら決める" });
    const list = await within(second).findByRole("list", { name: "まだゴールに入っていないトレース" });
    expect(
      within(list)
        .getAllByRole("link")
        .map((a) => a.getAttribute("href")),
    ).toEqual(["/traces/t5", "/traces/t4", "/traces/t3"]);
    expect(second.textContent).toContain("ほかに 1 件あります");
  });

  it("shows why the list could not be read", async () => {
    open(
      {
        listGoals: () => {
          throw new ConnectError("no store", Code.FailedPrecondition);
        },
      },
      "/goals",
    );
    expect(
      await screen.findByText(/ゴールの一覧の取得に失敗しました。ゴールを残す場所がない起動のしかたです/),
    ).toBeTruthy();
  });
});

describe("GoalPage", () => {
  const goal: GoalInit = {
    id: "g1",
    title: "Pod を増やすのはだれか",
    object: "kind: Deployment",
    note: "",
    traces: ["t1"],
    updatedAt: { seconds: 1n },
  };

  it("shows the goal without switching to it, and saves the edited fields", async () => {
    const fake = createGoalCatalog([goal]);
    open(fake.service, "/goals/g1");
    expect(await screen.findByRole("heading", { name: "Pod を増やすのはだれか" })).toBeTruthy();
    const save = screen.getByRole("button", { name: "保存する" });
    expect((save as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(screen.getByRole("textbox", { name: "結論" }), { target: { value: "controller が増やす" } });
    fireEvent.click(save);
    expect(await screen.findByText("保存しました")).toBeTruthy();
    expect(fake.updated).toHaveLength(1);
    expect(fake.updated[0]?.goal).toMatchObject({ id: "g1", conclusion: "controller が増やす", traces: ["t1"] });
    // 開いたときに読んだバージョンを添える。
    expect(fake.updated[0]?.revision).toBe("r-g1");
    expect((screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement).value).toBe("controller が増やす");
    expect(fake.opened).toEqual([]);
  });

  it("adds, renames, finishes and removes subgoals and saves them with the goal", async () => {
    const fake = createGoalCatalog([{ ...goal, subgoals: [{ title: "kube-apiserver が受け取る", done: false }] }]);
    open(fake.service, "/goals/g1");
    const fields = await screen.findByRole("group", { name: "サブゴール" });
    const save = screen.getByRole("button", { name: "保存する" });
    fireEvent.click(within(fields).getByRole("button", { name: "サブゴールを足す" }));
    // 空の文のサブゴールがあるあいだは保存できない。
    expect((save as HTMLButtonElement).disabled).toBe(true);
    fireEvent.change(within(fields).getByRole("textbox", { name: "サブゴール 2" }), {
      target: { value: " etcd に書く " },
    });
    fireEvent.click(within(fields).getByRole("checkbox", { name: "サブゴール 1 を済みにする" }));
    fireEvent.click(save);
    expect(await screen.findByText("保存しました")).toBeTruthy();
    expect(fake.updated[0]?.goal?.subgoals.map((s) => ({ title: s.title, done: s.done }))).toEqual([
      { title: "kube-apiserver が受け取る", done: true },
      { title: "etcd に書く", done: false },
    ]);

    const again = screen.getByRole("group", { name: "サブゴール" });
    fireEvent.click(within(again).getByRole("button", { name: "サブゴール 1 を消す" }));
    fireEvent.click(screen.getByRole("button", { name: "保存する" }));
    await waitFor(() => expect(fake.updated).toHaveLength(2));
    expect(fake.updated[1]?.goal?.subgoals.map((s) => s.title)).toEqual(["etcd に書く"]);
  });

  it("drafts subgoals from the newest trace of the goal, moves a range, and replaces the subgoals after asking", async () => {
    const fake = createGoalCatalog([
      { ...goal, traces: ["t1", "t2"], subgoals: [{ title: "手で書いた", done: false }] },
    ]);
    const getTrace = vi.fn(({ id }: { id: string }) => ({
      trace: {
        id,
        steps: [
          { id: "a1", component: "kube-apiserver", probe: "apiserver-etcd-write", function: "k.Put" },
          { id: "e1", component: "etcd", probe: "etcd-txn-recv", function: "e.Txn" },
          { id: "e2", component: "etcd", probe: "etcd-mvcc-put", function: "e.put" },
        ],
        result: { links: [{ from: "a1", to: "e1" }] },
      },
    }));
    open(fake.service, "/goals/g1", {
      traces: {
        listTraces: () => ({
          traces: [
            { id: "t1", object: { name: "old" }, startedAt: { seconds: 1n } },
            { id: "t2", object: { name: "new" }, startedAt: { seconds: 2n } },
            { id: "other", startedAt: { seconds: 3n } },
          ],
        }),
        getTrace,
      },
      probes: {
        listProbes: ({ component }) =>
          component === "etcd"
            ? {
                probes: [
                  { definition: { id: "etcd-txn-recv", component: "etcd", description: "etcd が Txn を受け取る。" } },
                ],
              }
            : {},
      },
    });
    const tools = await screen.findByRole("group", { name: "トレースから下書きする" });
    // ゴールに結んだトレースのうち、一番新しく送ったものを初めから選んでおく。
    const picker = await within(tools).findByRole("combobox", { name: "下書きに使うトレース" });
    expect((picker as HTMLSelectElement).value).toBe("t2");
    expect(within(picker).getAllByRole("option")).toHaveLength(2);
    fireEvent.click(within(tools).getByRole("button", { name: "下書きを作る" }));
    const drafts = await within(tools).findByRole("list", { name: "サブゴールの下書き" });
    expect(getTrace).toHaveBeenCalledWith(
      expect.objectContaining({ id: "t2", includeUnrelated: true }),
      expect.anything(),
    );
    const items = within(drafts).getAllByRole("listitem");
    expect(items.map((li) => li.querySelector("p")?.textContent)).toEqual(["kube-apiserver", "kube-apiserver → etcd"]);
    expect(items[1]?.textContent).toContain("etcd が Txn を受け取る。");
    expect(items[0]?.textContent).toContain("kube-apiserver: k.Put");

    // 説明が長くても「範囲を調整する」の文字が切れないよう、ボタンは縮めない（縮むのは説明の側）。
    expect(within(drafts).getByRole("button", { name: "下書き 2 の範囲を調整する" }).style.flexShrink).toBe("0");

    // 2つ目の範囲の終わりを e1 にずらす。
    fireEvent.click(within(drafts).getByRole("button", { name: "下書き 2 の範囲を調整する" }));
    const modal = await screen.findByRole("dialog", { name: "「kube-apiserver → etcd」の範囲" });
    fireEvent.change(within(modal).getByRole("combobox", { name: "終わりのステップ" }), { target: { value: "e1" } });
    fireEvent.click(within(modal).getByRole("button", { name: "この範囲にする" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(within(tools).getAllByRole("listitem")[1]?.textContent).toContain("終わり: #e1 etcd: e.Txn");

    // サブゴールがあるので、置き換える前に確かめる。
    fireEvent.click(within(tools).getByRole("button", { name: "サブゴールにする" }));
    fireEvent.click(within(tools).getByRole("button", { name: "置き換える" }));
    const fields = screen.getByRole("group", { name: "サブゴール" });
    expect(
      within(fields)
        .getAllByRole("textbox")
        .map((t) => (t as HTMLInputElement).value),
    ).toEqual(["kube-apiserver", "kube-apiserver → etcd"]);
    // 範囲のあるサブゴールから、読む画面の範囲の始まりのステップへ飛べる。
    expect(within(fields).getByRole("link", { name: "サブゴール 2 の範囲を読む画面で開く" }).getAttribute("href")).toBe(
      "/traces/t2/read/e1",
    );
    fireEvent.click(screen.getByRole("button", { name: "保存する" }));
    await waitFor(() => expect(fake.updated).toHaveLength(1));
    expect(fake.updated[0]?.goal?.subgoals.map((s) => [s.title, s.note, s.steps?.trace, s.steps?.stepIds])).toEqual([
      ["kube-apiserver", "kube-apiserver: k.Put", "t2", ["a1"]],
      ["kube-apiserver → etcd", "etcd が Txn を受け取る。", "t2", ["e1"]],
    ]);
  });

  it("opens the first step in the order of the flow for a range saved with only its ends", async () => {
    const subgoals = [
      { title: "保存する", steps: { trace: "t1", from: "s13", to: "s15" } },
      { title: "消えたトレース", steps: { trace: "t9", from: "s1", to: "s2" } },
      { title: "全部持つ", steps: { trace: "t1", from: "s20", to: "s13", stepIds: ["s20", "s13"] } },
    ];
    let finishReading = () => {};
    const reading = new Promise<void>((resolve) => {
      finishReading = resolve;
    });
    const getTrace = vi.fn(async ({ id }: { id: string }) => {
      await reading;
      return {
        trace: id === "t1" ? { id, steps: [{ id: "s14" }, { id: "s15" }, { id: "s13" }], result: {} } : undefined,
      };
    });
    renderAt(
      routes,
      "/goals/g1",
      createFakeTransport({ goals: createGoalCatalog([{ ...goal, subgoals }]).service, traces: { getTrace } }),
    );
    const fields = await screen.findByRole("group", { name: "サブゴール" });
    // トレースを読むまでは、最初のステップが分からない範囲を開けない。
    const waiting = await within(fields).findAllByRole("button", { name: /の範囲のトレースを読み込み中/ });
    expect(waiting.map((b) => [b.textContent, (b as HTMLButtonElement).disabled])).toEqual([
      ["読み込み中", true],
      ["読み込み中", true],
    ]);
    expect(within(fields).getByRole("link", { name: "サブゴール 3 の範囲を読む画面で開く" }).getAttribute("href")).toBe(
      "/traces/t1/read/s20",
    );
    expect(within(fields).queryByText(/範囲のトレースを読めないサブゴールがあります/)).toBeNull();
    finishReading();
    const hrefs = () =>
      within(fields)
        .getAllByRole("link", { name: /の範囲を読む画面で開く/ })
        .map((a) => a.getAttribute("href"));
    await waitFor(() => expect(hrefs()).toEqual(["/traces/t1/read/s14", "/traces/t9/read/s1", "/traces/t1/read/s20"]));
    expect(getTrace).toHaveBeenCalledTimes(2);
    expect(within(fields).getByText(/範囲のトレースを読めないサブゴールがあります/)).toBeTruthy();
  });

  it("says so when no trace is tied to the goal yet", async () => {
    open(createGoalCatalog([{ ...goal, traces: [] }]).service, "/goals/g1");
    const tools = await screen.findByRole("group", { name: "トレースから下書きする" });
    expect(within(tools).getByText(/このゴールに結んだトレースはまだありません/)).toBeTruthy();
  });

  it("says so when the goal has no subgoals yet", async () => {
    open(createGoalCatalog([goal]).service, "/goals/g1");
    const fields = await screen.findByRole("group", { name: "サブゴール" });
    expect(within(fields).getByText(/サブゴールはまだありません/)).toBeTruthy();
  });

  it("has a side panel with the breakpoints and the snapshots of the goal", async () => {
    const listed: string[] = [];
    const { router } = open(createGoalCatalog([goal]).service, "/goals/g1", {
      breakpoints: {
        listBreakpoints: () => ({
          breakpoints: [{ id: "b1", component: "kube-scheduler", location: { function: "main.run" } }],
        }),
      },
      snapshots: {
        listSnapshots: (req) => {
          listed.push(req.goalId);
          return { snapshots: [{ id: "snap1", takenAt: { seconds: 100n } }] };
        },
      },
    });
    expect(await screen.findByRole("separator", { name: "横のパネルの幅を変える" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "ブレークポイント" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.getByRole("button", { name: "ブレークポイントを置く" })).toBeTruthy();
    const placed = await screen.findByRole("list", { name: "置いたブレークポイント" });
    expect(within(placed).getByLabelText("ブレークポイント b1").textContent).toContain("kube-scheduler");

    fireEvent.click(screen.getByRole("tab", { name: "スナップショット" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=snapshots"));
    const snapshots = await screen.findByRole("list", { name: "スナップショット" });
    expect(within(snapshots).getByLabelText("スナップショット snap1")).toBeTruthy();
    expect(listed).toEqual(["g1"]);
    // ゴールの中身はそのまま。
    expect(screen.getByRole("form", { name: "ゴールの中身" })).toBeTruthy();
  });

  it("links to the submit page with the goal and lists the traces of the goal in the order they were added", async () => {
    open(createGoalCatalog([{ ...goal, traces: ["t2", "gone", "t1"] }]).service, "/goals/g1", {
      traces: {
        listTraces: () => ({
          traces: [
            {
              id: "t1",
              object: { gvk: { group: "apps", version: "v1", kind: "Deployment" }, namespace: "default", name: "web" },
              startedAt: { seconds: 100n },
              finished: true,
            },
            { id: "t2", startedAt: { seconds: 200n }, finished: false },
          ],
        }),
      },
    });
    const send = await screen.findByRole("link", { name: "このゴールの YAML を送る" });
    expect(send.getAttribute("href")).toBe("/submit?goal=g1");
    const list = await screen.findByRole("list", { name: "このゴールのトレース" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(3);
    // オブジェクトの分からないトレース（kubectl のために始めた記録）も、押せる題名を出す。
    expect(
      within(items[0] as HTMLElement)
        .getByRole("link", { name: "送信したオブジェクトを記録していないトレース" })
        .getAttribute("href"),
    ).toBe("/traces/t2");
    expect(items[0]?.textContent).toContain("記録の途中");
    expect(items[1]?.textContent).toContain("トレースが見つかりません");
    expect(
      within(items[2] as HTMLElement)
        .getByRole("link", { name: "apps/v1 Deployment default/web" })
        .getAttribute("href"),
    ).toBe("/traces/t1");
  });

  describe("進み具合", () => {
    const now = () => document.querySelector('[aria-current="step"]')?.textContent;
    const steps = { trace: "t1", from: "s1", to: "s2", stepIds: ["s1", "s2"] };

    it("starts with recording, and shows a trace that is added while recording without losing the edits", async () => {
      const fake = createGoalCatalog([{ ...goal, traces: [] }]);
      let recording = false;
      let recorded = false;
      open(fake.service, "/goals/g1", {
        traces: {
          listTraces: () => ({ traces: recorded ? [{ id: "t9", object: { name: "web" } }] : [] }),
          getRecording: () => ({ recording, traceId: recording ? "t9" : "" }),
          startRecording: async (req, ctx) => {
            recording = true;
            recorded = true;
            await fake.service.addGoalTrace?.({ goalId: req.goalId, traceId: "t9" } as never, ctx);
            return {};
          },
          stopRecording: () => {
            recording = false;
            return {};
          },
        },
      });
      await screen.findByRole("heading", { name: "このゴールの進み具合" });
      expect(now()).toContain("処理を記録する");
      fireEvent.change(screen.getByRole("textbox", { name: "結論" }), { target: { value: "書きかけ" } });
      fireEvent.click(screen.getByRole("button", { name: "記録を始める" }));
      fireEvent.click(await screen.findByRole("button", { name: "記録を終える" }));
      await waitFor(() => expect(now()).toContain("トレースをサブゴールに分けて読む"));
      expect((screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement).value).toBe("書きかけ");
      const list = await screen.findByRole("list", { name: "このゴールのトレース" });
      await waitFor(() => expect(within(list).getByRole("link").getAttribute("href")).toBe("/traces/t9"));
    });

    it("does not show a goal closed without doing anything as done", async () => {
      const fake = createGoalCatalog([{ ...goal, traces: [], subgoals: [], closed: true }]);
      open(fake.service, "/goals/g1");
      const steps = await screen.findByRole("list", { name: "このゴールの進み具合" });
      expect(within(steps).getAllByRole("img", { name: "済み" })).toHaveLength(1); // ゴールを立てる
      expect(screen.getByText(/トレースを入れずに閉じたゴールです/)).toBeTruthy();
    });

    it("leads to the next subgoal, then to the conclusion, and closes and reopens the goal with the edits", async () => {
      const fake = createGoalCatalog([{ ...goal, subgoals: [{ title: "a", done: false, steps }] }]);
      open(fake.service, "/goals/g1");
      const next = await screen.findByRole("link", { name: "次のサブゴールを読む" });
      expect(next.getAttribute("href")).toBe(readUrl("t1", "s1"));
      expect(now()).toContain("サブゴール 1 件のうち 0 件が済みました");

      // 保存する前の入力に合わせて進む。
      fireEvent.click(screen.getByRole("checkbox", { name: "サブゴール 1 を済みにする" }));
      expect(now()).toContain("結論を書いて、ゴールを閉じる");
      fireEvent.click(screen.getByRole("button", { name: "結論を書く" }));
      const conclusion = screen.getByRole("textbox", { name: "結論" });
      expect(document.activeElement).toBe(conclusion);
      fireEvent.change(conclusion, { target: { value: "controller が増やす" } });
      fireEvent.click(screen.getByRole("button", { name: "ゴールを閉じる" }));
      const reopen = await screen.findByRole("button", { name: "ゴールをもう一度開く" });
      expect(fake.updated[0]?.goal).toMatchObject({ closed: true, conclusion: "controller が増やす" });
      expect(fake.updated[0]?.goal?.subgoals[0]?.done).toBe(true);
      // 閉じたゴールには、記録もトレースも入れられない。
      expect(now()).toBeUndefined();
      expect(screen.queryByRole("button", { name: "記録を始める" })).toBeNull();

      fireEvent.click(reopen);
      expect(await screen.findByRole("button", { name: "ゴールを閉じる" })).toBeTruthy();
      expect(fake.updated[1]?.goal).toMatchObject({ closed: false, conclusion: "controller が増やす" });
    });
  });

  describe("記録済みのトレース", () => {
    const traces = {
      listTraces: () => ({
        traces: [
          { id: "t1", object: { name: "in" }, startedAt: { seconds: 3n } },
          { id: "t2", object: { name: "old" }, startedAt: { seconds: 1n } },
          { id: "t3", object: { name: "new" }, startedAt: { seconds: 2n } },
        ],
      }),
    };

    it("adds a picked trace, keeps the edits, and can still save them", async () => {
      const fake = createGoalCatalog([goal]);
      open(fake.service, "/goals/g1", { traces });
      const select = await screen.findByRole("combobox", { name: "記録済みのトレース" });
      // まだ入っていないものだけを、新しいものから出す。
      expect(Array.from((select as HTMLSelectElement).options, (o) => o.value)).toEqual(["t3", "t2"]);
      fireEvent.change(screen.getByRole("textbox", { name: "結論" }), { target: { value: "書きかけ" } });
      fireEvent.change(select, { target: { value: "t2" } });
      fireEvent.click(screen.getByRole("button", { name: "ゴールに入れる" }));
      const list = screen.getByRole("list", { name: "このゴールのトレース" });
      await waitFor(() => expect(within(list).getAllByRole("listitem")).toHaveLength(2));
      fireEvent.click(screen.getByRole("button", { name: "保存する" }));
      expect(await screen.findByText("保存しました")).toBeTruthy();
      expect(fake.updated[0]?.goal).toMatchObject({ conclusion: "書きかけ", traces: ["t1", "t2"] });
    });

    it("tells why a trace could not be added", async () => {
      const fake = createGoalCatalog([goal]);
      const addGoalTrace = () => {
        throw new ConnectError("trace not found", Code.NotFound);
      };
      open({ ...fake.service, addGoalTrace }, "/goals/g1", { traces });
      fireEvent.click(await screen.findByRole("button", { name: "ゴールに入れる" }));
      expect(await screen.findByText(/トレースをゴールに入れる操作に失敗しました/)).toBeTruthy();
    });
  });

  it("says so when the goal has no traces yet", async () => {
    open(createGoalCatalog([{ ...goal, traces: [] }]).service, "/goals/g1");
    expect(await screen.findByText(/「このゴールの YAML を送る」から送ると/)).toBeTruthy();
  });

  it("lists only the function-entry snapshots of the traces of the goal", async () => {
    const listed: string[] = [];
    open(createGoalCatalog([goal]).service, "/goals/g1?panel=snapshots", {
      snapshots: { listSnapshots: () => ({ snapshots: [] }) },
      captures: {
        listCaptures: (req) => {
          listed.push(req.goalId);
          return { captures: [] };
        },
      },
    });
    expect(
      await screen.findByText("このゴールのトレースで取った、関数の入口のスナップショットはまだありません。"),
    ).toBeTruthy();
    expect(listed).toEqual(["g1"]);
  });

  it("takes a snapshot into the goal and lists the snapshots again", async () => {
    const taken: string[] = [];
    const listed: string[] = [];
    open(createGoalCatalog([goal]).service, "/goals/g1?panel=snapshots", {
      snapshots: {
        takeSnapshot: (req) => {
          taken.push(req.goalId);
          return { snapshot: { id: "snap2", takenAt: { seconds: 200n } } };
        },
        listSnapshots: (req) => {
          listed.push(req.goalId);
          return { snapshots: [] };
        },
      },
    });
    expect(await screen.findByText("このゴールで取ったスナップショットはまだありません。")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "スナップショットを取る" }));
    expect(await screen.findByText(/スナップショット snap2 を取りました/)).toBeTruthy();
    await vi.waitFor(() => expect(taken).toEqual(["g1"]));
    await vi.waitFor(() => expect(listed).toEqual(["g1", "g1"]));
  });

  it("adds the side tabs to the command list", async () => {
    const { router } = open(createGoalCatalog([goal]).service, "/goals/g1");
    await screen.findByRole("heading", { name: "Pod を増やすのはだれか" });
    fireEvent.click(screen.getByRole("button", { name: "操作の一覧を開く" }));
    const list = await screen.findByRole("listbox", { name: "操作" });
    const page = within(list).getByRole("group", { name: "このページ" });
    expect(
      within(page)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["横のパネルで「スナップショット」を開く"]);
    fireEvent.click(within(page).getByRole("option", { name: "横のパネルで「スナップショット」を開く" }));
    await vi.waitFor(() => expect(router.state.location.search).toBe("?panel=snapshots"));
  });

  it("does not save an empty title", async () => {
    open(createGoalCatalog([goal]).service, "/goals/g1");
    fireEvent.change(await screen.findByRole("textbox", { name: "ゴールの文" }), { target: { value: "  " } });
    expect(screen.getByText("ゴールの文を入れてください")).toBeTruthy();
    expect((screen.getByRole("button", { name: "保存する" }) as HTMLButtonElement).disabled).toBe(true);
  });

  const readButton = () => screen.findByRole("button", { name: "このゴールで読む" });
  const press = async (button: HTMLElement) => {
    await act(async () => {
      fireEvent.click(button);
    });
  };
  /** goal だけがあり、openGoal が成り立つと、それが読んでいるゴールになる GoalService。 */
  const oneGoal = (openGoal: NonNullable<NonNullable<FakeServices["goals"]>["openGoal"]>): FakeServices["goals"] => {
    let reading = false;
    return {
      getGoal: () => ({ goal }),
      getCurrentGoal: () => (reading ? { goal } : {}),
      openGoal: async (req, ctx) => {
        const res = await openGoal(req, ctx);
        reading = true;
        return res;
      },
    };
  };
  const bar = () => screen.queryByRole("group", { name: "読んでいるゴール" });

  it("switches only when the read button is pressed, and names the goal that is being read", async () => {
    const other = { id: "g2", title: "ほかのゴール", object: "", note: "", traces: [] };
    const fake = createGoalCatalog([goal, other]);
    const { router } = open(fake.service, "/goals/g1");
    expect((await screen.findByText(/いま読んでいるゴールはありません/)).textContent).toContain("0 件に替えます");
    expect(bar()).toBeNull();
    await press(await readButton());
    expect(await screen.findByText("このゴールを読んでいます")).toBeTruthy();
    expect(fake.opened).toEqual(["g1"]);
    expect(
      within(bar() as HTMLElement)
        .getByRole("link", { name: goal.title })
        .getAttribute("href"),
    ).toBe("/goals/g1");

    // ほかのゴールを開いても替わらず、読んでいるゴールの名前が出る。
    await act(() => router.navigate("/goals/g2"));
    expect(await screen.findByText(/いま読んでいるゴール「Pod を増やすのはだれか」のものです/)).toBeTruthy();
    expect(screen.getByRole("note", { name: "ブレークポイントを保存する所" }).textContent).toContain(
      "「Pod を増やすのはだれか」に保存します",
    );
    expect(fake.opened).toEqual(["g1"]);
    await press(await readButton());
    expect(await screen.findByText("このゴールを読んでいます")).toBeTruthy();
    expect(screen.queryByRole("note", { name: "ブレークポイントを保存する所" })).toBeNull();
    expect(fake.opened).toEqual(["g1", "g2"]);
  });

  it("leaves the goal from the panel and from the bar at the top of every page", async () => {
    const fake = createGoalCatalog([goal]);
    const { router } = open(fake.service, "/goals/g1");
    await press(await readButton());
    await press(await screen.findByRole("button", { name: "このゴールをやめる" }));
    expect(await readButton()).toBeTruthy();
    expect(bar()).toBeNull();

    await press(await readButton());
    await act(() => router.navigate("/disk"));
    await waitFor(() => expect(bar()).toBeTruthy());
    await press(within(bar() as HTMLElement).getByRole("button", { name: "やめる" }));
    await waitFor(() => expect(bar()).toBeNull());
  });

  it("tells why the goal could not be left, on any page", async () => {
    const { service } = createGoalCatalog([goal]);
    open(
      {
        ...service,
        getCurrentGoal: () => ({ goal }),
        leaveGoal: () => {
          throw new ConnectError("agent is unreachable", Code.Unavailable);
        },
      },
      "/goals",
    );
    await waitFor(() => expect(bar()).toBeTruthy());
    await press(within(bar() as HTMLElement).getByRole("button", { name: "やめる" }));
    const alert = await screen.findByRole("alert", { name: "ゴールをやめられませんでした" });
    expect(alert.textContent).toContain("読んでいるゴールをやめることに失敗しました");
    expect(bar()).toBeTruthy();
  });

  it("reads the breakpoints again after switching and after leaving", async () => {
    const { service } = createGoalCatalog([goal]);
    let reads = 0;
    open(service, "/goals/g1", {
      breakpoints: {
        listBreakpoints: () => {
          reads += 1;
          return { breakpoints: [] };
        },
      },
    });
    await press(await readButton());
    await screen.findByText("このゴールを読んでいます");
    await waitFor(() => expect(reads).toBe(2));
    await press(screen.getByRole("button", { name: "このゴールをやめる" }));
    await waitFor(() => expect(reads).toBe(3));
  });

  it("lists the breakpoints that could not be placed", async () => {
    open(
      oneGoal(() => ({
        goal,
        failures: [
          {
            breakpoint: { component: "kube-apiserver", location: { function: "main.run" } },
            message: "could not find function main.run",
            reason: "function-not-in-binary",
          },
        ],
      })),
      "/goals/g1",
    );
    await press(await readButton());
    const alert = await screen.findByRole("alert", { name: "置けなかったブレークポイント" });
    expect(alert.textContent).toContain("kube-apiserver の main.run: この関数が、動いているバイナリにありません");
    expect(within(alert).getByText("could not find function main.run").closest("details")?.open).toBe(false);
  });

  it("keeps showing the goal when breakpoints cannot be used", async () => {
    open(
      {
        openGoal: () => {
          throw new ConnectError("no breakpoints", Code.FailedPrecondition);
        },
        getGoal: () => ({ goal }),
      },
      "/goals/g1",
    );
    expect(await screen.findByRole("heading", { name: "Pod を増やすのはだれか" })).toBeTruthy();
    await press(await readButton());
    expect(await screen.findByRole("alert", { name: "このゴールで読めませんでした" })).toBeTruthy();
  });

  it("lists the probe changes that reading would drop, and switches after dropping them", async () => {
    const requests: boolean[] = [];
    open(
      oneGoal((req) => {
        requests.push(req.discardUnsavedProbes);
        if (!req.discardUnsavedProbes) {
          throw new ConnectError("unsaved", Code.FailedPrecondition, undefined, [
            {
              desc: UnsavedProbesSchema,
              value: create(UnsavedProbesSchema, {
                added: [{ id: "my-sync", component: "kube-controller-manager", function: "pkg.(*C).syncDeployment" }],
                removed: [{ component: "kube-scheduler", id: "schedule-one" }],
              }),
            },
          ]);
        }
        return { goal };
      }),
      "/goals/g1",
    );
    await press(await readButton());
    const notice = await screen.findByRole("alert", { name: "このゴールで読むと外れる観測する箇所" });
    expect(notice.textContent).toContain("足した kube-controller-manager の my-sync");
    expect(notice.textContent).toContain("外した kube-scheduler の schedule-one");
    expect(notice.textContent).toContain("2件の変更が外れます");
    await act(async () => {
      fireEvent.click(within(notice).getByRole("button", { name: "変更を外してこのゴールで読む" }));
    });
    await waitFor(() =>
      expect(screen.queryByRole("alert", { name: "このゴールで読むと外れる観測する箇所" })).toBeNull(),
    );
    expect(requests).toEqual([false, true]);
  });

  it("tells when the goal's probes could not be applied to the recording", async () => {
    open(
      oneGoal(() => ({ goal, probeChange: { notApplied: "agent is unreachable", otherFailure: true } })),
      "/goals/g1",
    );
    await press(await readButton());
    const alert = await screen.findByRole("alert", { name: "記録中のトレースに反映できなかった観測する箇所" });
    expect(alert.textContent).toContain("agent is unreachable");
  });

  it("shows the save failure", async () => {
    open(
      {
        getGoal: () => ({ goal }),
        updateGoal: () => {
          throw new ConnectError("gone", Code.NotFound);
        },
      },
      "/goals/g1",
    );
    fireEvent.change(await screen.findByRole("textbox", { name: "結論" }), { target: { value: "x" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存する" }));
    });
    expect(await screen.findByText(/ゴールの保存に失敗しました。ゴールが見つかりません/)).toBeTruthy();
  });

  it("does not save over a save from another tab, keeps the edits, and reloads on request", async () => {
    const fake = createGoalCatalog([goal]);
    open(fake.service, "/goals/g1");
    const conclusion = await screen.findByRole("textbox", { name: "結論" });
    // ほかのタブが先に保存する。
    fake.saveElsewhere("g1", { conclusion: "ほかのタブのメモ" });
    fireEvent.change(conclusion, { target: { value: "このタブのメモ" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存する" }));
    });
    const notice = await screen.findByRole("alert", { name: "ほかのタブで保存されています" });
    expect(notice.textContent).toContain("保存していません");
    expect((screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement).value).toBe("このタブのメモ");
    expect(fake.updated).toHaveLength(1);

    await act(async () => {
      fireEvent.click(within(notice).getByRole("button", { name: "読み直す" }));
    });
    await waitFor(() =>
      expect((screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement).value).toBe("ほかのタブのメモ"),
    );
    expect(screen.queryByRole("alert", { name: "ほかのタブで保存されています" })).toBeNull();

    fireEvent.change(screen.getByRole("textbox", { name: "結論" }), { target: { value: "読み直してから書いた" } });
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "保存する" }));
    });
    expect(await screen.findByText("保存しました")).toBeTruthy();
  });

  describe("when a save gives no answer", () => {
    /** mode が lost のあいだは保存だけして応答を返さず、down のあいだは保存もしない UpdateGoal。 */
    function unanswered() {
      const fake = createGoalCatalog([goal]);
      let mode: "lost" | "down" | "up" = "up";
      const service: FakeServices["goals"] = {
        ...fake.service,
        updateGoal: async (req, ctx) => {
          const res = mode === "down" ? undefined : await fake.service.updateGoal?.(req, ctx);
          if (mode !== "up") {
            throw new ConnectError("connection reset", Code.Unavailable);
          }
          return res ?? {};
        },
      };
      return { ...fake, service, set: (next: typeof mode) => (mode = next) };
    }

    const conclusion = () => screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement;
    const saveConclusion = async (value: string) => {
      fireEvent.change(conclusion(), { target: { value } });
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "保存する" }));
      });
    };
    const conflict = () => screen.queryByRole("alert", { name: "ほかのタブで保存されています" });

    it("saves again without blaming another tab", async () => {
      const fake = unanswered();
      open(fake.service, "/goals/g1");
      await screen.findByRole("textbox", { name: "結論" });
      fake.set("lost");
      await saveConclusion("一回目");
      expect(await screen.findByText(/ゴールの保存に失敗しました/)).toBeTruthy();
      // 2回目は保存先に届いていない。それでも、1回目に送った中身を覚えている。
      fake.set("down");
      await saveConclusion("二回目");
      expect(await screen.findByText(/ゴールの保存に失敗しました/)).toBeTruthy();

      fake.set("up");
      await saveConclusion("三回目");
      expect(await screen.findByText("保存しました")).toBeTruthy();
      expect(conflict()).toBeNull();
      expect(conclusion().value).toBe("三回目");
      expect(fake.updated.at(-1)?.goal?.conclusion).toBe("三回目");
    });

    it("still does not save over a save from another tab", async () => {
      const fake = unanswered();
      open(fake.service, "/goals/g1");
      await screen.findByRole("textbox", { name: "結論" });
      fake.set("lost");
      await saveConclusion("このタブの一回目");
      await screen.findByText(/ゴールの保存に失敗しました/);

      fake.saveElsewhere("g1", { conclusion: "ほかのタブのメモ" });
      fake.set("up");
      await saveConclusion("このタブの二回目");
      await waitFor(() => expect(conflict()).toBeTruthy());
      expect(conclusion().value).toBe("このタブの二回目");
      expect(fake.updated).toHaveLength(2);
    });
  });

  describe("when the saved goal cannot be read again", () => {
    /** 1回目の保存はできるが、そのあとの読み直しだけが失敗するフェイク。restore で読めるようにする。 */
    function unreadableAfterSave() {
      const fake = createGoalCatalog([goal]);
      let broken = false;
      const service: FakeServices["goals"] = {
        ...fake.service,
        updateGoal: async (req, ctx) => {
          const res = await fake.service.updateGoal?.(req, ctx);
          broken = fake.updated.length === 1;
          return res ?? {};
        },
        getGoal: (req, ctx) => {
          if (broken) {
            throw new ConnectError("connection refused", Code.Unavailable);
          }
          return fake.service.getGoal?.(req, ctx) ?? {};
        },
      };
      return { ...fake, service, restore: () => (broken = false) };
    }

    const conclusion = () => screen.getByRole("textbox", { name: "結論" }) as HTMLTextAreaElement;
    const saveConclusion = async (value: string) => {
      fireEvent.change(conclusion(), { target: { value } });
      await act(async () => {
        fireEvent.click(screen.getByRole("button", { name: "保存する" }));
      });
    };

    it("saves again without blaming another tab", async () => {
      const fake = unreadableAfterSave();
      open(fake.service, "/goals/g1");
      await screen.findByRole("textbox", { name: "結論" });
      await saveConclusion("一回目");
      expect(await screen.findByText(/保存したゴールの読み直しに失敗しました/)).toBeTruthy();
      expect(conclusion().value).toBe("一回目");

      fake.restore();
      await saveConclusion("二回目");
      expect(await screen.findByText("保存しました")).toBeTruthy();
      expect(screen.queryByRole("alert", { name: "ほかのタブで保存されています" })).toBeNull();
      expect(fake.updated.at(-1)?.goal?.conclusion).toBe("二回目");
    });

    it("shows the saved goal, with nothing left to save", async () => {
      const fake = unreadableAfterSave();
      open(fake.service, "/goals/g1");
      fireEvent.change(await screen.findByRole("textbox", { name: "ゴールの文" }), { target: { value: "新しい文" } });
      await saveConclusion("メモ");
      await screen.findByText(/保存したゴールの読み直しに失敗しました/);
      expect(screen.getByRole("heading", { name: "新しい文" })).toBeTruthy();
      expect((screen.getByRole("button", { name: "保存する" }) as HTMLButtonElement).disabled).toBe(true);
    });

    it("still does not save over a save from another tab", async () => {
      const fake = unreadableAfterSave();
      open(fake.service, "/goals/g1");
      await screen.findByRole("textbox", { name: "結論" });
      await saveConclusion("このタブの一回目");
      await screen.findByText(/保存したゴールの読み直しに失敗しました/);

      fake.saveElsewhere("g1", { conclusion: "ほかのタブのメモ" });
      fake.restore();
      await saveConclusion("このタブの二回目");
      const notice = await screen.findByRole("alert", { name: "ほかのタブで保存されています" });
      expect(conclusion().value).toBe("このタブの二回目");
      await act(async () => {
        fireEvent.click(within(notice).getByRole("button", { name: "読み直す" }));
      });
      await waitFor(() => expect(conclusion().value).toBe("ほかのタブのメモ"));
    });
  });

  it("shows why the goal could not be opened", async () => {
    open(createGoalCatalog([]).service, "/goals/missing");
    expect(await screen.findByText(/ゴールの読み込みに失敗しました。ゴールが見つかりません/)).toBeTruthy();
  });
});
