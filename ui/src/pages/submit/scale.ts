import type { ObjectKind } from "../../gen/ui/v1/ui_pb";
import { readManifest, type JsonObject } from "./manifest";
import { kindKey } from "./submit";

/**
 * replicas の数を変えられる種類（spec.replicas を持ち、kube-apiserver が strategic merge patch で受け付けるもの）。
 * kubectl scale と同じく、patch で spec.replicas だけを送る。
 */
const scalableKinds: ReadonlySet<string> = new Set([
  "apps/v1/Deployment",
  "apps/v1/ReplicaSet",
  "apps/v1/StatefulSet",
  "/v1/ReplicationController",
]);

/** 種類 kind の replicas の数を変えられるか。 */
export function canScale(kind: Pick<ObjectKind, "group" | "version" | "kind">): boolean {
  return scalableKinds.has(kindKey(kind));
}

/** scale の patch を作った結果。作れなければ、その理由。 */
export type ScalePatch = { ok: true; patch: string } | { ok: false; message: string };

function text(v: unknown): string {
  return typeof v === "string" ? v : "";
}

/**
 * マニフェストの apiVersion、kind、metadata.name、metadata.namespace と replicas から、spec.replicas だけを変える
 * patch（JSON）を作る。送り先を決める項目は UI の API が manifest から読むので、patch にも入れる。
 */
export function scalePatch(manifest: string, replicas: number): ScalePatch {
  if (!Number.isInteger(replicas) || replicas < 0) {
    return { ok: false, message: "replicas は 0 以上の整数にしてください。" };
  }
  const read = readManifest(manifest);
  if (read.state !== "ok") {
    return { ok: false, message: "マニフェストを読めません。YAML の誤りを直してください。" };
  }
  const m = read.value;
  const metadata: JsonObject =
    m.metadata !== null && typeof m.metadata === "object" && !Array.isArray(m.metadata) ? m.metadata : {};
  const apiVersion = text(m.apiVersion);
  const kind = text(m.kind);
  const name = text(metadata.name);
  if (apiVersion === "" || kind === "" || name === "") {
    return { ok: false, message: "マニフェストに apiVersion、kind、metadata.name が要ります。" };
  }
  const namespace = text(metadata.namespace);
  const patch = {
    apiVersion,
    kind,
    metadata: namespace === "" ? { name } : { name, namespace },
    spec: { replicas },
  };
  return { ok: true, patch: JSON.stringify(patch) };
}
