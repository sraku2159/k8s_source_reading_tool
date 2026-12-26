import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { describeDumpError, snapshotDumpUrl } from "./snapshotDump";

describe("snapshotDumpUrl", () => {
  it("escapes the parts of the path", () => {
    expect(snapshotDumpUrl("s 1", "kube/x")).toBe("/snapshots/s%201/kube%2Fx");
  });
});

describe("describeDumpError", () => {
  it("explains failed_precondition", () => {
    expect(describeDumpError("goroutine の一覧の取得", new ConnectError("no reader", Code.FailedPrecondition))).toEqual(
      {
        text: "goroutine の一覧の取得に失敗しました。ダンプを開けません。コンポーネントごとのコンテナを使って起動していないか、ダンプを置いたコンテナが動いていません。",
        detail: "[failed_precondition] no reader",
      },
    );
  });
});
