import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  GetComponentSettingsResponseSchema,
  type GetComponentSettingsResponse,
  type RebuildComponentRequest,
} from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

type Init = MessageInitShape<typeof GetComponentSettingsResponseSchema>;

const settings = (init: Init = {}): GetComponentSettingsResponse =>
  create(GetComponentSettingsResponseSchema, {
    running: true,
    flags: [
      {
        name: "v",
        type: "Level",
        default: "0",
        description: "number for the log level verbosity",
        section: "Logs flags",
        value: "2",
        loaded: "2",
      },
      {
        name: "address",
        type: "string",
        default: "0.0.0.0",
        description: "The IP address on which to listen.",
        section: "Generic flags",
        loaded: "0.0.0.0",
      },
      {
        name: "profiling",
        type: "bool",
        default: "true",
        description: "Enable profiling via web interface.",
        section: "Generic flags",
        value: "false",
        loaded: "true",
      },
    ],
    featureGates: [
      {
        name: "AllAlpha",
        default: false,
        stage: "alpha",
        kep: { number: 1234n, url: "https://example.test/kep-1234" },
      },
      {
        name: "CBORServingAndStorage",
        default: false,
        stage: "beta",
        enabled: true,
        loaded: true,
        kep: { number: 4222n, title: "CBOR Serializer", url: "https://example.test/kep-4222" },
        definition: { path: "staging/src/k8s.io/apiserver/pkg/features/kube_features.go", line: 120n, column: 2n },
      },
      { name: "LegacyThing", default: true, stage: "ga", lockToDefault: true, loaded: true },
    ],
    ...init,
  });

/** フェイクのサーバー。設定値を返し、RebuildComponent の要求を覚える。edit は kube-apiserver に今重ねている書き換えのバージョン。 */
function fakeServer(initial: GetComponentSettingsResponse, rebuildError?: ConnectError, edit = "") {
  const feed = createEventFeed();
  const requests: RebuildComponentRequest[] = [];
  let response = initial;
  let reads = 0;
  const transport = createFakeTransport({
    cluster: {
      getStatus: () => ({ components: [{ component: "kube-apiserver", state: "running", edit }] }),
      getComponentSettings: (req) => {
        expect(req.component).toBe("kube-apiserver");
        reads += 1;
        return response;
      },
      rebuildComponent: (req) => {
        requests.push(req);
        if (rebuildError) {
          throw rebuildError;
        }
        return {};
      },
    },
    sources: {
      findFlagDefinition: (req) => {
        expect(req).toMatchObject({ component: "kube-apiserver", name: "profiling" });
        return {
          component: "kube-apiserver",
          links: [
            {
              position: { path: "staging/src/k8s.io/apiserver/pkg/server/options/feature.go", line: 64n, column: 18n },
            },
            { position: { path: "cmd/kubemark/app/hollow_node.go", line: 9n, column: 3n } },
          ],
        };
      },
      findNameReferences: (req) => {
        expect(req.subject).toEqual({
          case: "featureGate",
          value: expect.objectContaining({ component: "kube-apiserver", name: "CBORServingAndStorage" }),
        });
        const at = (path: string, line: bigint, fn: string) => ({
          link: { position: { path, line, column: 1n } },
          function: fn,
        });
        return {
          component: "kube-apiserver",
          searched: true,
          references: [
            at("staging/src/k8s.io/apiserver/pkg/server/config.go", 40n, "NewConfig"),
            at("staging/src/k8s.io/apiserver/pkg/server/config.go", 90n, "(*Config).Complete"),
            at("staging/src/k8s.io/apiserver/pkg/storage/storagebackend/factory/etcd3.go", 12n, ""),
          ],
        };
      },
    },
    watchEvents: feed.watchEvents,
  });
  return {
    feed,
    transport,
    requests,
    get reads() {
      return reads;
    },
    set response(r: GetComponentSettingsResponse) {
      response = r;
    },
  };
}

const row = (name: string) => screen.getByRole("row", { name: new RegExp(`^${name}\\b`) });

