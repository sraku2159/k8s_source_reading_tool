import { describe, expect, it } from "vitest";
import { flagInputError, invalidFlags } from "./flagInput";

describe("flagInputError", () => {
  it.each([
    ["int32", "5"],
    ["int", "-1"],
    ["int", "0x1f"],
    ["int", "1_000"],
    ["int", "017"],
    ["uint", "3"],
    ["Level", "4"],
    ["float32", "50"],
    ["float", "1.5e3"],
    ["duration", "1m30s"],
    ["duration", "0"],
    ["duration", "1.5h"],
    ["duration", "100ms"],
    ["int32", ""],
    ["string", "abc"],
    ["mapStringBool", "abc"],
    ["toString", "abc"],
  ])("takes %s %j", (type, text) => {
    expect(flagInputError(type, text)).toBeUndefined();
  });

  it.each([
    ["int32", "abc", "整数"],
    ["int", "1.5", "整数"],
    ["int", " 5", "整数"],
    ["int", "09", "整数"],
    ["uint", "-1", "0 以上の整数"],
    ["Level", "0x4", "整数"],
    ["float32", "abc", "数を入れて"],
    ["duration", "30", "単位の付いた時間"],
    ["duration", "abc", "単位の付いた時間"],
  ])("refuses %s %j", (type, text, reason) => {
    expect(flagInputError(type, text)).toContain(reason);
  });
});

it("lists only the changed flags that cannot be taken, in the order of the list", () => {
  const flags = [
    { name: "v", type: "Level" },
    { name: "syncs", type: "int32" },
    { name: "period", type: "duration" },
  ];
  expect(invalidFlags(flags, { period: "x", syncs: "5", v: "abc" })).toEqual(["v", "period"]);
  expect(invalidFlags(flags, {})).toEqual([]);
});
