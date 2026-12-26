import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { DetailedFunction, SetDetailedFunctionRequest } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

/** 指定を覚えるフェイクの DetailedFunctionService。回数は 1 から 20 まで、デフォルトは 3。 */
function fakeDetailed() {
  let functions: DetailedFunction[] = [];
  const sets: SetDetailedFunctionRequest[] = [];
  const service: FakeServices["detailed"] = {
    listDetailedFunctions: () => ({ functions: [...functions], defaultLimit: 3, maxLimit: 20 }),
    setDetailedFunction: (req) => {
      sets.push(req);
      const f = req.function as DetailedFunction;
      if (f.limit < 0 || f.limit > 20) {
        throw new ConnectError(`limit ${f.limit} is out of range 1..20 (0 for 3)`, Code.InvalidArgument);
      }
      functions = [...functions.filter((g) => g.component !== f.component || g.function !== f.function), f];
      return { function: f };
    },
    removeDetailedFunction: (req) => {
      const next = functions.filter((g) => g.component !== req.component || g.function !== req.function);
      if (next.length === functions.length) {
        throw new ConnectError("not found", Code.NotFound);
      }
      functions = next;
      return {};
    },
  };
  return { service, sets };
}

const cluster: FakeServices["cluster"] = {
  listComponents: () => ({ components: [{ name: "etcd" }, { name: "kube-controller-manager" }] }),
};

function open(url: string, detailed: FakeServices["detailed"]) {
  return renderAt(routes, url, createFakeTransport({ cluster, detailed }));
}

/** 「関数を指定する」を押してモーダルを開き、その中のフォームを返す。 */
async function openForm(): Promise<HTMLElement> {
  const button = await screen.findByRole("button", { name: "関数を指定する" });
  await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
  fireEvent.click(button);
  return screen.findByRole("form", { name: "詳しく記録する関数を指定する" });
}

describe("DetailedFunctionPage", () => {
  it("is reached from the navigation", async () => {
    renderAt(routes, "/", createFakeTransport({ cluster }));
    const link = await screen.findByRole("link", { name: "詳しく記録する関数" });
    expect(link.getAttribute("href")).toBe("/detailed-functions");
  });

  it("sets a function with the default count, changes its count and removes it", async () => {
    const fake = fakeDetailed();
    open("/detailed-functions", fake.service);
    expect(await screen.findByText("まだ指定していません。")).toBeTruthy();
    expect(screen.getByText(/次に記録を始めるとき（次の送信）から反映されます/)).toBeTruthy();

    const form = await openForm();
    await within(form).findByRole("option", { name: "kube-controller-manager" });
    fireEvent.change(within(form).getByRole("combobox", { name: "コンポーネント" }), {
      target: { value: "kube-controller-manager" },
    });
    expect(within(screen.getByRole("dialog")).getByText(/N は 1〜20 で選べて、デフォルトは 3 です。/)).toBeTruthy();
    const formLimit = within(form).getByRole("combobox", { name: "スナップショットを取る回数" }) as HTMLSelectElement;
    expect(formLimit.value).toBe("3");
    expect(within(formLimit).getAllByRole("option")).toHaveLength(20);
    expect(within(formLimit).getByRole("option", { name: "3（デフォルト）" })).toBeTruthy();
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: ` ${syncDeployment} ` } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));

    const item = await screen.findByRole("listitem", {
      name: "kube-controller-manager の deployment.(*DeploymentController).syncDeployment",
    });
    expect(fake.sets[0]?.function).toMatchObject({
      component: "kube-controller-manager",
      function: syncDeployment,
      limit: 3,
    });
    expect(screen.getByRole("status").textContent).toBe(
      "deployment.(*DeploymentController).syncDeployment を指定しました。スナップショットを取る回数は 3 です。",
    );
    // 指定できたらモーダルを閉じる。
    await waitFor(() => expect(screen.queryByRole("form", { name: "詳しく記録する関数を指定する" })).toBeNull());

    const limit = within(item).getByRole("combobox", {
      name: "deployment.(*DeploymentController).syncDeployment のスナップショットを取る回数",
    });
    expect((limit as HTMLSelectElement).value).toBe("3");
    fireEvent.change(limit, { target: { value: "10" } });
    expect(
      await screen.findByText(
        "deployment.(*DeploymentController).syncDeployment のスナップショットを取る回数を 10 にしました。",
      ),
    ).toBeTruthy();
    expect(fake.sets[1]?.function?.limit).toBe(10);

    fireEvent.click(
      within(item).getByRole("button", { name: "deployment.(*DeploymentController).syncDeployment を外す" }),
    );
    expect(await screen.findByText("まだ指定していません。")).toBeTruthy();
  });

  it("opens with the component and function from a stack frame", async () => {
    const fake = fakeDetailed();
    const params = new URLSearchParams({ component: "kube-controller-manager", function: syncDeployment });
    open(`/detailed-functions?${params.toString()}`, fake.service);
    const form = await screen.findByRole("form", { name: "詳しく記録する関数を指定する" });
    expect((within(form).getByRole("textbox") as HTMLInputElement).value).toBe(syncDeployment);
    expect((within(form).getByRole("combobox", { name: "コンポーネント" }) as HTMLSelectElement).value).toBe(
      "kube-controller-manager",
    );
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));
    await screen.findByRole("listitem", {
      name: "kube-controller-manager の deployment.(*DeploymentController).syncDeployment",
    });
    expect(fake.sets[0]?.function?.component).toBe("kube-controller-manager");
    // 閉じたあとに開き直すと、フレームから渡された関数は入っていない。
    await waitFor(() => expect(screen.queryByRole("form", { name: "詳しく記録する関数を指定する" })).toBeNull());
    const again = await openForm();
    expect((within(again).getByRole("textbox") as HTMLInputElement).value).toBe("");
  });

  it("checks the name before sending and shows a failed operation", async () => {
    const fake = fakeDetailed();
    open("/detailed-functions", {
      ...fake.service,
      setDetailedFunction: () => {
        throw new ConnectError("detailed functions are not configured", Code.FailedPrecondition);
      },
    });
    const form = await openForm();
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "pkg/a.go:12" } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));
    expect(screen.getByRole("alert", { name: "関数の指定のエラー" }).textContent).toBe(
      "「ファイル:行」ではなく、関数の名前を入れてください",
    );
    expect(fake.sets).toHaveLength(0);

    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.main" } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));
    const alert = await screen.findByRole("alert", { name: "操作の失敗" });
    expect(alert.textContent).toBe(
      "関数の指定に失敗しました。この起動のしかたでは、詳しく記録する関数を指定できません。元のエラーを見る[failed_precondition] detailed functions are not configured",
    );
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("shows the default count for a function set without one", async () => {
    open("/detailed-functions", {
      listDetailedFunctions: () => ({
        functions: [{ component: "etcd", function: "main.main", limit: 0 }],
        defaultLimit: 3,
        maxLimit: 20,
      }),
    });
    const limit = await screen.findByRole("combobox", { name: "main.main のスナップショットを取る回数" });
    expect((limit as HTMLSelectElement).value).toBe("3");
  });

  it("says when the list cannot be read", async () => {
    open("/detailed-functions", {
      listDetailedFunctions: () => {
        throw new ConnectError("down", Code.Unavailable);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "詳しく記録する関数の一覧の取得に失敗しました。バックエンドにつながりません。元のエラーを見る[unavailable] down",
    );
    expect(screen.queryByRole("form")).toBeNull();
  });
});
