import type { MessageInitShape } from "@bufbuild/protobuf";
import type { ComponentSource, StartClusterRequestSchema } from "../../gen/ui/v1/ui_pb";

/** Kubernetes のソースの名前（sourcecatalog/builtin の SourceKubernetes）。起動の指定（pins）の鍵に使う。 */
export const kubernetesSource = "kubernetes";

/**
 * 行を観測する定義（probecatalog/builtin の probes.yaml）が行番号を持つ Kubernetes のバージョン。ほかのバージョンでは
 * 行の観測が外れる。行を探し直す仕組みが入ったら、この一覧と lineProbeNotice は要らなくなる。
 */
export const versionsWithLineProbes: readonly string[] = ["v1.36.0", "v1.37.0"];

/**
 * 入力したバージョン version と、起動を最初から記録するか record から、StartCluster の要求を作る。バージョンが空白だけなら
 * 何も指定せず、定義のデフォルトで起動する。場所（location）は書かず、バックエンドが定義のデフォルトの場所を補う。
 */
export function startRequest(version: string, record = false): MessageInitShape<typeof StartClusterRequestSchema> {
  const ref = version.trim();
  return { ...(ref ? { pins: { [kubernetesSource]: { ref } } } : {}), ...(record ? { record } : {}) };
}

/** 最後に起動したときの Kubernetes のバージョン（ListSources の参照先）。まだ起動していないか、作業ツリーなら空。 */
export function lastStartedVersion(sources: readonly ComponentSource[]): string {
  const spec = sources.find((s) => s.source?.name === kubernetesSource)?.source?.build?.resolved?.spec;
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
