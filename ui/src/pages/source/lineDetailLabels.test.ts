import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { FeatureGateSchema, KEPSchema, PullRequestSchema } from "../../gen/ui/v1/ui_pb";
import { describeGate, failedOnGitHub, kepName, mergedDay, pullRequestName, stageLabel } from "./lineDetailLabels";

describe("line details", () => {
  it("names a KEP by its number and title", () => {
    expect(kepName(create(KEPSchema, { number: 2837n, title: "Pod level resources" }))).toBe(
      "KEP-2837 Pod level resources",
    );
    expect(kepName(create(KEPSchema, { number: 2837n }))).toBe("KEP-2837");
  });

  it("describes the default and the stage of a feature gate", () => {
    expect(describeGate(create(FeatureGateSchema, { name: "A", stage: "alpha" }))).toBe("デフォルトは無効（アルファ）");
    expect(
      describeGate(create(FeatureGateSchema, { name: "B", default: true, stage: "ga", lockToDefault: true })),
    ).toBe("デフォルトは有効（GA、デフォルト値に固定）");
    expect(stageLabel("beta")).toBe("ベータ");
    expect(stageLabel("deprecated")).toBe("非推奨");
    expect(stageLabel("removed")).toBe("removed");
  });

  it("shows the merged day in local time, and names a pull request", () => {
    expect(mergedDay(timestampFromDate(new Date(2026, 3, 1, 9, 30)))).toBe("2026-04-01");
    expect(mergedDay(undefined)).toBe("");
    expect(pullRequestName(create(PullRequestSchema, { number: 123n, title: "Add X" }))).toBe("#123 Add X");
    expect(pullRequestName(create(PullRequestSchema, { number: 45n }))).toBe("#45");
  });
});

describe("failedOnGitHub", () => {
  it.each([
    ["git line info source: pull request details: github: the token was rejected (401)", true],
    ["git line info source: history of a.go:1 at abc: not found", false],
    ["fetch failed", false],
  ])("tells whether %j came from reading GitHub", (detail, want) => {
    expect(failedOnGitHub({ text: "", detail })).toBe(want);
  });
});
