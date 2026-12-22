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
      getDiskUsage: () => ({ ...usage(gib), componentsKnown: false, snapshotsError: "agent is unreachable" }),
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

describe("BuildSpaceNotice in the confirmation of the start", () => {
  const build = (free: bigint) => ({
    space: { totalBytes: 100n * gib, freeBytes: free },
    estimates: [{ source: "kubernetes", bytes: 4n * gib }],
    neededBytes: 4n * gib,
    short: free < 4n * gib,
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
