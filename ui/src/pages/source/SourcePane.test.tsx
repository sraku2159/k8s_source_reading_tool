import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router";
import { ApiProvider } from "../../api/ApiProvider";
import { SourceTokenKind, type FindDefinitionRequest, type OpenSourceRequest } from "../../gen/ui/v1/ui_pb";
import { createFakeTransport, type FakeServices } from "../../testing/fakeApi";
import { UiProvider } from "../../ui/UiProvider";
import { SourcePane } from "./SourcePane";
import { SourceTraceContext } from "./sourceTrace";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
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

/** ファイルを開くたびに要求を覚えるフェイクの SourceService。 */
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
      return {
        links: [
          {
            position: { path: "pkg/controller/utils.go", line: 60n, column: 6n },
            permalink: `${remote}/pkg/controller/utils.go#L60`,
          },
        ],
      };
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

function show(
  sources: FakeServices["sources"],
  file = "/src/kubernetes/pkg/controller/deployment/sync.go",
  line = 5,
  traceId = "",
) {
  render(
    <UiProvider>
      <MemoryRouter>
        <ApiProvider transport={createFakeTransport({ sources })}>
          <SourceTraceContext value={traceId}>
            <SourcePane component="kube-controller-manager" file={file} line={line} />
          </SourceTraceContext>
        </ApiProvider>
      </MemoryRouter>
    </UiProvider>,
  );
}

