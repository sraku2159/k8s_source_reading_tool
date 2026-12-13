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

  it("tells tracefs missing and a finished trace apart from the page's failed_precondition reason", () => {
    const page = { [Code.FailedPrecondition]: "この起動のしかたでは使えません" };
    expect(
      failureMessage(
        "観測する箇所の変更",
        new ConnectError("attach: x (tracefs is missing)", Code.FailedPrecondition),
        page,
      ),
    ).toBe(
      "観測する箇所の変更に失敗しました。コンポーネントのコンテナに tracefs がないため、追跡を取り付けられません（failed_precondition）: attach: x (tracefs is missing)",
    );
    expect(
      failureMessage("停止", new ConnectError("trace t1: trace already finished", Code.FailedPrecondition), page),
    ).toBe("停止に失敗しました。記録はもう終わっています（failed_precondition）: trace t1: trace already finished");
    expect(failureMessage("取得", new ConnectError("no cluster", Code.FailedPrecondition), page)).toBe(
      "取得に失敗しました。この起動のしかたでは使えません（failed_precondition）: no cluster",
    );
  });

  it("explains permission_denied as the tracing permission", () => {
    expect(failureMessage("取得", new ConnectError("load: tracing is not permitted", Code.PermissionDenied))).toBe(
      "取得に失敗しました。権限が足りず、eBPF の読み込みか uprobe の取り付けを断られました（permission_denied）: load: tracing is not permitted",
    );
  });

  it("uses the common reason when the page has none, and the page's reason over it", () => {
    expect(failureMessage("取得", new ConnectError("down", Code.Unavailable), reasons)).toBe(
      "取得に失敗しました。バックエンドにつながりません（unavailable）: down",
    );
    expect(failureMessage("取得", new ConnectError("slow", Code.DeadlineExceeded))).toBe(
      "取得に失敗しました。バックエンドから時間内に応答がありませんでした（deadline_exceeded）: slow",
    );
    expect(
      failureMessage("取得", new ConnectError("down", Code.Unavailable), { [Code.Unavailable]: "止めています" }),
    ).toBe("取得に失敗しました。止めています（unavailable）: down");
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
