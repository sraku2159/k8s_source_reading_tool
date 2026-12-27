/** プロセスの失敗の理由。text は使う人に向けた文、detail は元の文（英語。ErrorDetail で見せる）。 */
export interface FailureReason {
  text: string;
  detail: string;
}

/**
 * 元の文（internal/adapter/componentruntime/process の wait、waitReady、settleStart）の形と、その意味。先に書いたものから比べる。
 * バックエンドの文を変えると合わなくなるので、同じ表（componentruntime/process の testdata/reasons.json）を両方のテストで読む。
 */
const known: readonly { pattern: RegExp; text: (match: RegExpExecArray) => string }[] = [
  { pattern: /^exited: signal: (.+)$/, text: ([, signal]) => `シグナル（${signal}）を受け取って終わりました。` },
  { pattern: /exited before it became ready/, text: () => "準備ができる前に、プロセスが終わりました。" },
  { pattern: /exited right after it became ready/, text: () => "準備ができた直後に、プロセスが終わりました。" },
  {
    pattern: /not ready within ([\w.]+)/,
    text: ([, limit]) => `${japaneseDuration(limit)}待っても、準備ができませんでした。`,
  },
  { pattern: /not ready: context canceled/, text: () => "準備ができるのを待っている途中で、起動を取りやめました。" },
];

/** 自分で終わったときの理由。終了コードは、通知の見出しに出る（describeFailure）。 */
const exitStatus = /^exited(: exit status \d+)?$/;

/**
 * 失敗の理由 reason（ProcessFailure.reason）を、使う人に向けた文にする。理由が残っていないか、終了コードのほかに伝えることが
 * なければ undefined。知らない形なら、起動の途中のエラー（プロセスを作れなかったなど）として、元の文を見てもらう。
 */
export function describeFailureReason({ reason }: { reason: string }): FailureReason | undefined {
  if (reason === "" || exitStatus.test(reason)) {
    return undefined;
  }
  for (const { pattern, text } of known) {
    const match = pattern.exec(reason);
    if (match) {
      return { text: text(match), detail: reason };
    }
  }
  return { text: "プロセスを起動する途中でエラーが起きました。", detail: reason };
}

/** Go の時間（例: 2m0s）を、日本語にする（例: 2分）。形が違えばそのまま返す。 */
function japaneseDuration(text: string): string {
  const match = /^(?:(\d+)h)?(?:(\d+)m)?(?:([\d.]+)s)?$/.exec(text);
  if (!match) {
    return text;
  }
  const units = ["時間", "分", "秒"];
  return match
    .slice(1)
    .map((n, i) => (n === undefined || Number(n) === 0 ? "" : `${n}${units[i]}`))
    .join("");
}
