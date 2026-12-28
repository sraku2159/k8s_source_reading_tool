import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { plainNotice } from "../../api/failure";
import { LossSchema, StepSchema, type Step } from "../../gen/trace/v1/trace_pb";
import { TraceSchema } from "../../gen/ui/v1/ui_pb";
import {
  appendLosses,
  appendSteps,
  initialTraceState,
  mergeSteps,
  repetitionsOf,
  traceReducer,
  type TraceState,
} from "./traceState";

const step = (id: string, component = "kube-apiserver", probe = "handler", workqueueKey?: string): Step =>
  create(StepSchema, {
    id,
    component,
    probe,
    keys: workqueueKey === undefined ? [] : [{ kind: "workqueue-key", value: workqueueKey }],
  });

const ids = (steps: readonly Step[]) => steps.map((s) => s.id);

describe("mergeSteps", () => {
  it("appends only the steps whose ID is new, in the order they came", () => {
    const got = mergeSteps([step("a"), step("b")], [step("b"), step("c"), step("c"), step("d")]);
    expect(ids(got)).toEqual(["a", "b", "c", "d"]);
  });

  it("puts a step that came late at its time, and a step without a time after the one before it", () => {
    const at = (id: string, ms: number) => create(StepSchema, { id, time: { seconds: 1n, nanos: ms * 1_000_000 } });
    const got = mergeSteps([at("s1", 3), at("s2", 4)], [step("s3"), at("s4", 1), at("s5", 3)]);
    expect(ids(got)).toEqual(["s4", "s1", "s5", "s2", "s3"]);
  });

  it("does not change its arguments", () => {
    const steps = [step("a")];
    mergeSteps(steps, [step("b")]);
    expect(ids(steps)).toEqual(["a"]);
  });
});

describe("repetitionsOf", () => {
  it("groups the steps at the same component, probe and workqueue key, in the order of the first step", () => {
    const got = repetitionsOf([
      step("a", "kube-scheduler", "schedule-one", "default/web-1"),
      step("b", "kube-controller-manager", "sync", "default/web"),
      step("c", "kube-scheduler", "schedule-one", "default/web-1"),
      step("d", "kube-controller-manager", "sync", "default/web"),
      step("e", "kube-controller-manager", "sync", "default/web"),
      step("f", "kube-scheduler", "sync", "default/web"),
    ]);
    expect(got.map((r) => [r.component, r.probe, r.key, r.steps])).toEqual([
      ["kube-scheduler", "schedule-one", "default/web-1", ["a", "c"]],
      ["kube-controller-manager", "sync", "default/web", ["b", "d", "e"]],
    ]);
  });

  it("does not count the same point with other workqueue keys, or steps without one", () => {
    const got = repetitionsOf([
      step("a", "kube-scheduler", "schedule-one", "default/web-1"),
      step("b", "kube-scheduler", "schedule-one", "default/web-2"),
      step("c", "etcd", "put"),
      step("d", "etcd", "put"),
    ]);
    expect(got).toEqual([]);
  });
});

describe("appendSteps", () => {
  it("returns the same trace when nothing is new", () => {
    const trace = create(TraceSchema, { id: "t", steps: [step("a")] });
    expect(appendSteps(trace, [step("a")])).toBe(trace);
  });

  it("recounts the repetitions with the added steps", () => {
    const trace = create(TraceSchema, { id: "t", steps: [step("a", "kcm", "sync", "k")] });
    const got = appendSteps(trace, [step("b", "kcm", "sync", "k")]);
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

  it("keeps the steps that came after the first fetch failed, until a later one succeeds", () => {
    const state = [
      { type: "stepAdded", step: step("b") } as const,
      { type: "fetchFailed", failure: plainNotice("x") } as const,
      // バックエンドにつながり直して取り直しているあいだに届いたステップ。応答は、その前に作られている。
      { type: "stepAdded", step: step("c") } as const,
      { type: "fetched", trace: trace(step("a")) } as const,
    ].reduce(traceReducer, initialTraceState);
    expect(loadedIds(state)).toEqual(["a", "b", "c"]);
  });

  it("fails on the first fetch, but keeps the trace when a reload fails", () => {
    expect(traceReducer(initialTraceState, { type: "fetchFailed", failure: plainNotice("x") })).toMatchObject({
      state: "failed",
      failure: plainNotice("x"),
    });
    const loaded = traceReducer(initialTraceState, { type: "fetched", trace: trace(step("a")) });
    const got = traceReducer(loaded, { type: "fetchFailed", failure: plainNotice("y") });
    expect(got.state === "loaded" && [ids(got.trace.steps), got.reloadError]).toEqual([["a"], plainNotice("y")]);
  });
});

describe("lost events", () => {
  const loss = (id: string) => create(LossSchema, { id, component: "etcd", count: 2n });
  const lossIds = (state: TraceState) => (state.state === "loaded" ? state.trace.losses.map((l) => l.id) : state.state);

  it("appends only the new lost events, and returns the same trace when nothing is new", () => {
    const trace = create(TraceSchema, { id: "t", losses: [loss("l1")] });
    expect(appendLosses(trace, [loss("l1")])).toBe(trace);
    expect(appendLosses(trace, [loss("l1"), loss("l2")]).losses.map((l) => l.id)).toEqual(["l1", "l2"]);
  });

  it("keeps the lost events that came before GetTrace answered, and adds the later ones", () => {
    let state = traceReducer(initialTraceState, { type: "lossAdded", loss: loss("l2") });
    state = traceReducer(state, {
      type: "fetched",
      trace: create(TraceSchema, { id: "t", losses: [loss("l1"), loss("l2")] }),
    });
    expect(lossIds(state)).toEqual(["l1", "l2"]);
    const before = state;
    expect(traceReducer(state, { type: "lossAdded", loss: loss("l2") })).toBe(before);
    state = traceReducer(state, { type: "lossAdded", loss: loss("l3") });
    expect(lossIds(state)).toEqual(["l1", "l2", "l3"]);
  });
});
