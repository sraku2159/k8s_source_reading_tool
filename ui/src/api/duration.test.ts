import { create } from "@bufbuild/protobuf";
import { DurationSchema } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { durationMs, formatDuration, formatMs } from "./duration";

describe("durationMs", () => {
  it("adds seconds and nanos, keeping the sign of a negative duration", () => {
    expect(durationMs(create(DurationSchema, { seconds: 1n, nanos: 250_000_000 }))).toBe(1250);
    expect(durationMs(create(DurationSchema, { seconds: -1n, nanos: -500_000_000 }))).toBe(-1500);
    expect(durationMs(create(DurationSchema, { nanos: 85_000_000 }))).toBe(85);
  });
});

describe("formatMs", () => {
  it("uses milliseconds below one second and seconds above", () => {
    expect(formatMs(85.4)).toBe("85 ミリ秒");
    expect(formatMs(999)).toBe("999 ミリ秒");
    expect(formatMs(1250)).toBe("1.25 秒");
    expect(formatMs(-40)).toBe("-40 ミリ秒");
    expect(formatMs(-1500)).toBe("-1.50 秒");
  });
});

describe("formatDuration", () => {
  it("shows milliseconds below a second and seconds above", () => {
    expect(formatDuration(create(DurationSchema, { seconds: 0n, nanos: 120_400_000 }))).toBe("120 ミリ秒");
    expect(formatDuration(create(DurationSchema, { seconds: 1n, nanos: 250_000_000 }))).toBe("1.25 秒");
    expect(formatDuration(undefined)).toBe("不明");
  });
});
