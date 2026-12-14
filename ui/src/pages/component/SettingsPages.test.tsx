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
      },
      { name: "LegacyThing", default: true, stage: "ga", lockToDefault: true, loaded: true },
    ],
    ...init,
  });

/** 偽のサーバー。設定値を返し、RebuildComponent の要求を覚える。 */
function fakeServer(initial: GetComponentSettingsResponse, rebuildError?: ConnectError) {
  const feed = createEventFeed();
  const requests: RebuildComponentRequest[] = [];
  let response = initial;
  let reads = 0;
  const transport = createFakeTransport({
    cluster: {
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

describe("ComponentSettingsPage", () => {
  it("lists the flags with their value, default, loaded value and description", async () => {
    renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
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
    expect(screen.getByLabelText("変えた値").textContent).toContain("値は変えていません。");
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

  it("shows why the rebuild failed and keeps the changes", async () => {
    const server = fakeServer(settings());
    renderAt(routes, "/components/kube-apiserver", server.transport);
    fireEvent.change(await screen.findByRole("textbox", { name: "--address の値" }), {
      target: { value: "bad" },
    });
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await screen.findByRole("status");
    await vi.waitFor(() => expect(server.feed.opened).toBe(1));
    act(() => server.feed.push("cluster-progress", { step: "rebuild", status: "failed", error: "exit status 1" }));
    expect((await screen.findByLabelText("ビルドし直しの失敗")).textContent).toBe(
      "ビルドし直しに失敗しました: exit status 1",
    );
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

  it("says another operation is in progress", async () => {
    const server = fakeServer(settings(), new ConnectError("busy", Code.Aborted));
    renderAt(routes, "/components/kube-apiserver", server.transport);
    fireEvent.click(await screen.findByRole("button", { name: "ビルドし直す" }));
    expect((await screen.findByLabelText("ビルドし直しの失敗")).textContent).toBe(
      "ビルドし直しに失敗しました。別の操作が進行中です。終わってから、もう一度ビルドしてください（aborted）: busy",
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
    await screen.findByText("クラスタを起動してビルドすると、設定値を読めます。");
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
    fireEvent.click(await screen.findByRole("checkbox", { name: "AllAlpha を有効にする" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "CBORServingAndStorage を有効にする" }));
    expect((screen.getByRole("checkbox", { name: "AllAlpha を有効にする" }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "ビルドし直す" }));
    await vi.waitFor(() => expect(server.requests).toHaveLength(1));
    const req = server.requests[0];
    // CBORServingAndStorage はデフォルト値（無効）に戻したので指定から外す。設定値は最後のビルドの指定のまま送る。
    expect(req.settings?.featureGates).toEqual({ AllAlpha: true });
    expect(req.settings?.flags).toEqual({ v: "2", profiling: "false" });
  });

  it("is reachable from the component page's navigation", async () => {
    const { router } = renderAt(routes, "/components/kube-apiserver", fakeServer(settings()).transport);
    const nav = await screen.findByRole("navigation", { name: "コンポーネントのページ" });
    fireEvent.click(within(nav).getByRole("link", { name: "feature gate" }));
    await screen.findByRole("heading", { name: "feature gate" });
    expect(router.state.location.pathname).toBe("/components/kube-apiserver/feature-gates");
  });
});
