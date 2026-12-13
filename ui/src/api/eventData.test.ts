import { create, toJsonString } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ClusterProgressSchema, ComponentStateSchema } from "../gen/ui/v1/ui_pb";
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
    expect(isEventKind("log")).toBe(false);
    expect(isEventKind("toString")).toBe(false);
  });
});
