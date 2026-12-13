import { act, cleanup, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../../api/ApiProvider";
import { createEventFeed, createFakeTransport } from "../../testing/fakeApi";
import { useCurrentPosition } from "./useCurrentPosition";

afterEach(cleanup);

function setup(idleMs: number) {
  const feed = createEventFeed();
  const transport = createFakeTransport({ watchEvents: feed.watchEvents });
  const wrapper = ({ children }: { children: ReactNode }) => (
    <ApiProvider transport={transport}>{children}</ApiProvider>
  );
  const hook = renderHook(() => useCurrentPosition(idleMs), { wrapper });
  return { feed, hook };
}

describe("useCurrentPosition", () => {
  it("follows current-position events and clears the highlight after the idle time", async () => {
    const { feed, hook } = setup(80);
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    act(() => feed.push("current-position", { traceId: "t1", component: "kube-apiserver" }));
    await vi.waitFor(() => expect(hook.result.current.current?.component).toBe("kube-apiserver"));
    act(() => feed.push("current-position", { traceId: "t1", component: "etcd" }));
    await vi.waitFor(() => expect(hook.result.current.previous).toBe("kube-apiserver"));
    await vi.waitFor(() => expect(hook.result.current).toEqual({ traceId: "t1", retired: [] }), { timeout: 1000 });
  });

  it("keeps the highlight while positions keep coming within the idle time", async () => {
    const { feed, hook } = setup(300);
    await vi.waitFor(() => expect(feed.opened).toBe(1));
    // 4回で待ちの長さを超えるが、位置が届くたびに待ち直すので消えない。
    for (const component of ["kube-scheduler", "kube-apiserver", "etcd", "kube-apiserver"]) {
      act(() => feed.push("current-position", { traceId: "t1", component }));
      await vi.waitFor(() => expect(hook.result.current.current?.component).toBe(component));
      await act(() => new Promise((r) => setTimeout(r, 120)));
      expect(hook.result.current.current?.component).toBe(component);
    }
  });
});
