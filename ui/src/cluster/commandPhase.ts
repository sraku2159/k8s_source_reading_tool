import type { CommandOutput, HistoryDownload } from "../gen/ui/v1/ui_pb";

/** コマンドがしていることの表示名（CommandOutput.phase）。 */
const phaseLabels: Record<string, string> = {
  preparing: "リポジトリのサーバーがデータを準備しています",
  receiving: "ダウンロードしています",
  resolving: "ダウンロードした差分を展開しています",
};

/** コマンドがいま何をしているかの文。進み具合の行でなければ undefined（画面には出力の行だけを出す）。 */
export function describePhase({ phase, percent }: CommandOutput): string | undefined {
  // 展開が終わると、git はダウンロードしたコミットがそろっているかを確認する。そのあいだは何も出力しない。
  if (phase === "resolving" && percent === 100) {
    return "ダウンロードしたデータに欠けがないか確認しています";
  }
  const label = phaseLabels[phase];
  return label === undefined || percent === undefined ? label : `${label}（${percent}%）`;
}

/** 残りの履歴のダウンロードの状態の文。retryTime は、失敗したあと、もう一度始める時刻の表示。 */
export function describeHistory({ state, output }: HistoryDownload, retryTime: string): string {
  switch (state) {
    case "waiting":
      return "クラスタの操作が終わると、ダウンロードを始めます。";
    case "retrying":
      return `ダウンロードに失敗しました。${retryTime} にもう一度始めます。`;
    default:
      return `${(output && describePhase(output)) ?? "リポジトリのサーバーに接続しています"}。`;
  }
}
