import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { codeName, errorText, failureMessage } from "./failure";

describe("codeName", () => {
  it.each([
    [Code.AlreadyExists, "already_exists"],
    [Code.NotFound, "not_found"],
    [Code.Internal, "internal"],
  ])("names %s", (code, want) => {
    expect(codeName(code)).toBe(want);
  });
});

describe("failureMessage", () => {
  const reasons = { [Code.NotFound]: "見つかりません" };

  it("adds the reason for the code", () => {
    expect(failureMessage("取得", new ConnectError("no such thing", Code.NotFound), reasons)).toBe(
      "取得に失敗しました。見つかりません（not_found）: no such thing",
    );
  });

  it("leaves the reason out for a code without one", () => {
    expect(failureMessage("取得", new ConnectError("boom", Code.Internal), reasons)).toBe(
      "取得に失敗しました（internal）: boom",
    );
  });

  it("treats a thrown value that is not a ConnectError as unknown", () => {
    expect(failureMessage("取得", new Error("network down"), reasons)).toBe(
      "取得に失敗しました（unknown）: network down",
    );
  });
});

describe("errorText", () => {
  it("Error ならその文、ほかは文字列にしたものを返す", () => {
    expect(errorText(new Error("壊れた"))).toBe("壊れた");
    expect(errorText("文字列")).toBe("文字列");
    expect(errorText(42)).toBe("42");
  });
});
