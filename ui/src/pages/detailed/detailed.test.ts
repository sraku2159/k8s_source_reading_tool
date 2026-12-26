import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import {
  describeDetailedError,
  detailedKey,
  effectiveLimit,
  limitChoices,
  limitExplanation,
  limitLabel,
  parseFunctionName,
} from "./detailed";

const limits = { defaultLimit: 3, maxLimit: 20 };

describe("limitChoices", () => {
  it("lists every count from 1 to the maximum", () => {
    expect(limitChoices({ defaultLimit: 3, maxLimit: 5 })).toEqual([1, 2, 3, 4, 5]);
    expect(limitChoices(limits)).toHaveLength(20);
  });
  it("is empty when the maximum is unknown (an unanswered list)", () => {
    expect(limitChoices({ defaultLimit: 0, maxLimit: 0 })).toEqual([]);
  });
});

describe("effectiveLimit", () => {
  it("uses the default for an unset count", () => {
    expect(effectiveLimit({ limit: 0 }, limits)).toBe(3);
    expect(effectiveLimit({ limit: 7 }, limits)).toBe(7);
  });
});

describe("limitLabel", () => {
  it("marks the default", () => {
    expect(limitLabel(3, limits)).toBe("3（デフォルト）");
    expect(limitLabel(4, limits)).toBe("4");
  });
});

describe("limitExplanation", () => {
  it("names the range and the default", () => {
    expect(limitExplanation(limits)).toContain("N は 1〜20 で選べて、デフォルトは 3 です。");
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
    const err = new ConnectError("limit 21 is out of range 1..20 (0 for 3)", Code.InvalidArgument);
    expect(describeDetailedError("関数の指定", err)).toEqual({
      text: "関数の指定に失敗しました。指定が正しくありません。",
      detail: "[invalid_argument] limit 21 is out of range 1..20 (0 for 3)",
    });
  });
});
