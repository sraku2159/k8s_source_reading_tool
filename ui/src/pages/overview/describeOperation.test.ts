import { create } from "@bufbuild/protobuf";
import { DurationSchema } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";
import { CommandOutputSchema, OperationLogLineSchema, OperationStepSchema } from "../../gen/ui/v1/ui_pb";
import { describeElapsed, describeLogLine, describePhase, describeStall } from "./describeOperation";

const seconds = (n: number) => create(DurationSchema, { seconds: BigInt(n) });

it.each([
  [0, "0秒"],
  [59, "59秒"],
  [303, "5分3秒"],
  [3725, "1時間2分"],
])("describeElapsed(%d) is %s", (n, want) => expect(describeElapsed(seconds(n))).toBe(want));

it.each([
  [{ phase: "receiving", percent: 45 }, "リポジトリの履歴をダウンロードしています（45%）"],
  [{ phase: "preparing" }, "リポジトリのサーバーがデータを準備しています"],
  [{ phase: "resolving", percent: 99 }, "ダウンロードした差分を展開しています（99%）"],
  [{ phase: "resolving", percent: 100 }, "ダウンロードしたデータに欠けがないか確認しています"],
  [{ text: "git fetch" }, undefined],
])("describePhase(%j) is %s", (init, want) => expect(describePhase(create(CommandOutputSchema, init))).toBe(want));

describe("describeStall", () => {
  const stall = (step: string, phase: string, idle: number) =>
    describeStall(
      create(OperationStepSchema, { progress: { step }, output: { text: "x", phase }, idle: seconds(idle) }),
    );

  it("tells how long nothing has arrived from the repository", () => {
    expect(stall("resolve-source", "receiving", 45)).toMatch(/^リポジトリからのデータが45秒間届いていません。/);
    // 最初の進み具合が届く前も、リポジトリからの応答を待っている。
    expect(stall("resolve-source", "", 30)).toMatch(/^リポジトリからのデータが30秒間/);
  });

  it("says nothing for a short silence, for local work, and for the other steps", () => {
    expect(stall("resolve-source", "receiving", 29)).toBeUndefined();
    expect(stall("resolve-source", "resolving", 300)).toBeUndefined();
    expect(stall("build", "", 300)).toBeUndefined();
  });
});

it("describes the lines of the log, and does not repeat the error of the failed step", () => {
  const line = (entry: Parameters<typeof create<typeof OperationLogLineSchema>>[1]) =>
    create(OperationLogLineSchema, entry);
  const failed = (step: string, target: string) =>
    line({ entry: { case: "progress", value: { step, target, status: "failed", error: "exit 1" } } });
  expect(describeLogLine(line({ entry: { case: "text", value: "git fetch" } }))).toBe("git fetch");
  expect(describeLogLine(failed("build", "etcd"))).toBe("ビルド（etcd）: 失敗 exit 1");
  expect(describeLogLine(failed("start", ""), failed("build", "etcd"))).toBe("クラスタの起動: 失敗");
});
