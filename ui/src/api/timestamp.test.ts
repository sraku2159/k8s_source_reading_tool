import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { formatClock, formatDateTime } from "./timestamp";

describe("the time shown in the pages", () => {
  it("formats times in the local time zone", () => {
    const t = timestampFromDate(new Date(2026, 11, 3, 4, 5, 6, 7));
    expect(formatClock(t)).toBe("04:05:06.007");
    expect(formatDateTime(t)).toBe("2026-12-03 04:05:06");
    expect(formatClock(undefined)).toBe("");
    expect(formatDateTime(undefined)).toBe("");
  });
});
