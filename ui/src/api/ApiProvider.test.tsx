import { act, cleanup, render, screen } from "@testing-library/react";
import { StrictMode, useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createEventFeed, createFakeTransport } from "../testing/fakeApi";
import { ApiProvider, useApi, useDropped, useEvents } from "./ApiProvider";

function StateView({ name }: { name: string }) {
  const [state, setState] = useState("unknown");
  useEvents("component-state", (d) => {
    if (d.component === name) {
      setState(d.state);
    }
  });
  return <p>{`${name}: ${state}`}</p>;
}

function DroppedView() {
  const [count, setCount] = useState(0);
  useDropped(() => setCount((c) => c + 1));
  return <p>{`dropped: ${count}`}</p>;
}

describe("ApiProvider", () => {
  afterEach(cleanup);

  it("opens one stream for the whole tree and delivers events to every subscriber", async () => {
    const feed = createEventFeed();
    const transport = createFakeTransport({ watchEvents: feed.watchEvents });
    render(
      <StrictMode>
        <ApiProvider transport={transport}>
          <StateView name="etcd" />
          <StateView name="kube-apiserver" />
          <DroppedView />
        </ApiProvider>
      </StrictMode>,
    );
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => {
      feed.push("component-state", { component: "etcd", state: "running" });
      feed.push("component-state", { component: "kube-apiserver", state: "building" });
      feed.drop(1n, 5n);
    });
    await screen.findByText("etcd: running");
    await screen.findByText("kube-apiserver: building");
    await screen.findByText("dropped: 1");
    expect(feed.opened).toBe(1);
  });

  it("closes the stream when unmounted", async () => {
    const feed = createEventFeed();
    const view = render(
      <ApiProvider transport={createFakeTransport({ watchEvents: feed.watchEvents })}>
        <p>x</p>
      </ApiProvider>,
    );
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    view.unmount();
    await vi.waitFor(() => expect(feed.opened).toBe(0));
  });

  it("gives pages the cluster client of the transport", async () => {
    const transport = createFakeTransport({ cluster: { getStatus: () => ({ components: [{ component: "etcd" }] }) } });
    function Status() {
      const { cluster } = useApi();
      const [names, setNames] = useState<string[]>([]);
      return (
        <button
          onClick={() => void cluster.getStatus({}).then((r) => setNames(r.components.map((c) => c.component)))}
        >{`names: ${names.join(",")}`}</button>
      );
    }
    render(
      <ApiProvider transport={transport}>
        <Status />
      </ApiProvider>,
    );
    act(() => screen.getByRole("button").click());
    await screen.findByText("names: etcd");
  });

  it("throws when used outside ApiProvider", () => {
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    function Bare() {
      useApi();
      return null;
    }
    expect(() => render(<Bare />)).toThrow(/inside <ApiProvider>/);
    spy.mockRestore();
  });
});
