import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { DeleteSnapshotRequest, SnapshotSchema } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

type SnapshotInit = MessageInitShape<typeof SnapshotSchema>;

const snapshot = (id: string, seconds: bigint): SnapshotInit => ({
  id,
  takenAt: { seconds },
  paused: { seconds: 0n, nanos: 85_000_000 },
  dumps: [
    { component: "etcd", pid: 12n, size: 2n * 1024n ** 3n, diskUsage: 300n * 1024n ** 2n },
    { component: "kube-apiserver", pid: 34n, size: 1024n ** 3n, diskUsage: 200n * 1024n ** 2n },
  ],
});

function open(snapshots: FakeServices["snapshots"], url = "/snapshots") {
  return renderAt(routes, url, createFakeTransport({ snapshots }));
}

/** 一覧と、消すことを受け付けるフェイクの SnapshotService。受けた DeleteSnapshot の要求を覚える。 */
function fakeCatalog(initial: SnapshotInit[]) {
  let list = initial;
  const deleted: DeleteSnapshotRequest[] = [];
  const service: FakeServices["snapshots"] = {
    listSnapshots: () => ({ snapshots: list }),
    deleteSnapshot: (req) => {
      deleted.push(req);
      list = list.filter((s) => s.id !== req.id);
      return {};
    },
  };
  return { service, deleted, add: (s: SnapshotInit) => (list = [s, ...list]) };
}

