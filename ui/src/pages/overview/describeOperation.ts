import type { Duration } from "@bufbuild/protobuf/wkt";
import { durationMs } from "../../api/duration";
import type { CommandOutput, OperationLogLine, OperationStep } from "../../gen/ui/v1/ui_pb";
import { describeProgress } from "./progress";

/** コマンドがしていることの表示名（CommandOutput.phase）。 */
const phaseLabels: Record<string, string> = {
  preparing: "リポジトリのサーバーがデータを準備しています",
  receiving: "リポジトリの履歴をダウンロードしています",
  resolving: "ダウンロードした差分を展開しています",
};

/** リポジトリからのデータがこの秒数届かなければ、通信が止まっている可能性があると画面に出す。 */
const stalledAfterSeconds = 30;

/** 経過した時間を、秒までの文にする（例: 8秒、5分3秒、1時間2分）。 */
export function describeElapsed(d: Duration | undefined): string {
  const total = d ? Math.max(0, Math.floor(durationMs(d) / 1000)) : 0;
  const [hours, minutes, seconds] = [Math.floor(total / 3600), Math.floor((total % 3600) / 60), total % 60];
  if (hours > 0) {
    return `${hours}時間${minutes}分`;
  }
  return minutes > 0 ? `${minutes}分${seconds}秒` : `${seconds}秒`;
}

/** コマンドがいま何をしているかの文。進み具合の行でなければ undefined（画面には出力の行だけを出す）。 */
export function describePhase({ phase, percent }: CommandOutput): string | undefined {
  // 展開が終わると、git はダウンロードしたコミットがそろっているかを確認する。そのあいだは何も出力しない。
  if (phase === "resolving" && percent === 100) {
    return "ダウンロードしたデータに欠けがないか確認しています";
  }
  const label = phaseLabels[phase];
  return label === undefined || percent === undefined ? label : `${label}（${percent}%）`;
}

/**
 * リポジトリとの通信が止まっている可能性があるときの文。ダウンロードが終わったあとの処理は通信をしないので、出さない。
 * 2分は internal/adapter/internal/gitrepo の StallTimeout。
 */
export function describeStall({ progress, output, idle }: OperationStep): string | undefined {
  if (progress?.step !== "resolve-source" || output?.phase === "resolving" || !idle) {
    return undefined;
  }
  if (durationMs(idle) < stalledAfterSeconds * 1000) {
    return undefined;
  }
  return `リポジトリからのデータが${describeElapsed(idle)}間届いていません。通信が止まっている可能性があります。URL が https で始まるリポジトリでは、この状態が2分続くと起動を中止します。中止したあとは、もう一度起動できます。`;
}

/**
 * ログの1行の文。手順の行は、画面の手順の表示と同じ文にし、失敗なら元のエラーを続ける。手順の失敗のあとには、操作全体の失敗が同じ
 * エラーで続くので、1つ前の行 before と同じエラーは省く。
 */
export function describeLogLine({ entry }: OperationLogLine, before?: OperationLogLine): string {
  switch (entry.case) {
    case "progress": {
      const { error } = entry.value;
      const repeated = before?.entry.case === "progress" && before.entry.value.error === error;
      return error === "" || repeated ? describeProgress(entry.value) : `${describeProgress(entry.value)} ${error}`;
    }
    case "text":
      return entry.value;
    case undefined:
      return "";
  }
}
