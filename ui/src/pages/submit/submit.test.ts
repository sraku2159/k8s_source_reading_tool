import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { codeName, describeFailure, kindKey, kindLabel } from "./submit";

describe("kindKey and kindLabel", () => {
  it("shows only the version for the core group", () => {
    const pod = { group: "", version: "v1", kind: "Pod" };
    expect(kindKey(pod)).toBe("/v1/Pod");
    expect(kindLabel(pod)).toBe("v1 Pod");
  });

  it("shows the group and the version for other groups", () => {
    const deploy = { group: "apps", version: "v1", kind: "Deployment" };
    expect(kindKey(deploy)).toBe("apps/v1/Deployment");
    expect(kindLabel(deploy)).toBe("apps/v1 Deployment");
  });

  it("gives different keys to kinds that differ only in the group", () => {
    expect(kindKey({ group: "a.example.com", version: "v1", kind: "Widget" })).not.toBe(
      kindKey({ group: "b.example.com", version: "v1", kind: "Widget" }),
    );
  });
});

describe("codeName", () => {
  const cases: [Code, string][] = [
    [Code.NotFound, "not_found"],
    [Code.AlreadyExists, "already_exists"],
    [Code.InvalidArgument, "invalid_argument"],
    [Code.FailedPrecondition, "failed_precondition"],
    [Code.Internal, "internal"],
  ];
  for (const [code, want] of cases) {
    it(`names ${want}`, () => {
      expect(codeName(code)).toBe(want);
    });
  }
});

describe("describeFailure", () => {
  it("explains a known code and keeps the message from the backend", () => {
    const err = new ConnectError('pods "web" already exists', Code.AlreadyExists);
    expect(describeFailure("送信", err)).toBe(
      '送信に失敗しました。同じ名前のオブジェクトがすでにあります（already_exists）: pods "web" already exists',
    );
  });

  it("shows only the code name for a code without an explanation", () => {
    const err = new ConnectError("slow down", Code.ResourceExhausted);
    expect(describeFailure("送信", err)).toBe("送信に失敗しました（resource_exhausted）: slow down");
  });

  it("treats an error that is not a ConnectError as unknown", () => {
    expect(describeFailure("種類の一覧の取得", new Error("boom"))).toBe(
      "種類の一覧の取得に失敗しました（unknown）: boom",
    );
  });
});
