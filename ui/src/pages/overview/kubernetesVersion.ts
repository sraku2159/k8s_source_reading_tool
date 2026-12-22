import type { MessageInitShape } from "@bufbuild/protobuf";
import type { ComponentSource, StartClusterRequestSchema } from "../../gen/ui/v1/ui_pb";
import { componentPinnedRule, writtenPins, type ComponentPins } from "./componentPins";
import { canChooseLaunch, findLaunchChoice, launchChoice, type LaunchChoice } from "./launchMode";

/** Kubernetes のソースの名前（sourcecatalog/builtin の SourceKubernetes）。起動の指定（pins）の鍵に使う。 */
export const kubernetesSource = "kubernetes";

/**
 * 行を観測する定義（probecatalog/builtin の probes.yaml）が行番号を持つ Kubernetes のバージョン。ほかのバージョンでは
 * 行の観測が外れる。行を探し直す仕組みが入ったら、この一覧と lineProbeNotice は要らなくなる。
 */
export const versionsWithLineProbes: readonly string[] = ["v1.36.0", "v1.37.0"];

/**
 * 起動のし方の入力。version は全体の Kubernetes のバージョン、pins はコンポーネントごとのバージョン、launch は選んだ起動
 * オプションの渡し方（まだ選んでいなければ undefined）、record は最初から記録するか、resetData は保存したデータを消してから
 * 起動するか。
 */
export interface StartInput {
  version: string;
  pins?: ComponentPins;
  launch?: LaunchChoice;
  record?: boolean;
  resetData?: boolean;
}

/**
 * 起動のし方の入力から、StartCluster の要求を作る。バージョンが空白だけなら何も指定せず、定義のデフォルトで起動する。
 * 場所（location）は書かず、バックエンドが定義の場所を補う。渡し方は、選べるときだけ指定する。
 */
export function startRequest({
  version,
  pins = {},
  launch,
  record = false,
  resetData = false,
}: StartInput): MessageInitShape<typeof StartClusterRequestSchema> {
  const ref = version.trim();
  const written = Object.entries(writtenPins(pins));
  return {
    ...(ref ? { pins: { [kubernetesSource]: { ref } } } : {}),
    ...(written.length > 0
      ? { componentPins: Object.fromEntries(written.map(([name, r]) => [name, { ref: r }])) }
      : {}),
    ...(canChooseLaunch(pins) ? { launchMode: findLaunchChoice(launchChoice(pins, launch))?.mode } : {}),
    ...(record ? { record } : {}),
    ...(resetData ? { resetData } : {}),
  };
}

/**
 * 最後に起動したときの、全体の Kubernetes のバージョン（ListSources の参照先）。まだ起動していないか、作業ツリーなら空。
 * コンポーネントごとに指定したものは除く。Kubernetes のコンポーネントをすべて指定していたら、依存の情報（etcd のバージョン）を
 * 読んだコミットを返す。
 */
export function lastStartedVersion(sources: readonly ComponentSource[]): string {
  const whole = sources.find((s) => s.source?.name === kubernetesSource && s.source.rule !== componentPinnedRule);
  if (!whole) {
    return sources.find((s) => s.source?.dependency?.from === kubernetesSource)?.source?.dependency?.fromCommit ?? "";
  }
  const spec = whole.source?.build?.resolved?.spec;
  return spec && !spec.workingTree ? spec.ref : "";
}

/**
 * 入力したバージョンで行の観測が外れるときの案内。空（デフォルトのバージョン）と、行番号を持つバージョンなら出さない。
 */
export function lineProbeNotice(version: string): string | undefined {
  const ref = version.trim();
  if (!ref || versionsWithLineProbes.includes(ref)) {
    return undefined;
  }
  return (
    `${versionsWithLineProbes.join(" と ")} 以外のバージョンでは、行を観測する定義が使えません。` +
    "このバージョンでも起動でき、関数の入口と戻りは記録できますが、workqueue の Add などの処理を関連付けにくくなります。"
  );
}