/** 「デフォルトから変えたものだけ」をオフにして、すべての行を出す。 */
async function showAll() {
  const changedOnly = await screen.findByRole("switch", { name: "デフォルトから変えたものだけ" });
  expect((changedOnly as HTMLInputElement).checked).toBe(true);
  fireEvent.click(changedOnly);
}

describe("ComponentSettingsPage", () => {
  it("lists the flags with their value, default, loaded value and description", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    await showAll();
    const v = within(await screen.findByRole("row", { name: /^--v Level/ }));
    expect((v.getByRole("textbox", { name: "--v の値" }) as HTMLInputElement).value).toBe("2");
    expect(v.getByRole("cell", { name: "number for the log level verbosity" })).toBeTruthy();
    expect(v.getByRole("cell", { name: "0" })).toBeTruthy();
    const address = within(row("--address"));
    const input = address.getByRole("textbox", { name: "--address の値" }) as HTMLInputElement;
    expect(input.value).toBe("");
    expect(input.placeholder).toBe("0.0.0.0");
    expect(screen.getByRole("columnheader", { name: "起動時に読んだ値" })).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "Generic flags" })).toBeTruthy();
    expect(screen.queryByText(/動いていないので/)).toBeNull();
    // 指定（false）と起動時に読んだ値（true）が違う行だけに、まだ反映されていないことを出す。
    expect(within(row("--profiling")).getByText(/まだ反映されていません/)).toBeTruthy();
    expect(within(row("--v")).queryByText(/まだ反映されていません/)).toBeNull();
  });

  it("rebuilds with the changed values over every configured value", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    await showAll();
    fireEvent.change(await screen.findByRole("textbox", { name: "--address の値" }), {
      target: { value: "127.0.0.1" },
    });
    fireEvent.change(screen.getByRole("textbox", { name: "--profiling の値" }), { target: { value: "" } });
    expect(screen.getByLabelText("変えた値").textContent).toContain("2 件の値を変えています。");
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    const req = server.requests[0];
    expect(req.component).toBe("kube-apiserver");
    expect(req.settings?.flags).toEqual({ v: "2", address: "127.0.0.1" });
    // 変えていない feature gate も、最後のビルドの指定のまま送る（送らないとデフォルト値に戻る）。
    expect(req.settings?.featureGates).toEqual({ CBORServingAndStorage: true });
    expect((await screen.findByRole("status")).textContent).toContain("ビルドし直しを始めました");
  });

  it("reloads when the rebuild finishes and keeps only the changes not applied", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    await showAll();
    fireEvent.change(await screen.findByRole("textbox", { name: "--address の値" }), {
      target: { value: "127.0.0.1" },
    });
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await screen.findByRole("status");
    await vi.waitFor(() => expect(server.feed.opened).toBe(1));
    const flags = settings().flags.map((f) =>
      f.name === "address" ? { ...f, value: "127.0.0.1", loaded: "127.0.0.1" } : f,
    );
    server.response = settings({ flags });
    act(() => server.feed.push("cluster-progress", { step: "start", target: "kube-apiserver", status: "succeeded" }));
    await vi.waitFor(() => expect(screen.getByRole("status").textContent).toBe("ビルドし直して、起動しました。"));
    // 取り直した一覧では、変えた値が指定になり、起動時に読んだ値にも出る。変更は反映されたので残らない。
    await vi.waitFor(() =>
      expect(within(row("--address")).getAllByRole("cell", { name: "127.0.0.1" })).toHaveLength(2),
    );
    expect(screen.getByLabelText("変えた値").textContent).toContain("最後のビルドの指定から変えた値はありません。");
  });

  it("reloads when the component's state changes and when events were dropped", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    await screen.findByRole("textbox", { name: "--v の値" });
    await vi.waitFor(() => expect(server.feed.opened).toBe(1));
    server.response = settings({ flags: [{ name: "v", default: "0", value: "3", loaded: "3" }] });
    act(() => server.feed.push("component-state", { component: "etcd", state: "running" }));
    act(() => server.feed.push("component-state", { component: "kube-apiserver", state: "running" }));
    await vi.waitFor(() =>
      expect((screen.getByRole("textbox", { name: "--v の値" }) as HTMLInputElement).value).toBe("3"),
    );
    server.response = settings({ flags: [{ name: "v", default: "0", value: "5" }] });
    act(() => server.feed.drop(1n, 9n));
    await vi.waitFor(() =>
      expect((screen.getByRole("textbox", { name: "--v の値" }) as HTMLInputElement).value).toBe("5"),
    );
  });

  it("shows what the long pause button puts in, and rebuilds with those values", async () => {
    const lease = { name: "leader-elect-lease-duration", type: "duration", default: "15s", section: "Leader-election" };
    const renew = { name: "leader-elect-renew-deadline", type: "duration", default: "10s", section: "Leader-election" };
    // デフォルト値と同じ値は入れない（変えていない起動オプションを渡し続けることになる）。
    const retry = { name: "leader-elect-retry-period", type: "duration", default: "2s", section: "Leader-election" };
    const server = fakeServer(
      settings({
        flags: [...settings().flags, lease, renew, retry],
        longPauseFlags: {
          "leader-elect-lease-duration": "3600s",
          "leader-elect-renew-deadline": "3000s",
          "leader-elect-retry-period": "2s",
        },
      }),
    );
    renderAt(routes, "/components/kube-apiserver", server.transport);
    const panel = within(await screen.findByRole("alert", { name: "ブレークポイントで長く止めるとき" }));
    // 押す前に、どのフラグにどの値を入れるかと、なぜ要るかが見える。
    expect(panel.getByText(/リーダーを失って終わります/)).toBeTruthy();
    const items = panel.getAllByRole("listitem").map((li) => li.textContent);
    expect(items).toEqual([
      "--leader-elect-lease-duration: デフォルト値 15s → 3600s",
      "--leader-elect-renew-deadline: デフォルト値 10s → 3000s",
    ]);
    fireEvent.click(panel.getByRole("button", { name: "リースの期間を延ばす値を入れる" }));
    // 入力に入るだけで、ビルドし直すまでは送らない。
    expect(server.requests).toHaveLength(0);
    expect(
      (screen.getByRole("textbox", { name: "--leader-elect-lease-duration の値" }) as HTMLInputElement).value,
    ).toBe("3600s");
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    expect(server.requests[0].settings?.flags).toEqual({
      v: "2",
      profiling: "false",
      "leader-elect-lease-duration": "3600s",
      "leader-elect-renew-deadline": "3000s",
    });
  });

  it("puts back the default of a long pause value that was set to another value", async () => {
    const retry = { name: "leader-elect-retry-period", type: "duration", default: "2s", value: "5s" };
    const server = fakeServer(
      settings({ flags: [...settings().flags, retry], longPauseFlags: { "leader-elect-retry-period": "2s" } }),
    );
    renderAt(routes, "/components/kube-apiserver", server.transport);
    fireEvent.click(await screen.findByRole("button", { name: "リースの期間を延ばす値を入れる" }));
    const input = screen.getByRole("textbox", { name: "--leader-elect-retry-period の値" }) as HTMLInputElement;
    expect(input.value).toBe("");
  });

  it("says that an option set to its default value is still passed", async () => {
    const same = { name: "leader-elect-retry-period", type: "duration", default: "2s", value: "2s" };
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings({ flags: [same] })).transport);
    const row = await screen.findByRole("row", { name: /--leader-elect-retry-period/ });
    expect(row.textContent).toContain("デフォルト値と同じ値を、起動オプションとして渡しています。");
  });

  it("shows no long pause button when the component has no such values", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    await screen.findByRole("textbox", { name: "--v の値" });
    expect(screen.queryByRole("alert", { name: "ブレークポイントで長く止めるとき" })).toBeNull();
  });

  it("shows why the rebuild failed and keeps the changes", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    await showAll();
    fireEvent.change(await screen.findByRole("textbox", { name: "--address の値" }), {
      target: { value: "bad" },
    });
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await screen.findByRole("status");
    await vi.waitFor(() => expect(server.feed.opened).toBe(1));
    act(() => server.feed.push("cluster-progress", { step: "rebuild", status: "failed", error: "exit status 1" }));
    const failure = await screen.findByLabelText("ビルドし直しの失敗");
    expect(failure.textContent).toContain("ビルドし直しに失敗しました。");
    expect(within(failure).getByText("元のエラーを見る").closest("details")?.textContent).toContain("exit status 1");
    await vi.waitFor(() => expect(server.reads).toBe(2));
    expect((screen.getByRole("textbox", { name: "--address の値" }) as HTMLInputElement).value).toBe("bad");
  });

  it("keeps the result when the rebuild ends before the call returns", async () => {
    const feed = createEventFeed();
    let respond = () => {};
    const transport = createFakeTransport({
      cluster: {
        getComponentSettings: () => settings(),
        rebuildComponent: () => new Promise((resolve) => (respond = () => resolve({}))),
      },
      watchEvents: feed.watchEvents,
    });
    renderAt(routes, "/components/kube-apiserver", transport);
    fireEvent.click(await screen.findByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("cluster-progress", { step: "start", target: "kube-apiserver", status: "succeeded" }));
    await vi.waitFor(() => expect(screen.getByRole("status").textContent).toBe("ビルドし直して、起動しました。"));
    await act(async () => respond());
    expect(screen.getByRole("status").textContent).toBe("ビルドし直して、起動しました。");
  });

  it("keeps the version edited on the reading screen when rebuilding", async () => {
    const server = fakeServer(settings(), undefined, "e7");
    renderAt(routes, "/components/kube-apiserver", server.transport);
    expect((await screen.findByLabelText("変えた値")).textContent).toContain(
      "読む画面で書き換えたバージョンも重ねたままビルドし直します。",
    );
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    expect(server.requests[0].edit).toBe("e7");
  });

  it("layers no version when none is layered now", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    fireEvent.click(await screen.findByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    expect(server.requests[0].edit).toBe("");
    expect(screen.getByLabelText("変えた値").textContent).not.toContain("書き換えたバージョン");
  });

  it("does not rebuild when the version layered now cannot be read", async () => {
    const requests: RebuildComponentRequest[] = [];
    let down = false;
    const transport = createFakeTransport({
      cluster: {
        getStatus: () => {
          if (down) {
            throw new ConnectError("down", Code.Unavailable);
          }
          return { components: [] };
        },
        getComponentSettings: () => settings(),
        rebuildComponent: (req) => {
          requests.push(req);
          return {};
        },
      },
    });
    renderAt(routes, "/components/kube-apiserver", transport);
    const button = await screen.findByRole("button", { name: "ビルドし直す" });
    // 開いたときは読め、押したときに読めない。
    down = true;
    fireEvent.click(button);
    expect((await screen.findByLabelText("ビルドし直しの失敗")).textContent).toContain(
      "今の書き換えのバージョンの読み込みに失敗しました",
    );
    expect(requests).toHaveLength(0);
  });

  it("says another operation is in progress", async () => {
    const server = fakeServer(settings(), new ConnectError("busy", Code.Aborted));
    renderAt(routes, "/components/kube-apiserver", server.transport);
    fireEvent.click(await screen.findByRole("button", { name: "ビルドし直す" }));
    expect((await screen.findByLabelText("ビルドし直しの失敗")).textContent).toBe(
      "ビルドし直しに失敗しました。別の操作が進行中です。終わってから、もう一度ビルドしてください。元のエラーを見る[aborted] busy",
    );
  });

  it("shows no loaded values when the component is not running", async () => {
    const flags = settings().flags.map((f) => ({ ...f, loaded: undefined }));
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings({ running: false, flags })).transport);
    await screen.findByText("コンポーネントが動いていないので、起動時に読んだ値はありません。");
    expect(within(row("--v")).getByRole("cell", { name: "—" })).toBeTruthy();
  });

  it("asks to start the cluster before the component is built, and loads after it starts", async () => {
    const feed = createEventFeed();
    let built = false;
    const transport = createFakeTransport({
      cluster: {
        getComponentSettings: () => {
          if (!built) {
            throw new ConnectError("not built", Code.FailedPrecondition);
          }
          return settings();
        },
      },
      watchEvents: feed.watchEvents,
    });
    renderAt(routes, "/components/kube-apiserver", transport);
    await screen.findByText(
      "クラスタを起動してビルドすると、設定値を読めます。起動中なのにこの表示になるときは、全体図に理由が出ています。",
    );
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    built = true;
    act(() => feed.push("component-state", { component: "kube-apiserver", state: "running" }));
    await screen.findByRole("textbox", { name: "--v の値" });
    expect(screen.queryByText(/クラスタを起動して/)).toBeNull();
  });
});

