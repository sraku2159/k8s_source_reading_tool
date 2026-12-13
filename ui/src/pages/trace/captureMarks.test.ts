import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { CaptureSkipMarkSchema } from "../../gen/trace/v1/trace_pb";
import { describeSkipReason, groupSkips } from "./captureMarks";

describe("describeSkipReason", () => {
  it.each([
    ["over-budget", "ディスクの上限に達したため"],
    ["busy", "前のスナップショットを処理している途中だったため"],
    ["failed", "スナップショットを作れなかったため"],
    ["something-new", "理由は分かりません"],
    ["", "理由は分かりません"],
  ])("explains %j", (reason, want) => {
    expect(describeSkipReason(reason)).toBe(want);
  });
});

describe("groupSkips", () => {
  const skip = (component: string, fn: string, reason: string) =>
    create(CaptureSkipMarkSchema, { component, function: fn, reason });
  it("counts each component, function and reason in the order they first appear", () => {
    expect(
      groupSkips([
        skip("kcm", "sync", "over-budget"),
        skip("kcm", "sync", "busy"),
        skip("kcm", "sync", "over-budget"),
        skip("apiserver", "create", "over-budget"),
      ]),
    ).toEqual([
      { component: "kcm", function: "sync", reason: "over-budget", count: 2 },
      { component: "kcm", function: "sync", reason: "busy", count: 1 },
      { component: "apiserver", function: "create", reason: "over-budget", count: 1 },
    ]);
  });
});
