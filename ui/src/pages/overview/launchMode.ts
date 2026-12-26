import { LaunchMode, type ArgAdjustment } from "../../gen/ui/v1/ui_pb";
import { writtenPins, type ComponentPins } from "./componentPins";

/** 起動オプションの渡し方（domain.LaunchMode）。fitted は合わせて起動、as-defined はそのまま起動。 */
export type LaunchChoice = "fitted" | "as-defined";

/** 渡し方の選択肢。label は画面の名前、note は何をするか、mode は StartCluster に渡す値。 */
export const launchChoices: readonly { value: LaunchChoice; label: string; note: string; mode: LaunchMode }[] = [
  {
    value: "fitted",
    label: "合わせて起動",
    note: "このツールが、ビルドしたバイナリにない起動オプションを外し、そのバージョンに要るものを足してから起動します。変えたものは、図のコンポーネントを押すと読めます。設定のページで変えた起動オプションは、ここでの選択では変わりません。渡すかデフォルトに戻すかは、「変えた起動オプション」で選びます。",
    mode: LaunchMode.FITTED,
  },
  {
    value: "as-defined",
    label: "そのまま起動",
    note: "このツールの定義に書いた起動オプションを、変えずに渡します。バイナリが受け取らなければ、そのコンポーネントは起動に失敗します。バージョンが合わないときの失敗を見たいときに選びます。このマシンで動かすのに要る環境変数は、どちらを選んでも渡します。",
    mode: LaunchMode.AS_DEFINED,
  },
];

/** 環境変数を渡したことを表す ArgAdjustment.action（domain.EnvSet）。 */
export const envSetAction = "env-set";

/** 起動のときにこのツールが変えた起動オプションの数と、渡した環境変数の数。 */
export interface LaunchChanges {
  options: number;
  env: number;
}

/** 起動のときに変えたものの一覧を、起動オプションと環境変数に分けて数える。 */
export function countChanges(adjustments: readonly Pick<ArgAdjustment, "action">[]): LaunchChanges {
  const env = adjustments.filter((a) => a.action === envSetAction).length;
  return { options: adjustments.length - env, env };
}

/** 名前 value の選択肢を返す。知らない名前なら undefined。 */
export function findLaunchChoice(value: string) {
  return launchChoices.find((c) => c.value === value);
}

/** 渡し方を選べるか。コンポーネントごとにバージョンを変えたときだけ選べる（docs/decisions/0036-dynamic-capabilities.md の「ストリーム」）。 */
export function canChooseLaunch(pins: ComponentPins): boolean {
  return Object.keys(writtenPins(pins)).length > 0;
}

/**
 * 起動に使う渡し方。chosen は利用者が選んだもの。すべて同じバージョンなら、選んだものによらず合わせて起動する。
 * コンポーネントごとに変えていて、まだ選んでいなければ、そのまま起動する（domain.StartSpec.LaunchMode のデフォルトと同じ）。
 */
export function launchChoice(pins: ComponentPins, chosen: LaunchChoice | undefined): LaunchChoice {
  return canChooseLaunch(pins) ? (chosen ?? "as-defined") : "fitted";
}

/**
 * 最後の起動で選んだ渡し方。mode は最後の起動での渡し方（ListSources の last_launch_mode）、started は最後の起動でコンポーネント
 * ごとに指定したバージョン。指定がなければ、選んだのではなく合わせて起動しただけなので undefined。
 */
export function startedLaunchChoice(mode: LaunchMode, started: ComponentPins): LaunchChoice | undefined {
  return canChooseLaunch(started) ? launchChoices.find((c) => c.mode === mode)?.value : undefined;
}
