import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const gib = 1n << 30n;

const usage = (freeBytes: bigint) => ({
  space: { totalBytes: 100n * gib, freeBytes },
  usedBytes: 7n * gib,
  componentsKnown: true,
  versions: [
    {
      source: "kubernetes",
      commit: "0123456789abcdef",
      tags: ["v1.36.0"],
      sourceBytes: gib,
      cacheBytes: 3n * gib,
      components: ["kube-apiserver"],
      goals: [{ id: "goal-1", title: "Pod ができるまで" }],
    },
    { source: "etcd", commit: "fedcba9876543210", sourceBytes: gib },
  ],
  others: [
    { kind: "go", name: "1.24.6", bytes: gib },
    { kind: "go", name: "1.23.0", bytes: gib },
  ],
});

const openDisk = (disk: FakeServices["disk"]) => renderAt(routes, "/disk", createFakeTransport({ disk }));

describe("DiskPage", () => {
  it("shows the size of each version and what uses it", async () => {
    openDisk({ getDiskUsage: () => usage(60n * gib) });
    const versions = within(await screen.findByRole("table", { name: "バージョンごとの使用量" }));
    const used = versions.getByText("kubernetes v1.36.0").closest("tr");
    expect(used?.textContent).toContain("4.0 GiB");
    expect(used?.textContent).toContain("kube-apiserver");
    expect(versions.getByRole("link", { name: "Pod ができるまで" }).getAttribute("href")).toBe("/goals/goal-1");
    const unused = versions.getByText("etcd fedcba987654").closest("tr");
    expect(unused?.textContent).toContain("使っていません");
    const others = screen.getByRole("table", { name: "そのほかの使用量" });
    expect(others.textContent).toContain("1.24.6: 1.0 GiB");
    expect(others.textContent).toContain("2.0 GiB");
    expect(screen.getByLabelText("ディスクの空き").textContent).toContain("空き 60.0 GiB / 全体 100.0 GiB");
  });

  it("counts again when asked", async () => {
    let free = 60n * gib;
    openDisk({ getDiskUsage: () => usage(free) });
    await screen.findByText("60.0 GiB");
    free = 50n * gib;
    fireEvent.click(screen.getByRole("button", { name: "数え直す" }));
    expect(await screen.findByText("50.0 GiB")).toBeTruthy();
  });

  it("does not call a version unused when it cannot tell, and says why the snapshots are missing", async () => {
    openDisk({
      getDiskUsage: () => ({
        ...usage(gib),
        versions: [{ source: "etcd", commit: "fedcba9876543210", sourceBytes: gib, keep: "unknown" }],
        componentsKnown: false,
        snapshotsError: "agent is unreachable",
      }),
    });
    const row = (await screen.findByText("etcd fedcba987654")).closest("tr");
    expect(row?.textContent).toContain("分かりません");
    expect(row?.textContent).not.toContain("使っていません");
    expect(screen.getByRole("alert").textContent).toContain("agent is unreachable");
  });

  it("says that nothing was fetched yet, and why the usage could not be read", async () => {
    const { view } = openDisk({ getDiskUsage: () => ({}) });
    expect(await screen.findByText(/取り出したソースはまだありません/)).toBeTruthy();
    view.unmount();
    openDisk({
      getDiskUsage: () => {
        throw new ConnectError("not configured", Code.FailedPrecondition);
      },
    });
    expect(await screen.findByText(/ディスクの使用量の取得に失敗しました/)).toBeTruthy();
  });
});

