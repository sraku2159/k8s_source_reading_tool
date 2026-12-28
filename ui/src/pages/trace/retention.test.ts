import { create } from "@bufbuild/protobuf";
import { DurationSchema, timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { TraceRetentionSchema, TraceRetentionState } from "../../gen/ui/v1/ui_pb";
import { describeKeepingTime, describeRetention } from "./retention";

it.each([
  [7 * 24 * 3600, "7日"],
  [12 * 3600, "12時間"],
  [36 * 3600, "36時間"],
  [5400, "1時間30分"],
  [600, "10分"],
  [0, "0分"],
])("describes %d seconds as %s", (seconds, text) => {
  expect(describeKeepingTime(create(DurationSchema, { seconds: BigInt(seconds) }))).toBe(text);
});

describe("describeRetention", () => {
  const retention = (state: TraceRetentionState, expiresAt?: Date) =>
    create(TraceRetentionSchema, {
      state,
      expiresAt: expiresAt && timestampFromDate(expiresAt),
      after: { seconds: 604_800n },
    });

  it("tells the date only for a trace of a version no longer used", () => {
    const text = describeRetention(retention(TraceRetentionState.SCHEDULED, new Date(2026, 11, 26, 11, 22, 23)));
    expect(text).toContain("2026-12-26 11:22:23 を過ぎると");
    expect(text).toContain("ゴールに結んで");
    expect(describeRetention(retention(TraceRetentionState.IN_USE))).toContain("そこから7日たったあとに消えます");
  });

  it("does not promise another week to a trace kept only because its version runs now", () => {
    const text = describeRetention(retention(TraceRetentionState.RUNNING, new Date(2026, 11, 9, 0, 0, 0)));
    expect(text).toContain("まだ消えません");
    expect(text).toContain("2026-12-09 00:00:00 を過ぎていれば");
    expect(text).not.toContain("7日");
  });

  it("tells that nothing is deleted while something is unreadable", () => {
    const text = describeRetention(retention(TraceRetentionState.HELD));
    expect(text).toContain("読めないゴールかトレースがあり");
    expect(text).toContain("自動では消えません");
  });

  it("tells that a linked trace stays", () => {
    expect(describeRetention(retention(TraceRetentionState.LINKED))).toBe(
      "ゴールに結んであるので、自動では消えません。",
    );
  });

  it("tells nothing when the state is not told, or when the backend does not remove traces", () => {
    expect(describeRetention(retention(TraceRetentionState.UNSPECIFIED))).toBeUndefined();
    expect(describeRetention(undefined)).toBeUndefined();
  });
});
