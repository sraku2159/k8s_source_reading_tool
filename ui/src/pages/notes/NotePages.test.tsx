import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { createFakeTransport } from "../../testing/fakeApi";
import { createGoalCatalog } from "../../testing/fakeGoals";
import { createNoteCatalog } from "../../testing/fakeNotes";
import { renderAt } from "../../testing/routeContract";
import { goalLink, subgoalLink } from "./notes";

afterEach(cleanup);

const goal = {
  id: "g1",
  title: "だれが増やすか",
  subgoals: [{ id: "sg1", title: "保存する", note: "etcd が保存する。" }, { title: "ID のないもの" }],
};

function open(url: string, notes: ReturnType<typeof createNoteCatalog>, goals = createGoalCatalog([goal])) {
  return renderAt(routes, url, createFakeTransport({ goals: goals.service, notes: notes.service }));
}

const write = (name: string, value: string) =>
  fireEvent.change(screen.getByRole("textbox", { name }), { target: { value } });
const press = (name: string, within_: HTMLElement = document.body) =>
  fireEvent.click(within(within_).getByRole("button", { name }));

describe("ゴールのページのメモ", () => {
  it("writes, edits and takes off notes of the goal and of a subgoal, leaving the goal as it is", async () => {
    const notes = createNoteCatalog();
    const goals = createGoalCatalog([goal]);
    open("/goals/g1", notes, goals);
    fireEvent.click(await screen.findByRole("button", { name: "このゴールにメモを書く" }));
    expect((screen.getByRole("button", { name: "メモを保存する" }) as HTMLButtonElement).disabled).toBe(true);
    write("このゴールに付けるメモ", "# 分かったこと\n\n- `controller` が増やす");
    press("メモを保存する");
    const list = await screen.findByRole("list", { name: "このゴールのメモ" });
    // Markdown として出す。
    expect(within(list).getByText("controller").tagName).toBe("CODE");
    expect(notes.notes()[0]?.links).toEqual([goalLink("g1")]);

    // 下書きの説明は、メモとしてではなく、サブゴールの下に出す。
    expect(screen.getByText("etcd が保存する。").closest("li")).toBeNull();
    press("サブゴール 1 にメモを書く");
    write("サブゴール 1 に付けるメモ", "etcd に書く所");
    press("メモを保存する");
    const sub = await screen.findByRole("list", { name: "サブゴール 1 のメモ" });
    expect(notes.notes()[0]?.links).toEqual([subgoalLink("g1", "sg1")]);
    expect(screen.queryByRole("button", { name: "サブゴール 2 にメモを書く" })).toBeNull();

    press("直す", sub);
    write("メモを直す", "直した");
    press("メモを保存する");
    await waitFor(() => expect(within(sub).getByText("直した")).toBeTruthy());

    press("ここから外す", sub);
    await waitFor(() => expect(screen.queryByRole("list", { name: "サブゴール 1 のメモ" })).toBeNull());
    expect(notes.notes().map((n) => [n.body, n.links.length])).toContainEqual(["直した", 0]);
    expect(goals.updated).toEqual([]);
  });

  it("does not save over a note changed in another tab until it is saved again", async () => {
    const notes = createNoteCatalog([{ id: "n1", body: "最初", links: [goalLink("g1")] }]);
    open("/goals/g1", notes);
    const list = await screen.findByRole("list", { name: "このゴールのメモ" });
    press("直す", list);
    notes.saveElsewhere("n1", "ほかのタブ");
    write("メモを直す", "このタブ");
    press("メモを保存する");
    expect(await screen.findByText(/ほかのタブで先に書き換えられています/)).toBeTruthy();
    expect(notes.notes()[0]?.body).toBe("ほかのタブ");
    expect((screen.getByRole("textbox", { name: "メモを直す" }) as HTMLTextAreaElement).value).toBe("このタブ");
    press("メモを保存する");
    await waitFor(() => expect(notes.notes()[0]?.body).toBe("このタブ"));
  });

  it("says to press again when a note changed in another tab is taken off", async () => {
    const notes = createNoteCatalog([{ id: "n1", body: "最初", links: [goalLink("g1")] }]);
    open("/goals/g1", notes);
    const list = await screen.findByRole("list", { name: "このゴールのメモ" });
    notes.saveElsewhere("n1", "ほかのタブ");
    press("ここから外す", list);
    expect(await screen.findByText(/先に書き換えられています.*もう一度押してください/)).toBeTruthy();
    expect(within(list).getByText("ほかのタブ")).toBeTruthy();
    press("ここから外す", list);
    await waitFor(() => expect(notes.notes()[0]?.links).toEqual([]));
    expect(notes.notes()[0]?.body).toBe("ほかのタブ");
  });

  it("keeps the note in the goal readable when it was not copied yet, and hides it after that", async () => {
    const old = { ...goal, note: "ゴールの中のメモ" };
    open("/goals/g1", createNoteCatalog(), createGoalCatalog([old]));
    const field = await screen.findByRole("textbox", { name: "独立したメモにまだコピーしていないメモ" });
    expect((field as HTMLTextAreaElement).value).toBe("ゴールの中のメモ");
    cleanup();
    open("/goals/g1", createNoteCatalog(), createGoalCatalog([{ ...old, notesMoved: true }]));
    await screen.findByRole("button", { name: "このゴールにメモを書く" });
    expect(screen.queryByText("ゴールの中のメモ")).toBeNull();
  });

  it("keeps what was written when a note cannot be saved", async () => {
    const notes = createNoteCatalog();
    const down = () => {
      throw new ConnectError("disk full", Code.Internal);
    };
    const read = notes.service.listNotes;
    let connected = true;
    notes.service.createNote = down;
    notes.service.listNotes = (...args) => (connected ? (read?.(...args) ?? {}) : down());
    open("/goals/g1", notes);
    fireEvent.click(await screen.findByRole("button", { name: "このゴールにメモを書く" }));
    // つながらなくなると、保存のあとの一覧の読み直しにも失敗する。
    connected = false;
    write("このゴールに付けるメモ", "書いたもの");
    press("メモを保存する");
    expect(await screen.findByText(/メモの保存に失敗しました/)).toBeTruthy();
    expect(screen.getByText(/メモの一覧の取得に失敗しました/)).toBeTruthy();
    expect((screen.getByRole("textbox", { name: "このゴールに付けるメモ" }) as HTMLTextAreaElement).value).toBe(
      "書いたもの",
    );
  });
});

