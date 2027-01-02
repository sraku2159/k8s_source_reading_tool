import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { TraceSummarySchema } from "../../gen/ui/v1/ui_pb";
import { filterTraces, selectedIds, toggleSelection, traceKinds } from "./traceSelection";

const trace = (id: string, kind: string, name: string) =>
  create(TraceSummarySchema, { id, object: { gvk: { version: "v1", kind }, namespace: "default", name } });
const traces = [
  trace("t4", "Deployment", "web"),
  trace("t3", "Pod", "web"),
  trace("t2", "Deployment", "api"),
  create(TraceSummarySchema, { id: "t1", object: { gvk: {} }, startup: ["etcd"] }),
];

describe("filterTraces", () => {
  it.each([
    [{ kind: "", name: "" }, ["t4", "t3", "t2", "t1"]],
    [{ kind: "Deployment", name: "" }, ["t4", "t2"]],
    [{ kind: "", name: " WEB " }, ["t4", "t3"]],
    [{ kind: "Deployment", name: "web" }, ["t4"]],
    [{ kind: "", name: "起動の記録" }, ["t1"]],
    [{ kind: "Service", name: "" }, []],
  ])("keeps what matches %j", (filter, want) => {
    expect(filterTraces(traces, filter).map((t) => t.id)).toEqual(want);
  });
});

describe("traceKinds", () => {
  it("lists the kinds once, with the selected one even when no trace has it", () => {
    expect(traceKinds(traces, "")).toEqual(["Deployment", "Pod"]);
    expect(traceKinds(traces, "Service")).toEqual(["Deployment", "Pod", "Service"]);
  });
});

describe("toggleSelection", () => {
  it.each([
    [[], "t1", ["t1"]],
    [["t1", "t2"], "t3", ["t1", "t2", "t3"]],
    [["t1", "t2"], "t1", ["t2"]],
  ])("toggles %j with %s into %j, without changing the given set", (ids, id, want) => {
    const selected = new Set(ids);
    expect([...toggleSelection(selected, id)]).toEqual(want);
    expect([...selected]).toEqual(ids);
  });
});

describe("selectedIds", () => {
  it("returns the selected ones in the order of the list, without those that are gone", () => {
    expect(selectedIds(traces, new Set(["t1", "gone", "t4"]))).toEqual(["t4", "t1"]);
  });
});
