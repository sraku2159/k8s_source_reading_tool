import { describe, expect, it } from "vitest";
import { recordingEnded, toRecordingStatus } from "./useRecording";

describe("toRecordingStatus", () => {
  it("reads the recording trace, or idle", () => {
    expect(toRecordingStatus({ recording: true, traceId: "t1" })).toEqual({ state: "recording", traceId: "t1" });
    expect(toRecordingStatus({ recording: false, traceId: "" })).toEqual({ state: "idle" });
  });
});

describe("recordingEnded", () => {
  it("is ended when nothing or another trace is recording, and not while unknown", () => {
    expect(recordingEnded("t1", { state: "idle" })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t2" })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t1" })).toBe(false);
    expect(recordingEnded("t1", { state: "unknown", message: "down" })).toBe(false);
  });
});
