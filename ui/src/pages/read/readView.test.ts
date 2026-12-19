import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { neighborAccesses, neighborSteps, parseFrameIndex, parseSidePanel, readUrl } from "./readView";

describe("parseSidePanel", () => {
  it.each([
    ["variables", "variables"],
    ["values", "variables"],
    ["steps", "steps"],
    ["definition", "definition"],
    [null, "variables"],
    ["", "variables"],
    ["unknown", "variables"],
    ["toString", "variables"],
  ] as const)("reads %s as %s", (value, want) => {
    expect(parseSidePanel(value)).toBe(want);
  });
});

describe("readUrl", () => {
  it("builds the URL of the read page with the panel in the query", () => {
    expect(readUrl("t1", "s2")).toBe("/traces/t1/read/s2");
    expect(readUrl("t 1", "s/2", "steps")).toBe("/traces/t%201/read/s%2F2?panel=steps");
    expect(readUrl("t1", "s2", "variables")).toBe("/traces/t1/read/s2?panel=variables");
    expect(readUrl("t1", "s2", "steps", true)).toBe("/traces/t1/read/s2?panel=steps&unrelated=show");
    expect(readUrl("t1", "s2", undefined, true)).toBe("/traces/t1/read/s2?unrelated=show");
  });
});

describe("neighborSteps", () => {
  const trace = create(TraceSchema, {
    steps: [
      { id: "s1", component: "kube-apiserver" },
      { id: "s2", component: "etcd" },
      { id: "s3", component: "kube-controller-manager" },
    ],
  });
  const ids = (n: ReturnType<typeof neighborSteps>) => [n.previous?.id, n.previous?.order, n.next?.id, n.next?.order];

  it("returns the previous and next steps in recorded order", () => {
    expect(ids(neighborSteps(trace, "s2"))).toEqual(["s1", 1, "s3", 3]);
  });

  it("leaves out the side past the ends and steps not in the trace", () => {
    expect(ids(neighborSteps(trace, "s1"))).toEqual([undefined, undefined, "s2", 2]);
    expect(ids(neighborSteps(trace, "s3"))).toEqual(["s2", 2, undefined, undefined]);
    expect(neighborSteps(trace, "nope")).toEqual({});
  });
});

describe("parseFrameIndex", () => {
  it.each([
    ["1", 3, 1],
    ["2", 3, 2],
    ["9", 3, 2],
    [null, 3, 0],
    ["-1", 3, 0],
    ["1.5", 3, 0],
    ["abc", 3, 0],
    ["", 3, 0],
    ["1", 0, 0],
  ] as const)("reads %s with %i frames as %i", (value, depth, want) => {
    expect(parseFrameIndex(value, depth)).toBe(want);
  });
});

describe("neighborAccesses", () => {
  const trace = create(TraceSchema, {
    steps: [
      { id: "s1", time: { seconds: 10n } },
      { id: "s2", time: { seconds: 20n } },
      { id: "s3", time: { seconds: 30n } },
    ],
    accesses: [
      { id: "n0", time: { seconds: 5n } },
      { id: "n1", time: { seconds: 15n } },
      { id: "n2", time: { seconds: 20n } },
      { id: "n3", time: { seconds: 35n } },
      { id: "n4" },
    ],
  });
  const ids = (accesses: { id: string }[]) => accesses.map((a) => a.id);

  it("puts each access between the two steps around its time, as on the trace page", () => {
    const s2 = neighborAccesses(trace, "s2");
    expect(ids(s2.before)).toEqual(["n1"]);
    expect(ids(s2.after)).toEqual(["n2"]);
  });

  it("gives the first step everything before it and the last step everything after it", () => {
    expect(ids(neighborAccesses(trace, "s1").before)).toEqual(["n0"]);
    expect(ids(neighborAccesses(trace, "s3").after)).toEqual(["n3", "n4"]);
  });

  it("returns nothing for a step not in the trace", () => {
    expect(neighborAccesses(trace, "nope")).toEqual({ before: [], after: [] });
  });
});

describe("neighbors with the unrelated filter", () => {
  // 関係するステップ（s1、s3）はどれもアクセスより前で、そのあいだと後に関係しないステップ（s2、s4）がある
  // （Mac の確かめで、関係するステップの前後にアクセスが出なかった形）。
  const trace = create(TraceSchema, {
    steps: [
      { id: "s1", time: { seconds: 10n } },
      { id: "s2", time: { seconds: 20n } },
      { id: "s3", time: { seconds: 30n } },
      { id: "s4", time: { seconds: 50n } },
    ],
    accesses: [
      { id: "n1", time: { seconds: 40n } },
      { id: "n2", time: { seconds: 45n } },
    ],
    result: { unrelated: ["s2", "s4", "n2"] },
  });
  const ids = (accesses: { id: string }[]) => accesses.map((a) => a.id);

  it("skips the unrelated steps by default, keeping the numbers of all steps", () => {
    const { previous, next } = neighborSteps(trace, "s3");
    expect([previous?.id, previous?.order, next?.id]).toEqual(["s1", 1, undefined]);
    expect(neighborSteps(trace, "s3", true).next?.id).toBe("s4");
  });

  it("puts the related accesses after the last related step, as on the trace page", () => {
    expect(ids(neighborAccesses(trace, "s3").after)).toEqual(["n1"]);
    expect(ids(neighborAccesses(trace, "s3", true).after)).toEqual(["n1", "n2"]);
  });

  it("still gives an opened unrelated step its neighbors", () => {
    const { previous, next } = neighborSteps(trace, "s2");
    expect([previous?.id, next?.id]).toEqual(["s1", "s3"]);
  });
});
