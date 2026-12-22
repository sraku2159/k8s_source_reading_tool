import { describe, expect, it } from "vitest";
import { describeFailure, describeKind, failureKind } from "./processFailure";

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

describe("failureKind", () => {
  const change = { adjustments: [{ action: "removed", arg: "--gone", reason: "" }], undecided: [] };
  const unread = { adjustments: [], undecided: [{ args: ["--v=2"], reason: "--help failed" }] };
  const exited = { exitCode: 1, reason: "exited" };
  it.each([
    ["the tool gave up", { exitCode: undefined, reason: "start: not ready" }, undefined, "unsupported"],
    ["the tool could not check the flags", exited, unread, "unsupported"],
    ["the tool changed the flags", exited, change, "adjusted"],
    ["the tool changed nothing", exited, { adjustments: [], undecided: [] }, "component"],
    ["no start was seen", exited, undefined, "component"],
    ["nothing is left", { exitCode: undefined, reason: "" }, change, "unknown"],
  ])("when %s", (_, failure, launch, want) => {
    expect(failureKind(failure, launch as Parameters<typeof failureKind>[1])).toBe(want);
  });

  it("names the component that failed by itself", () => {
    expect(describeKind("etcd", "component").label).toBe("etcd 自体の失敗です");
  });
});