describe("メモの一覧", () => {
  const initial = [
    { id: "n1", body: "Pod を数える", links: [goalLink("g1"), subgoalLink("g1", "sg1")] },
    { id: "n2", body: "付けていないメモ" },
  ];
  const bodies = () =>
    within(screen.getByRole("list", { name: "メモ" }))
      .getAllByRole("button", { name: "直す" })
      .map((b) => b.closest("li")?.textContent);

  it("lists every note with its places, and narrows them", async () => {
    open("/notes", createNoteCatalog(initial));
    const link = await screen.findByRole("link", { name: "サブゴール「保存する」（ゴール「だれが増やすか」）" });
    expect(link.getAttribute("href")).toBe("/goals/g1");
    expect(screen.getByText("どこにも付いていません。")).toBeTruthy();
    expect(screen.getByRole("status").textContent).toBe("2 件のうち 2 件を出しています。");
    fireEvent.click(screen.getByRole("radio", { name: "付いていない" }));
    expect(bodies()).toHaveLength(1);
    fireEvent.click(screen.getByRole("radio", { name: "すべて" }));
    write("メモを探す", "保存する pod");
    expect(bodies()).toEqual([expect.stringContaining("Pod を数える")]);
    write("メモを探す", "ない言葉");
    expect(screen.getByText("当てはまるメモはありません。")).toBeTruthy();
  });

  it("writes a note without a place, and deletes one after asking", async () => {
    const notes = createNoteCatalog(initial.slice(0, 1));
    open("/notes", notes);
    fireEvent.click(await screen.findByRole("button", { name: "メモを書く" }));
    write("どこにも付けないメモ", "あとで調べる");
    press("メモを保存する");
    await waitFor(() => expect(bodies()).toHaveLength(2));
    const old = screen.getByText("Pod を数える").closest("li") as HTMLElement;
    press("消す", old);
    expect(within(old).getByText(/2 か所に付いています/)).toBeTruthy();
    expect(notes.notes()).toHaveLength(2);
    press("消してよい", old);
    await waitFor(() => expect(notes.notes().map((n) => n.body)).toEqual(["あとで調べる"]));
  });

  it("says so when there are no notes, and why the list could not be read", async () => {
    open("/notes", createNoteCatalog());
    expect(await screen.findByText(/メモはまだありません/)).toBeTruthy();
    cleanup();
    const broken = createNoteCatalog();
    broken.service.listNotes = () => {
      throw new ConnectError("no store", Code.FailedPrecondition);
    };
    open("/notes", broken);
    expect(await screen.findByText(/メモを残す場所がない起動のしかたです/)).toBeTruthy();
  });
});
