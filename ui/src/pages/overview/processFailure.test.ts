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
  const env = { adjustments: [{ action: "env-set", arg: "A=1", reason: "arch" }], undecided: [] };
  const unread = { adjustments: [], undecided: [{ action: "kept", args: ["--v=2"], reason: "--help failed" }] };
  const notReady = { exitCode: undefined, reason: "start: not ready within 2m0s" };
  const exited = { exitCode: 1, reason: "exited" };
  const configured = { adjustments: [], undecided: [], settings: { flags: { v: "9" }, featureGates: {} } };
  it.each([
    ["the tool gave up waiting", notReady, undefined, "undetermined"],
    ["the tool changed the flags and gave up waiting", notReady, change, "adjusted"],
    ["the tool could not check the flags and gave up waiting", notReady, unread, "unsupported"],
    ["the tool could not check the flags", exited, unread, "unsupported"],
    ["the tool changed the flags", exited, change, "adjusted"],
    ["the tool only passed an environment variable", exited, env, "component"],
    ["the tool changed nothing", exited, { adjustments: [], undecided: [] }, "component"],
    ["the user changed the flags", exited, configured, "configured"],
    ["both the tool and the user changed the flags", exited, { ...configured, ...change }, "adjusted"],
    ["the user changed the flags and the tool gave up waiting", notReady, configured, "undetermined"],
    ["no start was seen", exited, undefined, "component"],
    ["nothing is left", { exitCode: undefined, reason: "" }, change, "unknown"],
  ])("when %s", (_, failure, launch, want) => {
    expect(failureKind(failure, launch as Parameters<typeof failureKind>[1])).toBe(want);
  });

  it("puts the refusal written in the log before the other kinds, when the process ended by itself", () => {
    const kind = (failure: typeof exited | typeof notReady, launch: unknown) =>
      failureKind(failure, launch as Parameters<typeof failureKind>[1], true);
    expect(kind(exited, configured)).toBe("refused");
    expect(kind(exited, { ...configured, ...change })).toBe("refused");
    expect(kind(notReady, configured)).toBe("undetermined");
  });

  it("names the component that failed by itself", () => {
    expect(describeKind("etcd", "component").label).toBe("etcd 自体の失敗です");
  });
});
