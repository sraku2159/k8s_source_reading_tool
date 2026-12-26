import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { GetSnapshotStackRequest, LoadSnapshotValueRequest } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

function open(snapshots: FakeServices["snapshots"], url = "/snapshots/s1/kube-apiserver") {
  return renderAt(routes, url, createFakeTransport({ snapshots }));
}

const handler = {
  function: "k8s.io/apiserver/pkg/endpoints/handlers.createHandler",
  file: "staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go",
  line: 120n,
};
const main = { function: "main.main", file: "cmd/kube-apiserver/apiserver.go", line: 33n };

/** goroutine を2つ持つダンプのフェイクの SnapshotService。受けた要求を覚える。 */
function fakeDump(overrides: Partial<FakeServices["snapshots"]> = {}) {
  const stacks: GetSnapshotStackRequest[] = [];
  const loads: LoadSnapshotValueRequest[] = [];
  const service: FakeServices["snapshots"] = {
    listSnapshotGoroutines: (req) => {
      expect(req.snapshotId).toBe("s1");
      expect(req.component).toBe("kube-apiserver");
      return {
        goroutines: [
          { id: 1n, current: main, start: "runtime.main" },
          { id: 7n, current: handler, start: "net/http.(*conn).serve" },
        ],
      };
    },
    getSnapshotStack: (req) => {
      stacks.push(req);
      return {
        frames: [handler, main],
        values: [{ args: [{ name: "obj", type: "runtime.Object", concreteType: "*apps.Deployment", ref: "r1" }] }, {}],
      };
    },
    loadSnapshotValue: (req) => {
      loads.push(req);
      return { value: { type: "*apps.Deployment", children: [{ name: "Name", type: "string", text: '"web"' }] } };
    },
    ...overrides,
  };
  return { service, stacks, loads };
}

async function openStackOf7() {
  const item = await screen.findByRole("listitem", { name: "goroutine 7" });
  fireEvent.click(within(item).getByRole("button", { name: "goroutine 7 を開く" }));
  await screen.findByRole("list", { name: "goroutine 7 のスタック" });
  fireEvent.click(screen.getByRole("button", { name: "handlers.createHandler の引数とローカル変数" }));
  return item;
}

