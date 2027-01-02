import { timestampDate, type Timestamp } from "@bufbuild/protobuf/wkt";
import type { FailureNotice } from "../../api/failure";
import type { FeatureGate, KEP, PullRequest } from "../../gen/ui/v1/ui_pb";

/** KEP の表示名。題がなければ番号。 */
export function kepName(kep: KEP): string {
  const number = `KEP-${kep.number.toString()}`;
  return kep.title ? `${number} ${kep.title}` : number;
}

/** feature gate の段階（domain.FeatureStage）の表示名。知らない段階はそのまま出す。 */
const stageLabels: Record<string, string> = {
  alpha: "アルファ",
  beta: "ベータ",
  ga: "GA",
  deprecated: "非推奨",
};

export function stageLabel(stage: string): string {
  return stageLabels[stage] ?? stage;
}

/** feature gate の参照先でのデフォルト値と段階を1行で表す。 */
export function describeGate(gate: FeatureGate): string {
  const value = gate.default ? "有効" : "無効";
  const lock = gate.lockToDefault ? "、デフォルト値に固定" : "";
  return `デフォルトは${value}（${stageLabel(gate.stage)}${lock}）`;
}

/** マージした日（手元の時刻で年-月-日）。分からなければ空。 */
export function mergedDay(mergedAt: Timestamp | undefined): string {
  if (!mergedAt) {
    return "";
  }
  const d = timestampDate(mergedAt);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** PR の表示名（#番号 題）。 */
export function pullRequestName(pr: PullRequest): string {
  return pr.title ? `#${pr.number.toString()} ${pr.title}` : `#${pr.number.toString()}`;
}

/**
 * 行の PR の読み込みが、PR の本文を GitHub から読む所で失敗したか。git の履歴を読めないときや、バックエンドにつながらないときは false。
 * バックエンドは、元のエラーの文に読んでいた所（lineinfosource/git の「pull request details」）を入れる。
 */
export const failedOnGitHub = (failure: FailureNotice): boolean =>
  failure.detail.includes("pull request details: github:");
