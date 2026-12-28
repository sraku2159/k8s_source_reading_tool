import { cleanup, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../routes";
import { createFakeTransport, type FakeServices } from "../testing/fakeApi";
import { renderAt } from "../testing/routeContract";

afterEach(cleanup);

const open = (url: string, services: FakeServices) => renderAt(routes, url, createFakeTransport(services));
const goal = { kind: "goal", id: "goal-2", path: "/work/goals/goal-2", error: "decode goal.json: unexpected end" };
const trace = { kind: "trace", id: "t-broken", path: "/work/traces/t-broken", error: "meta.json: unexpected end" };
const edit = { kind: "edit", id: "e-broken", path: "/work/edits/kubernetes/versions/e-broken.json", error: "bad" };

/** 名前 title の知らせに、id、場所、理由と、することが出るかを確かめる。 */
async function expectNotice(title: string, item: { id: string; path: string; error: string }) {
  const notice = await screen.findByRole("alert", { name: title });
  const items = within(notice).getByRole("list", { name: "読めないもの" });
  for (const part of [item.id, item.path, item.error]) {
    expect(items.textContent).toContain(part);
  }
  expect(notice.textContent).toContain("ファイルは消さずに残しています");
  expect(notice.textContent).toContain("バックアップがあれば");
  return notice;
}

describe("UnreadableNotice", () => {
  it("shows the goals that could be read next to the ones that could not", async () => {
    open("/goals", {
      goals: { listGoals: () => ({ goals: [{ id: "goal-1", title: "読めるゴール" }], unreadable: [goal] }) },
    });
    const notice = await expectNotice("読めないゴールが 1 件あります", goal);
    expect(notice.textContent).toContain("自動で消しません");
    expect(screen.getByRole("link", { name: "読めるゴール" })).toBeTruthy();
  });

  it("does not say that there is no goal yet when none could be read", async () => {
    open("/goals", { goals: { listGoals: () => ({ unreadable: [goal] }) } });
    await expectNotice("読めないゴールが 1 件あります", goal);
    expect(screen.queryByText(/ゴールはまだありません/)).toBeNull();
  });

  it("shows the traces that could be read next to the ones that could not", async () => {
    open("/traces", {
      traces: { listTraces: () => ({ traces: [{ id: "t1", object: { name: "web" } }], unreadable: [trace] }) },
    });
    await expectNotice("読めないトレースが 1 件あります", trace);
    expect(within(screen.getByRole("list", { name: "トレース" })).getAllByRole("listitem")).toHaveLength(1);
  });

  it("tells an unreadable trace of a goal from a deleted one, and leaves out those of other goals", async () => {
    const other = { ...trace, id: "t-other" };
    open("/goals/g1", {
      goals: { getGoal: () => ({ goal: { id: "g1", title: "Pod を増やすのはだれか", traces: ["t-broken", "gone"] } }) },
      traces: { listTraces: () => ({ unreadable: [trace, other] }) },
    });
    const list = await screen.findByRole("list", { name: "このゴールのトレース" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["t-brokenトレースを読めません", "goneトレースが見つかりません"]);
    const notice = await expectNotice("読めないトレースが 1 件あります", trace);
    expect(notice.textContent).not.toContain("t-other");
  });

  it("shows the versions that could be read next to the ones that could not", async () => {
    open("/components/kube-controller-manager/edits", {
      sourceEdits: { listSourceEdits: () => ({ edits: [{ id: "readable00001" }], unreadable: [edit] }) },
    });
    const notice = await expectNotice("読めない書き換えのバージョンが 1 件あります", edit);
    expect(notice.textContent).not.toContain("自動で消しません");
    expect(screen.getByRole("region", { name: "トレースを取っていないバージョン" })).toBeTruthy();
  });

  it("does not say that a version was never traced while a trace cannot be read", async () => {
    open("/components/kube-controller-manager/edits", {
      sourceEdits: { listSourceEdits: () => ({ edits: [{ id: "readable00001" }] }) },
      traces: { listTraces: () => ({ traces: [], unreadable: [trace] }) },
    });
    const untraced = await screen.findByRole("region", { name: "トレースを取っていないバージョン" });
    expect(untraced.textContent).toContain("読めないトレースを取ったバージョンも入っている");
    const traced = screen.getByRole("region", { name: "トレースを取ったバージョン" });
    expect(traced.textContent).not.toContain("まだありません");
  });

  it("does not say that every trace of the goal ran without edits while one cannot be read", async () => {
    open("/goals/g1", {
      goals: { getGoal: () => ({ goal: { id: "g1", title: "g", traces: [trace.id] } }) },
      traces: { listTraces: () => ({ traces: [], unreadable: [trace] }) },
    });
    const versions = await screen.findByRole("region", { name: "このゴールのトレースを取ったバージョン" });
    expect(await within(versions).findByText(/どのバージョンで取ったかは分かりません/)).toBeTruthy();
    expect(versions.textContent).not.toContain("書き換えずに取ったもの");
  });

  it("shows the captures whose record could not be read, which can still be opened and removed", async () => {
    const record = { kind: "capture", id: "kcm-1-2", path: "/data/captures/kcm-1-2.json", error: "unexpected end" };
    open("/snapshots", {
      captures: {
        listCaptures: () => ({
          captures: [
            { id: "kcm-1-1", component: "kcm", function: "main.f" },
            { id: "kcm-1-2", component: "kcm" },
          ],
          unreadable: [record],
        }),
      },
    });
    const notice = await expectNotice("読めないスナップショットの目録が 1 件あります", record);
    expect(notice.textContent).toContain("コンテナの中のパス");
    expect(notice.textContent).not.toContain("自動で消しません");
    expect(screen.getByRole("listitem", { name: "関数の入口のスナップショット kcm-1-1" })).toBeTruthy();
    const broken = screen.getByRole("listitem", { name: "関数の入口のスナップショット kcm-1-2" });
    expect(within(broken).getByRole("link", { name: /goroutine を見る/ })).toBeTruthy();
    expect(broken.textContent).toContain("取った関数、goroutine、止めた時間は分かりません");
    expect(within(broken).queryByText("止めた時間")).toBeNull();
  });

  it("keeps the sources on the disk page, and still offers the build cache", async () => {
    open("/disk", {
      disk: {
        getDiskUsage: () => ({
          versions: [{ source: "kubernetes", commit: "0ld", tags: ["v1.20.0"], cacheBytes: 1n, keep: "unreadable" }],
          componentsKnown: true,
          unreadable: [goal],
        }),
      },
    });
    await expectNotice("読めないゴールが 1 件あります", goal);
    const row = screen.getByText("kubernetes v1.20.0").closest("tr");
    expect(row?.textContent).toContain("分かりません");
    expect(screen.getByRole<HTMLInputElement>("checkbox", { name: "kubernetes v1.20.0 を消す" }).disabled).toBe(false);
  });
});
