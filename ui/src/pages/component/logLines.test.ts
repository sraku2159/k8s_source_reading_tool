import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { LogLineSchema, type LogLine } from "../../gen/ui/v1/ui_pb";
import {
  appendCapped,
  describeLogError,
  filterLogLines,
  formatLogTime,
  initialLogs,
  linesSince,
  logsReducer,
  parseLogKind,
  type LogStreamEvent,
  type LogsState,
} from "./logLines";

const line = (text: string): LogLine => create(LogLineSchema, { text });
const texts = (s: { lines: readonly LogLine[] }) => s.lines.map((l) => l.text);
const received = (...t: string[]): LogStreamEvent => ({ type: "received", lines: t.map(line) });
const run = (events: LogStreamEvent[], from: LogsState = initialLogs) => events.reduce(logsReducer, from);

describe("parseLogKind", () => {
  it.each([
    ["build", "build"],
    ["run", "run"],
    [null, "run"],
    ["", "run"],
    ["other", "run"],
  ] as const)("reads %j as %s", (value, want) => {
    expect(parseLogKind(value)).toBe(want);
  });
});

describe("appendCapped", () => {
  it("appends while under the cap", () => {
    const got = appendCapped([line("a")], 0, [line("b")], 3);
    expect(texts(got)).toEqual(["a", "b"]);
    expect(got.dropped).toBe(0);
  });

  it("keeps the newest lines and counts the dropped ones", () => {
    const got = appendCapped([line("a"), line("b")], 4, [line("c"), line("d")], 3);
    expect(texts(got)).toEqual(["b", "c", "d"]);
    expect(got.dropped).toBe(5);
  });

  it("does not change its arguments", () => {
    const lines = [line("a")];
    appendCapped(lines, 0, [line("b"), line("c")], 1);
    expect(texts({ lines })).toEqual(["a"]);
  });
});

describe("logsReducer", () => {
  it("shows the past lines and then the new ones in order", () => {
    const s = run([{ type: "opened" }, received("a", "b"), received(), received("c")]);
    expect(s.opened).toBe(true);
    expect(texts(s)).toEqual(["a", "b", "c"]);
  });

  it("ignores heartbeats without making a new state", () => {
    const s = run([{ type: "opened" }, received("a")]);
    expect(logsReducer(s, received())).toBe(s);
  });

  it("replaces the lines when the stream is opened again, without duplicating them", () => {
    const before = run([{ type: "opened" }, received("a", "b")]);
    const reopened = logsReducer(before, { type: "opened" });
    // 開き直しただけでは消さない（すぐに送り直されるので、表示がちらつかないように）。
    expect(texts(reopened)).toEqual(["a", "b"]);
    expect(texts(run([received("a", "b"), received("c")], reopened))).toEqual(["a", "b", "c"]);
  });

  it("clears the lines when the reopened stream has no lines", () => {
    const before = run([{ type: "opened" }, received("a")]);
    const s = run([{ type: "opened" }, received()], before);
    expect(texts(s)).toEqual([]);
    expect(s.replacing).toBe(false);
  });

  it("keeps the error until the stream opens again", () => {
    const error = { code: Code.Unavailable, reason: undefined, detail: "gone", retrying: true };
    const failed = run([{ type: "opened" }, received("a"), { type: "failed", error }]);
    expect(failed.error).toEqual(error);
    expect(texts(failed)).toEqual(["a"]);
    expect(logsReducer(failed, { type: "opened" }).error).toBeUndefined();
  });

  it("caps the lines at 5000 and counts what was dropped, also after reopening", () => {
    const many = Array.from({ length: 5003 }, (_, i) => String(i));
    const s = run([{ type: "opened" }, received(...many)]);
    expect(s.lines).toHaveLength(5000);
    expect(s.lines[0].text).toBe("3");
    expect(s.dropped).toBe(3);
    const reopened = run([{ type: "opened" }, received("x")], s);
    expect(texts(reopened)).toEqual(["x"]);
    expect(reopened.dropped).toBe(0);
  });
});

describe("filterLogLines", () => {
  const lines = ["starting etcd", "Listening on 127.0.0.1:2379", "ready to serve", "listening on peer"].map(line);
  it.each([
    { query: "", want: [0, 1, 2, 3] },
    { query: "listening", want: [1, 3] },
    { query: " READY ", want: [2] },
    { query: "nothing", want: [] },
  ])("query $query keeps the lines $want with their original positions", ({ query, want }) => {
    const got = filterLogLines(lines, query);
    expect(got.map((s) => s.index)).toEqual(want);
    expect(got.map((s) => s.line)).toEqual(want.map((i) => lines[i]));
  });
});

describe("formatLogTime", () => {
  it("formats the local time as HH:MM:SS", () => {
    expect(formatLogTime(timestampFromDate(new Date(2026, 11, 13, 9, 5, 3)))).toBe("09:05:03");
  });

  it("is empty without a time", () => {
    expect(formatLogTime(undefined)).toBe("");
  });
});

describe("describeLogError", () => {
  const error = {
    code: Code.Unavailable,
    reason: "バックエンドにつながりません",
    detail: "[unavailable] gone",
    retrying: true,
  };
  it.each([
    [{ ...error, code: Code.NotFound, reason: undefined, retrying: false }, "etcd は定義にないコンポーネントです。"],
    [
      { ...error, code: Code.InvalidArgument, reason: undefined, retrying: false },
      "ログを読めませんでした。原因は「元のエラーを見る」で確かめてください。",
    ],
    [error, "ログのストリームが切れました。バックエンドにつながりません。つなぎ直しています。"],
    [{ ...error, reason: undefined }, "ログのストリームが切れました。つなぎ直しています。"],
  ])("describes %j", (error, want) => {
    expect(describeLogError("etcd", error)).toEqual({ text: want, detail: "[unavailable] gone" });
  });
});

describe("linesSince", () => {
  const at = (ms: number) => timestampFromDate(new Date(ms));
  const lines = [
    create(LogLineSchema, { text: "before", time: at(999) }),
    create(LogLineSchema, { text: "at", time: at(1000) }),
    create(LogLineSchema, { text: "no time" }),
    create(LogLineSchema, { text: "after", time: at(2001) }),
  ];

  it("leaves out the lines written before the time, and keeps the lines without a time", () => {
    expect(linesSince(lines, at(1000)).map((l) => l.text)).toEqual(["at", "no time", "after"]);
  });

  it("keeps every line when the time is not known", () => {
    expect(linesSince(lines, undefined)).toBe(lines);
  });
});
