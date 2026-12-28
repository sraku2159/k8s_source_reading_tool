import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { domainErrorHeader, plainNotice } from "../../api/failure";
import { recordingEnded, startFailureNotice, stopFailureNotice, toRecordingStatus } from "./useRecording";

describe("toRecordingStatus", () => {
  it("reads the recording trace, or idle", () => {
    expect(toRecordingStatus({ recording: true, traceId: "t1", startup: ["etcd"], exited: [] })).toEqual({
      state: "recording",
      traceId: "t1",
      startup: ["etcd"],
      exited: [],
    });
    expect(toRecordingStatus({ recording: false, traceId: "", startup: [], exited: [] })).toEqual({ state: "idle" });
  });
});

describe("recordingEnded", () => {
  it("is ended when nothing or another trace is recording, and not while unknown", () => {
    expect(recordingEnded("t1", { state: "idle" })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t2", startup: [], exited: [] })).toBe(true);
    expect(recordingEnded("t1", { state: "recording", traceId: "t1", startup: [], exited: [] })).toBe(false);
    expect(recordingEnded("t1", { state: "unknown", failure: plainNotice("down") })).toBe(false);
  });
});

describe("startFailureNotice", () => {
  it("is not a failure when another recording is running", () => {
    expect(startFailureNotice(new ConnectError("in progress", Code.AlreadyExists))).toBeUndefined();
  });

  it("says no component is running on failed_precondition, unless the error names another reason", () => {
    expect(startFailureNotice(new ConnectError("not ready", Code.FailedPrecondition))).toEqual({
      text: "記録の開始に失敗しました。動いているコンポーネントがないので、記録を始められません。",
      detail: "[failed_precondition] not ready",
    });
    const tracefs = new ConnectError("no tracefs", Code.FailedPrecondition, { [domainErrorHeader]: "tracefs-missing" });
    expect(startFailureNotice(tracefs)).toEqual({
      text: "記録の開始に失敗しました。コンポーネントのコンテナに tracefs がないため、追跡を始められません。",
      detail: "[failed_precondition] no tracefs",
    });
  });

  it("観測するコンポーネントがどれも終わっていれば、起動し直しが要ることを出す", () => {
    const exited = new ConnectError("exited", Code.FailedPrecondition, {
      [domainErrorHeader]: "component-not-running",
    });
    expect(startFailureNotice(exited)?.text).toBe(
      "記録の開始に失敗しました。観測するコンポーネントのプロセスが、どれも終わっています。クラスタを起動し直してから、もう一度記録してください。",
    );
  });

  it("says the picked goal is gone on not_found", () => {
    expect(startFailureNotice(new ConnectError("no goal g1", Code.NotFound))).toEqual({
      text: "記録の開始に失敗しました。選んだゴールが見つかりません。ほかのタブで消したかもしれません。",
      detail: "[not_found] no goal g1",
    });
  });
});

describe("stopFailureNotice", () => {
  it("is not a failure when the recording had already ended", () => {
    expect(stopFailureNotice(new ConnectError("no recording", Code.NotFound))).toBeUndefined();
    expect(stopFailureNotice(new ConnectError("down", Code.Unavailable))).toEqual({
      text: "記録の停止に失敗しました。バックエンドにつながりません。",
      detail: "[unavailable] down",
    });
  });
});
