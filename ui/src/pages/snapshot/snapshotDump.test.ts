import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { SnapshotGoroutineSchema } from "../../gen/ui/v1/ui_pb";
import { describeDumpError, describeLoadValueError, filterGoroutines, snapshotDumpUrl } from "./snapshotDump";

const goroutine = (id: bigint, fn: string, file: string, start: string) =>
  create(SnapshotGoroutineSchema, { id, current: { function: fn, file, line: 1n }, start });

describe("snapshotDumpUrl", () => {
  it("escapes the parts of the path", () => {
    expect(snapshotDumpUrl("s 1", "kube/x")).toBe("/snapshots/s%201/kube%2Fx");
  });
});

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

describe("describeDumpError", () => {
  it("explains failed_precondition", () => {
    expect(describeDumpError("goroutine の一覧の取得", new ConnectError("no reader", Code.FailedPrecondition))).toBe(
      "goroutine の一覧の取得に失敗しました。ダンプを開けません。コンポーネントごとのコンテナを使って起動していないか、ダンプを置いたコンテナが動いていません（failed_precondition）: no reader",
    );
  });
});

describe("describeLoadValueError", () => {
  it("asks to reopen the stack when the reference is no longer known", () => {
    expect(describeLoadValueError(new ConnectError("value r1", Code.NotFound))).toContain(
      "スタックを開き直してください",
    );
  });
  it("falls back to the general description", () => {
    expect(describeLoadValueError(new ConnectError("boom", Code.Internal))).toBe(
      "中身の読み込みに失敗しました（internal）: boom",
    );
  });
});
