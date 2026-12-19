import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { neighborSteps, parseFrameIndex, parseSidePanel, readUrl } from "./readView";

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
