import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

/** 外の定義を読み直すと、etcd のビルドが使えるようになるフェイクの FeatureService。lists は一覧を取った回数。 */
function fakeFeatures() {
  let reloaded = false;
  let lists = 0;
  const report = () => ({ dir: "/definitions", kinds: [{ kind: "etcd-build", added: reloaded ? ["mine"] : [] }] });
  const service: FakeServices["features"] = {
    listFeatures: () => {
      lists++;
      return {
        components: [
          { component: "kube-apiserver", features: [{ feature: "build", state: "usable" }] },
          {
            component: "etcd",
            source: { name: "etcd", build: { resolved: { commit: "0123456789abcdef" } } },
            features: [{ feature: "build", state: reloaded ? "usable" : "unusable" }],
          },
        ],
      };
    },
    getDefinitions: () => ({ report: report() }),
    reloadDefinitions: () => {
      reloaded = true;
      return { report: report() };
    },
  };
  return { service, lists: () => lists };
}

const etcdRow = () => screen.getByRole("button", { name: "etcd" }).closest("tr");

describe("FeaturesPage", () => {
  it("shows the component in the URL, and changes it from the table", async () => {
    renderAt(routes, "/features?component=etcd", createFakeTransport({ features: fakeFeatures().service }));
    expect(await screen.findByRole("table", { name: "etcd の機能" })).toBeTruthy();
    // タグのない参照先は、コミットの頭で出す。
    expect(etcdRow()?.textContent).toContain("0123456789ab");
    fireEvent.click(screen.getByRole("button", { name: "kube-apiserver" }));
    expect(await screen.findByRole("table", { name: "kube-apiserver の機能" })).toBeTruthy();
  });

  it("checks again only when asked", async () => {
    const fake = fakeFeatures();
    renderAt(routes, "/features", createFakeTransport({ features: fake.service }));
    await screen.findByRole("table", { name: "機能の一覧" });
    const before = fake.lists();
    fireEvent.click(screen.getByRole("button", { name: "調べ直す" }));
    await waitFor(() => expect(fake.lists()).toBe(before + 1));
  });

  it("reads the list again after the definitions were reloaded, since they decide what is usable", async () => {
    renderAt(routes, "/features", createFakeTransport({ features: fakeFeatures().service }));
    await screen.findByRole("table", { name: "機能の一覧" });
    expect(etcdRow()?.textContent).toContain("使えない");
    fireEvent.click(await screen.findByRole("button", { name: "定義を読み直す" }));
    expect(await screen.findByText("mine（追加）")).toBeTruthy();
    await waitFor(() => expect(etcdRow()?.textContent).not.toContain("使えない"));
  });

  it("says why the list and the definitions could not be read", async () => {
    const fail = () => {
      throw new ConnectError("not configured", Code.FailedPrecondition);
    };
    renderAt(routes, "/features", createFakeTransport({ features: { listFeatures: fail, getDefinitions: fail } }));
    expect(await screen.findByText(/使える機能の一覧の取得に失敗しました/)).toBeTruthy();
    expect(await screen.findByText(/外の定義の取得に失敗しました/)).toBeTruthy();
  });
});