describe("FeatureGatesPage", () => {
  it("lists the gates with whether enabled, their default, stage, loaded value and KEP", async () => {
    renderAt(routes, "/components/kube-apiserver/feature-gates", fakeServer(settings()).transport);
    expect(await screen.findByRole("heading", { name: "feature gate" })).toBeTruthy();
    await showAll();
    const alpha = within(await screen.findByRole("row", { name: /^AllAlpha/ }));
    expect((alpha.getByRole("checkbox", { name: "AllAlpha を有効にする" }) as HTMLInputElement).checked).toBe(false);
    expect(alpha.getByRole("cell", { name: "alpha" })).toBeTruthy();
    expect(alpha.getByRole("cell", { name: "無効" })).toBeTruthy();
    expect(alpha.getByRole("link", { name: "KEP-1234" }).getAttribute("href")).toBe("https://example.test/kep-1234");
    const cbor = within(row("CBORServingAndStorage"));
    expect((cbor.getByRole("checkbox") as HTMLInputElement).checked).toBe(true);
    expect(cbor.getByRole("link", { name: "CBOR Serializer" })).toBeTruthy();
    expect(cbor.getByRole("cell", { name: "有効" })).toBeTruthy();
    const locked = within(row("LegacyThing"));
    expect((locked.getByRole("checkbox") as HTMLInputElement).disabled).toBe(true);
    expect(locked.getByText(/デフォルト値に固定/)).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "ゴール" }).textContent).toContain("feature gate を見る");
  });

  it("rebuilds with the changed gates over every configured value", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver/feature-gates", server.transport);
    await showAll();
    fireEvent.click(await screen.findByRole("checkbox", { name: "AllAlpha を有効にする" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "CBORServingAndStorage を有効にする" }));
    expect((screen.getByRole("checkbox", { name: "AllAlpha を有効にする" }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    const req = server.requests[0];
    // CBORServingAndStorage はデフォルト値（無効）に戻したので指定から外す。設定値は最後のビルドの指定のまま送る。
    expect(req.settings?.featureGates).toEqual({ AllAlpha: true });
    expect(req.settings?.flags).toEqual({ v: "2", profiling: "false" });
    expect(req.edit).toBe("");
  });

  it("keeps the version edited on the reading screen when rebuilding", async () => {
    const server = fakeServer(settings(), undefined, "e7");
    renderAt(routes, "/components/kube-apiserver/feature-gates", server.transport);
    fireEvent.click(await screen.findByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    expect(server.requests[0].edit).toBe("e7");
  });

  it("records the start only when it is chosen, and says why it was not recorded until the next rebuild", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver/feature-gates", server.transport);
    const button = await screen.findByRole("button", { name: "ビルドし直す" });
    fireEvent.click(button);
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    await vi.waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(screen.getByRole("checkbox", { name: "起動を最初から記録する" }));
    fireEvent.click(button);
    await vi.waitFor(() => expect(server.requests.map((r) => r.record)).toEqual([false, true]));

    await vi.waitFor(() => expect(server.feed.opened).toBeGreaterThan(0));
    act(() =>
      server.feed.push("cluster-progress", {
        step: "record",
        target: "kube-apiserver",
        status: "failed",
        error: "no tracefs",
      }),
    );
    const alert = await screen.findByRole("alert", { name: "起動を記録できませんでした" });
    expect(alert.textContent).toContain("kube-apiserver の起動を記録できませんでした。元のエラーを見るno tracefs");
    act(() => server.feed.push("cluster-progress", { step: "record", status: "failed", error: "no probes" }));
    await vi.waitFor(() => expect(alert.textContent).toContain("元のエラーを見るno probes"));
    fireEvent.click(button);
    await vi.waitFor(() => expect(screen.queryByRole("alert", { name: "起動を記録できませんでした" })).toBeNull());
  });

  it("is reachable from the component page's navigation", async () => {
    const { router } = renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    const nav = await screen.findByRole("navigation", { name: "コンポーネントのページ" });
    fireEvent.click(within(nav).getByRole("link", { name: "feature gate" }));
    await screen.findByRole("heading", { name: "feature gate" });
    expect(router.state.location.pathname).toBe("/components/kube-apiserver/feature-gates");
  });
});