describe("SnapshotDumpPage", () => {
  it("lists the goroutines with where they are and how they started", async () => {
    open(fakeDump().service);
    expect(await screen.findByRole("heading", { name: "スナップショット s1 の kube-apiserver" })).toBeTruthy();
    const list = await screen.findByRole("list", { name: "goroutine" });
    const items = within(list).getAllByRole("listitem", { name: /^goroutine / });
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["goroutine 1", "goroutine 7"]);
    expect(items[1]?.textContent).toContain(
      "handlers.createHandler staging/src/k8s.io/apiserver/pkg/endpoints/handlers/create.go:120",
    );
    expect(items[1]?.textContent).toContain("goroutine を始めた関数 http.(*conn).serve");
    expect(screen.getByLabelText("goroutine の数").textContent).toBe("goroutine は 2 個です");
  });

  it("narrows the goroutines by a query", async () => {
    open(fakeDump().service);
    await screen.findByRole("list", { name: "goroutine" });
    fireEvent.change(screen.getByRole("searchbox"), { target: { value: "createHandler" } });
    const items = within(screen.getByRole("list", { name: "goroutine" })).getAllByRole("listitem", {
      name: /^goroutine /,
    });
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["goroutine 7"]);
    expect(screen.getByLabelText("goroutine の数").textContent).toBe("2 個のうち 1 個が一致しました");
  });

  it("caps the list and asks to narrow it", async () => {
    const many = Array.from({ length: 250 }, (_, i) => ({ id: BigInt(i + 1), current: main, start: "" }));
    open(fakeDump({ listSnapshotGoroutines: () => ({ goroutines: many }) }).service);
    const list = await screen.findByRole("list", { name: "goroutine" });
    expect(within(list).getAllByRole("listitem", { name: /^goroutine / })).toHaveLength(200);
    expect(screen.getByLabelText("goroutine の数").textContent).toBe(
      "goroutine は 250 個です。先頭の 200 個を出しています。絞り込んでください",
    );
  });

  it("opens a goroutine's stack and reads a value that was not read yet", async () => {
    const dump = fakeDump();
    open(dump.service);
    await openStackOf7();
    expect(dump.stacks.map((r) => [r.snapshotId, r.component, r.goroutine])).toEqual([["s1", "kube-apiserver", 7n]]);
    const args = screen.getByRole("list", { name: "引数" });
    const obj = within(args).getByRole("listitem", { name: "obj" });
    // まだ読んでいない中身は、開くときに読む。
    expect(obj.textContent).toBe("obj runtime.Object(*apps.Deployment) → …");
    fireEvent.click(within(obj).getByRole("button", { name: "obj を開く" }));
    const content = await screen.findByRole("list", { name: "obj の中身" });
    expect(within(content).getByRole("listitem", { name: "Name" }).textContent).toBe('Name string "web"');
    expect(within(obj).getByRole("button", { name: "obj を開く" }).getAttribute("aria-expanded")).toBe("true");
    expect(obj.textContent).toContain("obj *apps.Deployment → {Name}");
    expect(dump.loads.map((r) => [r.snapshotId, r.component, r.ref])).toEqual([["s1", "kube-apiserver", "r1"]]);
  });

  it("asks to reopen the stack when the dump was opened again, and reopens it", async () => {
    const dump = fakeDump({
      loadSnapshotValue: () => {
        throw new ConnectError("value r1", Code.NotFound);
      },
    });
    open(dump.service);
    await openStackOf7();
    fireEvent.click(screen.getByRole("button", { name: "obj を開く" }));
    const alert = await screen.findByRole("alert", { name: "obj の読み込みの失敗" });
    expect(alert.textContent).toContain("スタックを開き直してください");
    fireEvent.click(screen.getByRole("button", { name: "スタックを開き直す" }));
    await screen.findByRole("button", { name: "handlers.createHandler の引数とローカル変数" });
    expect(dump.stacks).toHaveLength(2);
  });

  it("shows the stack of the chosen goroutine in the panel on the right, and keeps the choice in the URL", async () => {
    const { router } = open(fakeDump().service);
    const panel = screen.getByRole("complementary", { name: "スタック" });
    expect(panel.textContent).toBe("goroutine を選ぶと、ここにスタックと引数・ローカル変数を出します。");
    const item = await openStackOf7();
    expect(within(panel).getByRole("list", { name: "goroutine 7 のスタック" })).toBeTruthy();
    expect(within(item).getByRole("button", { name: "goroutine 7 を開く" }).getAttribute("aria-pressed")).toBe("true");
    expect(router.state.location.search).toBe("?goroutine=7");
  });

  it("opens the stack of the goroutine named in the URL", async () => {
    const dump = fakeDump();
    open(dump.service, "/snapshots/s1/kube-apiserver?goroutine=7");
    await screen.findByRole("list", { name: "goroutine 7 のスタック" });
    expect(dump.stacks.map((r) => r.goroutine)).toEqual([7n]);
  });

  it("explains why the dump cannot be opened", async () => {
    open({
      listSnapshotGoroutines: () => {
        throw new ConnectError("snapshot reader is not configured", Code.FailedPrecondition);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toContain(
      "コンポーネントごとのコンテナを使って起動していない",
    );
  });

  it("shows the goal under the snapshots", async () => {
    open(fakeDump().service);
    await screen.findByRole("list", { name: "goroutine" });
    const nav = screen.getByRole("navigation", { name: "ゴール" });
    expect(nav.textContent).toContain("スナップショットを選ぶ");
    expect(nav.textContent).toContain("スナップショット s1 の kube-apiserver を見る");
  });
});
