import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { failureNotice } from "../../api/failure";
import { SnapshotGoroutineSchema } from "../../gen/ui/v1/ui_pb";
import { describeLoadValueError, filterGoroutines, parseGoroutine, putFirst } from "./dumpReader";

const goroutine = (id: bigint, fn: string, file: string, start: string) =>
  create(SnapshotGoroutineSchema, { id, current: { function: fn, file, line: 1n }, start });

describe("filterGoroutines", () => {
  const gs = [
    goroutine(1n, "main.main", "cmd/kube-apiserver/apiserver.go", "runtime.main"),
    goroutine(
      7n,
      "k8s.io/apiserver/pkg/endpoints/handlers.createHandler",
      "handlers/create.go",
      "net/http.(*conn).serve",
    ),
    goroutine(17n, "runtime.gopark", "", "k8s.io/client-go/tools/cache.(*Reflector).Run"),
  ];
  it("returns every goroutine for an empty query", () => {
    expect(filterGoroutines(gs, "  ").map((g) => g.id)).toEqual([1n, 7n, 17n]);
  });
  it("matches the function, the file, the start function and the ID without case", () => {
    expect(filterGoroutines(gs, "CREATEHANDLER").map((g) => g.id)).toEqual([7n]);
    expect(filterGoroutines(gs, "apiserver.go").map((g) => g.id)).toEqual([1n]);
    expect(filterGoroutines(gs, "reflector").map((g) => g.id)).toEqual([17n]);
    expect(filterGoroutines(gs, "7").map((g) => g.id)).toEqual([7n, 17n]);
  });
});

describe("putFirst", () => {
  const gs = [1n, 7n, 17n].map((id) => goroutine(id, "f", "", ""));
  it("moves the given goroutine to the front and keeps the rest in order", () => {
    expect(putFirst(gs, 17n).map((g) => g.id)).toEqual([17n, 1n, 7n]);
  });
  it("keeps the order when there is none or it is missing", () => {
    expect(putFirst(gs, undefined).map((g) => g.id)).toEqual([1n, 7n, 17n]);
    expect(putFirst(gs, 99n).map((g) => g.id)).toEqual([1n, 7n, 17n]);
  });
});

describe("describeLoadValueError", () => {
  const describeError = failureNotice;
  it("asks to reopen the stack when the reference is no longer known", () => {
    expect(describeLoadValueError(new ConnectError("value r1", Code.NotFound), describeError)).toEqual({
      text: expect.stringContaining("スタックを開き直してください"),
      detail: "[not_found] value r1",
    });
  });
  it("falls back to the general description", () => {
    expect(describeLoadValueError(new ConnectError("boom", Code.Internal), describeError)).toEqual({
      text: "中身の読み込みに失敗しました。原因は「元のエラーを見る」で確かめてください。",
      detail: "[internal] boom",
    });
  });
});

describe("parseGoroutine", () => {
  it("reads the goroutine ID from the query", () => {
    expect(parseGoroutine("7")).toBe(7n);
    expect(parseGoroutine("7", 9n)).toBe(7n);
  });

  it("falls back when the query is missing or not an ID", () => {
    expect(parseGoroutine(null)).toBeUndefined();
    expect(parseGoroutine(null, 9n)).toBe(9n);
    expect(parseGoroutine("", 9n)).toBe(9n);
    expect(parseGoroutine("-1", 9n)).toBe(9n);
    expect(parseGoroutine("7x")).toBeUndefined();
  });
});
