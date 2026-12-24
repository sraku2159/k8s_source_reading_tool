import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { firstStepOf, makeStepRange, stepsInRange, type RangeSteps } from "./stepRange";

const traceOf = (ids: string[], unrelated: string[] = []) =>
  create(TraceSchema, { id: "t1", steps: ids.map((id) => ({ id })), result: { unrelated } });
const saved = (from: string, to: string, stepIds: string[] = []): RangeSteps => ({ from, to, stepIds });

// 8回目の Mac での確認のトレースを短くしたもの。s13（parseEvent）は、先に届いたが、etcd への書き込み（s14〜s17）から始まった。
const flow = traceOf(["s12", "s14", "s15", "s25", "s16", "s17", "s18", "s13", "s19"], ["s14"]);

const idsIn = (trace: typeof flow, range: RangeSteps) => stepsInRange(trace, range).map((s) => s.id);

describe("stepsInRange", () => {
  it("reads a range saved with only its ends in the order the steps were recorded", () => {
    expect(idsIn(flow, saved("s13", "s18"))).toEqual(["s14", "s15", "s16", "s17", "s18", "s13"]);
    expect(idsIn(flow, saved("s12", "s12"))).toEqual(["s12"]);
  });

  it("reads a range whose ends are in the reverse order of recording in the order of the trace", () => {
    expect(idsIn(flow, saved("s17", "s13"))).toEqual(["s17", "s18", "s13"]);
  });

  it("reads the ends in the order of the trace when the IDs have no number", () => {
    const named = traceOf(["a", "b", "c", "d"]);
    expect(idsIn(named, saved("b", "c"))).toEqual(["b", "c"]);
    expect(idsIn(named, saved("c", "b"))).toEqual(["b", "c"]);
  });

  it("is empty when an end of a range saved with only its ends is not in the trace", () => {
    expect(idsIn(flow, saved("gone", "s18"))).toEqual([]);
    expect(idsIn(flow, saved("s13", "gone"))).toEqual([]);
  });

  it("keeps the saved steps however the trace is ordered later", () => {
    const { from, to, stepIds } = makeStepRange(flow, "s15", "s17");
    expect([from, to, stepIds]).toEqual(["s15", "s17", ["s15", "s25", "s16", "s17"]]);
    const reordered = traceOf(["s12", "s13", "s14", "s15", "s16", "s17", "s18", "s19", "s25"]);
    expect(idsIn(reordered, { from, to, stepIds })).toEqual(["s15", "s16", "s17", "s25"]);
  });

  it("leaves out the saved steps the trace no longer has", () => {
    expect(idsIn(flow, saved("gone", "s18", ["gone", "s17", "s18"]))).toEqual(["s17", "s18"]);
  });
});

describe("firstStepOf", () => {
  it("starts at the first related step in the order of the trace", () => {
    expect(firstStepOf(flow, saved("s13", "s18"))).toBe("s15");
  });

  it("falls back to the start of the range", () => {
    expect(firstStepOf(flow, saved("gone", "s18"))).toBe("gone");
    expect(firstStepOf(flow, saved("s14", "s14"))).toBe("s14");
  });
});
