import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  PreviewTraceRetentionResponseSchema,
  SetTraceRetentionResponseSchema,
  TraceRetentionSettingSchema,
  TraceRetentionSource,
} from "../../gen/ui/v1/settings_pb";
import {
  cannotShorten,
  changeLabel,
  dayRange,
  daysToDuration,
  describeChanged,
  describeCurrent,
  describePreview,
  parseDays,
} from "./retention";

const days = daysToDuration;
const expired = ["t1", "t2"].map((id) => ({ id }));

describe("parseDays", () => {
  const range = dayRange(create(TraceRetentionSettingSchema, { min: days(1), max: days(3650) }));
  it("reads whole days in the range", () => {
    expect(range).toEqual({ min: 1, max: 3650 });
    expect(parseDays("30", range)).toEqual({ ok: true, value: 30 });
    expect(parseDays(" 3650 ", range)).toEqual({ ok: true, value: 3650 });
  });
  it.each(["", "0", "3651", "-1", "1.5", "7日", "1e2"])("refuses %j and says what can be typed", (text) => {
    expect(parseDays(text, range)).toEqual({ ok: false, message: "1 から 3650 までの整数で入れてください" });
  });
});

describe("describeCurrent", () => {
  it.each([
    [TraceRetentionSource.DEFAULT, "7日（デフォルト）"],
    [TraceRetentionSource.SAVED, "7日（この画面で保存した値）"],
    [TraceRetentionSource.OPTION, "7日（起動オプション -trace-retention の値）"],
  ])("says where the value of source %s comes from", (source, want) => {
    expect(describeCurrent(create(TraceRetentionSettingSchema, { source, after: days(7) }))).toBe(want);
  });
});

describe("describePreview", () => {
  it("tells how many traces are deleted at once, later, and never", () => {
    const preview = create(PreviewTraceRetentionResponseSchema, {
      after: days(2),
      expired,
      pendingCount: 3,
      linkedCount: 1,
    });
    const text = describePreview(preview).join("");
    expect(text).toContain("下の 2 件のトレースがすぐに消えます");
    expect(text).toContain("3 件は、そのバージョンで記録しなくなってから2日たつと消えます");
    expect(text).toContain("1 件は、ゴールに結んであるので消えません");
    expect(changeLabel(preview)).toBe("2日に変えて 2 件を消す");
  });
  it("says that nothing is deleted when nothing is, or when something cannot be read", () => {
    const none = create(PreviewTraceRetentionResponseSchema, { after: days(30) });
    expect(describePreview(none)).toEqual(["30日に変えても、いま消えるトレースはありません。"]);
    expect(changeLabel(none)).toBe("30日に変える");
    const held = create(PreviewTraceRetentionResponseSchema, {
      after: days(1),
      unreadable: [{ kind: "goal", id: "g" }],
    });
    expect(describePreview(held)[0]).toContain("いまはどのトレースも消えません");
  });
});

describe("cannotShorten", () => {
  const setting = create(TraceRetentionSettingSchema, { after: days(7) });
  const unreadable = [{ kind: "goal", id: "g" }];
  it.each([
    { to: 2, unreadable, blocked: true },
    { to: 7, unreadable, blocked: false },
    { to: 30, unreadable, blocked: false },
    { to: 2, unreadable: [], blocked: false },
  ])("is $blocked for $to days with $unreadable.length unreadable items", ({ to, unreadable, blocked }) => {
    const preview = create(PreviewTraceRetentionResponseSchema, { after: days(to), unreadable });
    expect(cannotShorten(setting, preview) !== undefined).toBe(blocked);
  });
});

describe("describeChanged", () => {
  it("tells what was deleted and what is left", () => {
    const text = (res: object) => describeChanged(days(2), create(SetTraceRetentionResponseSchema, res));
    expect(text({})).toBe("トレースを残す日数を 2日に変えました。");
    expect(text({ deletedTraceIds: ["t1"], failed: [{ traceId: "t2", error: "unreachable" }] })).toBe(
      "トレースを残す日数を 2日に変えました。1 件のトレースを消しました。1 件は消せずに残っています。次に記録が終わったときか、次にツールを起動したときに、もう一度消します。",
    );
  });
});