describe("SnapshotListPage", () => {
  it("lists the snapshots with the paused time and the size of each dump", async () => {
    open(fakeCatalog([snapshot("s2", 200n), snapshot("s1", 100n)]).service);
    const list = await screen.findByRole("list", { name: "スナップショット" });
    const items = within(list).getAllByRole("listitem", { name: /^スナップショット / });
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["スナップショット s2", "スナップショット s1"]);
    expect(items[0]?.id).toBe("snapshot-s2");
    expect(items[0]?.textContent).toContain("止めた時間 85 ミリ秒");
    expect(items[0]?.textContent).toContain("ディスクの使用量 500.0 MiB（ファイルの大きさ 3.0 GiB）");
    const dumps = within(items[0] as HTMLElement).getByRole("table", { name: "ダンプ" });
    expect(
      within(dumps)
        .getAllByRole("row")
        .slice(1)
        .map((row) => Array.from(row.children, (c) => c.textContent)),
    ).toEqual([
      ["etcd", "12", "300.0 MiB", "2.0 GiB", "goroutine を見る"],
      ["kube-apiserver", "34", "200.0 MiB", "1.0 GiB", "goroutine を見る"],
    ]);
    expect(
      within(dumps).getByRole("link", { name: "kube-apiserver のダンプの goroutine を見る" }).getAttribute("href"),
    ).toBe("/snapshots/s2/kube-apiserver");
  });

  it("explains what is unknown in a snapshot recovered from its files", async () => {
    const recovered: SnapshotInit = {
      id: "old",
      takenAt: { seconds: 100n },
      recovered: true,
      dumps: [
        { component: "etcd", size: 10n, diskUsage: 5n },
        { component: "kube-apiserver", missing: true },
      ],
    };
    open(fakeCatalog([recovered, { id: "empty", takenAt: { seconds: 50n }, recovered: true }]).service);
    const item = await screen.findByRole("listitem", { name: "スナップショット old" });
    expect(item.textContent).toContain("ダンプのファイルから一覧に戻しました");
    expect(item.textContent).toContain("止めた時間 不明");
    const rows = within(within(item).getByRole("table", { name: "ダンプ" }))
      .getAllByRole("row")
      .slice(1)
      .map((row) => Array.from(row.children, (c) => c.textContent));
    expect(rows[0]).toEqual(["etcd", "不明", "5 バイト", "10 バイト", "goroutine を見る"]);
    expect(rows[1]?.[4]).toContain("開けません");
    const empty = screen.getByRole("listitem", { name: "スナップショット empty" });
    expect(empty.textContent).toContain("ダンプのファイルがありません");
    expect(within(empty).getByRole("button", { name: /消す/ })).toBeTruthy();
  });

  it("says that nothing is listed when the cluster was not started in boxes", async () => {
    open({});
    expect(await screen.findByText(/^スナップショットはまだありません/)).toBeTruthy();
  });

  it("takes a snapshot, shows the paused time and the marked trace, and lists again", async () => {
    const catalog = fakeCatalog([]);
    const { router } = open({
      ...catalog.service,
      takeSnapshot: () => {
        const taken = snapshot("s9", 300n);
        catalog.add(taken);
        return { snapshot: taken, traceId: "t1" };
      },
    });
    await screen.findByText(/^スナップショットはまだありません/);
    fireEvent.click(screen.getByRole("button", { name: "スナップショットを取る" }));
    const result = await screen.findByLabelText("スナップショットの結果");
    expect(result.textContent).toContain("スナップショット s9 を取りました。止めた時間: 85 ミリ秒。");
    expect(await screen.findByRole("listitem", { name: "スナップショット s9" })).toBeTruthy();
    fireEvent.click(within(result).getByRole("link", { name: "t1" }));
    await vi.waitFor(() => expect(router.state.location.pathname).toBe("/traces/t1"));
  });

  it("does not link a trace when it was not recording", async () => {
    open({ takeSnapshot: () => ({ snapshot: snapshot("s9", 300n), traceId: "" }) });
    fireEvent.click(await screen.findByRole("button", { name: "スナップショットを取る" }));
    const result = await screen.findByLabelText("スナップショットの結果");
    expect(within(result).queryByRole("link")).toBeNull();
  });

  it("explains why it could not take a snapshot", async () => {
    open({
      takeSnapshot: () => {
        throw new ConnectError("snapshots are not configured", Code.FailedPrecondition);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: "スナップショットを取る" }));
    expect((await screen.findByLabelText("スナップショットの失敗")).textContent).toContain(
      "スナップショットは、コンポーネントごとのコンテナで起動したクラスタでだけ取れます。元のエラーを見る[failed_precondition]",
    );
  });

  it("deletes a snapshot only after confirming, and can be cancelled", async () => {
    const catalog = fakeCatalog([snapshot("s2", 200n), snapshot("s1", 100n)]);
    open(catalog.service);
    const item = await screen.findByRole("listitem", { name: "スナップショット s1" });
    fireEvent.click(within(item).getByRole("button", { name: "消す" }));
    fireEvent.click(within(item).getByRole("button", { name: "やめる" }));
    expect(catalog.deleted).toEqual([]);

    fireEvent.click(within(item).getByRole("button", { name: "消す" }));
    expect(within(item).getByLabelText("削除の確認").textContent).toContain("トレースは残ります");
    fireEvent.click(within(item).getByRole("button", { name: "消してよい" }));
    await vi.waitFor(() => expect(screen.queryByRole("listitem", { name: "スナップショット s1" })).toBeNull());
    expect(catalog.deleted.map((r) => r.id)).toEqual(["s1"]);
    expect(screen.getByRole("listitem", { name: "スナップショット s2" })).toBeTruthy();
  });

  it("shows why a snapshot could not be deleted", async () => {
    open({
      listSnapshots: () => ({ snapshots: [snapshot("s1", 100n)] }),
      deleteSnapshot: () => {
        throw new ConnectError('no snapshot "s1"', Code.NotFound);
      },
    });
    const item = await screen.findByRole("listitem", { name: "スナップショット s1" });
    fireEvent.click(within(item).getByRole("button", { name: "消す" }));
    fireEvent.click(within(item).getByRole("button", { name: "消してよい" }));
    expect((await screen.findByLabelText("削除の失敗")).textContent).toBe(
      'スナップショット s1 の削除に失敗しました。スナップショットが見つかりません。すでに消えているかもしれません。元のエラーを見る[not_found] no snapshot "s1"',
    );
  });

  it("shows why the snapshots could not be listed", async () => {
    open({
      listSnapshots: () => {
        throw new ConnectError("down", Code.Unavailable);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toContain("スナップショットの一覧の取得に失敗しました");
  });
});
