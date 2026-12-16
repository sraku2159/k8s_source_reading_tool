import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { Operation, SubmittedObjectSchema } from "../../gen/trace/v1/trace_pb";
import { TraceSummarySchema } from "../../gen/ui/v1/ui_pb";
import { objectLabel, operationLabel, sortNewestFirst, traceListUrl } from "./traceList";

describe("sortNewestFirst", () => {
  it("puts the newest first, keeps the order of ties, and puts traces without a time last", () => {
    const at = (id: string, seconds?: bigint, nanos = 0) =>
      create(TraceSummarySchema, { id, startedAt: seconds === undefined ? undefined : { seconds, nanos } });
    const got = sortNewestFirst([at("old", 10n), at("none"), at("tie1", 20n), at("tie2", 20n), at("new", 20n, 5)]);
    expect(got.map((t) => t.id)).toEqual(["new", "tie1", "tie2", "old", "none"]);
  });
});

describe("objectLabel", () => {
  it("shows the apiVersion, kind and namespaced name", () => {
    const deploy = create(SubmittedObjectSchema, {
      gvk: { group: "apps", version: "v1", kind: "Deployment" },
      namespace: "default",
      name: "web",
    });
    expect(objectLabel(deploy)).toBe("apps/v1 Deployment default/web");
    const ns = create(SubmittedObjectSchema, { gvk: { group: "", version: "v1", kind: "Namespace" }, name: "dev" });
    expect(objectLabel(ns)).toBe("v1 Namespace dev");
  });
});

describe("operationLabel", () => {
  it("names the operations", () => {
    expect(operationLabel(Operation.CREATE)).toBe("作成");
    expect(operationLabel(Operation.DELETE)).toBe("削除");
    expect(operationLabel(Operation.PATCH)).toBe("patch");
    expect(operationLabel(Operation.APPLY)).toBe("apply");
    expect(operationLabel(undefined)).toBe("");
  });
});

describe("traceListUrl", () => {
  it("filters by the kind when given", () => {
    expect(traceListUrl("Deployment")).toBe("/traces?kind=Deployment");
    expect(traceListUrl()).toBe("/traces");
  });
});
