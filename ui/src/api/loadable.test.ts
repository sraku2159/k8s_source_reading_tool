import { act, renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useAction, useFetched, useReloadable } from "./loadable";

const failure = (err: unknown) => ({ text: "失敗", detail: String(err) });

describe("useReloadable", () => {
  it("読めたら値を state と並べて出す", async () => {
    const fetch = vi.fn(() => Promise.resolve({ items: [1, 2] }));
    const { result } = renderHook(() => useReloadable(fetch, failure));
    expect(result.current.value).toEqual({ state: "loading" });
    await waitFor(() => expect(result.current.value).toEqual({ state: "loaded", items: [1, 2] }));
  });

  it("失敗したら failure の知らせを出す", async () => {
    const fetch = () => Promise.reject(new Error("x"));
    const { result } = renderHook(() => useReloadable(fetch, failure));
    await waitFor(() =>
      expect(result.current.value).toEqual({ state: "failed", failure: { text: "失敗", detail: "Error: x" } }),
    );
  });

  it("reload で読み直し、読み直すあいだは前の値を出したままにする", async () => {
    let n = 0;
    const fetch = vi.fn(() => Promise.resolve({ n: ++n }));
    const { result } = renderHook(() => useReloadable(fetch, failure));
    await waitFor(() => expect(result.current.value).toEqual({ state: "loaded", n: 1 }));
    act(() => result.current.reload());
    expect(result.current.value).toEqual({ state: "loaded", n: 1 });
    await waitFor(() => expect(result.current.value).toEqual({ state: "loaded", n: 2 }));
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("止めた読み込みの結果は捨てる", async () => {
    const resolvers: ((v: { n: number }) => void)[] = [];
    const fetch = vi.fn(() => new Promise<{ n: number }>((r) => resolvers.push(r)));
    const { result } = renderHook(() => useReloadable(fetch, failure));
    act(() => result.current.reload());
    await waitFor(() => expect(resolvers).toHaveLength(2));
    await act(async () => resolvers[1]({ n: 2 }));
    await act(async () => resolvers[0]({ n: 1 }));
    expect(result.current.value).toEqual({ state: "loaded", n: 2 });
  });
});

describe("useFetched", () => {
  it("key ごとに読み、key が変わったら読めるまで loading を返す", async () => {
    let n = 0;
    const fetch = vi.fn(() => Promise.resolve({ n: ++n }));
    const { result, rerender } = renderHook(({ k }) => useFetched(k, fetch, failure), { initialProps: { k: "a" } });
    await waitFor(() => expect(result.current).toEqual({ state: "loaded", n: 1 }));
    rerender({ k: "b" });
    expect(result.current).toEqual({ state: "loading" });
    await waitFor(() => expect(result.current).toEqual({ state: "loaded", n: 2 }));
  });

  it("failure が変わっても読み直さない", async () => {
    const fetch = vi.fn(() => Promise.resolve({ ok: true }));
    const { result, rerender } = renderHook(({ f }) => useFetched("a", fetch, f), { initialProps: { f: failure } });
    await waitFor(() => expect(result.current.state).toBe("loaded"));
    rerender({ f: (err: unknown) => ({ text: "別の文", detail: String(err) }) });
    await act(async () => {});
    expect(fetch).toHaveBeenCalledTimes(1);
  });
});

describe("useAction", () => {
  const describeAction = (action: string, err: unknown) => ({ text: action, detail: String(err) });

  it("成功したら値を返し、after を呼び、error は空のまま", async () => {
    const after = vi.fn();
    const { result } = renderHook(() => useAction(describeAction, after));
    let got: unknown;
    await act(async () => {
      got = await result.current.act("追加", () => Promise.resolve(7));
    });
    expect(got).toEqual({ ok: true, value: 7 });
    expect(after).toHaveBeenCalledTimes(1);
    expect(result.current.error).toBeUndefined();
  });

  it("失敗したら error に知らせを出し、after も呼ぶ。次の操作で文を消す", async () => {
    const after = vi.fn();
    const { result } = renderHook(() => useAction(describeAction, after));
    let got: unknown;
    await act(async () => {
      got = await result.current.act("削除", () => Promise.reject(new Error("y")));
    });
    expect(got).toEqual({ ok: false });
    expect(after).toHaveBeenCalledTimes(1);
    expect(result.current.error).toEqual({ text: "削除", detail: "Error: y" });
    await act(async () => {
      await result.current.act("追加", () => Promise.resolve(1));
    });
    expect(result.current.error).toBeUndefined();
  });
});
