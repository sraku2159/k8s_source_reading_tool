import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import { launchArgsStatus, type LaunchArgsStatus } from "./launchArgsStatus";

const etcd = (init: MessageInitShape<typeof ComponentStateSchema>) =>
  create(ComponentStateSchema, { component: "etcd", ...init });

describe("launchArgsStatus", () => {
  const cases: { name: string; state: ReturnType<typeof etcd> | undefined; want: LaunchArgsStatus["kind"] }[] = [
    { name: "no state yet", state: undefined, want: "unread" },
    { name: "stopped", state: etcd({ state: "stopped", process: "stopped" }), want: "not-started" },
    { name: "the first build", state: etcd({ state: "building", process: "stopped" }), want: "not-started" },
    {
      name: "a failed first build",
      state: etcd({ state: "failed", process: "failed", buildError: "exit status 1" }),
      want: "not-started",
    },
    { name: "initializing", state: etcd({ state: "initializing", process: "initializing" }), want: "unknown" },
    { name: "running", state: etcd({ state: "running", process: "running" }), want: "unknown" },
    { name: "a rebuild while running", state: etcd({ state: "building", process: "running" }), want: "unknown" },
    { name: "shutting down", state: etcd({ state: "shutting-down", process: "shutting-down" }), want: "unknown" },
    { name: "a failed process", state: etcd({ state: "failed", process: "failed", failure: {} }), want: "unknown" },
    { name: "stopped after a start", state: etcd({ state: "stopped", launchArgs: { mode: "fitted" } }), want: "known" },
  ];
  it.each(cases)("$name: $want", ({ state, want }) => {
    expect(launchArgsStatus(state).kind).toBe(want);
  });

  it("passes the launch args on", () => {
    const state = etcd({ state: "running", launchArgs: { mode: "fitted" } });
    expect(launchArgsStatus(state)).toEqual({ kind: "known", args: state.launchArgs });
  });
});
