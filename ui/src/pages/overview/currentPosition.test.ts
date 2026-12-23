import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { CurrentPositionSchema } from "../../gen/ui/v1/ui_pb";
import {
  initialPositionState,
  reducePosition,
  retiredLimit,
  type PositionAction,
  type PositionState,
} from "./currentPosition";

const at = (traceId: string, component: string, fn = ""): PositionAction => ({
  type: "position",
  position: create(CurrentPositionSchema, {
    traceId,
    component,
    frame: fn === "" ? undefined : { function: fn },
  } satisfies MessageInitShape<typeof CurrentPositionSchema>),
});

const run = (actions: PositionAction[], from: PositionState = initialPositionState) =>
  actions.reduce(reducePosition, from);

describe("reducePosition", () => {
  const cases: { name: string; actions: PositionAction[]; want: PositionState }[] = [
    {
      name: "highlights the first position with its function",
      actions: [at("t1", "kube-apiserver", "handler.Create")],
      want: { traceId: "t1", current: { component: "kube-apiserver", function: "handler.Create" }, retired: [] },
    },
    {
      name: "keeps the component it came from when moving to another component",
      actions: [at("t1", "kube-apiserver", "a"), at("t1", "etcd", "b")],
      want: { traceId: "t1", current: { component: "etcd", function: "b" }, previous: "kube-apiserver", retired: [] },
    },
    {
      name: "keeps the previous component while staying in the same component",
      actions: [at("t1", "kube-apiserver"), at("t1", "etcd", "b"), at("t1", "etcd", "c")],
      want: { traceId: "t1", current: { component: "etcd", function: "c" }, previous: "kube-apiserver", retired: [] },
    },
    {
      name: "switches to a new trace without linking it to the old one",
      actions: [at("t1", "kube-apiserver"), at("t1", "etcd"), at("t2", "kube-scheduler")],
      want: { traceId: "t2", current: { component: "kube-scheduler", function: "" }, retired: ["t1"] },
    },
    {
      name: "ignores positions of traces it stopped following",
      actions: [at("t1", "kube-apiserver"), at("t2", "kube-scheduler"), at("t1", "etcd")],
      want: { traceId: "t2", current: { component: "kube-scheduler", function: "" }, retired: ["t1"] },
    },
    {
      name: "ignores positions without a component",
      actions: [at("t1", "kube-apiserver"), at("t1", "")],
      want: { traceId: "t1", current: { component: "kube-apiserver", function: "" }, retired: [] },
    },
    {
      name: "clears the highlight when idle, and highlights again when the same trace goes on",
      actions: [at("t1", "kube-apiserver"), at("t1", "etcd"), { type: "idle" }],
      want: { traceId: "t1", retired: [] },
    },
    {
      name: "starts without a previous component after an idle clear",
      actions: [at("t1", "kube-apiserver"), { type: "idle" }, at("t1", "etcd")],
      want: { traceId: "t1", current: { component: "etcd", function: "" }, retired: [] },
    },
    {
      name: "starts without a previous component after events were dropped",
      actions: [at("t1", "etcd"), { type: "dropped" }, at("t1", "kube-apiserver")],
      want: { traceId: "t1", current: { component: "kube-apiserver", function: "" }, retired: [] },
    },
    {
      name: "forgets the previous component when the same component comes after events were dropped",
      actions: [at("t1", "kube-apiserver"), at("t1", "etcd"), { type: "dropped" }, at("t1", "etcd")],
      want: { traceId: "t1", current: { component: "etcd", function: "" }, retired: [] },
    },
    {
      name: "links the positions again from the second one after events were dropped",
      actions: [at("t1", "etcd"), { type: "dropped" }, at("t1", "kube-apiserver"), at("t1", "etcd")],
      want: { traceId: "t1", current: { component: "etcd", function: "" }, previous: "kube-apiserver", retired: [] },
    },
    {
      name: "waits for a position of the followed trace after events were dropped",
      actions: [at("t1", "etcd"), at("t2", "etcd"), { type: "dropped" }, at("t1", "etcd"), at("t2", "kube-apiserver")],
      want: { traceId: "t2", current: { component: "kube-apiserver", function: "" }, retired: ["t1"] },
    },
  ];
  for (const c of cases) {
    it(c.name, () => {
      expect(run(c.actions)).toEqual(c.want);
    });
  }

  it("returns the same state when nothing changes", () => {
    const state = run([at("t1", "kube-apiserver"), at("t2", "etcd")]);
    expect(reducePosition(state, at("t1", "etcd"))).toBe(state);
    expect(reducePosition(initialPositionState, { type: "idle" })).toBe(initialPositionState);
    expect(reducePosition(initialPositionState, { type: "dropped" })).toBe(initialPositionState);
  });

  it("forgets the oldest retired traces beyond the limit", () => {
    const actions = Array.from({ length: retiredLimit + 2 }, (_, i) => at(`t${i}`, "etcd"));
    const state = run(actions);
    expect(state.retired).toHaveLength(retiredLimit);
    expect(state.retired[0]).toBe(`t${retiredLimit}`);
    expect(state.retired).not.toContain("t0");
  });
});
