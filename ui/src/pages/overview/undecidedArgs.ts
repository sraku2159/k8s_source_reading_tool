import type { UndecidedArgs } from "../../gen/ui/v1/ui_pb";

/** 画面に出す、調べられずに変えなかった起動オプションか環境変数のまとまり。 */
export interface UndecidedGroup {
  /** 実際にしたことの文。 */
  action: string;
  args: string[];
  /** 調べられなかった原因の文。 */
  reason: string;
  /** 元のエラーの文。1つのエラーを1行にする。 */
  detail: string;
}

/** 調べられなかったときに、実際にしたこと（UndecidedArgs.action の値ごと）。 */
const actionTexts: Record<string, string> = {
  kept: "バイナリが受け取るかを調べられなかったので、外さずに渡しました",
  "not-added": "足す必要があるかを調べられなかったので、足しませんでした",
  "env-not-set": "この環境変数が要るかを調べられなかったので、渡しませんでした",
};

/** 調べられなかった原因（UndecidedArgs.cause の値ごと、domain.UnknownCause）。 */
const causeTexts: Record<string, string> = {
  "not-built": "調べるバイナリを、まだビルドしていません。",
  "not-run": "調べるためにバイナリを実行しようとしましたが、始められませんでした。",
  "timed-out": "調べるために実行したバイナリが、時間内に終わりませんでした。",
  "unreadable-answer": "調べるために実行したバイナリの出力を、このツールが読み取れませんでした。",
};
const unknownCause = "原因の種類は分かりません。「元のエラーを見る」で確かめられます。";

/**
 * 調べられなかったものを、したことと原因が同じものにまとめる。元のエラーの文には起動オプションの名前が入り、1つずつ違うので、まとめた
 * 中に並べる。並びは、最初に出てきた順。
 */
export function undecidedGroups(
  undecided: readonly Pick<UndecidedArgs, "action" | "args" | "reason" | "cause">[],
): UndecidedGroup[] {
  const groups = new Map<string, UndecidedGroup>();
  for (const u of undecided) {
    const reason = causeTexts[u.cause] ?? unknownCause;
    const key = `${u.action}\n${reason}`;
    const known = groups.get(key);
    groups.set(key, {
      action: actionTexts[u.action] ?? u.action,
      args: [...(known?.args ?? []), ...u.args],
      reason,
      detail: known === undefined ? u.reason : `${known.detail}\n${u.reason}`,
    });
  }
  return [...groups.values()];
}