describe("filtering and the detail of the settings", () => {
  const count = () => screen.getByLabelText("表示している件数").textContent;

  it("shows only the flags changed from the default at first, and filters by name and description", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    await screen.findByRole("row", { name: /^--v Level/ });
    // --v は指定した値がデフォルト値と違い、--profiling は起動時に読んだ値が指定と違う。--address はデフォルト値のまま。
    expect(row("--profiling")).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "--address の値" })).toBeNull();
    expect(count()).toBe("3 件中 2 件");

    const query = screen.getByRole("textbox", { name: "絞り込み" });
    fireEvent.change(query, { target: { value: "VERBOSITY" } });
    expect(count()).toBe("3 件中 1 件");
    expect(screen.queryByRole("textbox", { name: "--profiling の値" })).toBeNull();

    fireEvent.change(query, { target: { value: "listen" } });
    expect(screen.getByLabelText("絞り込みの結果").textContent).toContain(
      "デフォルトから変えたものの中に、「listen」を含むものはありません。",
    );
    fireEvent.click(screen.getByRole("button", { name: "すべて表示する" }));
    expect((screen.getByRole("switch", { name: "デフォルトから変えたものだけ" }) as HTMLInputElement).checked).toBe(
      false,
    );
    expect(screen.getByRole("textbox", { name: "--address の値" })).toBeTruthy();
    expect(count()).toBe("3 件中 1 件");
  });

  it("says nothing is changed and how to show every flag", async () => {
    const flags = settings().flags.map((f) => ({ ...f, value: undefined, loaded: f.default }));
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings({ flags })).transport);
    const empty = await screen.findByLabelText("絞り込みの結果");
    expect(empty.textContent).toContain("デフォルトから変えたものはありません。");
    expect(empty.textContent).toContain("「デフォルトから変えたものだけ」をオフにすると");
    expect(screen.queryByRole("table")).toBeNull();
    fireEvent.click(within(empty).getByRole("button", { name: "すべて表示する" }));
    expect(screen.getAllByRole("textbox", { name: /^--.+ の値$/ })).toHaveLength(3);
    expect(count()).toBe("3 件中 3 件");
  });

  it("keeps a row being edited even when its value goes back to the default", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    fireEvent.change(await screen.findByRole("textbox", { name: "--v の値" }), { target: { value: "" } });
    expect(screen.getByRole("textbox", { name: "--v の値" })).toBeTruthy();
  });

  it("opens the full description and the values of a flag in a dialog", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    fireEvent.click(await screen.findByRole("button", { name: "--profiling" }));
    const dialog = within(await screen.findByRole("dialog", { name: "--profiling" }));
    expect(dialog.getByText("Enable profiling via web interface.")).toBeTruthy();
    expect(dialog.getByText("bool")).toBeTruthy();
    expect(dialog.getByText("Generic flags")).toBeTruthy();
    expect(dialog.getByText(/まだ反映されていません/)).toBeTruthy();
    // モーダルで変えた値は、表の行の入力にも出る。
    fireEvent.change(dialog.getByRole("textbox", { name: "値を変える" }), { target: { value: "true" } });
    expect((screen.getByRole("textbox", { name: "--profiling の値" }) as HTMLInputElement).value).toBe("true");
    expect(screen.getByLabelText("変えた値").textContent).toContain("1 件の値を変えています。");
    // 説明の定義のタブ。参照先のソースで起動オプションを定義した箇所の候補を、確からしい順に出す。
    fireEvent.click(dialog.getByRole("tab", { name: "定義" }));
    const first = await dialog.findByRole("link", {
      name: "staging/src/k8s.io/apiserver/pkg/server/options/feature.go:64",
    });
    expect(first.getAttribute("href")).toBe(
      "/components/kube-apiserver/code?dir=staging%2Fsrc%2Fk8s.io%2Fapiserver%2Fpkg%2Fserver%2Foptions&file=staging%2Fsrc%2Fk8s.io%2Fapiserver%2Fpkg%2Fserver%2Foptions%2Ffeature.go&line=64",
    );
    expect(
      dialog.getByText(
        /^kube-apiserver を最後にビルドしたときの参照先のソースで、定義した箇所を探した結果です。.*候補が 2 件あります。確からしい順に並べています。$/,
      ),
    ).toBeTruthy();
  });

  it("keeps the filter while the component has no feature gates for a time", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver/feature-gates", server.transport);
    await showAll();
    fireEvent.change(screen.getByRole("textbox", { name: "絞り込み" }), { target: { value: "legacy" } });
    await vi.waitFor(() => expect(server.feed.opened).toBe(1));
    const reload = (response: GetComponentSettingsResponse) => {
      server.response = response;
      act(() => server.feed.push("component-state", { component: "kube-apiserver", state: "running" }));
    };
    reload(settings({ featureGates: [] }));
    await screen.findByText("このコンポーネントには feature gate がありません。");
    reload(settings());
    expect((await screen.findByRole<HTMLInputElement>("textbox", { name: "絞り込み" })).value).toBe("legacy");
    expect(count()).toBe("3 件中 1 件");
  });

  it("filters the feature gates and opens one in a dialog", async () => {
    renderAt(routes, "/components/kube-apiserver/feature-gates", fakeServer(settings()).transport);
    await screen.findByRole("row", { name: /^CBORServingAndStorage/ });
    expect(screen.queryByRole("checkbox", { name: "AllAlpha を有効にする" })).toBeNull();
    expect(count()).toBe("3 件中 1 件");
    await showAll();
    fireEvent.change(screen.getByRole("textbox", { name: "絞り込み" }), { target: { value: "serializer" } });
    expect(count()).toBe("3 件中 1 件");

    fireEvent.click(screen.getByRole("button", { name: "CBORServingAndStorage" }));
    const dialog = within(await screen.findByRole("dialog", { name: "CBORServingAndStorage" }));
    expect(dialog.getByRole("link", { name: "CBOR Serializer" })).toBeTruthy();
    expect(dialog.getByText("beta")).toBeTruthy();
    fireEvent.click(dialog.getByRole("checkbox", { name: "有効にする" }));
    fireEvent.click(dialog.getByRole("tab", { name: "定義" }));
    expect(
      dialog.getByRole("link", { name: "staging/src/k8s.io/apiserver/pkg/features/kube_features.go:120" }),
    ).toBeTruthy();
    // 関連のタブ。参照先のソースで feature gate を使っている箇所を、ディレクトリごとに出す。
    fireEvent.click(dialog.getByRole("tab", { name: "関連" }));
    const server = within(await dialog.findByRole("region", { name: "staging/src/k8s.io/apiserver/pkg/server" }));
    expect(server.getAllByRole("link").map((l) => l.textContent)).toEqual([
      "NewConfig config.go:40",
      "(*Config).Complete config.go:90",
    ]);
    expect(dialog.getByRole("link", { name: "関数の外 etcd3.go:12" }).getAttribute("href")).toContain("line=12");
    expect(
      dialog.getByText(
        /CBORServingAndStorage を定義した const を参照している箇所.*2 個のディレクトリに、合わせて 3 件あります。$/,
      ),
    ).toBeTruthy();
    fireEvent.click(dialog.getByRole("tab", { name: "概要" }));
    expect(
      (screen.getByRole("checkbox", { name: "CBORServingAndStorage を有効にする" }) as HTMLInputElement).checked,
    ).toBe(false);
  });
});
