import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import {
  SourceEditAuthor,
  SourceTokenKind,
  type FindDefinitionRequest,
  type OpenSourceRequest,
  type RebuildComponentRequest,
  type SaveSourceEditRequest,
  type SourceLink,
} from "../../gen/ui/v1/ui_pb";
import { createEventFeed, createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { UiProvider } from "../../ui/UiProvider";
import { ReadSource, SourceAt, useWrapPreference } from "./ReadSource";
import { popLocation, startStack, wrapStorageKey, type LocationStack, type SourceLocation } from "./sourceReading";

// jsdom で Monaco は動かないので、エディタを、識別子をボタンにしたフェイクのエディタに替える。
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

/** OpenSource が返すもの。utils.go ならその中身、ほかは sync.go の中身。 */
function openedPage(req: OpenSourceRequest) {
  const path = req.file.replace(/^\/src\/kubernetes\//, "");
  return {
    component: req.component,
    path,
    line: req.line,
    content: path.endsWith("utils.go") ? utilsGo : syncGo,
    commit: "abc123def4567890",
    permalink: `${remote}/${path}#L${req.line.toString()}`,
  };
}

function fakeSources(overrides: FakeServices["sources"] = {}) {
  const opened: OpenSourceRequest[] = [];
  const definitions: FindDefinitionRequest[] = [];
  const service: FakeServices["sources"] = {
    openSource: (req) => {
      opened.push(req);
      return openedPage(req);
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

const first: SourceLocation = { file: "/src/kubernetes/pkg/controller/deployment/sync.go", line: 5 };

/** 読む画面の本体の代わりに、開いた位置の並びと折り返しを持ち、onOpen に渡した位置を opened に残す。 */
function Harness({ initial, opened }: { initial: LocationStack; opened: SourceLink[] }) {
  const [stack, setStack] = useState(initial);
  const [wrap, setWrap] = useWrapPreference();
  return (
    <ReadSource
      component="kube-controller-manager"
      stack={stack}
      onBack={() => setStack(popLocation)}
      wrap={wrap}
      onWrap={setWrap}
      onOpen={(link) => opened.push(link)}
    />
  );
}

function show(
  sources: FakeServices["sources"],
  initial: LocationStack = startStack(first),
  services: Omit<FakeServices, "sources"> = {},
) {
  const opened: SourceLink[] = [];
  render(
    <UiProvider>
      <MemoryRouter>
        <ApiProvider transport={createFakeTransport({ ...services, sources })}>
          <Harness initial={initial} opened={opened} />
        </ApiProvider>
      </MemoryRouter>
    </UiProvider>,
  );
  return { opened };
}

/** 開くように渡した位置（path:line）。 */
const where = (links: SourceLink[]) =>
  links.map((l) => `${l.position?.path ?? ""}:${(l.position?.line ?? 0n).toString()}`);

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
    expect(
      screen.getByText(/Ctrl を押しながら識別子をクリックすると、横のパネルの「定義」タブに定義を開きます/),
    ).toBeTruthy();
    expect(screen.getByRole("region", { name: "5 行目について" })).toBeTruthy();
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("finds the definition of the identifier under the cursor with its byte column and passes it on, keeping the source", async () => {
    const fake = fakeSources();
    const { opened } = show(fake.service);
    const line = await screen.findByRole("listitem", { name: "5 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }));
    const selected = screen.getByRole("group", { name: "選んだ識別子" });
    expect(selected.textContent).toContain("syncStatusOnly（5 行目）");
    expect(screen.getByRole("region", { name: "5 行目について" })).toBeTruthy();
    fireEvent.click(within(selected).getByRole("button", { name: "定義へ" }));

    await waitFor(() => expect(where(opened)).toEqual(["pkg/controller/utils.go:60"]));
    expect(fake.definitions[0]).toMatchObject({
      component: "kube-controller-manager",
      position: { path: "pkg/controller/deployment/sync.go", line: 5n, column: 12n },
    });
    // 真ん中のソースは、元の位置のまま。
    expect(fake.opened).toHaveLength(1);
    expect(screen.getByText("pkg/controller/deployment/sync.go:5")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "前の位置に戻る" })).toBeNull();
  });

  it("passes on the definition on a Cmd or Ctrl click", async () => {
    const fake = fakeSources();
    const { opened } = show(fake.service);
    const line = await screen.findByRole("listitem", { name: "4 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "dLister" }), { metaKey: true });
    await waitFor(() => expect(where(opened)).toEqual(["pkg/controller/utils.go:60"]));
    expect(fake.definitions[0]?.position).toMatchObject({ line: 4n, column: 24n });
  });

  it("shows the last opened location and goes back to the one before it", async () => {
    const fake = fakeSources();
    show(fake.service, [first, { file: "pkg/controller/utils.go", line: 60 }]);
    const editor = await screen.findByRole("list", { name: editorName("pkg/controller/utils.go") });
    expect(within(editor).getByRole("listitem", { name: "60 行目" }).getAttribute("aria-current")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "前の位置に戻る" }));
    await screen.findByText("pkg/controller/deployment/sync.go:5");
    expect(screen.queryByRole("button", { name: "前の位置に戻る" })).toBeNull();
  });

  it("lists the implementations, clears them when another identifier is chosen, and passes one on", async () => {
    const fake = fakeSources();
    const { opened } = show(fake.service);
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
    expect(where(opened)).toEqual(["pkg/controller/utils.go:90"]);
  });

  it("toggles wrapping long lines, remembers it, and keeps it after going back to another location", async () => {
    show(fakeSources().service, [first, { file: "pkg/controller/utils.go", line: 60 }]);
    const editor = await screen.findByRole("list", { name: editorName("pkg/controller/utils.go") });
    expect(editor.getAttribute("data-wrap")).toBe("off");
    const wrap = screen.getByRole("switch", { name: "長い行を折り返す" });
    fireEvent.click(wrap);
    expect(editor.getAttribute("data-wrap")).toBe("on");
    expect(localStorage.getItem(wrapStorageKey)).toBe("on");

    fireEvent.click(screen.getByRole("button", { name: "前の位置に戻る" }));
    const back = await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(back.getAttribute("data-wrap")).toBe("on");

    cleanup();
    show(fakeSources().service);
    const remembered = await screen.findByRole("switch", { name: "長い行を折り返す" });
    expect((remembered as HTMLInputElement).checked).toBe(true);
  });

  it("passes the kinds of words to the editor once gopls answers, and tells while it loads", async () => {
    let answer: (data: number[]) => void = () => {};
    show(
      fakeSources({
        getSourceTokens: () =>
          new Promise((resolve) => {
            answer = (data) => resolve({ data });
          }),
      }).service,
    );
    const editor = await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(editor.getAttribute("data-tokens")).toBe("none");
    expect(screen.getByText(/変数や関数の色分けを待っています/)).toBeTruthy();
    act(() => answer([4, 2, 10, SourceTokenKind.LOCAL_VARIABLE, 5, 9, 2, SourceTokenKind.PARAMETER]));
    await waitFor(() => expect(editor.getAttribute("data-tokens")).toBe("2"));
    expect(screen.queryByText(/変数や関数の色分けを待っています/)).toBeNull();
  });

  it("tells that the file has no colors when gopls returns no words", async () => {
    show(fakeSources({ getSourceTokens: () => ({ data: [] }) }).service);
    expect(await screen.findByText("このファイルでは変数や関数を色分けできません。")).toBeTruthy();
  });

  it("lets the source in the center be edited only after turning editing on, and discards the edit", async () => {
    show(fakeSources().service);
    const path = "pkg/controller/deployment/sync.go";
    await screen.findByRole("list", { name: editorName(path) });
    expect(screen.queryByRole("textbox", { name: `${path} の書き換え` })).toBeNull();

    fireEvent.click(screen.getByRole("switch", { name: "ソースを書き換える" }));
    const draft = screen.getByRole("textbox", { name: `${path} の書き換え` });
    expect(screen.queryByRole("group", { name: "書き換え" })).toBeNull();
    fireEvent.change(draft, { target: { value: syncGo.replace("syncStatusOnly", "syncRolloutStatus") } });
    const edit = screen.getByRole("group", { name: "書き換え" });
    expect(edit.textContent).toContain("まだバージョンに残していません");

    // 元の中身に戻したら、書き換えていないことになる。
    fireEvent.change(draft, { target: { value: syncGo } });
    expect(screen.queryByRole("group", { name: "書き換え" })).toBeNull();

    // 取り消すと、エディタは元の中身に戻る（書き換えられるまま）。
    fireEvent.change(draft, { target: { value: "package deployment\n" } });
    fireEvent.click(
      within(screen.getByRole("group", { name: "書き換え" })).getByRole("button", { name: "書き換えを取り消す" }),
    );
    expect(screen.queryByRole("group", { name: "書き換え" })).toBeNull();
    expect((screen.getByRole("textbox", { name: `${path} の書き換え` }) as HTMLTextAreaElement).value).toBe(syncGo);

    // 書き換えをやめると、エディタは書き換えられなくなる。
    fireEvent.click(screen.getByRole("switch", { name: "ソースを書き換える" }));
    expect(screen.queryByRole("textbox", { name: `${path} の書き換え` })).toBeNull();
  });

  it("saves a version over the opened version and rebuilds with it, keeping the last build's settings", async () => {
    const feed = createEventFeed();
    const saved: SaveSourceEditRequest[] = [];
    const rebuilds: RebuildComponentRequest[] = [];
    const path = "pkg/controller/deployment/sync.go";
    show(fakeSources({ openSource: (req) => ({ ...openedPage(req), edit: "e1" }) }).service, startStack(first), {
      cluster: {
        getComponentSettings: () => ({ flags: [{ name: "v", value: "4" }] }),
        rebuildComponent: (req) => {
          rebuilds.push(req);
          return {};
        },
        watchLogs: async function* (_, ctx) {
          yield { lines: [{ text: "$ make all" }, { text: `${path}:42:5: undefined: x` }, { text: "!!! Call tree:" }] };
          await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
        },
      },
      sourceEdits: {
        saveSourceEdit: (req) => {
          saved.push(req);
          return { id: `e${(saved.length + 1).toString()}` };
        },
      },
      watchEvents: feed.watchEvents,
    });
    await screen.findByRole("list", { name: editorName(path) });
    fireEvent.click(screen.getByRole("switch", { name: "ソースを書き換える" }));
    const edited = syncGo.replace("syncStatusOnly", "syncRolloutStatus");
    fireEvent.change(screen.getByRole("textbox", { name: `${path} の書き換え` }), { target: { value: edited } });
    const edit = within(screen.getByRole("group", { name: "書き換え" }));
    fireEvent.change(edit.getByRole("textbox", { name: "バージョンに付けるメモ（なくてもよい）" }), {
      target: { value: "状態だけ更新する" },
    });
    fireEvent.click(edit.getByRole("checkbox", { name: "起動を最初から記録する" }));
    fireEvent.click(edit.getByRole("button", { name: "バージョンを残してビルドし直す" }));

    await vi.waitFor(() => expect(rebuilds).toHaveLength(1));
    expect(saved).toHaveLength(1);
    expect(saved[0]).toMatchObject({
      component: "kube-controller-manager",
      base: "e1",
      path,
      content: edited,
      author: SourceEditAuthor.HUMAN,
      note: "状態だけ更新する",
    });
    expect(rebuilds[0]).toMatchObject({ component: "kube-controller-manager", edit: "e2", record: true });
    expect(rebuilds[0].settings?.flags).toEqual({ v: "4" });
    // 残したので、まだ残していない書き換えはない。エディタの中身は書き換えたまま。
    expect(screen.queryByRole("group", { name: "書き換え" })).toBeNull();
    expect((screen.getByRole("textbox", { name: `${path} の書き換え` }) as HTMLTextAreaElement).value).toBe(edited);
    expect((await screen.findByRole("status")).textContent).toContain("ビルドし直しを始めました");

    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("cluster-progress", { step: "start", target: "kube-controller-manager", status: "succeeded" }));
    await vi.waitFor(() => expect(screen.getByRole("status").textContent).toBe("ビルドし直して、起動しました。"));

    // 続けて書き換えると、いま残したバージョンをもとに次のバージョンを残す。
    const again = edited.replace("deployment, err", "d, err");
    fireEvent.change(screen.getByRole("textbox", { name: `${path} の書き換え` }), { target: { value: again } });
    fireEvent.click(
      within(screen.getByRole("group", { name: "書き換え" })).getByRole("button", {
        name: "バージョンを残してビルドし直す",
      }),
    );
    await vi.waitFor(() => expect(rebuilds).toHaveLength(2));
    expect(saved[1]).toMatchObject({ base: "e2", content: again, note: "" });
    expect(rebuilds[1].edit).toBe("e3");

    // ビルドが失敗したら、書き換えている画面に、エラーのある行を出す。
    act(() =>
      feed.push("cluster-progress", { step: "build", target: "kube-controller-manager", status: "failed", error: "x" }),
    );
    act(() =>
      feed.push("component-state", {
        component: "kube-controller-manager",
        state: "failed",
        buildError: "exit status 2",
      }),
    );
    act(() => feed.push("cluster-progress", { step: "rebuild", status: "failed", error: "exit status 2" }));
    const errors = await screen.findByRole("list", { name: "コンパイルエラー" });
    expect(errors.textContent).toBe(`${path}:42:5 undefined: x`);
  });

  it("keeps the edit and shows why when the version cannot be saved", async () => {
    const rebuilds: RebuildComponentRequest[] = [];
    const path = "pkg/controller/deployment/sync.go";
    show(fakeSources().service, startStack(first), {
      cluster: {
        getComponentSettings: () => ({}),
        rebuildComponent: (req) => {
          rebuilds.push(req);
          return {};
        },
      },
      sourceEdits: {
        saveSourceEdit: () => {
          throw new ConnectError("no build", Code.NotFound);
        },
      },
    });
    await screen.findByRole("list", { name: editorName(path) });
    fireEvent.click(screen.getByRole("switch", { name: "ソースを書き換える" }));
    fireEvent.change(screen.getByRole("textbox", { name: `${path} の書き換え` }), {
      target: { value: "package deployment\n" },
    });
    fireEvent.click(
      within(screen.getByRole("group", { name: "書き換え" })).getByRole("button", {
        name: "バージョンを残してビルドし直す",
      }),
    );
    expect((await screen.findByRole("alert")).textContent).toContain(
      "バージョンを残すのに失敗しました。まだビルドしていないか、もとにしたバージョンが見つかりません",
    );
    expect(rebuilds).toHaveLength(0);
    expect(screen.getByRole("group", { name: "書き換え" })).toBeTruthy();
  });

  it("colors the lines a version changed from the commit, and the lines edited on the screen", async () => {
    const path = "pkg/controller/deployment/sync.go";
    const versioned = syncGo.replace("syncStatusOnly", "syncRolloutStatus");
    show(
      fakeSources({
        openSource: (req) => ({
          ...openedPage(req),
          content: versioned,
          edit: "e1",
          edited: true,
          originalContent: syncGo,
        }),
      }).service,
    );
    const marks = await screen.findByRole("list", { name: `${path} の書き換えた所` });
    expect(
      within(marks)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["5 行目を書き換えた"]);
    expect(screen.getByText("コミットのソースから書き換えた所に色を付けています（書き換えた行 1 行）。")).toBeTruthy();

    // 画面で書き換えると、その行にも色を付ける。コミットの中身に戻した行の色は消える。
    fireEvent.click(screen.getByRole("switch", { name: "ソースを書き換える" }));
    fireEvent.change(screen.getByRole("textbox", { name: `${path} の書き換え` }), {
      target: { value: syncGo.replace("package deployment\n\n", "package deployment\n") },
    });
    expect(
      within(screen.getByRole("list", { name: `${path} の書き換えた所` }))
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["2 行目の前の行を消した"]);
  });

  it("colors every line of a file the version added", async () => {
    const path = "pkg/controller/deployment/sync.go";
    show(
      fakeSources({ openSource: (req) => ({ ...openedPage(req), content: "a\nb\n", edit: "e1", edited: true }) })
        .service,
    );
    const marks = await screen.findByRole("list", { name: `${path} の書き換えた所` });
    expect(
      within(marks)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["1 行目を書き換えた", "2 行目を書き換えた"]);
  });

  it("colors nothing when the file is the commit's", async () => {
    show(fakeSources().service);
    await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(screen.queryByRole("list", { name: /の書き換えた所$/ })).toBeNull();
  });

  it("does not offer editing in the side panel", async () => {
    render(
      <UiProvider>
        <MemoryRouter>
          <ApiProvider transport={createFakeTransport({ sources: fakeSources().service })}>
            <SourceAt
              place="side"
              component="kube-controller-manager"
              location={first}
              wrap={false}
              onOpen={() => {}}
            />
          </ApiProvider>
        </MemoryRouter>
      </UiProvider>,
    );
    await screen.findByRole("list", { name: editorName("pkg/controller/deployment/sync.go") });
    expect(screen.queryByRole("switch", { name: "ソースを書き換える" })).toBeNull();
  });

  it("does not let a library file be edited and tells why", async () => {
    show(
      fakeSources({
        openSource: (req) => ({
          component: req.component,
          path: "/go/src/net/http/server.go",
          line: 1n,
          content: "package http\n",
          library: { version: "1.26.11", path: "net/http/server.go" },
        }),
      }).service,
    );
    expect(
      await screen.findByText("Go 1.26.11 の標準ライブラリのファイルは、読むだけで、書き換えられません。"),
    ).toBeTruthy();
    expect(screen.getByRole<HTMLInputElement>("switch", { name: "ソースを書き換える" }).disabled).toBe(true);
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
    expect(await screen.findByText(/標準ライブラリや外部のモジュールにもない/)).toBeTruthy();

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
