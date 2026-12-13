import { describe, expect, it, vi } from "vitest";
import type { UIEvent } from "../gen/ui/v1/ui_pb";
import { createEventFeed, createFakeTransport } from "../testing/fakeApi";
import { createEventClient } from "./client";
import { createEventHub } from "./eventHub";

/** cond が真になるまで待つ。 */
async function until(cond: () => boolean) {
  await vi.waitFor(() => expect(cond()).toBe(true));
}

function setup(onError?: (e: Error, ev: UIEvent) => void) {
  const feed = createEventFeed();
  const client = createEventClient(createFakeTransport({ watchEvents: feed.watchEvents }));
  const hub = createEventHub(client, { onError });
  const controller = new AbortController();
  const running = hub.run(controller.signal);
  return { feed, hub, controller, running };
}

describe("createEventHub", () => {
  it("delivers each kind only to its subscribers, decoded", async () => {
    const { feed, hub, controller, running } = setup();
    const states: string[] = [];
    const steps: string[] = [];
    hub.subscribe("component-state", (d) => states.push(`${d.component}:${d.state}`));
    hub.subscribe("cluster-progress", (d) => steps.push(d.step));
    await until(() => feed.opened === 1);
    feed.push("component-state", { component: "etcd", state: "building" });
    feed.push("cluster-progress", { step: "build" });
    feed.pushRaw("log", '{"line":"x"}');
    await until(() => states.length === 1 && steps.length === 1);
    expect(states).toEqual(["etcd:building"]);
    expect(steps).toEqual(["build"]);
    controller.abort();
    await running;
  });

  it("stops delivering after unsubscribe", async () => {
    const { feed, hub, controller, running } = setup();
    const got: string[] = [];
    const off = hub.subscribe("component-state", (d) => got.push(d.state));
    await until(() => feed.opened === 1);
    feed.push("component-state", { state: "running" });
    await until(() => got.length === 1);
    off();
    feed.push("component-state", { state: "failed" });
    feed.push("cluster-progress", { step: "after" });
    const seen: string[] = [];
    hub.subscribe("cluster-progress", (d) => seen.push(d.step));
    feed.push("cluster-progress", { step: "marker" });
    await until(() => seen.includes("marker"));
    expect(got).toEqual(["running"]);
    controller.abort();
    await running;
  });

  it("reports broken data and throwing subscribers without stopping the stream", async () => {
    const errors: string[] = [];
    const { feed, hub, controller, running } = setup((e, ev) => errors.push(`${ev.kind}:${e.message}`));
    const got: string[] = [];
    hub.subscribe("component-state", (d) => {
      if (d.state === "boom") {
        throw new Error("boom");
      }
      got.push(d.state);
    });
    await until(() => feed.opened === 1);
    feed.pushRaw("component-state", "{broken");
    feed.push("component-state", { state: "boom" });
    feed.push("component-state", { state: "running" });
    await until(() => got.length === 1);
    expect(got).toEqual(["running"]);
    expect(errors).toHaveLength(2);
    expect(errors[1]).toBe("component-state:boom");
    controller.abort();
    await running;
  });

  it("tells dropped subscribers that events were lost", async () => {
    const { feed, hub, controller, running } = setup();
    const dropped: bigint[] = [];
    hub.onDropped((d) => dropped.push(d.oldest));
    await until(() => feed.opened === 1);
    feed.drop(3n, 10n);
    await until(() => dropped.length === 1);
    expect(dropped).toEqual([10n]);
    controller.abort();
    await running;
  });

  it("waits for the previous run to end so that only one stream is open", async () => {
    const { feed, hub, controller, running } = setup();
    await until(() => feed.opened === 1);
    const second = new AbortController();
    const next = hub.run(second.signal);
    controller.abort();
    await running;
    await until(() => feed.opened === 1);
    const got: string[] = [];
    hub.subscribe("component-state", (d) => got.push(d.state));
    feed.push("component-state", { state: "running" });
    await until(() => got.length === 1);
    expect(feed.opened).toBe(1);
    second.abort();
    await next;
  });

  it("does not open a stream when aborted before its turn", async () => {
    const { feed, hub, controller, running } = setup();
    await until(() => feed.opened === 1);
    const second = new AbortController();
    const next = hub.run(second.signal);
    second.abort();
    controller.abort();
    await running;
    await next;
    expect(feed.opened).toBe(0);
  });
});
