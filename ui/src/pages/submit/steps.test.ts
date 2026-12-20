import { describe, expect, it } from "vitest";
import { canLeaveYamlStep, clampStep, lastStep, recordingModes, submitSteps } from "./steps";

describe("submitSteps", () => {
  it("has the three steps in order, ending at sending", () => {
    expect(submitSteps).toEqual(["YAML を書く", "記録のしかたを選ぶ", "送る"]);
    expect(lastStep).toBe(2);
  });

  it("records as the default recording mode", () => {
    expect(recordingModes.map((m) => m.value)).toEqual(["record", "overhead"]);
  });
});

describe("canLeaveYamlStep", () => {
  it.each([
    { kindChosen: false, manifest: "kind: Pod\n", want: false },
    { kindChosen: true, manifest: "", want: false },
    { kindChosen: true, manifest: "  \n", want: false },
    { kindChosen: true, manifest: "kind: Pod\n", want: true },
  ])("is $want with kindChosen $kindChosen and manifest $manifest", ({ kindChosen, manifest, want }) => {
    expect(canLeaveYamlStep(kindChosen, manifest)).toBe(want);
  });
});

describe("clampStep", () => {
  it.each([
    [-1, 0],
    [0, 0],
    [2, 2],
    [3, 2],
  ])("moves %i to %i", (step, want) => {
    expect(clampStep(step)).toBe(want);
  });
});
