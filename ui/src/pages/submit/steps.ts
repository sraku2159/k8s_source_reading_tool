/**
 * データの送信の手順（docs/decisions/0022-ui-goal-motion-look.md の「画面ごとの分け方」）。
 * 「YAML を書く」「記録のしかたを選ぶ」「送る」の順に、一度に1つだけ出す。
 */
export const submitSteps = ["YAML を書く", "記録のしかたを選ぶ", "送る"] as const;

/** 最後の手順（送る）の位置。 */
export const lastStep = submitSteps.length - 1;

/**
 * 記録のしかた。record は1回送ってトレースに記録する。overhead は同じマニフェストを追跡しないときと追跡するときに
 * 何回かずつ送り、追跡のオーバーヘッドを測る（OverheadMeasure）。
 */
export type RecordingMode = "record" | "overhead";

/** 選べる記録のしかた1つ。label は選ぶところの名前、note は名前の下に出す説明。 */
export interface RecordingModeChoice {
  value: RecordingMode;
  label: string;
  note: string;
}

/** 選べる記録のしかた。最初の1つをデフォルトにする。 */
export const recordingModes: readonly RecordingModeChoice[] = [
  {
    value: "record",
    label: "送って記録する",
    note: "マニフェストを1回送り、送ってから起きた処理をトレースに記録します。",
  },
  {
    value: "overhead",
    label: "追跡のオーバーヘッドを測る",
    note: "マニフェストを、追跡しないときと追跡するときに同じ回数ずつ送り、かかる時間の差を測ります。トレースに残すのは追跡するときの1回目だけです。",
  },
];

/** YAML を書き終えて、次の手順へ進めるか。種類を選び、マニフェストが空でなければ進める。 */
export function canLeaveYamlStep(kindChosen: boolean, manifest: string): boolean {
  return kindChosen && manifest.trim() !== "";
}

/** 手順を step に移したときの位置。0 から最後の手順までに収める。 */
export function clampStep(step: number): number {
  return Math.min(Math.max(step, 0), lastStep);
}