describe("removing versions", () => {
  const old = { source: "kubernetes", commit: "0ld", tags: ["v1.20.0"], sourceBytes: gib, cacheBytes: 3n * gib };
  const goal = { ...old, commit: "g0al", tags: ["v1.21.0"], keep: "goal-source" };
  const used = { ...old, commit: "us3d", tags: ["v1.36.0"], components: ["etcd"], keep: "in-use" };

  /** 消した頼みを removals に覚え、頼まれたら一覧から除くフェイクの DiskService。 */
  function fakeDisk(fail?: ConnectError) {
    let versions = [used, goal, old];
    const removals: string[] = [];
    const service: FakeServices["disk"] = {
      getDiskUsage: () => ({ ...usage(gib), versions }),
      removeDiskVersions: (req) => {
        removals.push(...req.removals.map((r) => `${r.kind} ${r.commit}`));
        if (fail) {
          throw fail;
        }
        versions = versions.filter((v) => !req.removals.some((r) => r.kind === "source" && r.commit === v.commit));
        return {};
      },
    };
    return { service, removals };
  }
  const choose = (name: string) => fireEvent.click(screen.getByRole("checkbox", { name }));
  const removeButton = () => screen.getByRole<HTMLButtonElement>("button", { name: "消す" });

  it("shows what disappears before anything is removed", async () => {
    const { service, removals } = fakeDisk();
    openDisk(service);
    await screen.findByText("kubernetes v1.20.0");
    const panel = screen.getByRole("region", { name: "消えるもの" });
    expect(panel.textContent).toContain("バージョンを選ぶと");
    expect(removeButton().disabled).toBe(true);

    choose("kubernetes v1.20.0 を消す");
    choose("kubernetes v1.21.0 を消す");
    choose("取り出したソースも消す");
    const items = within(screen.getByRole("list", { name: "消えるものの一覧" }))
      .getAllByRole("listitem")
      .map((i) => i.textContent);
    expect(items).toEqual([
      "kubernetes v1.21.0: ビルドのキャッシュ（3.0 GiB）ゴールに結んだトレースのソースなので、取り出したソースは残します",
      "kubernetes v1.20.0: 取り出したソースとビルドのキャッシュ（4.0 GiB）",
    ]);
    expect(panel.textContent).toContain("トレース、スナップショット、etcd のデータは消しません");

    fireEvent.click(removeButton());
    expect(screen.getByLabelText("削除の確認").textContent).toContain("2 件を消します。約 7.0 GiB 空きます");
    expect(removals).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "消してよい" }));
    await waitFor(() => expect(screen.queryByText("kubernetes v1.20.0")).toBeNull());
    expect(removals).toEqual(["build-cache g0al", "source 0ld"]);
    expect((await screen.findByRole("status")).textContent).toBe(
      "kubernetes v1.21.0 のビルドのキャッシュ、kubernetes v1.20.0 の取り出したソースとビルドのキャッシュを消しました。約 7.0 GiB 空きました。",
    );
    expect(panel.textContent).toContain("バージョンを選ぶと");
  });

  it("asks again after the choice changed, and goes back to the build cache after a removal", async () => {
    openDisk(fakeDisk().service);
    await screen.findByText("kubernetes v1.20.0");
    choose("kubernetes v1.20.0 を消す");
    choose("取り出したソースも消す");
    fireEvent.click(removeButton());
    choose("kubernetes v1.20.0 を消す");
    choose("kubernetes v1.21.0 を消す");
    expect(screen.queryByRole("button", { name: "消してよい" })).toBeNull();
    fireEvent.click(removeButton());
    fireEvent.click(screen.getByRole("button", { name: "消してよい" }));
    expect(screen.getByRole<HTMLInputElement>("checkbox", { name: "取り出したソースも消す" }).checked).toBe(false);
    await waitFor(() => expect(removeButton().hasAttribute("data-loading")).toBe(false));
  });

  it("removes only the build cache by default", async () => {
    const { service, removals } = fakeDisk();
    openDisk(service);
    await screen.findByText("kubernetes v1.20.0");
    choose("kubernetes v1.20.0 を消す");
    fireEvent.click(removeButton());
    fireEvent.click(screen.getByRole("button", { name: "消してよい" }));
    await waitFor(() => expect(removals).toEqual(["build-cache 0ld"]));
  });

  it("does not let a version in use be chosen, and says why", async () => {
    openDisk(fakeDisk().service);
    await screen.findByText("kubernetes v1.36.0");
    const box = screen.getByRole<HTMLInputElement>("checkbox", { name: "kubernetes v1.36.0 を消す" });
    expect(box.disabled).toBe(true);
    expect(box.closest("tr")?.textContent).toContain("コンポーネントが使っているので、消せません");
  });

  it("says that nothing was removed when a version came into use", async () => {
    openDisk(fakeDisk(new ConnectError("kept", Code.FailedPrecondition)).service);
    await screen.findByText("kubernetes v1.20.0");
    choose("kubernetes v1.20.0 を消す");
    fireEvent.click(removeButton());
    fireEvent.click(screen.getByRole("button", { name: "消してよい" }));
    expect((await screen.findByRole("alert")).textContent).toContain("何も消していません");
    expect(screen.queryByText(/を消しました/)).toBeNull();
  });
});

describe("BuildSpaceNotice in the confirmation of the start", () => {
  const build = (free: bigint) => ({
    space: { totalBytes: 100n * gib, freeBytes: free },
    estimates: [{ source: "kubernetes", bytes: 4n * gib }],
    neededBytes: 4n * gib,
    short: free < 4n * gib,
  });

  it("reads the free space again when events were dropped", async () => {
    let free = 60n * gib;
    const feed = createEventFeed();
    renderAt(
      routes,
      "/",
      createFakeTransport({ disk: { getBuildSpace: () => build(free) }, watchEvents: feed.watchEvents }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
    await screen.findByLabelText("ディスクの空き");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    free = gib;
    act(() => feed.drop(1n, 9n));
    expect(await screen.findByRole("alert", { name: "ディスクの空きが足りないかもしれません" })).toBeTruthy();
  });

  it("shows the free space before a build, warns when it is short, and never blocks the start", async () => {
    let free = 60n * gib;
    const feed = createEventFeed();
    renderAt(
      routes,
      "/",
      createFakeTransport({ disk: { getBuildSpace: () => build(free) }, watchEvents: feed.watchEvents }),
    );
    fireEvent.click(await screen.findByRole("button", { name: "クラスタを起動" }));
    expect((await screen.findByLabelText("ディスクの空き")).textContent).toContain("空きは 60.0 GiB");
    expect(screen.queryByText("ディスクの空きが足りないかもしれません")).toBeNull();
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    free = gib;
    act(() => feed.push("cluster-progress", { step: "build", target: "etcd", status: "succeeded" }));
    const notice = await screen.findByRole("alert", { name: "ディスクの空きが足りないかもしれません" });
    expect(notice.textContent).toContain("約 3.0 GiB 足りません");
    expect(within(notice).getByRole("link", { name: "ディスクの使用量を見る" }).getAttribute("href")).toBe("/disk");
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "この内容で起動" }).hasAttribute("disabled")).toBe(false),
    );
  });
});
