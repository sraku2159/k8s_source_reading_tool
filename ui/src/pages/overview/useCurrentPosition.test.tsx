import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { act, cleanup, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import { createEventFeed, createFakeTransport } from "../../testing/fakeApi";
import type { PacingOptions } from "./pacing";
import { isStale, useCurrentPosition } from "./useCurrentPosition";

afterEach(cleanup);

function setup(pacing: Partial<PacingOptions>) {
  const feed = createEventFeed();
  const transport = createFakeTransport({ watchEvents: feed.watchEvents });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <ApiProvider transport={transport}>{children}</ApiProvider>
  );
  const hook = renderHook(() => useCurrentPosition(pacing), { wrapper });
  return { feed, hook };
}

const sleep = (ms: number) => act(() => new Promise((r) => setTimeout(r, ms)));

describe("useCurrentPosition", () => {
  it("follows current-position events and clears the highlight after the idle time", async () => {
    const { feed, hook } = setup({ idleMs: 80, dwellMs: 10 });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }));
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("kube-apiserver"));
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd" }));
    await vi.waitFor(() => expect(hook.result.current.position.previous).toBe("kube-apiserver"));
    await vi.waitFor(() => expect(hook.result.current.position).toEqual({ traceId: "t1", retired: [] }), {
      timeout: 1000,
    });
  });

  it("keeps the highlight when events were dropped, and does not link the next position to it", async () => {
    const { feed, hook } = setup({ idleMs: 5000, dwellMs: 10 });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd" }));
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("etcd"));
    act(() => feed.drop(1n, 9n));
    await sleep(30);
    expect(hook.result.current.position.current?.component).toBe("etcd");
    expect(hook.result.current.pace).toEqual({ waiting: 0, skipped: 0 });
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }));
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("kube-apiserver"));
    expect(hook.result.current.position.previous).toBeUndefined();
  });

  it("keeps the highlight while positions keep coming within the idle time", async () => {
    const { feed, hook } = setup({ idleMs: 300, dwellMs: 10 });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    // 4回で待ちの長さを超えるが、位置が届くたびに待ち直すので消えない。
    for (const component of ["kube-scheduler", "kube-apiserver", "etcd", "kube-apiserver"]) {
      act(() => feed.push("current-position", { traceId: "t1", component }));
      await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe(component));
      await sleep(120);
      expect(hook.result.current.position.current?.component).toBe(component);
    }
  });

  it("shows positions that arrive together one at a time, each for the dwell time", async () => {
    const { feed, hook } = setup({ idleMs: 5000, dwellMs: 150 });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => {
      for (const component of ["kube-apiserver", "etcd", "kube-controller-manager"]) {
        feed.push("current-position", { traceId: "t1", component });
      }
    });
    await vi.waitFor(() => expect(hook.result.current.pace.waiting).toBe(2));
    expect(hook.result.current.position.current?.component).toBe("kube-apiserver");
    await sleep(60);
    expect(hook.result.current.position.current?.component).toBe("kube-apiserver");
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("etcd"));
    expect(hook.result.current.pace.waiting).toBe(1);
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("kube-controller-manager"));
    expect(hook.result.current.position.previous).toBe("etcd");
    expect(hook.result.current.pace.waiting).toBe(0);
  });

  it("ignores positions older than the idle time, such as those resent when the page loads", async () => {
    const { feed, hook } = setup({ idleMs: 1000, dwellMs: 10 });
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "old", component: "etcd" }, new Date(Date.now() - 60_000)));
    await sleep(30);
    expect(hook.result.current.position.current).toBeUndefined();
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }, new Date()));
    await vi.waitFor(() => expect(hook.result.current.position.current?.component).toBe("kube-apiserver"));
    expect(hook.result.current.position.retired).toEqual([]);
  });
});

describe("isStale", () => {
  const now = Date.parse("2026-12-21T10:00:00Z");
  const at = (iso: string) => timestampFromDate(new Date(iso));

  it.each([
    { name: "an event without a time", time: undefined, want: false },
    { name: "an event within the limit", time: at("2026-12-21T09:59:55Z"), want: false },
    { name: "an event at the limit", time: at("2026-12-21T09:59:50Z"), want: false },
    { name: "an event older than the limit", time: at("2026-12-21T09:59:49Z"), want: true },
  ])("$name", ({ time, want }) => {
    expect(isStale(time, now, 10_000)).toBe(want);
  });
});
