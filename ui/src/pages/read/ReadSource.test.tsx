import { Code, ConnectError } from "@connectrpc/connect";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import type { FindDefinitionRequest, OpenSourceRequest } from "../../gen/ui/v1/ui_pb";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { UiProvider } from "../../ui/UiProvider";
import { ReadSource } from "./ReadSource";
import { wrapStorageKey } from "./sourceReading";

// jsdom で Monaco は動かないので、エディタを、識別子をボタンにした偽のエディタに替える。
vi.mock("./MonacoSourceView", async () => ({ default: (await import("../../testing/FakeSourceView")).FakeSourceView }));

afterEach(() => {
  cleanup();
  localStorage.clear();
});

const remote = "https://github.com/kubernetes/kubernetes/blob/abc123def4567890";
const syncGo = [
  "package deployment",
  "",
  "func (dc *DeploymentController) syncDeployment(ctx context.Context, key string) error {",
  "\tdeployment, err := dc.dLister.Deployments(namespace).Get(name)",
  "\treturn dc.syncStatusOnly(ctx, deployment)",
  "}",
].join("\n");
const utilsGo = Array.from({ length: 100 }, (_, i) => `// line ${i + 1}`).join("\n") + "\n";

function fakeSources(overrides: FakeServices["sources"] = {}) {
  const opened: OpenSourceRequest[] = [];
  const definitions: FindDefinitionRequest[] = [];
  const service: FakeServices["sources"] = {
    openSource: (req) => {
      opened.push(req);
      const path = req.file.replace(/^\/src\/kubernetes\//, "");
      return {
        component: req.component,
        path,
        line: req.line,
        content: path.endsWith("utils.go") ? utilsGo : syncGo,
        commit: "abc123def4567890",
        permalink: `${remote}/${path}#L${req.line.toString()}`,
      };
    },
    findDefinition: (req) => {
      definitions.push(req);
      return { links: [{ position: { path: "pkg/controller/utils.go", line: 60n, column: 6n } }] };
    },
    findImplementations: () => ({
      links: [
        { position: { path: "pkg/controller/utils.go", line: 10n, column: 1n } },
        { position: { path: "pkg/controller/utils.go", line: 90n, column: 1n } },
      ],
    }),
    ...overrides,
  };
  return { service, opened, definitions };
}

function show(sources: FakeServices["sources"]) {
  render(
    <UiProvider>
      <MemoryRouter>
        <ApiProvider transport={createFakeTransport({ sources })}>
          <ReadSource
            component="kube-controller-manager"
            file="/src/kubernetes/pkg/controller/deployment/sync.go"
            line={5}
          />
        </ApiProvider>
      </MemoryRouter>
    </UiProvider>,
  );
}

const editorName = (path: string) => `${path} のソース`;

describe("ReadSource", () => {
  it("shows the whole file in the editor with the current line, the commit, the permalink and the line details", async () => {
    const fake = fakeSources();
    show(fake.service);
    const editor = await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(fake.opened[0]).toMatchObject({
      component: "kube-controller-manager",
      file: "/src/kubernetes/pkg/controller/deployment/sync.go",
      line: 5n,
    });
    expect(within(editor).getAllByRole("listitem")).toHaveLength(6);
    expect(within(editor).getByRole("listitem", { name: "5 行目" }).getAttribute("aria-current")).toBe("true");
    expect(screen.getByText("pkg/controller/deployment/sync.go:5")).toBeTruthy();
    expect(screen.getByText("abc123def456").getAttribute("title")).toBe("abc123def4567890");
    expect(screen.getByRole("link", { name: "permalink" }).getAttribute("href")).toBe(
      `${remote}/pkg/controller/deployment/sync.go#L5`,
    );
    expect(screen.getByText(/Ctrl を押しながら識別子をクリックすると/)).toBeTruthy();
    expect(screen.getByRole("region", { name: "5 行目について" })).toBeTruthy();
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("finds the definition of the identifier under the cursor with its byte column, opens it and goes back", async () => {
    const fake = fakeSources();
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "5 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }));
    const selected = screen.getByRole("group", { name: "選んだ識別子" });
    expect(selected.textContent).toContain("syncStatusOnly（5 行目）");
    expect(screen.getByRole("region", { name: "5 行目について" })).toBeTruthy();
    fireEvent.click(within(selected).getByRole("button", { name: "定義へ" }));

    await screen.findByText("pkg/controller/utils.go:60");
    expect(fake.definitions[0]).toMatchObject({
      component: "kube-controller-manager",
      position: { path: "pkg/controller/deployment/sync.go", line: 5n, column: 12n },
    });
    expect(fake.opened[1]).toMatchObject({ file: "pkg/controller/utils.go", line: 60n });
    const editor = screen.getByRole("list", { name: editorName("pkg/controller/utils.go") });
    expect(within(editor).getByRole("listitem", { name: "60 行目" }).getAttribute("aria-current")).toBe("true");

    fireEvent.click(screen.getByRole("button", { name: "← 前の位置に戻る" }));
    await screen.findByText("pkg/controller/deployment/sync.go:5");
    expect(screen.queryByRole("button", { name: "← 前の位置に戻る" })).toBeNull();
  });

  it("jumps to the definition on a Cmd or Ctrl click", async () => {
    const fake = fakeSources();
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "4 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "dLister" }), { metaKey: true });
    await screen.findByText("pkg/controller/utils.go:60");
    expect(fake.definitions[0]?.position).toMatchObject({ line: 4n, column: 24n });
  });

  it("lists the implementations, clears them when another identifier is chosen, and opens one", async () => {
    const fake = fakeSources();
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "3 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncDeployment" }));
    fireEvent.click(screen.getByRole("button", { name: "実装の一覧" }));
    const list = await screen.findByRole("list", { name: "syncDeployment の実装" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);

    // 同じ識別子にカーソルを置き直しても、結果は残る。別の識別子を選ぶと消える。
    fireEvent.click(within(line).getByRole("button", { name: "syncDeployment" }));
    expect(screen.getByRole("list", { name: "syncDeployment の実装" })).toBeTruthy();
    fireEvent.click(within(line).getByRole("button", { name: "ctx" }));
    expect(screen.queryByRole("list", { name: "syncDeployment の実装" })).toBeNull();

    fireEvent.click(within(line).getByRole("button", { name: "syncDeployment" }));
    fireEvent.click(screen.getByRole("button", { name: "実装の一覧" }));
    fireEvent.click(
      within(await screen.findByRole("list", { name: "syncDeployment の実装" })).getByRole("button", {
        name: "pkg/controller/utils.go:90",
      }),
    );
    await screen.findByText("pkg/controller/utils.go:90");
    expect(fake.opened[1]).toMatchObject({ file: "pkg/controller/utils.go", line: 90n });
  });

  it("toggles wrapping long lines, remembers it, and keeps it after opening another location", async () => {
    show(fakeSources().service);
    const editor = await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(editor.getAttribute("data-wrap")).toBe("off");
    const wrap = screen.getByRole("switch", { name: "長い行を折り返す" });
    fireEvent.click(wrap);
    expect(editor.getAttribute("data-wrap")).toBe("on");
    expect(localStorage.getItem(wrapStorageKey)).toBe("on");

    const line = screen.getByRole("listitem", { name: "5 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }), { ctrlKey: true });
    const opened = await screen.findByRole("list", { name: editorName("pkg/controller/utils.go") });
    expect(opened.getAttribute("data-wrap")).toBe("on");

    cleanup();
    show(fakeSources().service);
    const remembered = await screen.findByRole("switch", { name: "長い行を折り返す" });
    expect((remembered as HTMLInputElement).checked).toBe(true);
  });

  it("shows a dirty work tree, a file outside the repository and a failure", async () => {
    show(
      fakeSources({
        openSource: (req) => ({ component: req.component, path: "a.go", line: 1n, content: "x", dirty: true }),
      }).service,
    );
    expect((await screen.findByRole("note")).textContent).toContain("コミットしていない変更");

    cleanup();
    show(fakeSources({ openSource: () => ({ outsideRepository: true }) }).service);
    expect(await screen.findByText(/リポジトリの外/)).toBeTruthy();

    cleanup();
    show(
      fakeSources({
        openSource: () => {
          throw new ConnectError("kube-controller-manager has not been built", Code.NotFound);
        },
      }).service,
    );
    await waitFor(() =>
      expect(screen.getByRole("alert").textContent).toContain("ソースコードの読み込みに失敗しました。"),
    );
  });
});
