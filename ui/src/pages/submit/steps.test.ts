import { describe, expect, it } from "vitest";
import { clampStep, lastStep, recordingModes, submitSteps, yamlStepBlock } from "./steps";

describe("submitSteps", () => {
  it("has the three steps in order, ending at sending", () => {
    expect(submitSteps).toEqual(["YAML を書く", "記録のしかたを選ぶ", "送る"]);
    expect(lastStep).toBe(2);
  });

  it("records as the default recording mode", () => {
    expect(recordingModes.map((m) => m.value)).toEqual(["record", "overhead"]);
  });
});

describe("yamlStepBlock", () => {
  it.each([
    [false, "kind: Pod\n", "種類を選ぶと"],
    [true, "", "YAML が空なので"],
    [true, "  \n", "YAML が空なので"],
    [true, "kind: Pod\nmetadata: {name: x\n", "YAML の書き方が正しくないので"],
    [true, "a: b: c\n", "YAML の書き方が正しくないので"],
    [true, "a: *missing\n", "YAML の書き方が正しくないので"],
    [true, "- kind: Pod\n", "YAML の一番上がオブジェクトでないので"],
  ])("gives the reason with kindChosen %s and manifest %j", (kindChosen, manifest, reason) => {
    expect(yamlStepBlock(kindChosen, manifest)?.reason).toContain(reason);
  });

  it("gives the original message and the line of a YAML error", () => {
    const block = yamlStepBlock(true, "kind: Pod\na: b: c\n");
    expect(block?.reason).toContain("2行目");
    expect(block?.detail).toMatch(/at line 2/);
  });

  // バックエンドは、同じキーは後のものを、複数の文書は最初のものを読んで送れるので、止めない。
  it.each(["kind: Pod\n", "a: 1\na: 2\n", "a: 1\n---\nb: 2\n"])("lets a YAML that can be sent pass: %j", (manifest) => {
    expect(yamlStepBlock(true, manifest)).toBeUndefined();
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
