import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { DetailedFunction, SetDetailedFunctionRequest } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment";

/** 指定を覚える偽の DetailedFunctionService。深さは 1 から 5 まで。 */
function fakeDetailed() {
  let functions: DetailedFunction[] = [];
  const sets: SetDetailedFunctionRequest[] = [];
  const service: FakeServices["detailed"] = {
    listDetailedFunctions: () => ({ functions: [...functions], minDepth: 1, maxDepth: 5 }),
    setDetailedFunction: (req) => {
      sets.push(req);
      const f = req.function as DetailedFunction;
      if (f.depth < 1 || f.depth > 5) {
        throw new ConnectError(`depth ${f.depth} is out of range 1..5`, Code.InvalidArgument);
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

describe("DetailedFunctionPage", () => {
  it("is reached from the navigation", async () => {
    renderAt(routes, "/", createFakeTransport({ cluster }));
    const link = await screen.findByRole("link", { name: "詳しく記録する関数" });
    expect(link.getAttribute("href")).toBe("/detailed-functions");
  });

  it("sets a function with the default depth, changes its depth and removes it", async () => {
    const fake = fakeDetailed();
    open("/detailed-functions", fake.service);
    expect(await screen.findByText("まだ指定していません。")).toBeTruthy();
    expect(screen.getByText(/次に記録を始めるとき（次の送信）から効きます/)).toBeTruthy();

    const form = screen.getByRole("form", { name: "詳しく記録する関数を指定する" });
    await within(form).findByRole("option", { name: "kube-controller-manager" });
    fireEvent.change(within(form).getByRole("combobox", { name: "コンポーネント" }), {
      target: { value: "kube-controller-manager" },
    });
    expect((within(form).getByRole("combobox", { name: "深さ" }) as HTMLSelectElement).value).toBe("2");
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: ` ${syncDeployment} ` } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));

    const item = await screen.findByRole("listitem", {
      name: "kube-controller-manager の deployment.(*DeploymentController).syncDeployment",
    });
    expect(fake.sets[0]?.function).toMatchObject({
      component: "kube-controller-manager",
      function: syncDeployment,
      depth: 2,
    });
    expect(screen.getByRole("status").textContent).toBe(
      "deployment.(*DeploymentController).syncDeployment を深さ 2 で指定しました。",
    );
    expect((within(form).getByRole("textbox") as HTMLInputElement).value).toBe("");

    const depth = within(item).getByRole("combobox", {
      name: "deployment.(*DeploymentController).syncDeployment の深さ",
    });
    expect((depth as HTMLSelectElement).value).toBe("2");
    fireEvent.change(depth, { target: { value: "4" } });
    expect(
      await screen.findByText("deployment.(*DeploymentController).syncDeployment の深さを 4 にしました。"),
    ).toBeTruthy();
    expect(fake.sets[1]?.function?.depth).toBe(4);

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
  });

  it("checks the name before sending and shows a failed operation", async () => {
    const fake = fakeDetailed();
    open("/detailed-functions", {
      ...fake.service,
      setDetailedFunction: () => {
        throw new ConnectError("detailed functions are not configured", Code.FailedPrecondition);
      },
    });
    const form = await screen.findByRole("form", { name: "詳しく記録する関数を指定する" });
    await within(form).findByRole("option", { name: "etcd" });
    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "pkg/a.go:12" } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));
    expect(screen.getByRole("alert", { name: "関数の指定の誤り" }).textContent).toBe(
      "「ファイル:行」ではなく、関数の名前を入れてください",
    );
    expect(fake.sets).toHaveLength(0);

    fireEvent.change(within(form).getByRole("textbox"), { target: { value: "main.main" } });
    fireEvent.click(within(form).getByRole("button", { name: "指定する" }));
    const alert = await screen.findByRole("alert", { name: "操作の失敗" });
    expect(alert.textContent).toBe(
      "関数の指定に失敗しました。この起動のしかたでは、詳しく記録する関数を指定できません（failed_precondition）: detailed functions are not configured",
    );
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("says when the list cannot be read", async () => {
    open("/detailed-functions", {
      listDetailedFunctions: () => {
        throw new ConnectError("down", Code.Unavailable);
      },
    });
    expect((await screen.findByRole("alert")).textContent).toBe(
      "詳しく記録する関数の一覧の取得に失敗しました。バックエンドにつながりません（unavailable）: down",
    );
    expect(screen.queryByRole("form")).toBeNull();
  });
});