describe("SourcePane", () => {
  it("opens the frame's file around its line with the commit and the permalink", async () => {
    const fake = fakeSources();
    show(fake.service);
    const code = await screen.findByRole("list", {
      name: /pkg\/controller\/deployment\/sync\.go の 1 行目から 6 行目/,
    });
    expect(fake.opened[0]).toMatchObject({
      component: "kube-controller-manager",
      file: "/src/kubernetes/pkg/controller/deployment/sync.go",
      line: 5n,
    });
    const current = within(code).getByRole("listitem", { name: "5 行目" });
    expect(current.getAttribute("aria-current")).toBe("true");
    expect(current.textContent).toBe("\treturn dc.syncStatusOnly(ctx, deployment)");
    expect(screen.getByText("pkg/controller/deployment/sync.go:5")).toBeTruthy();
    expect(screen.getByText("abc123def456").getAttribute("title")).toBe("abc123def4567890");
    expect(screen.getByRole("link", { name: "permalink" }).getAttribute("href")).toBe(
      `${remote}/pkg/controller/deployment/sync.go#L5`,
    );
    expect(screen.queryByRole("note")).toBeNull();
  });

  it("changes the size of the letters and keeps it for the next source", async () => {
    show(fakeSources().service);
    const code = await screen.findByRole("list", { name: /sync\.go の 1 行目から/ });
    const controls = screen.getByRole("group", { name: "ソースコードの文字の大きさ" });
    expect(code.style.fontSize).toBe("calc(0.75rem * var(--mantine-scale))");
    fireEvent.click(within(controls).getByRole("button", { name: "文字を大きくする" }));
    fireEvent.click(within(controls).getByRole("button", { name: "文字を大きくする" }));
    expect(controls.textContent).toContain("14px");
    expect(code.style.fontSize).toBe("calc(0.875rem * var(--mantine-scale))");

    cleanup();
    show(fakeSources().service);
    await screen.findByRole("list", { name: /sync\.go の 1 行目から/ });
    expect(screen.getByRole("group", { name: "ソースコードの文字の大きさ" }).textContent).toContain("14px");
    for (let i = 0; i < 4; i++) {
      fireEvent.click(screen.getByRole("button", { name: "文字を小さくする" }));
    }
    expect(screen.getByRole("button", { name: "文字を小さくする" })).toHaveProperty("disabled", true);
  });

  it("fills the screen without losing what is open, and goes back with the button or Escape", async () => {
    show(fakeSources().service);
    const line = await screen.findByRole("listitem", { name: "5 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }));
    const pane = screen.getByRole("region", { name: "ソースコード" });
    const filled = () => pane.hasAttribute("data-kd-expanded");
    expect(filled()).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "画面いっぱいに広げる" }));
    expect(filled()).toBe(true);
    // 中の部品は作り直さないので、選んだ識別子が残る。
    expect(screen.getByRole("group", { name: "選んだ識別子" }).textContent).toContain("syncStatusOnly");
    expect(screen.getByRole("listitem", { name: "5 行目" })).toBe(line);
    fireEvent.click(screen.getByRole("button", { name: "元の大きさに戻す（Esc）" }));
    expect(filled()).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "画面いっぱいに広げる" }));
    // 日本語の変換を取り消す Esc では戻さない。
    fireEvent.keyDown(line, { key: "Escape", isComposing: true });
    expect(filled()).toBe(true);
    fireEvent.keyDown(line, { key: "Escape" });
    expect(filled()).toBe(false);
  });

  it("can go back from the full screen while the source cannot be opened", async () => {
    show({
      openSource: () => {
        throw new ConnectError("no such file", Code.NotFound);
      },
    });
    await screen.findByRole("alert");
    fireEvent.click(screen.getByRole("button", { name: "画面いっぱいに広げる" }));
    fireEvent.click(screen.getByRole("button", { name: "元の大きさに戻す（Esc）" }));
    expect(screen.getByRole("region", { name: "ソースコード" }).hasAttribute("data-kd-expanded")).toBe(false);
  });

  it("looks for the definition in the source of the trace, and says why it cannot when that source was removed", async () => {
    const file = "pkg/controller/deployment/sync.go";
    const goToDefinition = async () => {
      const line = await screen.findByRole("listitem", { name: "5 行目" });
      fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }));
      fireEvent.click(screen.getByRole("button", { name: "定義へ" }));
    };
    const fake = fakeSources();
    show(fake.service, file, 5, "t1");
    await goToDefinition();
    await waitFor(() => expect(fake.definitions[0]).toMatchObject({ traceId: "t1" }));
    expect(fake.opened[0]).toMatchObject({ traceId: "t1" });

    cleanup();
    const removed = fakeSources({
      openSource: (req) => ({
        component: req.component,
        path: req.file,
        line: req.line,
        content: syncGo,
        traceSource: { match: "different", ref: "v1.36.0", navigation: "removed" },
      }),
    });
    show(removed.service, file, 5, "t1");
    await goToDefinition();
    expect(await screen.findByText(/^取り出したソースが消されているので、使えません/)).toBeTruthy();
    expect(removed.definitions).toEqual([]);
  });

  it("tells where it looked when the source of the trace is not found", async () => {
    show(
      {
        openSource: () => {
          throw new ConnectError("no such file", Code.NotFound);
        },
      },
      "pkg/a.go",
      5,
      "t1",
    );
    expect((await screen.findByRole("alert")).textContent).toContain("記録したときのソースの中を探しました");
  });

  it("copies the permalink, and says so when the clipboard cannot be used", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    show(fakeSources().service);
    fireEvent.click(await screen.findByRole("button", { name: "permalink をコピー" }));
    expect((await screen.findByRole("status")).textContent).toBe(" permalink をコピーしました。");
    expect(writeText).toHaveBeenCalledWith(`${remote}/pkg/controller/deployment/sync.go#L5`);

    cleanup();
    vi.stubGlobal("navigator", {});
    show(fakeSources().service);
    fireEvent.click(await screen.findByRole("button", { name: "permalink をコピー" }));
    expect(screen.getByRole("status").textContent).toBe(
      " コピーできませんでした。リンクを開いて、アドレスをコピーしてください。",
    );
  });

  it("jumps to the single definition of a selected identifier and goes back", async () => {
    const fake = fakeSources();
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "5 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncStatusOnly" }));
    const selected = screen.getByRole("group", { name: "選んだ識別子" });
    expect(selected.textContent).toContain("syncStatusOnly（5 行目）");
    fireEvent.click(within(selected).getByRole("button", { name: "定義へ" }));

    await screen.findByText("pkg/controller/utils.go:60");
    expect(fake.definitions[0]).toMatchObject({
      component: "kube-controller-manager",
      position: { path: "pkg/controller/deployment/sync.go", line: 5n, column: 12n },
    });
    expect(fake.opened[1]).toMatchObject({ file: "pkg/controller/utils.go", line: 60n });
    const code = screen.getByRole("list", { name: /pkg\/controller\/utils\.go の 30 行目から 90 行目/ });
    expect(within(code).getByRole("listitem", { name: "60 行目" }).getAttribute("aria-current")).toBe("true");

    fireEvent.click(screen.getByRole("button", { name: "前の行を出す" }));
    expect(screen.getByRole("list", { name: /の 1 行目から 90 行目/ })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "後ろの行を出す" }));
    expect(screen.getByRole("list", { name: /の 1 行目から 100 行目/ })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "後ろの行を出す" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "前の位置に戻る" }));
    await screen.findByText("pkg/controller/deployment/sync.go:5");
    expect(screen.queryByRole("button", { name: "前の位置に戻る" })).toBeNull();
  });

  describe("while a search is on its way", () => {
    /** 定義の答えを、release を呼ぶまで返さないフェイク。asked は、探した列。 */
    function slowDefinitions() {
      const release: (() => void)[] = [];
      const fake = fakeSources({
        findDefinition: async (req) => {
          await new Promise<void>((resolve) => release.push(resolve));
          return { links: [{ position: { path: "pkg/controller/utils.go", line: req.position?.column ?? 1n } }] };
        },
      });
      return { ...fake, release };
    }
    const find = (line: HTMLElement, name: string) => {
      fireEvent.click(within(line).getByRole("button", { name }));
      fireEvent.click(screen.getByRole("button", { name: "定義へ" }));
    };
    const answer = (release: () => void) =>
      act(async () => {
        release();
        await new Promise((r) => setTimeout(r, 20));
      });

    it("drops the answer when another identifier is chosen", async () => {
      const fake = slowDefinitions();
      show(fake.service);
      const line = await screen.findByRole("listitem", { name: "5 行目" });
      find(line, "syncStatusOnly");
      await waitFor(() => expect(fake.release).toHaveLength(1));
      fireEvent.click(within(line).getByRole("button", { name: "deployment" }));
      await answer(fake.release[0]);
      expect(fake.opened).toHaveLength(1);
      expect(screen.getByRole("group", { name: "選んだ識別子" }).textContent).toContain("deployment");
      expect((screen.getByRole("button", { name: "定義へ" }) as HTMLButtonElement).disabled).toBe(false);
    });

    it("answers only the last of two searches, even when the first answers later", async () => {
      const fake = slowDefinitions();
      show(fake.service);
      const line = await screen.findByRole("listitem", { name: "5 行目" });
      find(line, "syncStatusOnly");
      await waitFor(() => expect(fake.release).toHaveLength(1));
      find(line, "deployment");
      await waitFor(() => expect(fake.release).toHaveLength(2));
      await answer(fake.release[1]);
      await answer(fake.release[0]);
      expect(fake.opened.slice(1).map((o) => o.line)).toEqual([32n]);
    });

    it("drops the answer after going back to the previous place", async () => {
      const fake = slowDefinitions();
      show(fake.service);
      find(await screen.findByRole("listitem", { name: "5 行目" }), "syncStatusOnly");
      await waitFor(() => expect(fake.release).toHaveLength(1));
      await answer(fake.release[0]);
      find(await screen.findByRole("listitem", { name: "12 行目" }), "line");
      await waitFor(() => expect(fake.release).toHaveLength(2));
      fireEvent.click(screen.getByRole("button", { name: "前の位置に戻る" }));
      await screen.findByText("pkg/controller/deployment/sync.go:5");
      const opened = fake.opened.length;
      await answer(fake.release[1]);
      expect(fake.opened).toHaveLength(opened);
      expect(screen.getByText("pkg/controller/deployment/sync.go:5")).toBeTruthy();
    });
  });

  it("lists the implementations and opens one", async () => {
    const fake = fakeSources();
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "3 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "DeploymentController" }));
    fireEvent.click(screen.getByRole("button", { name: "実装の一覧" }));
    const list = await screen.findByRole("list", { name: "DeploymentController の実装" });
    expect(
      within(list)
        .getAllByRole("listitem")
        .map((li) => li.textContent),
    ).toEqual(["pkg/controller/utils.go:10", "pkg/controller/utils.go:90"]);
    fireEvent.click(within(list).getByRole("button", { name: "pkg/controller/utils.go:90" }));
    await screen.findByText("pkg/controller/utils.go:90");
    expect(fake.opened.at(-1)).toMatchObject({ file: "pkg/controller/utils.go", line: 90n });
  });

  it("lists the callers of a selected function", async () => {
    const fake = fakeSources({
      findCallers: (req) => {
        expect(req.position).toMatchObject({ path: "pkg/controller/deployment/sync.go", line: 3n });
        return { links: [{ position: { path: "pkg/controller/utils.go", line: 42n, column: 9n } }] };
      },
    });
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "3 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "syncDeployment" }));
    fireEvent.click(screen.getByRole("button", { name: "呼び出し元" }));
    const list = await screen.findByRole("list", { name: "syncDeployment の呼び出し元" });
    fireEvent.click(within(list).getByRole("button", { name: "pkg/controller/utils.go:42" }));
    await screen.findByText("pkg/controller/utils.go:42");
    expect(fake.opened.at(-1)).toMatchObject({ file: "pkg/controller/utils.go", line: 42n });
  });

  it("shows the feature gates checked on the line and the pull requests that changed it, for the selected line", async () => {
    const asked: string[] = [];
    const kep = {
      number: 2837n,
      title: "Pod level resources",
      url: "https://github.com/kubernetes/enhancements/issues/2837",
    };
    const fake = fakeSources({
      getLineFeatureGates: (req) => {
        asked.push(`gates ${req.component} ${req.path}:${req.line.toString()}`);
        return req.line === 4n ? { gates: [{ name: "PodLevelResources", stage: "alpha", kep }] } : {};
      },
      getLineInfo: (req) => {
        asked.push(`info ${req.path}:${req.line.toString()}`);
        return {
          pullRequests: [
            {
              number: 123n,
              title: "Add pod level resources",
              url: "https://github.com/kubernetes/kubernetes/pull/123",
              keps: [kep],
            },
          ],
        };
      },
    });
    show(fake.service);
    const opened = await screen.findByRole("region", { name: "5 行目について" });
    const prs = await within(opened).findByRole("list", { name: "この行を変更した PR" });
    expect(within(prs).getByRole("link", { name: "#123 Add pod level resources" }).getAttribute("href")).toBe(
      "https://github.com/kubernetes/kubernetes/pull/123",
    );
    expect(within(prs).getByRole("link", { name: "KEP-2837 Pod level resources" })).toBeTruthy();
    expect(within(opened).queryByRole("list", { name: "この行で判定している feature gate" })).toBeNull();
    expect(within(opened).getByRole("link", { name: "この行を観測する箇所に足す" }).getAttribute("href")).toBe(
      "/components/kube-controller-manager/probes?file=pkg%2Fcontroller%2Fdeployment%2Fsync.go&line=5",
    );

    fireEvent.click(within(screen.getByRole("listitem", { name: "4 行目" })).getByRole("button", { name: "Get" }));
    const selected = await screen.findByRole("region", { name: "4 行目について" });
    const gates = await within(selected).findByRole("list", { name: "この行で判定している feature gate" });
    expect(gates.textContent).toBe("PodLevelResources: デフォルトは無効（アルファ） KEP-2837 Pod level resources");
    expect(asked).toEqual([
      "info pkg/controller/deployment/sync.go:5",
      "gates kube-controller-manager pkg/controller/deployment/sync.go:5",
      "info pkg/controller/deployment/sync.go:4",
      "gates kube-controller-manager pkg/controller/deployment/sync.go:4",
    ]);
  });

  it("says that the KEPs were not looked up without a token", async () => {
    const pullRequests = [{ number: 123n, title: "Add pod level resources" }];
    const note = "PR に書かれた KEP は調べていません。PR の本文を GitHub から読むには、GitHub のトークンが要ります。";
    show(fakeSources({ getLineInfo: () => ({ pullRequests, kepsSkipped: true }) }).service);
    const region = await screen.findByRole("region", { name: "5 行目について" });
    expect(await within(region).findByRole("list", { name: "この行を変更した PR" })).toBeTruthy();
    expect(within(region).getByText(note)).toBeTruthy();
  });

  it("shows the feature gates even when the pull requests cannot be read", async () => {
    show(
      fakeSources({
        getLineInfo: () => {
          throw new ConnectError("github: no token", Code.Internal);
        },
        getLineFeatureGates: () => ({
          gates: [{ name: "SidecarContainers", default: true, stage: "ga", lockToDefault: true }],
        }),
      }).service,
    );
    const region = await screen.findByRole("region", { name: "5 行目について" });
    expect((await within(region).findByRole("alert")).textContent).toBe(
      "この行を変更した PR の読み込みに失敗しました。原因は「元のエラーを見る」で確かめてください。元のエラーを見る[internal] github: no token",
    );
    expect((await within(region).findByRole("list", { name: "この行で判定している feature gate" })).textContent).toBe(
      "SidecarContainers: デフォルトは有効（GA、デフォルト値に固定）",
    );
  });

  it("says when nothing is found or the search fails", async () => {
    const fake = fakeSources({
      findDefinition: () => ({ links: [] }),
      findImplementations: () => {
        throw new ConnectError("gopls is not installed", Code.Internal);
      },
    });
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "4 行目" });
    fireEvent.click(within(line).getByRole("button", { name: "Get" }));
    fireEvent.click(screen.getByRole("button", { name: "定義へ" }));
    expect(await screen.findByText("Get の定義は、参照先のリポジトリの中に見つかりませんでした。")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "実装の一覧" }));
    expect((await screen.findByRole("alert")).textContent).toBe(
      "実装の検索に失敗しました。原因は「元のエラーを見る」で確かめてください。元のエラーを見る[internal] gopls is not installed",
    );
  });

  it("shows a dirty work tree, a missing permalink, a file outside the repository and a failure", async () => {
    show(
      fakeSources({
        openSource: (req) => ({
          component: req.component,
          path: "a.go",
          line: 1n,
          content: "package a\n",
          dirty: true,
        }),
      }).service,
    );
    expect((await screen.findByRole("note")).textContent).toBe(
      "参照先の作業ツリーに、コミットしていない変更がありました。行番号が permalink とずれることがあります。",
    );
    expect(screen.getByText("参照先に https のリモートがないので、permalink はありません。")).toBeTruthy();

    cleanup();
    show(
      fakeSources({ openSource: (req) => ({ component: req.component, line: req.line, outsideRepository: true }) })
        .service,
    );
    expect(
      await screen.findByText(
        "このファイルは参照先のリポジトリの外（Go の標準ライブラリなど）にあるので、ソースコードを出せません。",
      ),
    ).toBeTruthy();

    cleanup();
    show(
      fakeSources({
        openSource: () => {
          throw new ConnectError("kube-controller-manager has not been built", Code.NotFound);
        },
      }).service,
    );
    await waitFor(() =>
      expect(screen.getByRole("alert").textContent).toBe(
        "ソースコードの読み込みに失敗しました。見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルです。元のエラーを見る[not_found] kube-controller-manager has not been built",
      ),
    );
  });
});

