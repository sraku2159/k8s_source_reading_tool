/**
 * ステップの ID の番号（s41 なら 41）。バックエンドは ID を、記録に届いた順に s1、s2… と振る（ui.proto の Trace.steps）。
 * その形でない ID では undefined。
 */
export function recordedNumber(stepId: string): number | undefined {
  const digits = /^s(\d+)$/.exec(stepId)?.[1];
  return digits === undefined ? undefined : Number(digits);
}

/**
 * 画面でステップを呼ぶ番号（「ステップ 41」の 41）。URL の ID（s41）と同じ番号にする。並びの中の位置で呼ぶと、並べ方が変わる
 * たびに同じステップの呼び方が変わり、ID とも違ってしまうため（#1015）。番号のない ID は、そのまま使う。
 */
export function stepNumber(stepId: string): string {
  return recordedNumber(stepId)?.toString() ?? stepId;
}
