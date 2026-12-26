import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import {
  ListedProbeSchema,
  type ListedProbe,
  type ProbeDefinition,
  type RemoveProbeRequest,
  type RestoreProbeRequest,
  UnplacedReason,
} from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const kcm = "kube-controller-manager";
const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

/**
 * 組み込みの1つから始まり、足す・外す・戻すを覚えるフェイクの ProbeService。notApplied を返すようにもできる。extra は
 * 一覧の最後にいつも足す定義。
 */
function fakeProbes(notApplied = "", extra: ListedProbe[] = []) {
  const builtin = create(ListedProbeSchema, {
    definition: {
      id: "kcm-deployment-sync",
      component: kcm,
      function: syncDeployment,
      stepKind: "controller-sync",
      extract: [{ name: "key", expr: "key" }],
    },
  });
  let added: ListedProbe[] = [];
  const set: ProbeDefinition[] = [];
  const removed: RemoveProbeRequest[] = [];
  const restored: RestoreProbeRequest[] = [];
  const service: FakeServices["probes"] = {
    listProbes: (req) => {
      if (req.component !== kcm) {
        throw new ConnectError("not built", Code.FailedPrecondition);
      }
      return { probes: [...(added.some((p) => p.replaces) ? [] : [builtin]), ...added, ...extra] };
    },
    setProbe: (req) => {
      const d = req.definition;
      if (!d) {
        throw new ConnectError("definition is required", Code.InvalidArgument);
      }
      if (d.function.includes("Bad")) {
        throw new ConnectError(`probe "${d.id}": bad symbol`, Code.InvalidArgument);
      }
      set.push(d);
      added = [
        ...added.filter((p) => p.definition?.id !== d.id),
        create(ListedProbeSchema, { definition: d, added: true, replaces: d.id === builtin.definition?.id }),
      ];
      return { change: { notApplied } };
    },
    removeProbe: (req) => {
      removed.push(req);
      const before = added.length;
      added = added.filter((p) => p.definition?.id !== req.id);
      if (added.length === before) {
        builtin.removed = true;
      }
      return { change: { notApplied } };
    },
    restoreProbe: (req) => {
      restored.push(req);
      builtin.removed = false;
      return { change: {} };
    },
  };
  return { service, set, removed, restored };
}

function open(url: string, probes: FakeServices["probes"], sources: FakeServices["sources"] = {}) {
  return renderAt(routes, url, createFakeTransport({ probes, sources }));
}

function field(form: HTMLElement, name: string) {
  return within(form).getByRole("textbox", { name });
}

