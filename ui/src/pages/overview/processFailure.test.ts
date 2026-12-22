import { describe, expect, it } from "vitest";
import { describeFailure } from "./processFailure";

describe("describeFailure", () => {
  it.each([
    [
      { exitCode: 1, reason: "exited: exit status 1" },
      "プロセスが終了コード 1 で終わりました",
      "このツールが止めたのではなく",
    ],
    [{ exitCode: 0, reason: "exited" }, "プロセスが終了コード 0 で終わりました", "このツールが止めたのではなく"],
    [
      { exitCode: -1, reason: "exited: signal: killed" },
      "プロセスがシグナルで終わりました",
      "このツールが止めたのではなく",
    ],
    [
      { exitCode: undefined, reason: "start: not ready" },
      "起動できませんでした",
      "このツールがプロセスを作れなかったか",
    ],
    [{ exitCode: undefined, reason: "" }, "プロセスが失敗しています", "残っていません"],
  ])("describes %o", (failure, heading, detail) => {
    const got = describeFailure(failure);
    expect(got.heading).toBe(heading);
    expect(got.detail).toContain(detail);
  });
});
