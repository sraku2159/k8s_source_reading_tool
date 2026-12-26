import { readManifest, type JsonObject } from "./manifest";
import type { JsonSchema } from "./schema";
import type { KindTemplate } from "./useKindTemplate";

/** replicas の数を変えられるか。変えられなければ、その理由。note は、変えられるときに添える注意。 */
export type ScaleSupport = { ok: true; note?: string } | { ok: false; reason: string };

/** spec.replicas を整数で持つ種類のスキーマか。 */
function hasReplicas(schema: JsonSchema): boolean {
  return schema.properties?.spec?.properties?.replicas?.type === "integer";
}

/**
 * 選んだ種類の replicas の数を変えられるか。kubectl scale と同じく patch で spec.replicas だけを送るので、クラスタの返した
 * スキーマに spec.replicas があるかで決める。種類の名前やバージョンでは決めない（Deployment は apps/v1 のほか、古い
 * Kubernetes では apps/v1beta1 や extensions/v1beta1 にある）。スキーマを読めなかったときは、ないとは言い切れないので止めない。
 */
export function scaleSupport(template: KindTemplate): ScaleSupport {
  switch (template.state) {
    case "loaded":
      return hasReplicas(template.schema)
        ? { ok: true }
        : { ok: false, reason: "この種類には spec.replicas がありません。" };
    case "error":
      return { ok: true, note: "項目の説明を読めなかったので、この種類に spec.replicas があるかは分かりません。" };
    case "none":
    case "loading":
      return { ok: false, reason: "この種類の項目をまだ読み終わっていません。" };
  }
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
    return { ok: false, message: "マニフェストを読めません。YAML のエラーを直してください。" };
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
