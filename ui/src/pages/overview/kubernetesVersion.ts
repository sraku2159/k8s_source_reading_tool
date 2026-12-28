import type { MessageInitShape } from "@bufbuild/protobuf";
import type { ComponentSource, StartClusterRequestSchema } from "../../gen/ui/v1/ui_pb";
import { componentPinnedRule, writtenPins, type ComponentPins } from "./componentPins";
import { canChooseLaunch, findLaunchChoice, launchChoice, type LaunchChoice } from "./launchMode";

/** Kubernetes のソースの名前（sourcecatalog/builtin の SourceKubernetes）。起動の指定（pins）の鍵に使う。 */
export const kubernetesSource = "kubernetes";

/**
 * 起動のし方の入力。version は全体の Kubernetes のバージョン、pins はコンポーネントごとのバージョン、launch は選んだ起動
 * オプションの渡し方（まだ選んでいなければ undefined）、record は最初から記録するか、resetData は保存したデータを消してから
 * 起動するか、resetSettings は変えた設定値をデフォルトに戻すコンポーネント。
 */
export interface StartInput {
  version: string;
  pins?: ComponentPins;
  launch?: LaunchChoice;
  record?: boolean;
  resetData?: boolean;
  resetSettings?: readonly string[];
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
  resetSettings = [],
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
    ...(resetSettings.length > 0 ? { resetSettings: [...resetSettings] } : {}),
  };
}

/**
 * 最後に起動したときの、全体の Kubernetes のバージョン（sources は ListSources の last_started）。まだ起動していないか、作業ツリーなら空。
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
 * バージョンの入力を空にすると、どうなるかの説明。needsVersion は、最後に起動したバージョンが分からず、空のままでは起動できないこと。
 * started は、最後に起動したバージョン（まだなければ空）で、書き換えるまで入力に入っている。
 */
export function describeEmptyVersion({ needsVersion, started }: { needsVersion: boolean; started: string }): string {
  if (needsVersion) {
    return "最後に起動したバージョンが分からないので、空のままでは起動できません。";
  }
  return started
    ? "開いたときは、最後に起動したバージョンが入っています。空にすると、デフォルトのバージョンで起動します。"
    : "空なら、デフォルトのバージョンで起動します。";
}

/**
 * 入力の version と pins で起動すると、どのバージョンになるかの説明。defaultVersion は、指定しなければ使うバージョン（分からなければ
 * 空）、latest は最新の正式リリース（分からなければ空）、started は、最後に起動したバージョン（まだなければ空）。
 */
export function describePlannedVersion(
  { version, pins = {} }: Pick<StartInput, "version" | "pins">,
  { defaultVersion, latest = "", started }: { defaultVersion: string; latest?: string; started: string },
): string {
  const ref = version.trim();
  const others =
    Object.keys(writtenPins(pins)).length > 0 ? "下でバージョンを個別に指定したコンポーネントを除き、" : "";
  if (!ref) {
    const mark = defaultVersion === latest ? "（最新の正式リリース）" : " ";
    return `入力が空なので、${others}${defaultVersion ? `デフォルトの ${defaultVersion}${mark}` : "デフォルトのバージョン"}で起動します。`;
  }
  return `${others}${ref}${ref === started ? "（最後に起動したバージョン）" : " "}で起動します。`;
}

/**
 * 最後の起動からのバージョンの変わり方。none は、変わらないか、まだ起動していない。changed は、指定が変わる。unknown は、変わるか
 * どうか分からない（最後の起動を読めないか、作業ツリーで起動したか、同じブランチでもソースが進んでいるかもしれない）。
 */
export type VersionChange = "none" | "changed" | "unknown";

/**
 * 指すソースが動かない参照先（リリースのタグの形か、省略していないコミットのハッシュ）か。バックエンドの判定（domain.SourceSpec.Fixed）と
 * そろえる。違うと、起動の前の確認の中で、バージョンは変わらないと言いながら、ビルドするかは調べるまで分からないと言う。
 */
export const isFixedRef = (ref: string) =>
  /^v\d+\.\d+\.\d+(-(alpha|beta|rc)\.\d+)?$|^([0-9a-f]{40}|[0-9a-f]{64})$/.test(ref);

/**
 * 起動のし方の入力で起動すると、最後の起動からバージョンが変わるか。last は、最後の起動の参照先と、全体とコンポーネントごとの
 * バージョン。読めていなければ undefined。
 */
export function versionChange(
  { version, pins = {} }: Pick<StartInput, "version" | "pins">,
  last: { sources: readonly ComponentSource[]; version: string; pins: ComponentPins } | undefined,
): VersionChange {
  if (last?.sources.length === 0) {
    return "none";
  }
  if (!last?.version) {
    return "unknown";
  }
  const written = writtenPins(pins);
  const refs = (p: ComponentPins) => JSON.stringify(Object.entries(writtenPins(p)).sort());
  if (version.trim() !== last.version || refs(pins) !== refs(last.pins)) {
    return "changed";
  }
  return [last.version, ...Object.values(written)].every(isFixedRef) ? "none" : "unknown";
}
