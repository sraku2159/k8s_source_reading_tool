import { describe, expect, it } from "vitest";
import { recordedNumber, stepNumber } from "./stepNumber";

describe("stepNumber", () => {
  it.each([
    ["s41", 41, "41"],
    ["s1", 1, "1"],
    ["a1", undefined, "a1"],
    ["s", undefined, "s"],
    ["s1x", undefined, "s1x"],
    ["", undefined, ""],
  ])("calls %j by the number of its ID", (id, number, text) => {
    expect(recordedNumber(id)).toBe(number);
    expect(stepNumber(id)).toBe(text);
  });
});
