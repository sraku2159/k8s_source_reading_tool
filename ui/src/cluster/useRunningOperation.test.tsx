import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiProvider } from "../api/ApiProvider";
import { createFakeTransport } from "../testing/fakeApi";
import { operationLabel, useRunningOperation } from "./useRunningOperation";

beforeEach(() => vi.useFakeTimers({ shouldAdvanceTime: true }));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function Shown() {
  return <output>{useRunningOperation().operation || "なし"}</output>;
}

const shown = () => screen.getByRole("status").textContent;

describe("useRunningOperation", () => {
  it("reads again until the operation ends, without an event", async () => {
    let operation = "rebuild";
    const getStatus = vi.fn(() => ({ operation }));
    render(
      <ApiProvider transport={createFakeTransport({ cluster: { getStatus } })}>
        <Shown />
      </ApiProvider>,
    );
    await vi.waitFor(() => expect(shown()).toBe("rebuild"));
    operation = "";
    act(() => vi.advanceTimersByTime(1000));
    await vi.waitFor(() => expect(shown()).toBe("なし"));
    const reads = getStatus.mock.calls.length;
    act(() => vi.advanceTimersByTime(5000));
    expect(getStatus).toHaveBeenCalledTimes(reads);
  });

  it("keeps the operation while the status cannot be read, and reads again until it ends", async () => {
    let fail = false;
    let operation = "start";
    const getStatus = vi.fn(() => {
      if (fail) {
        throw new Error("down");
      }
      return { operation };
    });
    render(
      <ApiProvider transport={createFakeTransport({ cluster: { getStatus } })}>
        <Shown />
      </ApiProvider>,
    );
    await vi.waitFor(() => expect(shown()).toBe("start"));
    fail = true;
    const reads = getStatus.mock.calls.length;
    act(() => vi.advanceTimersByTime(1000));
    await vi.waitFor(() => expect(getStatus.mock.calls.length).toBeGreaterThan(reads));
    expect(shown()).toBe("start");
    fail = false;
    operation = "";
    act(() => vi.advanceTimersByTime(2000));
    await vi.waitFor(() => expect(shown()).toBe("なし"));
  });
});

describe("operationLabel", () => {
  it("names the operations and keeps unknown ones as they are", () => {
    expect(["start", "stop", "reset-data", "rebuild", "restart", "next"].map(operationLabel)).toEqual([
      "クラスタの起動",
      "クラスタの停止",
      "データの初期化",
      "コンポーネントのビルドし直し",
      "リーダーを失ったコンポーネントの起動し直し",
      "next",
    ]);
  });
});
