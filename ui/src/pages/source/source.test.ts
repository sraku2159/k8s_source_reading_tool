import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { byteColumn, describeSourceError, rangeAround, shortCommit, splitLines, tokenize, widen } from "./source";

describe("tokenize", () => {
  it("splits a line into identifiers with their byte columns and the rest", () => {
    expect(tokenize("\tdc.syncDeployment(ctx, key)")).toEqual([
      { kind: "text", text: "\t" },
      { kind: "ident", text: "dc", column: 2 },
      { kind: "text", text: "." },
      { kind: "ident", text: "syncDeployment", column: 5 },
      { kind: "text", text: "(" },
      { kind: "ident", text: "ctx", column: 20 },
      { kind: "text", text: ", " },
      { kind: "ident", text: "key", column: 25 },
      { kind: "text", text: ")" },
    ]);
  });
  it("counts columns in bytes after non-ASCII text", () => {
    // 「名」は UTF-8 で 3 バイト。
    expect(tokenize('"名" + x').at(-1)).toEqual({ kind: "ident", text: "x", column: 9 });
    expect(byteColumn("名x", 1)).toBe(4);
  });
  it("returns no tokens for an empty line", () => {
    expect(tokenize("")).toEqual([]);
  });
});

describe("splitLines", () => {
  it("drops the empty line after the last newline", () => {
    expect(splitLines("a\nb\n")).toEqual(["a", "b"]);
    expect(splitLines("a\r\nb")).toEqual(["a", "b"]);
    expect(splitLines("")).toEqual([""]);
  });
});

describe("rangeAround and widen", () => {
  it("keeps the range inside the file", () => {
    expect(rangeAround(5, 100, 3)).toEqual({ first: 2, last: 8 });
    expect(rangeAround(2, 100, 3)).toEqual({ first: 1, last: 5 });
    expect(rangeAround(99, 100, 3)).toEqual({ first: 96, last: 100 });
    expect(rangeAround(500, 100, 3)).toEqual({ first: 97, last: 100 });
  });
  it("widens before or after", () => {
    expect(widen({ first: 40, last: 60 }, 100, "before", 50)).toEqual({ first: 1, last: 60 });
    expect(widen({ first: 40, last: 60 }, 100, "after", 50)).toEqual({ first: 40, last: 100 });
  });
});

describe("describeSourceError", () => {
  it("explains the code", () => {
    expect(describeSourceError("ソースコードの読み込み", new ConnectError("not built", Code.NotFound))).toEqual({
      text: "ソースコードの読み込みに失敗しました。見つかりません。コンポーネントをまだビルドしていないか、参照先にないファイルです。",
      detail: "[not_found] not built",
    });
  });
});

describe("shortCommit", () => {
  it("keeps the first 12 characters", () => {
    expect(shortCommit("0123456789abcdef")).toBe("0123456789ab");
  });
});
