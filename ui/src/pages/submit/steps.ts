import { readManifest } from "./manifest";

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

/** YAML を書く手順から先へ進めない理由。detail は元のエラーの文（英語）で、なければ空。 */
export interface StepBlock {
  reason: string;
  detail: string;
}

/**
 * YAML を書く手順から先へ進めない理由を返す。進めるなら undefined。読めない YAML は、kube-apiserver に届く前にこのツールの中で
 * 失敗し、送っても Kubernetes の動きは見られないので、送る前に止めて直す所を知らせる。書き方の正しい YAML は、中身が
 * 間違っていても止めない（kube-apiserver が断るところを見られる）。
 */
export function yamlStepBlock(kindChosen: boolean, manifest: string): StepBlock | undefined {
  if (!kindChosen) {
    return { reason: "種類を選ぶと、次へ進めます。", detail: "" };
  }
  if (manifest.trim() === "") {
    return { reason: "YAML が空なので、次へ進めません。", detail: "" };
  }
  const read = readManifest(manifest);
  switch (read.state) {
    case "ok":
      return undefined;
    case "not-object":
      return {
        reason: "YAML の一番上がオブジェクトでないので、送れません。「kind: Pod」のように、キーと値で書いてください。",
        detail: "",
      };
    case "invalid":
      return read.sendable
        ? undefined
        : {
            reason: `YAML の書き方が正しくないので、送れません。${read.line === undefined ? "" : `${read.line}行目の近くを`}直すと、次へ進めます。`,
            detail: read.message,
          };
  }
}

/** 手順を step に移したときの位置。0 から最後の手順までに収める。 */
export function clampStep(step: number): number {
  return Math.min(Math.max(step, 0), lastStep);
}
