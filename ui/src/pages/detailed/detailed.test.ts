import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
  defaultDepth,
  depthChoices,
  describeDepth,
  describeDetailedError,
  detailedKey,
  parseFunctionName,
} from "./detailed";

describe("defaultDepth", () => {
  it("prefers 2 and keeps it inside the range", () => {
    expect(defaultDepth({ min: 1, max: 5 })).toBe(2);
    expect(defaultDepth({ min: 1, max: 1 })).toBe(1);
    expect(defaultDepth({ min: 3, max: 5 })).toBe(3);
  });
});

describe("depthChoices", () => {
  it("lists every depth in the range", () => {
    expect(depthChoices({ min: 1, max: 5 })).toEqual([1, 2, 3, 4, 5]);
    expect(depthChoices({ min: 0, max: 0 })).toEqual([0]);
  });
  it("is empty for an empty range (an unanswered list)", () => {
    expect(depthChoices({ min: 1, max: 0 })).toEqual([]);
  });
});

describe("describeDepth", () => {
  it("says how far the values are opened", () => {
    expect(describeDepth(1)).toBe("変数そのものと、その1段先まで");
    expect(describeDepth(3)).toBe("変数から 3 段先まで");
  });
});

describe("detailedKey", () => {
  it("tells functions apart by component and function", () => {
    expect(detailedKey({ component: "a", function: "f" })).not.toBe(detailedKey({ component: "b", function: "f" }));
  });
});

describe("parseFunctionName", () => {
  it("trims the name", () => {
    expect(parseFunctionName("  pkg.(*T).F \n")).toEqual({ ok: true, function: "pkg.(*T).F" });
  });
  it("rejects an empty name, a file:line and a name with spaces", () => {
    expect(parseFunctionName(" ")).toEqual({ ok: false, message: "関数の名前を入れてください" });
    expect(parseFunctionName("pkg/controller/deployment/sync.go:233")).toEqual({
      ok: false,
      message: "「ファイル:行」ではなく、関数の名前を入れてください",
    });
    expect(parseFunctionName("pkg.F pkg.G")).toEqual({ ok: false, message: "関数の名前に空白は入りません" });
  });
});

describe("describeDetailedError", () => {
  it("explains the code", () => {
    const err = new ConnectError("depth 9 is out of range 1..5", Code.InvalidArgument);
    expect(describeDetailedError("関数の指定", err)).toBe(
      "関数の指定に失敗しました。指定が正しくありません（invalid_argument）: depth 9 is out of range 1..5",
    );
  });
});
