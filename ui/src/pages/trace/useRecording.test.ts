import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { domainErrorHeader } from "../../api/failure";
import { recordingEnded, startFailureMessage, stopFailureMessage, toRecordingStatus } from "./useRecording";

describe("toRecordingStatus", () => {
  it("reads the recording trace, or idle", () => {
    expect(toRecordingStatus({ recording: true, traceId: "t1", startup: ["etcd"] })).toEqual({
      state: "recording",
      traceId: "t1",
      startup: ["etcd"],
    });
    expect(toRecordingStatus({ recording: false, traceId: "", startup: [] })).toEqual({ state: "idle" });
  });
});

describe("recordingEnded", () => {
  it("is ended when nothing or another trace is recording, and not while unknown", () => {
    expect(recordingEnded("t1", { state: "idle" })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t2", startup: [] })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t1", startup: [] })).toBe(false);
    expect(recordingEnded("t1", { state: "unknown", message: "down" })).toBe(false);
  });
});

describe("startFailureMessage", () => {
  it("is not a failure when another recording is running", () => {
    expect(startFailureMessage(new ConnectError("in progress", Code.AlreadyExists))).toBeUndefined();
  });

  it("says no component is running on failed_precondition, unless the error names another reason", () => {
    expect(startFailureMessage(new ConnectError("not ready", Code.FailedPrecondition))).toBe(
      "記録の開始に失敗しました。動いているコンポーネントがないので、記録を始められません（failed_precondition）: not ready",
    );
    const tracefs = new ConnectError("no tracefs", Code.FailedPrecondition, { [domainErrorHeader]: "tracefs-missing" });
    expect(startFailureMessage(tracefs)).toBe(
      "記録の開始に失敗しました。コンポーネントのコンテナに tracefs がないため、追跡を取り付けられません（failed_precondition）: no tracefs",
    );
  });

  it("says the picked goal is gone on not_found", () => {
    expect(startFailureMessage(new ConnectError("no goal g1", Code.NotFound))).toBe(
      "記録の開始に失敗しました。選んだゴールが見つかりません。ほかのタブで消したかもしれません（not_found）: no goal g1",
    );
  });
});

describe("stopFailureMessage", () => {
  it("is not a failure when the recording had already ended", () => {
    expect(stopFailureMessage(new ConnectError("no recording", Code.NotFound))).toBeUndefined();
    expect(stopFailureMessage(new ConnectError("down", Code.Unavailable))).toBe(
      "記録の停止に失敗しました。バックエンドにつながりません（unavailable）: down",
    );
  });
});
