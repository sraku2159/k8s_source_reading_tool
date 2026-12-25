/** プロセスを終わらせたエラーの行の形。--help と同じ起動オプションの一覧が続くログでも、この行だけを拾えるように、行の頭から合わせる。 */
const fatal: readonly RegExp[] = [
  // Go の実行時のエラー。
  /^(panic|fatal error): /,
  // cobra（Kubernetes のコンポーネント。例: Error: unknown flag: --name）と、Go の flag（etcd）。
  /^Error: /,
  /^(unknown (shorthand )?flag|flag provided but not defined)\b/,
  /^invalid (argument|(boolean )?value) ".*" for /,
  // klog の Fatal と、klog の Error で書いてから終わるもの（component-base の cli.Run）。
  /^F\d{4} /,
  /^E\d{4} .*"command failed"/,
  // etcd のログ（zap の JSON と、3.4 以前の capnslog の Critical）。
  /"level":"(fatal|panic)"/,
  /^\d{4}-\d{2}-\d{2} \S+ C \| /,
];

/** このツールが、プロセスを起動するたびに実行のログに、ビルドするたびにビルドのログに書く行（internal/adapter/componentruntime/process）。 */
const launched = /^\$ /;

/** 実行かビルドのログ lines のうち、最後に起動したプロセスか、最後のビルドが書いた行。 */
export function lastRun<Line extends { text: string }>(lines: readonly Line[]): Line[] {
  return lines.slice(lines.findLastIndex(({ text }) => launched.test(text)) + 1);
}

const isFatal = ({ text }: { text: string }) => fatal.some((form) => form.test(text));

/** 実行のログ lines から、最後に起動したプロセスを終わらせたエラーと見られる行（causeLines と同じ書式の行）を、すべて選ぶ。 */
export function endingLines<Line extends { text: string }>(lines: readonly Line[]): Line[] {
  return lastRun(lines).filter(isFatal);
}

/**
 * 実行のログ lines から、最後に起動したプロセスの、原因と見られる行を、新しいものから max 行まで選び、ログの順に返す。
 * 最後の tail 行は、別に全部出すので除く。
 */
export function causeLines<Line extends { text: string }>(
  lines: readonly Line[],
  { tail, max }: { tail: number; max: number },
): Line[] {
  const run = lastRun(lines);
  return run
    .slice(0, Math.max(0, run.length - tail))
    .filter(isFatal)
    .slice(-max);
}
