import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { OverheadSchema } from "../../gen/trace/v1/trace_pb";
import {
  GetOverheadMeasurementResponseSchema,
  OverheadMeasurementState,
  OverheadSummarySchema,
} from "../../gen/ui/v1/ui_pb";
import { formatGap, parseRuns, summaryRows, toMeasurementStatus } from "./overhead";

const ms = (n: number) => ({ seconds: BigInt(Math.trunc(n / 1000)), nanos: (n % 1000) * 1_000_000 });

describe("toMeasurementStatus", () => {
  const res = (init: Parameters<typeof create<typeof GetOverheadMeasurementResponseSchema>>[1]) =>
    toMeasurementStatus(create(GetOverheadMeasurementResponseSchema, init));

  it("reads each state, and treats a response without a state as idle", () => {
    expect(res({ state: OverheadMeasurementState.IDLE })).toEqual({ state: "idle" });
    expect(res({})).toEqual({ state: "idle" });
    expect(res({ state: OverheadMeasurementState.RUNNING, name: "web", runs: 15 })).toEqual({
      state: "running",
      name: "web",
      runs: 15,
    });
    expect(res({ state: OverheadMeasurementState.SUCCEEDED, name: "web", runs: 15, traceId: "t1" })).toEqual({
      state: "succeeded",
      name: "web",
      runs: 15,
      traceId: "t1",
    });
    expect(res({ state: OverheadMeasurementState.FAILED, name: "web", runs: 3, error: "boom" })).toEqual({
      state: "failed",
      name: "web",
      runs: 3,
      traceId: "",
      error: "boom",
    });
  });
});

describe("parseRuns", () => {
  it("accepts whole numbers from 1 to 100 only", () => {
    expect(parseRuns("15")).toBe(15);
    expect(parseRuns(" 1 ")).toBe(1);
    expect(parseRuns("100")).toBe(100);
    for (const bad of ["0", "101", "", "-3", "2.5", "abc", "1e2"]) {
      expect(parseRuns(bad)).toBeUndefined();
    }
  });
});

describe("formatGap", () => {
  it("marks an increase with +, and keeps the minus of a decrease", () => {
    expect(formatGap(create(OverheadSummarySchema).median)).toBe("不明");
    expect(formatGap({ seconds: 0n, nanos: 120_000_000 } as never)).toBe("+120 ミリ秒");
    expect(formatGap({ seconds: 0n, nanos: -40_000_000 } as never)).toBe("-40 ミリ秒");
    expect(formatGap({ seconds: 0n, nanos: 0 } as never)).toBe("0 ミリ秒");
  });
});

describe("summaryRows", () => {
  const overhead = create(OverheadSchema, {
    withTracing: ms(1500),
    withoutTracing: ms(1200),
    runs: Array.from({ length: 6 }, () => ({ withTracing: ms(1500), withoutTracing: ms(1200) })),
  });

  it("labels the range of the median apart from the spread of the gaps", () => {
    const summary = create(OverheadSummarySchema, {
      median: ms(300),
      q1: ms(250),
      q3: ms(400),
      medianLow: ms(200),
      medianHigh: ms(450),
      hasMedianRange: true,
    });
    expect(summaryRows(summary, overhead)).toEqual([
      { label: "送った回数", value: "それぞれ 6 回" },
      { label: "時間の差の中央値", value: "+300 ミリ秒" },
      { label: "差の中央値の95%信頼区間", value: "+200 ミリ秒 〜 +450 ミリ秒" },
      { label: "差の四分位範囲（25%〜75%）", value: "+250 ミリ秒 〜 +400 ミリ秒" },
      { label: "追跡したときの時間の中央値", value: "1.50 秒" },
      { label: "追跡しないときの時間の中央値", value: "1.20 秒" },
    ]);
  });

  it("says when there are too few pairs for the range of the median", () => {
    const summary = create(OverheadSummarySchema, { median: ms(300), q1: ms(250), q3: ms(400) });
    expect(summaryRows(summary, undefined).find((r) => r.label === "差の中央値の95%信頼区間")?.value).toBe(
      "送った回数が6回より少ないので出せません",
    );
    expect(summaryRows(summary, undefined)[0]).toEqual({ label: "送った回数", value: "それぞれ 0 回" });
  });
});
