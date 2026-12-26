import type { RestoreProblem } from "../../gen/ui/v1/ui_pb";

/** 同じ原因で読み戻せなかったコンポーネントのまとまり。reason は画面に出す理由、details は元のエラーの文。 */
export interface NotRestoredGroup {
  names: string[];
  reason: string;
  details: string[];
}

/** 原因（usecase.RestoreCause）ごとの理由。 */
const reasons: Record<string, string> = {
  unreadable:
    "前の起動の記録のファイルを読めませんでした。最後に起動したバージョンが分からないので、バージョンの入力は空になっています。起動するバージョンを入れるまで、クラスタは起動できません。変えていた起動オプションも分からないので、次の起動ではデフォルトの値になります。",
  "old-record":
    "古いバージョンのこのツールが残した記録なので、重ねた書き換え、変えた起動オプション、起動したプロセスが書かれていません。次の起動では、起動オプションはデフォルトの値になります。",
  "no-record": "前の起動の記録に、このコンポーネントがありません。",
  source: "ビルドに使ったソースが、手元で見つかりません。",
  state: "コンポーネントの状態を読めませんでした。",
  changing: "起動か停止の途中でした。",
  "other-process": "動いているプロセスが、前の起動の記録にあるものと違います。",
};

/** 読み戻せなかったものを、原因ごとにまとめる。知らない原因はそのまま出す。 */
export function groupNotRestored(problems: readonly RestoreProblem[]): NotRestoredGroup[] {
  const causes = [...new Set(problems.map((p) => p.cause))];
  return causes.map((cause) => {
    const same = problems.filter((p) => p.cause === cause);
    return {
      names: same.map((p) => p.component).filter((name) => name !== ""),
      reason: reasons[cause] ?? cause,
      details: same.map((p) => p.detail).filter((detail) => detail !== ""),
    };
  });
}

/** 変えていた設定値も分からなくなる原因。ほかの原因では、設定値は読み戻せている（usecase.Cluster.Restore）。 */
const settingsLostCauses: readonly string[] = ["unreadable", "old-record"];

/**
 * 前の起動で変えていた設定値が分からなくなったこと。なければ undefined。names は、そのコンポーネント。すべてのコンポーネントの
 * 設定値が分からなければ空。
 */
export function lostSettings(problems: readonly RestoreProblem[]): { names: string[] } | undefined {
  const lost = problems.filter((p) => settingsLostCauses.includes(p.cause));
  if (lost.length === 0) {
    return undefined;
  }
  return { names: lost.some((p) => p.component === "") ? [] : lost.map((p) => p.component) };
}
