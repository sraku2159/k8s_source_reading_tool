import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { ComponentStateSchema } from "../../gen/ui/v1/ui_pb";
import { launchChoice, startedLaunchChoice } from "./launchMode";

const mixed = { "kube-scheduler": "v1.35.0" };

describe("launchChoice", () => {
  it.each([
    ["the versions are the same", {}, undefined, "fitted"],
    ["the versions are the same, whatever was chosen", { etcd: " " }, "as-defined", "fitted"],
    ["the versions differ and nothing was chosen", mixed, undefined, "as-defined"],
    ["the versions differ and fitting was chosen", mixed, "fitted", "fitted"],
  ] as const)("when %s", (_, pins, chosen, want) => {
    expect(launchChoice(pins, chosen)).toBe(want);
  });
});

describe("startedLaunchChoice", () => {
  const states = [
    create(ComponentStateSchema, { component: "etcd" }),
    create(ComponentStateSchema, { component: "kube-scheduler", launchArgs: { mode: "fitted" } }),
  ];
  it("keeps the choice of a start with mixed versions only", () => {
    expect(startedLaunchChoice(states, mixed)).toBe("fitted");
    expect(startedLaunchChoice(states, {})).toBeUndefined();
    expect(startedLaunchChoice([], mixed)).toBeUndefined();
  });
});
