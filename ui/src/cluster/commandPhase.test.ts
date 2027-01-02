import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";
import { CommandOutputSchema, HistoryDownloadSchema } from "../gen/ui/v1/ui_pb";
import { describeHistory, describePhase } from "./commandPhase";

it.each([
  [{ phase: "receiving", percent: 45 }, "ダウンロードしています（45%）"],
  [{ phase: "preparing" }, "リポジトリのサーバーがデータを準備しています"],
  [{ phase: "resolving", percent: 99 }, "ダウンロードした差分を展開しています（99%）"],
  [{ phase: "resolving", percent: 100 }, "ダウンロードしたデータに欠けがないか確認しています"],
  [{ text: "git fetch" }, undefined],
])("describePhase(%j) is %s", (init, want) => expect(describePhase(create(CommandOutputSchema, init))).toBe(want));

it.each([
  [{ state: "waiting" }, "クラスタの操作が終わると、ダウンロードを始めます。"],
  [{ state: "downloading" }, "リポジトリのサーバーに接続しています。"],
  [{ state: "downloading", output: { phase: "receiving", percent: 45 } }, "ダウンロードしています（45%）。"],
  [{ state: "retrying" }, "ダウンロードに失敗しました。23:15:00 にもう一度始めます。"],
])("describeHistory(%j) is %s", (init, want) =>
  expect(describeHistory(create(HistoryDownloadSchema, init), "23:15:00")).toBe(want),
);
