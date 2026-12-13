import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSummarySchema } from "../../gen/ui/v1/ui_pb";
import { compareIds, comparePair, toggleSelection, traceCompareUrl } from "./compareSelection";

describe("traceCompareUrl and compareIds", () => {
  it("puts the two IDs in the URL and reads them back", () => {
    const url = traceCompareUrl("t 1/x", "t&2");
    expect(url).toBe("/traces/compare?a=t+1%2Fx&b=t%262");
    expect(compareIds(new URLSearchParams(url.split("?")[1]))).toEqual({ a: "t 1/x", b: "t&2" });
  });

  it.each(["", "a=t1", "b=t2", "a=&b=t2"])("returns undefined without both IDs (%s)", (search) => {
    expect(compareIds(new URLSearchParams(search))).toBeUndefined();
  });
});

describe("toggleSelection", () => {
  it.each([
    [[], "t1", ["t1"]],
    [["t1"], "t2", ["t1", "t2"]],
    [["t1", "t2"], "t1", ["t2"]],
    // 2つ選んだあとは、外すまで足さない。
    [["t1", "t2"], "t3", ["t1", "t2"]],
  ])("toggles %j with %s into %j", (selected, id, want) => {
    expect(toggleSelection(selected, id)).toEqual(want);
  });

  it("does not change the given array", () => {
    const selected = Object.freeze(["t1"]);
    toggleSelection(selected, "t2");
    toggleSelection(selected, "t1");
    expect(selected).toEqual(["t1"]);
  });
});

describe("comparePair", () => {
  // 一覧の順（新しいものから）。
  const traces = ["new", "middle", "old"].map((id) => create(TraceSummarySchema, { id }));

  it("puts the earlier trace as a and the later one as b, whatever order they were chosen in", () => {
    expect(comparePair(["new", "old"], traces)).toEqual({ a: "old", b: "new" });
    expect(comparePair(["old", "middle"], traces)).toEqual({ a: "old", b: "middle" });
  });

  it.each([[[]], [["new"]]])("returns undefined unless two are chosen (%j)", (selected) => {
    expect(comparePair(selected, traces)).toBeUndefined();
  });
});
