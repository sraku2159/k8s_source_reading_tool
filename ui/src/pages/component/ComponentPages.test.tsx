import { create } from "@bufbuild/protobuf";
import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ListSourcesResponseSchema, type ListSourcesResponse } from "../../gen/ui/v1/ui_pb";
import { routes } from "../../routes";
import { createEventFeed, createFakeTransport } from "../../testing/fakeApi";
import { renderAt } from "../../testing/routeContract";

afterEach(cleanup);

describe("ComponentPage", () => {
  it("shows the current state and follows component-state events", async () => {
    const feed = createEventFeed();
    const transport = createFakeTransport({
      cluster: { getStatus: () => ({ components: [{ component: "etcd", state: "building" }] }) },
      watchEvents: feed.watchEvents,
    });
    renderAt(routes, "/components/etcd", transport);
    expect((await screen.findByLabelText("状態")).textContent).toBe("ビルド中");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("component-state", { component: "kube-apiserver", state: "failed" }));
    act(() => feed.push("component-state", { component: "etcd", state: "running" }));
    await vi.waitFor(() => expect(screen.getByLabelText("状態").textContent).toBe("起動中"));
  });

  it("shows why the last build failed", async () => {
    const transport = createFakeTransport({
      cluster: {
        getStatus: () => ({ components: [{ component: "etcd", state: "failed", buildError: "exit status 1" }] }),
        watchLogs: async function* (_, ctx) {
          yield { lines: [{ text: "$ go build ." }, { text: "server.go:12:3: undefined: foo" }] };
          await new Promise((resolve) => ctx.signal.addEventListener("abort", resolve));
        },
      },
    });
    renderAt(routes, "/components/etcd", transport);
    const failure = await screen.findByLabelText("ビルドの失敗");
    expect(failure.textContent).toContain("exit status 1");
    await within(failure).findByText(/undefined: foo/);
  });

  it("switches to the same page of another component", async () => {
    const transport = createFakeTransport({
      cluster: { getStatus: () => ({ components: [{ component: "etcd" }, { component: "kube-scheduler" }] }) },
    });
    const { router } = renderAt(routes, "/components/etcd/code?dir=server&file=server/a.go", transport);
    const select = await screen.findByRole("combobox", { name: "コンポーネントを切り替える" });
    await within(select).findByRole("option", { name: "kube-scheduler" });
    fireEvent.change(select, { target: { value: "kube-scheduler" } });
    await screen.findByRole("heading", { level: 1, name: "kube-scheduler" });
    expect(router.state.location.pathname).toBe("/components/kube-scheduler/code");
    expect(router.state.location.search).toBe("");
  });

  it("reloads the states when events were dropped", async () => {
    const feed = createEventFeed();
    let state = "building";
    const transport = createFakeTransport({
      cluster: { getStatus: () => ({ components: [{ component: "etcd", state }] }) },
      watchEvents: feed.watchEvents,
    });
    renderAt(routes, "/components/etcd", transport);
    await screen.findByText("ビルド中");
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    state = "running";
    act(() => feed.drop(1n, 9n));
    await screen.findByText("起動中");
  });
});

const followed = (differs: boolean): ListSourcesResponse =>
  create(ListSourcesResponseSchema, {
    sources: [
      {
        component: "etcd",
        source: {
          name: "etcd",
          rule: differs ? "pinned" : "followed",
          build: {
            resolved: {
              spec: { location: "https://github.com/etcd-io/etcd", ref: differs ? "v3.6.7" : "v3.6.8" },
              commit: "4e814e2",
            },
            goVersion: "1.24.9",
          },
          dependency: {
            from: "kubernetes",
            fromCommit: "ecf6dec",
            version: { name: "etcd", version: "3.6.8", file: "build/dependencies.yaml", line: 57n },
            expected: { location: "https://github.com/etcd-io/etcd", ref: "v3.6.8" },
            differs,
          },
        },
      },
    ],
  });

describe("SourcePage", () => {
  it("shows the source and the evidence it was chosen by", async () => {
    renderAt(
      routes,
      "/components/etcd/source",
      createFakeTransport({ cluster: { listSources: () => followed(false) } }),
    );
    expect((await screen.findByText("依存に従う")).tagName).toBe("DD");
    expect(screen.getByText("https://github.com/etcd-io/etcd v3.6.8")).toBeTruthy();
    expect(screen.getByLabelText("根拠").textContent).toContain(
      "kubernetes の build/dependencies.yaml:57 にある etcd のバージョン 3.6.8",
    );
    expect(screen.queryByLabelText("依存の情報との違い")).toBeNull();
  });

  it("shows when a pinned version differs from the dependency", async () => {
    renderAt(
      routes,
      "/components/etcd/source",
      createFakeTransport({ cluster: { listSources: () => followed(true) } }),
    );
    expect((await screen.findByLabelText("依存の情報との違い")).textContent).toBe(
      "依存の情報では https://github.com/etcd-io/etcd v3.6.8 ですが、https://github.com/etcd-io/etcd v3.6.7 を使っています。",
    );
  });

  it("says there is no source before the first build, and reloads after a step finishes", async () => {
    const feed = createEventFeed();
    let response = create(ListSourcesResponseSchema, {});
    const transport = createFakeTransport({ cluster: { listSources: () => response }, watchEvents: feed.watchEvents });
    renderAt(routes, "/components/etcd/source", transport);
    await screen.findByText(/まだビルドしていない/);
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    response = followed(false);
    act(() => feed.push("cluster-progress", { step: "start", status: "succeeded" }));
    await screen.findByText("依存に従う");
  });
});
