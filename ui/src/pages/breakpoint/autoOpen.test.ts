import { describe, expect, it } from "vitest";
import { advanceAutoOpen, dismissStops, initialAutoOpen, type AutoOpenState, type ReadingNow } from "./autoOpen";

const reading = (stops: string[] | undefined, now: Partial<ReadingNow> = {}): ReadingNow => ({
  stops,
  showing: false,
  typing: false,
  ...now,
});
/** 読む画面を開いて、止まっているものがないことを読み終えた状態。 */
const ready = advanceAutoOpen(initialAutoOpen, reading([]));
/** 開き終えた（コードを出した）。 */
const settled = (state: AutoOpenState): AutoOpenState => ({ ...state, opening: undefined });

describe("advanceAutoOpen", () => {
  it("does not open the stops from before the page was opened", () => {
    expect(advanceAutoOpen(initialAutoOpen, reading(undefined))).toBe(initialAutoOpen);
    const state = advanceAutoOpen(initialAutoOpen, reading(["a"]));
    expect(state.opening).toBeUndefined();
    expect(advanceAutoOpen(state, reading(["a", "b"])).opening?.stop).toBe("b");
  });

  it("opens every new stop of a component that stops again and again", () => {
    const first = advanceAutoOpen(ready, reading(["a1"]));
    expect(first.opening?.stop).toBe("a1");
    const resumed = advanceAutoOpen(settled(first), reading([]));
    expect(resumed.opening).toBeUndefined();
    expect(advanceAutoOpen(resumed, reading(["a2"])).opening?.stop).toBe("a2");
  });

  it("opens the stops of several components one at a time, in the order they stopped", () => {
    const first = advanceAutoOpen(ready, reading(["a", "b"]));
    expect(first.opening?.stop).toBe("a");
    const showing = advanceAutoOpen(settled(first), reading(["a", "b"], { showing: true }));
    expect(showing.opening).toBeUndefined();
    // a が動き出したので、待っていた b を開く。
    expect(advanceAutoOpen(showing, reading(["b"])).opening?.stop).toBe("b");
  });

  it("does not open a stop while something may be typed, nor after that ends", () => {
    const edited = advanceAutoOpen(ready, reading(["a"], { typing: true }));
    expect(edited.opening).toBeUndefined();
    expect(advanceAutoOpen(edited, reading(["a"])).opening).toBeUndefined();
  });

  it("gives up opening when the typing starts before the stack is read, unless the button was pressed", () => {
    const first = advanceAutoOpen(ready, reading(["a"]));
    expect(advanceAutoOpen(first, reading(["a"], { typing: true })).opening).toBeUndefined();
    const asked: AutoOpenState = { ...first, opening: { stop: "a", asked: true } };
    expect(advanceAutoOpen(asked, reading(["a"], { typing: true }))).toBe(asked);
  });

  it("gives up opening a stop that ended before its stack was read", () => {
    const first = advanceAutoOpen(ready, reading(["a"]));
    expect(advanceAutoOpen(first, reading([])).opening).toBeUndefined();
  });

  it("returns the same state when nothing changes", () => {
    const first = advanceAutoOpen(ready, reading(["a"]));
    expect(advanceAutoOpen(first, reading(["a"]))).toBe(first);
  });
});

describe("dismissStops", () => {
  it("keeps the current stops closed, and opens only what stops after it", () => {
    const waiting = settled(advanceAutoOpen(ready, reading(["a", "b"])));
    const closed = dismissStops(waiting, ["a", "b"]);
    expect(advanceAutoOpen(closed, reading(["a", "b"])).opening).toBeUndefined();
    expect(advanceAutoOpen(closed, reading(["a", "b", "c"])).opening?.stop).toBe("c");
  });
});
