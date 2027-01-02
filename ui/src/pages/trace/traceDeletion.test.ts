import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { TraceExpirySchema, TraceKeepReason, UnreadableSchema } from "../../gen/ui/v1/ui_pb";
import {
  afterOne,
  deleteTraces,
  describeCaptures,
  describeDeleteError,
  describeDone,
  describeRemoveButton,
  describeSooner,
  groupKept,
  startOf,
  type DeletionProgress,
} from "./traceDeletion";

describe("afterOne", () => {
  const start = startOf(["t1", "t2"]);

  it("counts a deleted trace with its captures", () => {
    expect(afterOne(start, { captures: 2 })).toEqual({ deleted: 1, captures: 2, gone: 0, failed: [], rest: ["t2"] });
  });

  it("does not call a trace that is already gone a failure", () => {
    expect(afterOne(start, { error: new ConnectError("no such trace", Code.NotFound) })).toEqual({
      ...start,
      gone: 1,
      rest: ["t2"],
    });
  });

  it.each([
    [Code.Aborted, "消す前の確認のあとでゴールに結ばれたので"],
    [Code.FailedPrecondition, "保存がまだ終わっていないか"],
    [Code.Internal, "スナップショットか、トレースのファイルを消せなかったので"],
  ])("says why a trace was kept (code %s)", (code, want) => {
    const { failed, rest } = afterOne(start, { error: new ConnectError("why", code) });
    expect(failed.map((f) => f.id)).toEqual(["t1"]);
    expect(failed[0]?.failure.text).toContain(want);
    expect(failed[0]?.failure.detail).toContain("why");
    expect(rest).toEqual(["t2"]);
  });
});

describe("describeDeleteError", () => {
  it.each([
    ["goal", "読めないゴールがあり"],
    ["trace", "トレースのファイルの一部を読めず"],
  ])("tells an unreadable %s from a file that could not be deleted", (kind, want) => {
    const err = new ConnectError("line 1", Code.Internal, undefined, [{ desc: UnreadableSchema, value: { kind } }]);
    expect(describeDeleteError(err).text).toContain(want);
  });
});

describe("deleteTraces", () => {
  const unreachable = new ConnectError("fetch failed", Code.Unknown, undefined, undefined, new TypeError("fetch"));

  it("goes on after a failure and reports each step", async () => {
    const seen: number[] = [];
    const { progress } = await deleteTraces(
      ["t1", "t2", "t3"],
      (id) =>
        id === "t2" ? Promise.reject(new ConnectError("linked", Code.Aborted)) : Promise.resolve({ captures: 1 }),
      (p) => seen.push(p.rest.length),
      new AbortController().signal,
    );
    expect(progress).toMatchObject({ deleted: 2, captures: 2, rest: [] });
    expect(progress.failed.map((f) => f.id)).toEqual(["t2"]);
    expect(seen).toEqual([2, 1, 0]);
  });

  it("stops after the one in progress when it is told to", async () => {
    const controller = new AbortController();
    const asked: string[] = [];
    const { progress } = await deleteTraces(
      ["t1", "t2", "t3"],
      (id) => {
        asked.push(id);
        controller.abort();
        return Promise.resolve({ captures: 0 });
      },
      () => {},
      controller.signal,
    );
    expect(asked).toEqual(["t1"]);
    expect(progress).toMatchObject({ deleted: 1, rest: ["t2", "t3"] });
  });

  it("stops when the backend cannot be reached, instead of failing every other trace", async () => {
    const { progress, unreachable: why } = await deleteTraces(
      ["t1", "t2"],
      () => Promise.reject(unreachable),
      () => {},
      new AbortController().signal,
    );
    expect(progress).toEqual(startOf(["t1", "t2"]));
    expect(why?.text).toContain("バックエンドにつながりません");
  });
});

describe("groupKept", () => {
  it("groups by the reason and names each goal once", () => {
    const linked = (id: string, ...goalTitles: string[]) => ({ id, reason: TraceKeepReason.LINKED, goalTitles });
    const got = groupKept([
      linked("t1", "A"),
      { id: "t2", reason: TraceKeepReason.UNFINISHED, goalTitles: [] },
      linked("t3", "A", "B"),
    ]);
    expect(got.map((g) => [g.reason, g.ids])).toEqual([
      [TraceKeepReason.LINKED, ["t1", "t3"]],
      [TraceKeepReason.UNFINISHED, ["t2"]],
    ]);
    expect(got[0]?.text).toContain("（「A」、「B」）");
  });
});

describe("the texts", () => {
  it.each([
    ["loading", "確認が終わるまで消せません"],
    ["failed", "確認に失敗したので消せません"],
    [0, "消せるトレースはありません"],
    [3, "3 件を消す"],
  ] as const)("says on the button what it does, or why it cannot be pressed (%s)", (removable, want) => {
    expect(describeRemoveButton(removable)).toBe(want);
  });

  it("says how many captures go with the traces", () => {
    expect(describeCaptures(0, 0n)).toBe("一緒に消えるスナップショットはありません。");
    expect(describeCaptures(2, 3n * 1024n * 1024n)).toBe(
      "関数の入口で取ったスナップショット 2 個（約 3.0 MiB）も一緒に消えます。",
    );
    expect(describeCaptures(1, 0n)).toBe("関数の入口で取ったスナップショット 1 個も一緒に消えます。");
  });

  it("warns about the traces that will be removed sooner, and which are already overdue", () => {
    const at = (seconds: bigint) => create(TraceExpirySchema, { id: `${seconds}`, expiresAt: { seconds } });
    expect(describeSooner([], 0)).toBeUndefined();
    expect(describeSooner([at(100n), at(50n)], 60_000)).toContain("2 件は");
    expect(describeSooner([at(100n), at(50n)], 60_000)).toContain("そのうち 1 件は、その期限をすでに過ぎているので");
    expect(describeSooner([at(100n)], 60_000)).toMatch(/一番早い期限は 1970-01-0[12] .* です。$/);
  });

  it("sums up the result", () => {
    const done: DeletionProgress = { deleted: 3, captures: 1, gone: 2, failed: [], rest: ["t9"] };
    expect(describeDone(done)).toBe(
      "3 件のトレースを消しました。関数の入口で取ったスナップショットも 1 個消しました。2 件は、すでに消えていました。途中で止めたので、残りの 1 件は消していません。",
    );
    expect(describeDone(done, true)).toMatch(
      /残りの 1 件は消していません。ただし、最後に消そうとした1件は、消えているかもしれません。$/,
    );
  });
});