describe("ProbesPage", () => {
  it("lists the builtin probes from the component page, removes one and restores it", async () => {
    const fake = fakeProbes();
    open(`/components/${kcm}`, fake.service);
    fireEvent.click(await screen.findByRole("link", { name: "観測する箇所" }));
    const item = await screen.findByRole("listitem", { name: "kcm-deployment-sync" });
    expect(item.textContent).toContain("（組み込み）");
    expect(item.textContent).toContain("deployment.(*DeploymentController).syncDeployment の入口");
    expect(item.textContent).toContain("ステップの種類 controller-sync、取り出す値 key=key");

    fireEvent.click(within(item).getByRole("button", { name: "kcm-deployment-sync を外す" }));
    expect((await screen.findByRole("status")).textContent).toBe("kcm-deployment-sync を外しました。");
    expect(fake.removed[0]).toMatchObject({ component: kcm, id: "kcm-deployment-sync" });
    const removed = await screen.findByRole("button", { name: "kcm-deployment-sync を戻す" });
    expect(screen.getByRole("listitem", { name: "kcm-deployment-sync" }).textContent).toContain(
      "（組み込み、外している）",
    );

    fireEvent.click(removed);
    expect(await screen.findByRole("button", { name: "kcm-deployment-sync を外す" })).toBeTruthy();
    expect(fake.restored[0]).toMatchObject({ component: kcm, id: "kcm-deployment-sync" });
  });

  it("adds a line probe with a condition and extracted values written like probes.yaml", async () => {
    const fake = fakeProbes();
    open(`/components/${kcm}/probes?file=pkg/controller/deployment/sync.go&line=42`, fake.service, {
      getLineFunction: (req) => {
        expect(req).toMatchObject({ component: kcm, path: "pkg/controller/deployment/sync.go", line: 42n });
        return { function: syncDeployment };
      },
    });
    const form = await screen.findByRole("form", { name: "観測する箇所を足す" });
    expect(within(form).getByRole("radio", { name: "関数の中の行" })).toHaveProperty("checked", true);
    expect(field(form, "ファイル")).toHaveProperty("value", "pkg/controller/deployment/sync.go");
    expect(field(form, "行")).toHaveProperty("value", "42");

    fireEvent.change(field(form, "ID"), { target: { value: "my-line" } });
    // 行を含む関数の名前は、入っている。
    expect(field(form, "関数")).toHaveProperty("value", syncDeployment);
    fireEvent.change(field(form, "条件"), { target: { value: 'key != ""' } });
    fireEvent.change(field(form, "ステップの種類"), { target: { value: "controller-sync" } });
    fireEvent.change(field(form, "説明"), { target: { value: " Deployment を sync する。 " } });
    fireEvent.change(field(form, "取り出す値 1 の名前"), { target: { value: "key" } });
    fireEvent.change(field(form, "取り出す値 1 の式"), { target: { value: "key" } });
    fireEvent.click(within(form).getByRole("button", { name: "取り出す値を増やす" }));
    fireEvent.change(field(form, "取り出す値 2 の名前"), { target: { value: "namespace" } });
    fireEvent.change(field(form, "取り出す値 2 の式"), { target: { value: "d.Namespace" } });
    fireEvent.click(within(form).getByRole("button", { name: "足す" }));

    expect((await screen.findByRole("status")).textContent).toBe("my-line を足しました。");
    expect(fake.set[0]).toMatchObject({
      id: "my-line",
      component: kcm,
      function: syncDeployment,
      file: "pkg/controller/deployment/sync.go",
      line: 42n,
      return: false,
      condition: 'key != ""',
      stepKind: "controller-sync",
      description: "Deployment を sync する。",
      extract: [
        { name: "key", expr: "key" },
        { name: "namespace", expr: "d.Namespace" },
      ],
    });
    const item = await screen.findByRole("listitem", { name: "my-line" });
    expect(item.textContent).toContain("Deployment を sync する。");
    expect(item.textContent).toContain("（足したもの）");
    expect(item.textContent).toContain("syncDeployment、pkg/controller/deployment/sync.go の 42 行目");
    expect(field(form, "ID")).toHaveProperty("value", "");
  });

  it("leaves the function empty when the line is not in one", async () => {
    open(`/components/${kcm}/probes?file=pkg/a.go&line=3`, fakeProbes().service, {
      getLineFunction: () => {
        throw new ConnectError("the line is not in a function", Code.NotFound);
      },
    });
    const form = await screen.findByRole("form", { name: "観測する箇所を足す" });
    expect(field(form, "関数")).toHaveProperty("value", "");
    expect(field(form, "行")).toHaveProperty("value", "3");
    expect(screen.getByText(/この行を含む関数が分からないので、関数の名前を入れてください/)).toBeTruthy();
  });

  it("copies a builtin probe into the form to replace it, and says when the change could not reach the recording", async () => {
    const fake = fakeProbes("agent unreachable");
    open(`/components/${kcm}/probes`, fake.service);
    fireEvent.click(await screen.findByRole("button", { name: "kcm-deployment-sync をコピーして足す" }));
    const form = screen.getByRole("form", { name: "観測する箇所を足す" });
    expect(field(form, "ID")).toHaveProperty("value", "kcm-deployment-sync");
    expect(field(form, "取り出す値 1 の式")).toHaveProperty("value", "key");
    fireEvent.click(within(form).getByRole("radio", { name: "関数の戻り" }));
    fireEvent.click(within(form).getByRole("button", { name: "足す" }));

    const note = await screen.findByRole("alert", { name: "反映できなかった変更" });
    expect(note.textContent).toContain(
      "変更は受け付けましたが、記録の途中のトレースに反映できなかったものがあります。",
    );
    expect(note.textContent).toContain("変更は、次の記録から反映されます。");
    expect(within(note).getByText("元のエラーを見る").closest("details")?.textContent).toContain("agent unreachable");
    expect(fake.set[0]).toMatchObject({ id: "kcm-deployment-sync", return: true });
  });

  it("says the builtin definition is back in the list after removing its replacement", async () => {
    const fake = fakeProbes();
    open(`/components/${kcm}/probes`, fake.service);
    fireEvent.click(await screen.findByRole("button", { name: "kcm-deployment-sync をコピーして足す" }));
    const form = screen.getByRole("form", { name: "観測する箇所を足す" });
    fireEvent.click(within(form).getByRole("button", { name: "足す" }));
    await waitFor(() =>
      expect(screen.getByRole("listitem", { name: "kcm-deployment-sync" }).textContent).toContain(
        "（足したもの、同じ ID の組み込みの代わり）",
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "kcm-deployment-sync を外す" }));
    await waitFor(() =>
      expect(screen.getByRole("status").textContent).toBe(
        "足した kcm-deployment-sync を外しました。同じ ID の組み込みの定義が、一覧に戻りました。",
      ),
    );
    await waitFor(() =>
      expect(screen.getByRole("listitem", { name: "kcm-deployment-sync" }).textContent).toContain("（組み込み）"),
    );
  });

  it("points out a missing field before sending and shows the backend's rejection", async () => {
    const fake = fakeProbes();
    open(`/components/${kcm}/probes`, fake.service);
    const form = await screen.findByRole("form", { name: "観測する箇所を足す" });
    fireEvent.change(field(form, "ID"), { target: { value: "p" } });
    fireEvent.change(field(form, "関数"), { target: { value: "pkg.Bad" } });
    fireEvent.click(within(form).getByRole("button", { name: "足す" }));
    expect(within(form).getByRole("alert", { name: "定義のエラー" }).textContent).toBe(
      "ステップの種類を入れてください（例: controller-sync）",
    );
    expect(fake.set).toEqual([]);

    fireEvent.change(field(form, "ステップの種類"), { target: { value: "s" } });
    fireEvent.click(within(form).getByRole("button", { name: "足す" }));
    expect((await screen.findByRole("alert", { name: "操作の失敗" })).textContent).toBe(
      '観測する箇所の追加に失敗しました。定義が正しくありません。元のエラーを見る[invalid_argument] probe "p": bad symbol',
    );
  });

  it("keeps a probe on a line the edit version rewrote from being edited", async () => {
    const fake = fakeProbes("", [
      create(ListedProbeSchema, {
        definition: { id: "my-line", component: kcm, function: syncDeployment, file: "pkg/a.go", stepKind: "s" },
        added: true,
        notInEdit: true,
      }),
    ]);
    open(`/components/${kcm}/probes`, fake.service);
    const item = await screen.findByRole("listitem", { name: "my-line" });
    expect(item.textContent).toContain("今のビルドに重ねたバージョンでこの行を書き換えたか消したので使わない");
    expect(item.textContent).toContain("pkg/a.go の、書き換えたバージョンにはない行");
    expect(within(item).getByRole("button", { name: "my-line を直す" })).toHaveProperty("disabled", true);
    expect(within(item).getByRole("button", { name: "my-line を外す" })).toHaveProperty("disabled", false);
  });

  it("says why a builtin probe could not be placed in this build's source, and opens it in the form to fix it", async () => {
    const fake = fakeProbes("", [
      create(ListedProbeSchema, {
        definition: {
          id: "kcm-workqueue-push",
          component: kcm,
          function: "k8s.io/client-go/util/workqueue.(*Typed[string]).Add",
          file: "staging/src/k8s.io/client-go/util/workqueue/queue.go",
          stepKind: "workqueue-push",
          extract: [{ name: "key", expr: "item" }],
        },
        unplaced: UnplacedReason.LINE_AMBIGUOUS,
        unplacedLines: [249n, 260n],
      }),
    ]);
    open(`/components/${kcm}/probes`, fake.service);
    const item = await screen.findByRole("listitem", { name: "kcm-workqueue-push" });
    expect(item.textContent).toContain("今のビルドのソースに置けないので使わない");
    expect(item.textContent).toContain("queue.go の行（今のビルドのソースで行が決まらない）");
    expect(within(item).getByRole("alert", { name: "kcm-workqueue-push を置けない理由" }).textContent).toBe(
      "観測する行のコードが関数の中に複数あり（249 行目、260 行目）、どれか決められません。この定義は記録に使わないので、この観測を使う関連付けは弱くなります。「直す」からこのバージョンに合う定義を同じ ID で足すと、組み込みの定義の代わりにその定義を使います。",
    );
    fireEvent.click(within(item).getByRole("button", { name: "kcm-workqueue-push を直す" }));
    const form = screen.getByRole("form", { name: "観測する箇所を足す" });
    expect(field(form, "ID")).toHaveProperty("value", "kcm-workqueue-push");
    expect(field(form, "行")).toHaveProperty("value", "");
  });

  it("says before recording that this build's source does not have the function of an added probe", async () => {
    const fake = fakeProbes("", [
      create(ListedProbeSchema, {
        definition: { id: "mine", component: kcm, function: "pkg.noSuchFunction", stepKind: "s" },
        added: true,
        unplaced: UnplacedReason.FUNCTION_MISSING,
      }),
    ]);
    open(`/components/${kcm}/probes`, fake.service);
    const item = await screen.findByRole("listitem", { name: "mine" });
    expect(item.textContent).toContain("（足したもの、今のビルドのソースに見つからない）");
    expect(within(item).getByRole("alert", { name: "mine を置けない理由" }).textContent).toContain(
      "今のビルドのソースに、この関数がありません。",
    );
    expect(within(item).getByRole("button", { name: "mine を直す" })).toHaveProperty("disabled", false);
  });

  it("shows a removed ID that the builtin probes no longer have, with only a restore button", async () => {
    const fake = fakeProbes("", [
      create(ListedProbeSchema, { definition: { id: "gone", component: kcm }, removed: true, missing: true }),
    ]);
    open(`/components/${kcm}/probes`, fake.service);
    const item = await screen.findByRole("listitem", { name: "gone" });
    expect(item.textContent).toContain("（組み込みに見つからない）");
    expect(item.textContent).toContain("記録には影響しません");
    expect(within(item).queryByRole("button", { name: "gone をコピーして足す" })).toBeNull();
    fireEvent.click(within(item).getByRole("button", { name: "gone を戻す" }));
    await waitFor(() => expect(fake.restored[0]).toMatchObject({ component: kcm, id: "gone" }));
  });

  it("says when the component has not been built", async () => {
    open("/components/kube-scheduler/probes", fakeProbes().service);
    expect((await screen.findByRole("alert")).textContent).toContain(
      "観測する箇所の一覧の取得に失敗しました。このコンポーネントはまだビルドしていないか",
    );
  });
});
