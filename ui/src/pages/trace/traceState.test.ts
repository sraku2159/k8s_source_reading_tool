import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { StepSchema, type Step } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import { appendSteps, initialTraceState, mergeSteps, repetitionsOf, traceReducer, type TraceState } from "./traceState";

const step = (id: string, component = "kube-apiserver", probe = "handler", lost = 0n): Step =>
  create(StepSchema, { id, component, probe, lost });

const ids = (steps: readonly Step[]) => steps.map((s) => s.id);

describe("mergeSteps", () => {
  it("appends only the steps whose ID is new, in the order they came", () => {
    const got = mergeSteps([step("a"), step("b")], [step("b"), step("c"), step("c"), step("d")]);
    expect(ids(got)).toEqual(["a", "b", "c", "d"]);
  });

  it("does not change its arguments", () => {
    const steps = [step("a")];
    mergeSteps(steps, [step("b")]);
    expect(ids(steps)).toEqual(["a"]);
  });
});

describe("repetitionsOf", () => {
  it("groups the steps at the same component and probe, in the order of the first step", () => {
    const got = repetitionsOf([
      step("a", "etcd", "put"),
      step("b", "kube-controller-manager", "sync"),
      step("c", "etcd", "put"),
      step("d", "kube-controller-manager", "sync"),
      step("e", "kube-controller-manager", "sync"),
      step("f", "kube-scheduler", "sync"),
    ]);
    expect(got.map((r) => [r.component, r.probe, r.steps])).toEqual([
      ["etcd", "put", ["a", "c"]],
      ["kube-controller-manager", "sync", ["b", "d", "e"]],
    ]);
  });

  it("does not count the steps of dropped events", () => {
    expect(repetitionsOf([step("a", "etcd", "", 2n), step("b", "etcd", "", 3n)])).toEqual([]);
  });
});

describe("appendSteps", () => {
  it("returns the same trace when nothing is new", () => {
    const trace = create(TraceSchema, { id: "t", steps: [step("a")] });
    expect(appendSteps(trace, [step("a")])).toBe(trace);
  });

  it("recounts the repetitions with the added steps", () => {
    const trace = create(TraceSchema, { id: "t", steps: [step("a", "kcm", "sync")] });
    const got = appendSteps(trace, [step("b", "kcm", "sync")]);
    expect(ids(got.steps)).toEqual(["a", "b"]);
    expect(got.repetitions.map((r) => r.steps)).toEqual([["a", "b"]]);
  });
});

describe("traceReducer", () => {
  const trace = (...steps: Step[]) => create(TraceSchema, { id: "t", steps });
  const loadedIds = (state: TraceState) => (state.state === "loaded" ? ids(state.trace.steps) : state.state);

  it("keeps the steps that came before GetTrace answered, and merges them without duplicates", () => {
    let state = traceReducer(initialTraceState, { type: "stepAdded", step: step("b") });
    state = traceReducer(state, { type: "stepAdded", step: step("c") });
    state = traceReducer(state, { type: "fetched", trace: trace(step("a"), step("b")) });
    expect(loadedIds(state)).toEqual(["a", "b", "c"]);
  });

  it("adds steps after GetTrace answered, once each", () => {
    let state = traceReducer(initialTraceState, { type: "fetched", trace: trace(step("a")) });
    state = traceReducer(state, { type: "stepAdded", step: step("b") });
    const same = traceReducer(state, { type: "stepAdded", step: step("b") });
    expect(same).toBe(state);
    expect(loadedIds(state)).toEqual(["a", "b"]);
  });

  it("takes a fetched trace as the base and keeps steps it does not have yet", () => {
    let state = traceReducer(initialTraceState, { type: "fetched", trace: trace(step("a")) });
    state = traceReducer(state, { type: "stepAdded", step: step("c") });
    state = traceReducer(state, { type: "fetched", trace: trace(step("a"), step("b")) });
    expect(loadedIds(state)).toEqual(["a", "b", "c"]);
  });

  it("fails on the first fetch, but keeps the trace when a reload fails", () => {
    expect(traceReducer(initialTraceState, { type: "fetchFailed", message: "x" })).toEqual({
      state: "failed",
      message: "x",
    });
    const loaded = traceReducer(initialTraceState, { type: "fetched", trace: trace(step("a")) });
    const got = traceReducer(loaded, { type: "fetchFailed", message: "y" });
    expect(got.state === "loaded" && [ids(got.trace.steps), got.reloadError]).toEqual([["a"], "y"]);
  });
});
