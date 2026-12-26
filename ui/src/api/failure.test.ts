import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { createConnectTransport } from "@connectrpc/connect-web";
import { createClusterClient } from "./client";
import {
  domainErrorHeader,
  domainErrorKind,
  FailureError,
  failureNotice,
  failureReason,
  noticeOf,
  readNotice,
  unexplainedNotice,
} from "./failure";

describe("failureNotice", () => {
  const reasons = { [Code.NotFound]: "見つかりません" };

  it("adds the reason for the code", () => {
    expect(failureNotice("取得", new ConnectError("no such thing", Code.NotFound), reasons)).toEqual({
      text: "取得に失敗しました。見つかりません。",
      detail: "[not_found] no such thing",
    });
  });

  it("asks to see the original error for a code without a reason", () => {
    expect(failureNotice("取得", new ConnectError("boom", Code.Internal), reasons)).toEqual({
      text: "取得に失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "[internal] boom",
    });
  });

  it("tells tracefs missing and a finished trace apart from the page's failed_precondition reason by the kind", () => {
    const page = { [Code.FailedPrecondition]: "この起動のしかたでは使えません" };
    const withKind = (message: string, kind: string) =>
      new ConnectError(message, Code.FailedPrecondition, { [domainErrorHeader]: kind });
    expect(failureNotice("観測する箇所の変更", withKind("attach: x", "tracefs-missing"), page)).toEqual({
      text: "観測する箇所の変更に失敗しました。コンポーネントのコンテナに tracefs がないため、追跡を始められません。",
      detail: "[failed_precondition] attach: x",
    });
    expect(failureNotice("停止", withKind("trace t1", "trace-finished"), page)).toEqual({
      text: "停止に失敗しました。記録はもう終わっています。",
      detail: "[failed_precondition] trace t1",
    });
    expect(failureNotice("取得", withKind("no cluster", "not-ready"), page)).toEqual({
      text: "取得に失敗しました。この起動のしかたでは使えません。",
      detail: "[failed_precondition] no cluster",
    });
    expect(failureNotice("取得", new ConnectError("tracefs is missing", Code.FailedPrecondition), page)).toEqual({
      text: "取得に失敗しました。この起動のしかたでは使えません。",
      detail: "[failed_precondition] tracefs is missing",
    });
    expect(failureNotice("取得", withKind("x", "__proto__"), page)).toEqual({
      text: "取得に失敗しました。この起動のしかたでは使えません。",
      detail: "[failed_precondition] x",
    });
  });

  it("reads the kind from the error's metadata", () => {
    expect(domainErrorKind(new ConnectError("x", Code.NotFound, { [domainErrorHeader]: "not-found" }))).toBe(
      "not-found",
    );
    expect(domainErrorKind(new ConnectError("x", Code.Internal))).toBeUndefined();
  });

  it("explains permission_denied as the tracing permission", () => {
    expect(failureNotice("取得", new ConnectError("load: tracing is not permitted", Code.PermissionDenied))).toEqual({
      text: "取得に失敗しました。権限が足りず、eBPF の読み込みか uprobe のアタッチを断られました。",
      detail: "[permission_denied] load: tracing is not permitted",
    });
  });

  it("uses the common reason when the page has none, and the page's reason over it", () => {
    expect(failureNotice("取得", new ConnectError("down", Code.Unavailable), reasons)).toEqual({
      text: "取得に失敗しました。バックエンドにつながりません。",
      detail: "[unavailable] down",
    });
    expect(failureNotice("取得", new ConnectError("slow", Code.DeadlineExceeded))).toEqual({
      text: "取得に失敗しました。バックエンドから時間内に応答がありませんでした。",
      detail: "[deadline_exceeded] slow",
    });
    expect(
      failureNotice("取得", new ConnectError("down", Code.Unavailable), { [Code.Unavailable]: "止めています" }),
    ).toEqual({ text: "取得に失敗しました。止めています。", detail: "[unavailable] down" });
  });

  it("treats a thrown value that is not a ConnectError as unknown", () => {
    expect(failureNotice("取得", new Error("network down"), reasons)).toEqual({
      text: "取得に失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "[unknown] network down",
    });
  });
});

describe("バックエンドが動いていないとき", () => {
  /** 画面と同じ connect-web の通り道で、ブラウザの fetch が失敗したときのエラー。 */
  const failedCall = (reason: unknown) =>
    createClusterClient(createConnectTransport({ baseUrl: "http://localhost", fetch: () => Promise.reject(reason) }))
      .getStatus({})
      .then(
        () => undefined,
        (err: unknown) => err,
      );

  it("fetch がつながらない失敗（TypeError）を、つながらないと説明し、元の文を残す", async () => {
    const err = await failedCall(new TypeError("Failed to fetch"));
    expect(failureNotice("取得", err)).toEqual({
      text: "取得に失敗しました。バックエンドにつながりません。",
      detail: "[unknown] Failed to fetch",
    });
  });

  it("画面のコードのバグによる TypeError は、つながらないとは言わない", () => {
    expect(failureReason(new TypeError("x is undefined"))).toBeUndefined();
  });
});

describe("noticeOf", () => {
  it("FailureError が運ぶ通知をそのまま返し、ほかのエラーは操作の失敗にする", () => {
    const notice = { text: "設定値を読めません。", detail: "[internal] boom" };
    expect(noticeOf("ビルドし直し", new FailureError(notice))).toBe(notice);
    expect(noticeOf("ビルドし直し", new ConnectError("busy", Code.Internal)).text).toBe(
      "ビルドし直しに失敗しました。原因は「元のエラーを見る」で確かめてください。",
    );
  });
});

describe("unexplainedNotice", () => {
  it("元のエラーがあるときだけ、元のエラーを見てもらう文を続ける", () => {
    expect(unexplainedNotice("測定に失敗しました", "watch timed out")).toEqual({
      text: "測定に失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "watch timed out",
    });
    expect(unexplainedNotice("測定に失敗しました", "")).toEqual({ text: "測定に失敗しました。", detail: "" });
  });
});

describe("readNotice", () => {
  it("読めなかったものと理由を書き、理由が分からなければ元のエラーを見てもらう", () => {
    expect(readNotice("状態", new ConnectError("down", Code.Unavailable)).text).toBe(
      "状態を読めませんでした。バックエンドにつながりません。",
    );
    expect(readNotice("状態", new ConnectError("disk full", Code.Internal))).toEqual({
      text: "状態を読めませんでした。原因は「元のエラーを見る」で確かめてください。",
      detail: "[internal] disk full",
    });
  });
});
