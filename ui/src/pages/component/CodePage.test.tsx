import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { ListSourceDirRequest, OpenSourceRequest } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

const tree: Record<string, { name: string; dir?: boolean }[]> = {
  "": [{ name: "cmd", dir: true }, { name: "pkg", dir: true }, { name: "go.mod" }],
  pkg: [{ name: "controller", dir: true }],
  "pkg/controller": [{ name: "deployment", dir: true }, { name: "controller_utils.go" }],
};

function fakeSources(overrides: FakeServices["sources"] = {}) {
  const listed: ListSourceDirRequest[] = [];
  const opened: OpenSourceRequest[] = [];
  const service: FakeServices["sources"] = {
    listSourceDir: (req) => {
      listed.push(req);
      const entries = tree[req.dir];
      if (!entries) {
        throw new ConnectError(`${req.dir}: not found`, Code.NotFound);
      }
      return { entries };
    },
    openSource: (req) => {
      opened.push(req);
      return {
        component: req.component,
        path: req.file,
        line: req.line,
        content: "package controller\n\nfunc A() {}\n",
      };
    },
    ...overrides,
  };
  return { service, listed, opened };
}

function open(url: string, sources: FakeServices["sources"]) {
  return renderAt(routes, url, createFakeTransport({ sources }));
}

describe("CodePage", () => {
  it("walks the directories of the last build from the component page and opens a file", async () => {
    const fake = fakeSources();
    const { router } = open("/components/kube-controller-manager", fake.service);
    fireEvent.click(await screen.findByRole("link", { name: "ソースコード" }));
    const root = await screen.findByRole("list", { name: "リポジトリの直下 の中身" });
    expect(
      within(root)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["cmd/", "pkg/", "go.mod"]);
    expect(fake.listed[0]).toMatchObject({ component: "kube-controller-manager", dir: "" });

    fireEvent.click(within(root).getByRole("link", { name: "pkg/" }));
    fireEvent.click(
      within(await screen.findByRole("list", { name: "pkg の中身" })).getByRole("link", { name: "controller/" }),
    );
    const dir = await screen.findByRole("list", { name: "pkg/controller の中身" });
    const crumbs = screen.getByRole("navigation", { name: "ディレクトリのたどり方" });
    expect(crumbs.textContent).toBe("リポジトリの直下 / pkg / controller");

    fireEvent.click(within(dir).getByRole("link", { name: "controller_utils.go" }));
    await screen.findByText("pkg/controller/controller_utils.go:1");
    expect(fake.opened.at(-1)).toMatchObject({
      component: "kube-controller-manager",
      file: "pkg/controller/controller_utils.go",
      line: 1n,
    });
    expect(router.state.location.search).toBe("?dir=pkg%2Fcontroller&file=pkg%2Fcontroller%2Fcontroller_utils.go");
    expect(within(dir).getByRole("link", { name: "controller_utils.go" }).getAttribute("aria-current")).toBe("page");

    fireEvent.click(within(crumbs).getByRole("link", { name: "リポジトリの直下" }));
    expect(await screen.findByRole("list", { name: "リポジトリの直下 の中身" })).toBeTruthy();
    // たどり直すと、開いていたファイルは閉じる。
    expect(screen.queryByText("pkg/controller/controller_utils.go:1")).toBeNull();
  });

  it("opens a file by its path at the line in the search part", async () => {
    const fake = fakeSources();
    const { router } = open("/components/kube-controller-manager/code?file=go.mod&line=3", fake.service);
    await screen.findByText("go.mod:3");
    expect(fake.opened[0]).toMatchObject({ file: "go.mod", line: 3n });

    fireEvent.change(screen.getByRole("textbox", { name: "パスで開く" }), {
      target: { value: " /pkg/controller/controller_utils.go " },
    });
    fireEvent.click(screen.getByRole("button", { name: "開く" }));
    await screen.findByText("pkg/controller/controller_utils.go:1");
    expect(router.state.location.search).toBe("?dir=pkg%2Fcontroller&file=pkg%2Fcontroller%2Fcontroller_utils.go");
    expect(await screen.findByRole("list", { name: "pkg/controller の中身" })).toBeTruthy();
  });

  it("says when a directory is missing or the component is not built", async () => {
    open("/components/kube-controller-manager/code?dir=nope", fakeSources().service);
    expect((await screen.findByRole("alert")).textContent).toBe(
      "ディレクトリの読み込みに失敗しました。見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルです。元のエラーを見る[not_found] nope: not found",
    );
  });
});
