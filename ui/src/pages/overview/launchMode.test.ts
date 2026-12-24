import { describe, expect, it } from "vitest";
import { LaunchMode } from "../../gen/ui/v1/ui_pb";
import { launchChoice, launchChoices, startedLaunchChoice } from "./launchMode";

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
  it("keeps the choice of a start with mixed versions only", () => {
    expect(startedLaunchChoice(LaunchMode.FITTED, mixed)).toBe("fitted");
    expect(startedLaunchChoice(LaunchMode.FITTED, {})).toBeUndefined();
    expect(startedLaunchChoice(LaunchMode.UNSPECIFIED, mixed)).toBeUndefined();
  });
});

describe("launchChoices", () => {
  it("sends the reader to the other choice for the options changed by the user", () => {
    const fitted = launchChoices.find((c) => c.value === "fitted");
    expect(fitted?.note).toContain("渡すかデフォルトに戻すかは、「変えた起動オプション」で選びます。");
    expect(fitted?.note).not.toContain("外しません");
  });
});