describe("SourcePane colors", () => {
  it("colors the words by the kinds that gopls returned and keeps identifiers selectable", async () => {
    const fake = fakeSources({
      // 4行目の deployment（ローカル変数）、dc（引数）、dLister（フィールド）。
      getSourceTokens: (req) => {
        expect(req).toMatchObject({ component: "kube-controller-manager", path: "pkg/controller/deployment/sync.go" });
        return {
          data: [
            4,
            2,
            10,
            SourceTokenKind.LOCAL_VARIABLE,
            4,
            21,
            2,
            SourceTokenKind.PARAMETER,
            4,
            24,
            7,
            SourceTokenKind.FIELD,
          ],
        };
      },
    });
    show(fake.service);
    const line = await screen.findByRole("listitem", { name: "4 行目" });
    await waitFor(() =>
      expect(within(line).getByRole("button", { name: "deployment" }).style.color).toBe(
        "var(--kd-syntax-localVariable)",
      ),
    );
    expect(within(line).getByRole("button", { name: "dc" }).style.color).toBe("var(--kd-syntax-parameter)");
    expect(within(line).getByRole("button", { name: "dLister" }).style.color).toBe("var(--kd-syntax-field)");
    expect(within(line).getByRole("button", { name: "err" }).style.color).toBe("inherit");
    expect(screen.queryByText(/色分けを待っています/)).toBeNull();
  });

  it("tells that the colors are loading and that it may take minutes", async () => {
    show(fakeSources({ getSourceTokens: () => new Promise(() => {}) }).service);
    expect(
      await screen.findByText(
        /変数や関数の色分けを待っています。gopls が参照先のソースを読み込み終えるまで、数分かかることがあります。/,
      ),
    ).toBeTruthy();
  });

  it("tells why the colors are missing when the tokens fail", async () => {
    show(
      fakeSources({
        getSourceTokens: () => {
          throw new ConnectError("gopls is not installed", Code.Internal);
        },
      }).service,
    );
    const note = await screen.findByText(/変数や関数の色分けを出せません。/);
    expect(
      within(note)
        .getByText(/gopls is not installed/)
        .closest("details")?.open,
    ).toBe(false);
  });
});
