import { create, toJsonString } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  ClusterProgressSchema,
  ComponentStateSchema,
  CurrentPositionSchema,
  TraceLossSchema,
  TraceStepSchema,
} from "../gen/ui/v1/ui_pb";
import { decodeEventData, isEventKind } from "./eventData";

describe("decodeEventData", () => {
  it("reads component-state into ComponentState", () => {
    const json = toJsonString(
      ComponentStateSchema,
      create(ComponentStateSchema, { component: "etcd", state: "running", buildError: "" }),
    );
    const got = decodeEventData("component-state", json);
    expect(got.ok && got.value.component).toBe("etcd");
    expect(got.ok && got.value.state).toBe("running");
  });

  it("reads cluster-progress into ClusterProgress", () => {
    const json = toJsonString(
      ClusterProgressSchema,
      create(ClusterProgressSchema, { step: "build", status: "failed", error: "x" }),
    );
    const got = decodeEventData("cluster-progress", json);
    expect(got.ok && got.value.error).toBe("x");
  });

  it("reads trace-step into TraceStep with its step", () => {
    const json = toJsonString(
      TraceStepSchema,
      create(TraceStepSchema, { traceId: "t1", step: { id: "s1", component: "etcd", function: "put" } }),
    );
    const got = decodeEventData("trace-step", json);
    expect(got.ok && [got.value.traceId, got.value.step?.id, got.value.step?.function]).toEqual(["t1", "s1", "put"]);
  });

  it("reads trace-loss into TraceLoss with its lost events", () => {
    const json = toJsonString(
      TraceLossSchema,
      create(TraceLossSchema, { traceId: "t1", loss: { id: "s2", component: "etcd", count: 2n } }),
    );
    const got = decodeEventData("trace-loss", json);
    expect(got.ok && [got.value.traceId, got.value.loss?.id, got.value.loss?.count]).toEqual(["t1", "s2", 2n]);
  });

  it("reads current-position into CurrentPosition", () => {
    const json = toJsonString(
      CurrentPositionSchema,
      create(CurrentPositionSchema, { traceId: "t1", stepId: "s1", frame: { function: "f", line: 3n } }),
    );
    const got = decodeEventData("current-position", json);
    expect(got.ok && [got.value.stepId, got.value.frame?.function]).toEqual(["s1", "f"]);
  });

  it("skips fields it does not know", () => {
    const got = decodeEventData("component-state", '{"component":"etcd","addedLater":1}');
    expect(got.ok && got.value.component).toBe("etcd");
  });

  it("returns an error instead of throwing for broken data", () => {
    const got = decodeEventData("component-state", "{not json");
    expect(got.ok).toBe(false);
  });
});

describe("isEventKind", () => {
  it("knows only the kinds with a schema", () => {
    expect(isEventKind("component-state")).toBe(true);
    expect(isEventKind("trace-step")).toBe(true);
    expect(isEventKind("current-position")).toBe(true);
    expect(isEventKind("log")).toBe(false);
    expect(isEventKind("toString")).toBe(false);
  });
});
