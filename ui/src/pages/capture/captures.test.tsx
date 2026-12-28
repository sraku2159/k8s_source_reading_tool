import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type {
  CaptureSchema,
  DeleteCaptureRequest,
  GetCaptureStackRequest,
  LoadCaptureValueRequest,
} from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";
import { captureListDescription, captureListUrl, captureUrl, missingCaptureNote } from "./captures";

afterEach(cleanup);

type CaptureInit = MessageInitShape<typeof CaptureSchema>;

const capture = (id: string, goroutine: bigint): CaptureInit => ({
  id,
  component: "kube-controller-manager",
  pid: 42n,
  function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
  goroutine,
  at: { seconds: 100n },
  paused: { seconds: 0n, nanos: 3_000_000 },
  diskUsage: 50n * 1024n ** 2n,
});

const sync = {
  function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment",
  file: "pkg/controller/deployment/deployment_controller.go",
  line: 590n,
};
const main = { function: "main.main", file: "cmd/kube-controller-manager/controller-manager.go", line: 30n };

function open(captures: FakeServices["captures"], url: string) {
  return renderAt(routes, url, createFakeTransport({ captures }));
}

/** 2つのスナップショットを持ち、goroutine 1 と 9 を開けるフェイクの CaptureService。受けた要求を覚える。 */
function fakeCaptures(initial: CaptureInit[] = [capture("c1", 9n), capture("c2", 11n)]) {
  let list = initial;
  const deleted: DeleteCaptureRequest[] = [];
  const stacks: GetCaptureStackRequest[] = [];
  const loads: LoadCaptureValueRequest[] = [];
  const service: FakeServices["captures"] = {
    listCaptures: () => ({ captures: list }),
    deleteCapture: (req) => {
      deleted.push(req);
      list = list.filter((c) => c.id !== req.id);
      return {};
    },
    listCaptureGoroutines: (req) => {
      expect(req.captureId).toBe("c1");
      return {
        goroutines: [
          { id: 1n, current: main, start: "runtime.main" },
          { id: 9n, current: sync, start: "k8s.io/client-go/util/workqueue.(*Type).Get" },
        ],
      };
    },
    getCaptureStack: (req) => {
      stacks.push(req);
      return {
        frames: [sync, main],
        values: [{ args: [{ name: "key", type: "string", ref: "r1" }] }, {}],
      };
    },
    loadCaptureValue: (req) => {
      loads.push(req);
      return { value: { type: "string", text: '"default/web"' } };
    },
  };
  return { service, deleted, stacks, loads };
}

describe("captureUrl", () => {
  it("escapes the ID and points back to the row in the list", () => {
    expect(captureUrl("c 1")).toBe("/snapshots/captures/c%201");
    expect(captureListUrl("c1")).toBe("/snapshots#capture-c1");
  });
});

describe("the list of snapshots taken at function entries", () => {
  it("lists them on the snapshot page with the function, the goroutine and the size", async () => {
    open(fakeCaptures().service, "/snapshots");
    const list = await screen.findByRole("list", { name: "関数の入口で取ったスナップショット" });
    const items = within(list).getAllByRole("listitem");
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual([
      "関数の入口のスナップショット c1",
      "関数の入口のスナップショット c2",
    ]);
    expect(items[0]?.id).toBe("capture-c1");
    expect(items[0]?.textContent).toContain(
      "kube-controller-manager の deployment.(*DeploymentController).syncDeployment",
    );
    expect(items[0]?.textContent).toContain("goroutine 9");
    expect(items[0]?.textContent).toContain("止めた時間 3 ミリ秒");
    expect(items[0]?.textContent).toContain("ディスクの使用量 50.0 MiB");
    expect(
      within(items[0]!).getByRole("link", { name: "スナップショット c1 の goroutine を見る" }).getAttribute("href"),
    ).toBe("/snapshots/captures/c1");
  });

  it("shows the binary kept to open it, and why one without a binary cannot be opened", async () => {
    open(
      fakeCaptures([
        { ...capture("c1", 9n), binaryDiskUsage: 149n * 1024n ** 2n },
        { ...capture("c2", 11n), missing: true },
      ]).service,
      "/snapshots",
    );
    const kept = await screen.findByRole("listitem", { name: "関数の入口のスナップショット c1" });
    expect(kept.textContent).toContain("一緒に残したバイナリ 149.0 MiB（同じビルドのスナップショットと共有）");
    expect(kept.textContent).not.toContain("開けません");
    const gone = screen.getByRole("listitem", { name: "関数の入口のスナップショット c2" });
    expect(gone.textContent).toContain(missingCaptureNote);
    expect(gone.textContent).not.toContain("一緒に残したバイナリ");
    expect(within(gone).queryByRole("link", { name: "スナップショット c2 の goroutine を見る" })).toBeNull();
    expect(within(gone).getByRole("button", { name: "消す" })).toBeTruthy();
  });

  it("removes one after it is confirmed", async () => {
    const fake = fakeCaptures();
    open(fake.service, "/snapshots");
    const item = await screen.findByRole("listitem", { name: "関数の入口のスナップショット c1" });
    fireEvent.click(within(item).getByRole("button", { name: "消す" }));
    expect(within(item).getByLabelText("削除の確認").textContent).toContain(
      "スナップショット c1 を kube-controller-manager のコンテナから消します",
    );
    fireEvent.click(within(item).getByRole("button", { name: "消してよい" }));
    await vi.waitFor(() =>
      expect(screen.queryByRole("listitem", { name: "関数の入口のスナップショット c1" })).toBeNull(),
    );
    expect(fake.deleted.map((r) => r.id)).toEqual(["c1"]);
  });

  it("says when there are none, and why it could not remove one", async () => {
    open(fakeCaptures([]).service, "/snapshots");
    await screen.findByText("関数の入口で取ったスナップショットはまだありません。");
    cleanup();
    open(
      {
        ...fakeCaptures().service,
        deleteCapture: () => {
          throw new ConnectError("capture c1", Code.NotFound);
        },
      },
      "/snapshots",
    );
    const item = await screen.findByRole("listitem", { name: "関数の入口のスナップショット c1" });
    fireEvent.click(within(item).getByRole("button", { name: "消す" }));
    fireEvent.click(within(item).getByRole("button", { name: "消してよい" }));
    expect(
      (await screen.findByRole("alert", { name: "関数の入口で取ったスナップショットの削除の失敗" })).textContent,
    ).toBe(
      "スナップショット c1 の削除に失敗しました。スナップショットが見つかりません。すでに消えているかもしれません。元のエラーを見る[not_found] capture c1",
    );
  });
});

describe("CaptureDumpPage", () => {
  it("puts the goroutine that hit the entry first, opens its stack and reads a value from the snapshot", async () => {
    const fake = fakeCaptures();
    open(fake.service, "/snapshots/captures/c1");
    expect((await screen.findByLabelText("スナップショットを取ったところ")).textContent).toContain(
      "kube-controller-manager の deployment.(*DeploymentController).syncDeployment を呼んだときに取りました。止めた時間は 3 ミリ秒です。",
    );
    expect(screen.getByText(/1つ選ぶと/)).toBeTruthy();
    const list = await screen.findByRole("list", { name: "goroutine" });
    const items = within(list).getAllByRole("listitem", { name: /^goroutine \d+$/ });
    expect(items.map((li) => li.getAttribute("aria-label"))).toEqual(["goroutine 9", "goroutine 1"]);
    expect(items[0]?.textContent).toContain("この関数を呼んだ goroutine");
    await screen.findByRole("list", { name: "goroutine 9 のスタック" });
    expect(fake.stacks.map((r) => [r.captureId, r.goroutine])).toEqual([["c1", 9n]]);
    fireEvent.click(screen.getByRole("button", { name: /syncDeployment の引数とローカル変数/ }));
    fireEvent.click(await screen.findByRole("button", { name: "key を開く" }));
    await screen.findByText('"default/web"');
    expect(fake.loads.map((r) => [r.captureId, r.ref])).toEqual([["c1", "r1"]]);
  });

  it("says why the snapshot could not be opened", async () => {
    open(
      {
        ...fakeCaptures().service,
        listCaptureGoroutines: () => {
          throw new ConnectError("no capture reader", Code.FailedPrecondition);
        },
      },
      "/snapshots/captures/c1",
    );
    expect((await screen.findByRole("alert")).textContent).toBe(
      "goroutine の一覧の取得に失敗しました。スナップショットを開けません。コンポーネントごとのコンテナを使って起動していないか、スナップショットを置いたコンテナが動いていません。元のエラーを見る[failed_precondition] no capture reader",
    );
  });

  it("does not state what the unreadable record would say, and still lists the goroutines", async () => {
    const fake = fakeCaptures([{ id: "c1", component: "kube-controller-manager", at: { seconds: 100n } }]);
    open(fake.service, "/snapshots/captures/c1");
    const taken = await screen.findByLabelText("スナップショットを取ったところ");
    expect(taken.textContent).toContain("取った関数、goroutine、止めた時間は分かりません");
    expect(taken.textContent).not.toContain("goroutine 0");
    expect(await screen.findByText(/runtime\.main/)).toBeTruthy();
    expect(fake.stacks).toEqual([]);
  });

  it("says why a snapshot without a binary cannot be opened, without trying to open it", async () => {
    open(
      {
        ...fakeCaptures([{ ...capture("c1", 9n), missing: true }]).service,
        listCaptureGoroutines: () => {
          throw new Error("must not be opened");
        },
      },
      "/snapshots/captures/c1",
    );
    expect((await screen.findByRole("alert")).textContent).toBe(missingCaptureNote);
    expect(screen.getByLabelText("スナップショットを取ったところ").textContent).toContain("goroutine 9 が");
    expect(screen.queryByText(/1つ選ぶと/)).toBeNull();
  });

  it("says when the snapshot is no longer in the list", async () => {
    open(fakeCaptures().service, "/snapshots/captures/gone");
    expect((await screen.findByRole("alert")).textContent).toBe(
      "スナップショット gone は一覧にありません。すでに消えているかもしれません。",
    );
  });
});

describe("captureListDescription", () => {
  it("joins the sentences without a space between them", () => {
    expect(captureListDescription(false)).toContain("取る回数は関数ごとに決めます。スナップショットを置く場所は");
    expect(captureListDescription(false)).not.toMatch(/。 /);
    expect(captureListDescription(true)).toMatch(/バイナリも消えます。ここには、このゴールの/);
  });
});
